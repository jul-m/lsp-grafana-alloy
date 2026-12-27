package main

import (
	"bytes"
	_ "embed"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const generatedTypesImport = "types \"github.com/jul-m/lsp-grafana-alloy/src/internal/types\""

type generatedComponent struct {
	Name      string
	Detail    string
	Doc       string
	DocURL    string
	LabelHint string
	Scopes    map[string]map[string]generatedAttr
	Exports   map[string]generatedAttr
}

type generatedAttr struct {
	Doc         string
	DocURL      string
	Type        string
	Default     string
	Required    bool
	RequiresRef bool
	EnumValues  []string
	IsBlock     bool
	AllowsLabel bool
	Repeatable  bool
}

type generatedFunction struct {
	Name       string
	Detail     string
	Doc        string
	DocURL     string
	Signature  string
	ReturnType string
	Params     []generatedFunctionParam
	Snippet    string
}

type generatedConstant struct {
	Name     string
	Detail   string
	Doc      string
	DocURL   string
	TypeName string
}

const productName = "Alloy"

var productNameParamPattern = regexp.MustCompile(`\{\{<\s*param\s+"PRODUCT_NAME"\s*>\}\}`)
var repeatedWhitespacePattern = regexp.MustCompile(`[ \t]{2,}`)

func normalizeDocValue(text string) string {
	if text == "" {
		return ""
	}
	text = productNameParamPattern.ReplaceAllString(text, productName)
	text = repeatedWhitespacePattern.ReplaceAllString(text, " ")
	return strings.TrimSpace(text)
}

type generatedFunctionParam struct {
	Name     string
	Type     string
	Optional bool
	Variadic bool
}

type generatedExportedFieldTypeRule struct {
	BoolArgument string
	TrueType     string
	FalseType    string
}

type functionHint struct {
	Signature  string
	ReturnType string
	Params     []generatedFunctionParam
	Snippet    string
}

var builtinFunctionOverrides = map[string]functionHint{
	"array.combine_maps": {
		Signature:  "array.combine_maps(left, right, keys, keep_unmatched)",
		ReturnType: "list(map(any))",
		Params: []generatedFunctionParam{
			{Name: "left", Type: "list(map(any))"},
			{Name: "right", Type: "list(map(any))"},
			{Name: "keys", Type: "list(string)"},
			{Name: "keep_unmatched", Type: "bool", Optional: true},
		},
	},
	"array.concat": {
		Signature:  "array.concat(values...)",
		ReturnType: "list(any)",
		Params: []generatedFunctionParam{
			{Name: "values", Type: "list(any)", Variadic: true, Optional: true},
		},
	},
	"array.group_by": {
		Signature:  "array.group_by(items, key, drop_unmatched)",
		ReturnType: "list(map(any))",
		Params: []generatedFunctionParam{
			{Name: "items", Type: "list(map(any))"},
			{Name: "key", Type: "string"},
			{Name: "drop_unmatched", Type: "bool"},
		},
	},
	"coalesce": {
		Signature:  "coalesce(values...)",
		ReturnType: "any",
		Params: []generatedFunctionParam{
			{Name: "values", Type: "any", Variadic: true, Optional: true},
		},
		Snippet: "coalesce(${1:value1}, ${2:value2})",
	},
}

type table struct {
	Headers []string
	Rows    [][]string
}

type section struct {
	Heading string
	Path    []string
	Lines   []string
}

func main() {
	var (
		repoPath = flag.String("repo", "submodules/alloy", "Path to a local grafana/alloy checkout (git submodule)")
		outPath  = flag.String("out", "src/registry/alloy_generated.go", "Generated Go output path")
		refresh  = flag.String("refresh-schema", "", "Compile Alloy, write its schema to this path and exit")
	)
	flag.Parse()

	resolvedRepo, cleanup, err := resolveRepo(*repoPath)
	if err != nil {
		fatalf("resolve repo: %v", err)
	}
	defer cleanup()

	if *refresh != "" {
		if err := refreshSchema(resolvedRepo, *refresh); err != nil {
			fatalf("%v", err)
		}
		return
	}

	components, configBlocks, configBlockSingletons, err := parseAlloyDocs(resolvedRepo)
	if err != nil {
		fatalf("parse docs: %v", err)
	}
	if len(components) == 0 {
		fatalf("no components parsed from %s", resolvedRepo)
	}
	if len(configBlocks) == 0 {
		fatalf("no configuration blocks parsed from %s", resolvedRepo)
	}

	builtinFunctions, err := parseStdlibFunctions(resolvedRepo)
	if err != nil {
		fatalf("parse stdlib functions: %v", err)
	}
	builtinConstants, err := parseStdlibConstants(resolvedRepo)
	if err != nil {
		fatalf("parse stdlib constants: %v", err)
	}

	content, err := renderGeneratedFile(resolvedRepo, components, configBlocks, configBlockSingletons, builtinFunctions, builtinConstants)
	if err != nil {
		fatalf("render generated file: %v", err)
	}
	content = dedupePackageClause(content)
	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		fatalf("mkdir %s: %v", filepath.Dir(*outPath), err)
	}
	if err := os.WriteFile(*outPath, content, 0o644); err != nil {
		fatalf("write %s: %v", *outPath, err)
	}
	fmt.Fprintf(os.Stdout, "generated %s from %s with %d components and %d configuration blocks\n", *outPath, resolvedRepo, len(components), len(configBlocks))
}

func resolveRepo(repoPath string) (string, func(), error) {
	if repoPath == "" {
		return "", nil, fmt.Errorf("empty repo path")
	}
	info, err := os.Stat(repoPath)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() {
		return "", nil, fmt.Errorf("repo path is not a directory: %s", repoPath)
	}
	if _, err := os.Stat(filepath.Join(repoPath, "docs", "sources", "reference", "components")); err != nil {
		return "", nil, fmt.Errorf("invalid alloy repo at %s: %w", repoPath, err)
	}
	return repoPath, func() {}, nil
}

func parseAlloyDocs(repoRoot string) (map[string]generatedComponent, map[string]generatedComponent, map[string]bool, error) {
	sharedSchemas, err := parseSharedSchemas(filepath.Join(repoRoot, "docs", "sources", "shared"))
	if err != nil {
		return nil, nil, nil, err
	}

	components, err := parseComponentDocs(repoRoot, sharedSchemas)
	if err != nil {
		return nil, nil, nil, err
	}

	configBlocks, configBlockSingletons, err := parseConfigBlockDocs(repoRoot, sharedSchemas)
	if err != nil {
		return nil, nil, nil, err
	}

	schema, err := loadSchema()
	if err != nil {
		return nil, nil, nil, err
	}
	applyComponentSchemas(components, schema.Components)
	applyConfigBlockSchemas(configBlocks, schema.ConfigBlocks)

	return components, configBlocks, configBlockSingletons, nil
}

func parseComponentDocs(repoRoot string, sharedSchemas map[string]map[string]generatedAttr) (map[string]generatedComponent, error) {
	components := map[string]generatedComponent{}
	componentRoot := filepath.Join(repoRoot, "docs", "sources", "reference", "components")
	err := filepath.WalkDir(componentRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(path) != ".md" || entry.Name() == "_index.md" {
			return nil
		}
		component, ok, err := parseComponentDoc(path, componentRoot, sharedSchemas)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		components[component.Name] = component
		return nil
	})
	if err != nil {
		return nil, err
	}
	return components, nil
}

func parseConfigBlockDocs(repoRoot string, sharedSchemas map[string]map[string]generatedAttr) (map[string]generatedComponent, map[string]bool, error) {
	blocks := map[string]generatedComponent{}
	singletons := map[string]bool{}
	configBlockRoot := filepath.Join(repoRoot, "docs", "sources", "reference", "config-blocks")
	err := filepath.WalkDir(configBlockRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(path) != ".md" || entry.Name() == "_index.md" {
			return nil
		}
		block, singleton, ok, err := parseConfigBlockDoc(path, configBlockRoot, sharedSchemas)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		blocks[block.Name] = block
		singletons[block.Name] = singleton
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return blocks, singletons, nil
}

func parseSharedSchemas(sharedRoot string) (map[string]map[string]generatedAttr, error) {
	shared := map[string]map[string]generatedAttr{}
	err := filepath.WalkDir(sharedRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(path) != ".md" {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(content), "\n")
		tbl, _ := firstTable(lines, func(headers []string) bool {
			return hasHeader(headers, "name") && hasHeader(headers, "type") && hasHeader(headers, "description")
		})
		if tbl == nil {
			return nil
		}
		attrs := attrsFromTable(*tbl, "")
		if len(attrs) == 0 {
			return nil
		}
		rel, err := filepath.Rel(sharedRoot, path)
		if err != nil {
			return err
		}
		shared[filepath.ToSlash(rel)] = attrs
		return nil
	})
	return shared, err
}

func parseComponentDoc(path, componentRoot string, sharedSchemas map[string]map[string]generatedAttr) (generatedComponent, bool, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return generatedComponent{}, false, err
	}
	lines := strings.Split(string(content), "\n")
	name := markdownTitle(lines)
	if name == "" || !strings.Contains(name, ".") {
		return generatedComponent{}, false, nil
	}

	component := generatedComponent{
		Name:    name,
		Detail:  firstSentence(extractSummary(lines)),
		Doc:     extractSummary(lines),
		DocURL:  referenceDocURL(componentRoot, path, "components"),
		Scopes:  map[string]map[string]generatedAttr{"": {}},
		Exports: map[string]generatedAttr{},
	}
	linkRefs := markdownLinkDefinitions(lines)
	if component.Detail == "" {
		component.Detail = name
	}
	if component.Doc == "" {
		component.Doc = name
	}

	if argsSection := sectionLines(lines, "## Arguments"); len(argsSection) > 0 {
		if tbl, _ := firstTable(argsSection, func(headers []string) bool {
			return hasHeader(headers, "name") && hasHeader(headers, "type") && hasHeader(headers, "description")
		}); tbl != nil {
			mergeAttrs(component.Scopes[""], attrsFromTable(*tbl, component.DocURL+"#arguments"))
		}
	}

	for _, heading := range []string{"## Exported fields", "## Exports"} {
		exportsSection := sectionLines(lines, heading)
		if len(exportsSection) == 0 {
			continue
		}
		anchor := component.DocURL + "#" + slugifyAnchor(strings.TrimSpace(strings.TrimPrefix(heading, "## ")))
		if tbl, _ := firstTable(exportsSection, func(headers []string) bool {
			return hasHeader(headers, "name") && hasHeader(headers, "type") && hasHeader(headers, "description")
		}); tbl != nil {
			mergeAttrs(component.Exports, attrsFromTable(*tbl, anchor))
		}
		for _, lookup := range sharedLookups(exportsSection) {
			if sharedAttrs, ok := sharedSchemas[lookup]; ok {
				cloned := cloneAttrs(sharedAttrs)
				for name, attr := range cloned {
					attr.DocURL = anchor
					cloned[name] = attr
				}
				mergeAttrs(component.Exports, cloned)
			}
		}
	}

	documentBlocks(component.Scopes, lines, component.DocURL, linkRefs, sharedSchemas)

	return component, true, nil
}

func parseConfigBlockDoc(path, configBlockRoot string, sharedSchemas map[string]map[string]generatedAttr) (generatedComponent, bool, bool, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return generatedComponent{}, false, false, err
	}
	lines := strings.Split(string(content), "\n")
	name := markdownTitle(lines)
	if name == "" {
		return generatedComponent{}, false, false, nil
	}

	block := generatedComponent{
		Name:   name,
		Detail: firstSentence(extractSummary(lines)),
		Doc:    extractSummary(lines),
		DocURL: referenceDocURL(configBlockRoot, path, "config-blocks"),
		Scopes: map[string]map[string]generatedAttr{"": {}},
	}
	linkRefs := markdownLinkDefinitions(lines)
	if block.Detail == "" {
		block.Detail = name
	}
	if block.Doc == "" {
		block.Doc = name
	}

	if argsSection := sectionLines(lines, "## Arguments"); len(argsSection) > 0 {
		if tbl, _ := firstTable(argsSection, func(headers []string) bool {
			return hasHeader(headers, "name") && hasHeader(headers, "type") && hasHeader(headers, "description")
		}); tbl != nil {
			mergeAttrs(block.Scopes[""], attrsFromTable(*tbl, block.DocURL+"#arguments"))
		}
	}

	documentBlocks(block.Scopes, lines, block.DocURL, linkRefs, sharedSchemas)

	labelHint, hasLabel := configBlockUsageLabel(name, lines)
	block.LabelHint = labelHint
	singleton := !hasLabel
	return block, singleton, true, nil
}

// documentBlocks fills scopes from the "Blocks" table and from the section of each block.
func documentBlocks(scopes map[string]map[string]generatedAttr, lines []string, docURL string, linkRefs map[string]string, sharedSchemas map[string]map[string]generatedAttr) {
	if tbl, _ := firstTable(sectionLines(lines, "## Blocks"), func(headers []string) bool {
		return (hasHeader(headers, "block") || hasHeader(headers, "name")) && hasHeader(headers, "description")
	}); tbl != nil {
		blockColumn := blockTableColumn(*tbl)
		for _, row := range tbl.Rows {
			cell := cellByHeader(*tbl, row, blockColumn)
			path := blockPathFromCell(cell)
			if len(path) == 0 {
				continue
			}
			blockURL := docURL + "#blocks"
			if anchor := blockAnchorFromCell(cell, linkRefs); anchor != "" {
				blockURL = docURL + "#" + anchor
			}
			addBlockPath(scopes, path, cleanInline(cellByHeader(*tbl, row, "description")), blockURL)
		}
	}

	for _, sec := range blockSections(lines) {
		sectionURL := docURL + "#" + slugifyAnchor(sec.Heading)
		attrs := map[string]generatedAttr{}
		for _, lookup := range sharedLookups(sec.Lines) {
			mergeAttrs(attrs, sharedSchemas[lookup])
		}
		if tbl, _ := firstTable(sec.Lines, func(headers []string) bool {
			return hasHeader(headers, "name") && hasHeader(headers, "type") && hasHeader(headers, "description")
		}); tbl != nil {
			mergeAttrs(attrs, attrsFromTable(*tbl, sectionURL))
		}
		if len(attrs) == 0 {
			continue
		}
		for name, attr := range attrs {
			attr.DocURL = sectionURL
			attrs[name] = attr
		}
		// A block is documented under its own name, or under the headings of its parents.
		scope := pathKey(sec.Path)
		ensureScope(scopes, scope)
		mergeAttrs(scopes[scope], attrs)
	}
}

func configBlockUsageLabel(name string, lines []string) (string, bool) {
	usage := sectionLines(lines, "## Usage")
	if len(usage) == 0 {
		return "", false
	}
	placeholderPattern := regexp.MustCompile(`"(<[^>]+>)"`)
	labelPattern := regexp.MustCompile(`"[^"]+"`)
	for _, line := range usage {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "```") {
			continue
		}
		if !strings.HasPrefix(trimmed, name) {
			continue
		}
		header := trimmed
		if brace := strings.Index(header, "{"); brace >= 0 {
			header = header[:brace]
		}
		if match := placeholderPattern.FindStringSubmatch(header); len(match) == 2 {
			return match[1], true
		}
		if labelPattern.MatchString(header) {
			return "", true
		}
	}
	return "", false
}

func normalizeGeneratedDocs(components map[string]generatedComponent, configBlocks map[string]generatedComponent, builtinFunctions []generatedFunction, builtinConstants []generatedConstant) {
	for name, component := range components {
		component.Detail = normalizeDocValue(component.Detail)
		component.Doc = normalizeDocValue(component.Doc)
		for scope, attrs := range component.Scopes {
			for attrName, attr := range attrs {
				attr.Doc = normalizeDocValue(attr.Doc)
				attrs[attrName] = attr
			}
			component.Scopes[scope] = attrs
		}
		for exportName, export := range component.Exports {
			export.Doc = normalizeDocValue(export.Doc)
			component.Exports[exportName] = export
		}
		components[name] = component
	}

	for name, block := range configBlocks {
		block.Detail = normalizeDocValue(block.Detail)
		block.Doc = normalizeDocValue(block.Doc)
		for scope, attrs := range block.Scopes {
			for attrName, attr := range attrs {
				attr.Doc = normalizeDocValue(attr.Doc)
				attrs[attrName] = attr
			}
			block.Scopes[scope] = attrs
		}
		for exportName, export := range block.Exports {
			export.Doc = normalizeDocValue(export.Doc)
			block.Exports[exportName] = export
		}
		configBlocks[name] = block
	}

	for i := range builtinFunctions {
		builtinFunctions[i].Detail = normalizeDocValue(builtinFunctions[i].Detail)
		builtinFunctions[i].Doc = normalizeDocValue(builtinFunctions[i].Doc)
	}

	for i := range builtinConstants {
		builtinConstants[i].Detail = normalizeDocValue(builtinConstants[i].Detail)
		builtinConstants[i].Doc = normalizeDocValue(builtinConstants[i].Doc)
	}
}

func renderGeneratedFile(repoRoot string, components map[string]generatedComponent, configBlocks map[string]generatedComponent, configBlockSingletons map[string]bool, builtinFunctions []generatedFunction, builtinConstants []generatedConstant) ([]byte, error) {
	var buf bytes.Buffer
	normalizeGeneratedDocs(components, configBlocks, builtinFunctions, builtinConstants)
	buf.WriteString("package registry\n\n")
	buf.WriteString("import " + generatedTypesImport + "\n\n")
	buf.WriteString("// Code generated by generate-alloy-registry; DO NOT EDIT.\n")
	fmt.Fprintf(&buf, "// Source: %s\n\n", repoRoot)

	componentNames := sortedKeys(components)
	configBlockNames := sortedKeys(configBlocks)

	buf.WriteString("var Components = map[string]types.ComponentInfo{\n")
	for _, name := range componentNames {
		component := components[name]
		fmt.Fprintf(&buf, "\t%q: {Detail: %q, Doc: %q, DocURL: %q", name, component.Detail, component.Doc, component.DocURL)
		if component.LabelHint != "" {
			fmt.Fprintf(&buf, ", LabelHint: %q", component.LabelHint)
		}
		buf.WriteString("},\n")
	}
	buf.WriteString("}\n\n")

	buf.WriteString("var ComponentDocs = map[string]string{\n")
	for _, name := range componentNames {
		fmt.Fprintf(&buf, "\t%q: %q,\n", name, components[name].Doc)
	}
	buf.WriteString("}\n\n")

	buf.WriteString("var ConfigurationBlocks = map[string]types.ComponentInfo{\n")
	for _, name := range configBlockNames {
		block := configBlocks[name]
		fmt.Fprintf(&buf, "\t%q: {Detail: %q, Doc: %q, DocURL: %q", name, block.Detail, block.Doc, block.DocURL)
		if block.LabelHint != "" {
			fmt.Fprintf(&buf, ", LabelHint: %q", block.LabelHint)
		}
		buf.WriteString("},\n")
	}
	buf.WriteString("}\n\n")

	buf.WriteString("var ConfigurationBlockSingletons = map[string]bool{\n")
	for _, name := range configBlockNames {
		if configBlockSingletons[name] {
			fmt.Fprintf(&buf, "\t%q: true,\n", name)
		}
	}
	buf.WriteString("}\n\n")

	writeScopes(&buf, "ComponentAttrs", components)

	buf.WriteString("\nvar ComponentExports = map[string]map[string]types.AttrInfo{\n")
	for _, name := range componentNames {
		fmt.Fprintf(&buf, "\t%q: {\n", name)
		writeAttrs(&buf, components[name].Exports)
		buf.WriteString("\t},\n")
	}
	buf.WriteString("}\n")

	exportedRules := detectGeneratedExportedFieldTypeRules(components)
	buf.WriteString("\nvar GeneratedExportedFieldTypeRules = map[string]map[string]struct {\n")
	buf.WriteString("\tBoolArgument string\n")
	buf.WriteString("\tTrueType     string\n")
	buf.WriteString("\tFalseType    string\n")
	buf.WriteString("}{\n")
	for _, name := range sortedKeys(exportedRules) {
		fmt.Fprintf(&buf, "\t%q: {\n", name)
		for _, exportName := range sortedKeys(exportedRules[name]) {
			rule := exportedRules[name][exportName]
			fmt.Fprintf(&buf, "\t\t%q: {BoolArgument: %q, TrueType: %q, FalseType: %q},\n", exportName, rule.BoolArgument, rule.TrueType, rule.FalseType)
		}
		buf.WriteString("\t},\n")
	}
	buf.WriteString("}\n")

	buf.WriteString("\n")
	writeScopes(&buf, "ConfigurationBlockAttrs", configBlocks)

	knownProps := collectKnownProperties(components, configBlocks)
	buf.WriteString("\nvar KnownProperties = []string{\n")
	for _, prop := range knownProps {
		fmt.Fprintf(&buf, "\t%q,\n", prop)
	}
	buf.WriteString("}\n")

	buf.WriteString("\nvar BuiltinConstants = []types.BuiltinConstant{\n")
	for _, c := range builtinConstants {
		fmt.Fprintf(&buf, "\t{Name: %q", c.Name)
		if c.Detail != "" {
			fmt.Fprintf(&buf, ", Detail: %q", c.Detail)
		}
		if c.Doc != "" {
			fmt.Fprintf(&buf, ", Doc: %q", c.Doc)
		}
		if c.DocURL != "" {
			fmt.Fprintf(&buf, ", DocURL: %q", c.DocURL)
		}
		if c.TypeName != "" {
			fmt.Fprintf(&buf, ", TypeName: %q", c.TypeName)
		}
		buf.WriteString("},\n")
	}
	buf.WriteString("}\n")

	buf.WriteString("\nvar BuiltinFunctions = []types.BuiltinFunction{\n")
	for _, fn := range builtinFunctions {
		fmt.Fprintf(&buf, "\t{Name: %q", fn.Name)
		if fn.Detail != "" {
			fmt.Fprintf(&buf, ", Detail: %q", fn.Detail)
		}
		if fn.Doc != "" {
			fmt.Fprintf(&buf, ", Doc: %q", fn.Doc)
		}
		if fn.DocURL != "" {
			fmt.Fprintf(&buf, ", DocURL: %q", fn.DocURL)
		}
		if fn.Signature != "" {
			fmt.Fprintf(&buf, ", Signature: %q", fn.Signature)
		}
		if fn.ReturnType != "" {
			fmt.Fprintf(&buf, ", ReturnType: %q", fn.ReturnType)
		}
		if len(fn.Params) > 0 {
			buf.WriteString(", Params: []types.BuiltinFunctionParam{")
			for i, p := range fn.Params {
				if i > 0 {
					buf.WriteString(", ")
				}
				fmt.Fprintf(&buf, "{Name: %q", p.Name)
				if p.Type != "" {
					fmt.Fprintf(&buf, ", TypeName: %q", p.Type)
				}
				if p.Optional {
					buf.WriteString(", Optional: true")
				}
				if p.Variadic {
					buf.WriteString(", Variadic: true")
				}
				buf.WriteString("}")
			}
			buf.WriteString("}")
		}
		if fn.Snippet != "" {
			fmt.Fprintf(&buf, ", Snippet: %q", fn.Snippet)
		}
		buf.WriteString("},\n")
	}
	buf.WriteString("}\n")

	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, err
	}
	return formatted, nil
}

// writeScopes writes one variable per block, then the table that lists them: a single literal is too large a
// function for the WebAssembly compiler.
func writeScopes(buf *bytes.Buffer, variable string, blocks map[string]generatedComponent) {
	prefix := strings.ToLower(variable[:1]) + variable[1:] + "_"
	part := func(name string) string { return prefix + strings.ReplaceAll(name, ".", "_") }
	for _, name := range sortedKeys(blocks) {
		fmt.Fprintf(buf, "var %s = map[string]map[string]types.AttrInfo{\n", part(name))
		for _, scope := range sortedKeys(blocks[name].Scopes) {
			fmt.Fprintf(buf, "\t%q: {\n", scope)
			writeAttrs(buf, blocks[name].Scopes[scope])
			buf.WriteString("\t},\n")
		}
		buf.WriteString("}\n\n")
	}
	fmt.Fprintf(buf, "var %s = map[string]map[string]map[string]types.AttrInfo{\n", variable)
	for _, name := range sortedKeys(blocks) {
		fmt.Fprintf(buf, "\t%q: %s,\n", name, part(name))
	}
	buf.WriteString("}\n")
}

func writeAttrs(buf *bytes.Buffer, attrs map[string]generatedAttr) {
	for _, name := range sortedKeys(attrs) {
		attr := attrs[name]
		fmt.Fprintf(buf, "\t\t%q: {Doc: %q", name, attr.Doc)
		for _, text := range []struct{ field, value string }{
			{"DocURL", attr.DocURL}, {"TypeName", attr.Type}, {"DefaultVal", attr.Default},
		} {
			if text.value != "" {
				fmt.Fprintf(buf, ", %s: %q", text.field, text.value)
			}
		}
		if len(attr.EnumValues) > 0 {
			fmt.Fprintf(buf, ", EnumValues: %#v", attr.EnumValues)
		}
		for _, flag := range []struct {
			field string
			set   bool
		}{
			{"Required", attr.Required}, {"RequiresRef", attr.RequiresRef}, {"IsBlock", attr.IsBlock},
			{"AllowsLabel", attr.AllowsLabel}, {"Repeatable", attr.Repeatable},
		} {
			if flag.set {
				fmt.Fprintf(buf, ", %s: true", flag.field)
			}
		}
		buf.WriteString("},\n")
	}
}

func addBlockPath(scopes map[string]map[string]generatedAttr, parts []string, description, docURL string) {
	parentScope := pathKey(parts[:len(parts)-1])
	ensureScope(scopes, parentScope)
	ensureScope(scopes, pathKey(parts))
	leaf := parts[len(parts)-1]
	attr := scopes[parentScope][leaf]
	attr.IsBlock = true
	// By default, nested blocks do not allow labels
	// Exceptions can be added by setting AllowsLabel = true in special cases
	attr.AllowsLabel = false
	if description != "" {
		attr.Doc = description
	}
	if docURL != "" {
		attr.DocURL = docURL
	}
	scopes[parentScope][leaf] = attr
}

func ensureScope(scopes map[string]map[string]generatedAttr, scope string) {
	if _, ok := scopes[scope]; !ok {
		scopes[scope] = map[string]generatedAttr{}
	}
}

func pathKey(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	key := parts[0]
	for _, part := range parts[1:] {
		key += "/" + part
	}
	return key
}

func mergeAttrs(dst, src map[string]generatedAttr) {
	for key, value := range src {
		existing := dst[key]
		if value.Doc != "" {
			existing.Doc = value.Doc
		}
		if value.Type != "" {
			existing.Type = value.Type
		}
		if value.Default != "" {
			existing.Default = value.Default
		}
		if value.DocURL != "" {
			existing.DocURL = value.DocURL
		}
		existing.Required = existing.Required || value.Required
		existing.RequiresRef = existing.RequiresRef || value.RequiresRef
		if len(value.EnumValues) > 0 {
			existing.EnumValues = append([]string(nil), value.EnumValues...)
		}
		existing.IsBlock = existing.IsBlock || value.IsBlock
		existing.Repeatable = existing.Repeatable || value.Repeatable
		dst[key] = existing
	}
}

func cloneAttrs(src map[string]generatedAttr) map[string]generatedAttr {
	cloned := make(map[string]generatedAttr, len(src))
	mergeAttrs(cloned, src)
	return cloned
}

func attrsFromTable(tbl table, docURL string) map[string]generatedAttr {
	attrs := map[string]generatedAttr{}
	for _, row := range tbl.Rows {
		name := cleanName(cellByHeader(tbl, row, "name"))
		if name == "" {
			continue
		}
		typeName := normalizeGeneratedTypeName(cleanInline(cellByHeader(tbl, row, "type")))
		typeNameLower := strings.ToLower(typeName)
		description := cleanInline(cellByHeader(tbl, row, "description"))
		defaultValue := cleanInline(cellByHeader(tbl, row, "default"))
		required := strings.ToLower(cleanInline(cellByHeader(tbl, row, "required")))
		attr := generatedAttr{
			Doc:         description,
			DocURL:      docURL,
			Type:        typeName,
			Default:     defaultValue,
			Required:    required == "yes" || required == "true",
			RequiresRef: strings.Contains(typeName, "Capsule(") || strings.Contains(typeName, "Receiver"),
		}
		if typeNameLower == "bool" || typeNameLower == "boolean" {
			attr.EnumValues = []string{"true", "false"}
		}
		attrs[name] = attr
	}
	return attrs
}

func normalizeGeneratedTypeName(typeName string) string {
	raw := strings.TrimSpace(typeName)
	normalized := strings.ToLower(strings.ReplaceAll(raw, "`", ""))
	normalized = strings.ReplaceAll(normalized, " ", "")
	if normalized == "stringorsecret" || normalized == "string|secret" {
		return "`string|secret`"
	}
	return raw
}

func detectGeneratedExportedFieldTypeRules(components map[string]generatedComponent) map[string]map[string]generatedExportedFieldTypeRule {
	out := map[string]map[string]generatedExportedFieldTypeRule{}
	for componentName, component := range components {
		if len(component.Exports) == 0 {
			continue
		}
		for exportName, export := range component.Exports {
			if normalizedGeneratedTypeName(export.Type) != "string|secret" {
				continue
			}
			if boolArg := candidateSecretToggleArg(exportName, component.Scopes[""]); boolArg != "" {
				if out[componentName] == nil {
					out[componentName] = map[string]generatedExportedFieldTypeRule{}
				}
				out[componentName][exportName] = generatedExportedFieldTypeRule{
					BoolArgument: boolArg,
					TrueType:     "secret",
					FalseType:    "string",
				}
			}
		}
	}
	return out
}

func candidateSecretToggleArg(exportName string, rootAttrs map[string]generatedAttr) string {
	candidates := []string{"is_secret", exportName + "_is_secret"}
	for _, name := range candidates {
		attr, ok := rootAttrs[name]
		if !ok {
			continue
		}
		if normalizedGeneratedTypeName(attr.Type) == "bool" {
			return name
		}
	}
	return ""
}

func normalizedGeneratedTypeName(typeName string) string {
	t := strings.ToLower(strings.TrimSpace(typeName))
	t = strings.ReplaceAll(t, "`", "")
	t = strings.ReplaceAll(t, " ", "")
	return t
}

func markdownLinkDefinitions(lines []string) map[string]string {
	defs := map[string]string{}
	re := regexp.MustCompile(`^\[([^\]]+)\]:\s*(\S+)\s*$`)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		m := re.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		defs[m[1]] = strings.TrimSpace(m[2])
	}
	return defs
}

func blockAnchorFromCell(cell string, refs map[string]string) string {
	refRe := regexp.MustCompile(`\[[^\]]+\]\[([^\]]+)\]`)
	if m := refRe.FindStringSubmatch(cell); m != nil {
		target := refs[m[1]]
		if strings.HasPrefix(target, "#") {
			return strings.TrimPrefix(target, "#")
		}
	}
	linkRe := regexp.MustCompile(`\[[^\]]+\]\((#[^\)]+)\)`)
	if m := linkRe.FindStringSubmatch(cell); m != nil {
		return strings.TrimPrefix(m[1], "#")
	}
	return ""
}

func slugifyAnchor(raw string) string {
	raw = strings.ToLower(cleanName(raw))
	raw = strings.ReplaceAll(raw, ".", "")
	raw = strings.ReplaceAll(raw, "_", "-")
	re := regexp.MustCompile(`[^a-z0-9\-]+`)
	raw = re.ReplaceAllString(raw, "-")
	raw = strings.Trim(raw, "-")
	for strings.Contains(raw, "--") {
		raw = strings.ReplaceAll(raw, "--", "-")
	}
	return raw
}

func collectKnownProperties(components map[string]generatedComponent, configBlocks map[string]generatedComponent) []string {
	set := map[string]bool{}
	for _, component := range components {
		for _, scope := range component.Scopes {
			for name := range scope {
				if name != "" {
					set[name] = true
				}
			}
		}
	}
	for _, component := range configBlocks {
		for _, scope := range component.Scopes {
			for name := range scope {
				if name != "" {
					set[name] = true
				}
			}
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func parseStdlibFunctions(repoRoot string) ([]generatedFunction, error) {
	stdlibRoot := filepath.Join(repoRoot, "docs", "sources", "reference", "stdlib")
	files, err := filepath.Glob(filepath.Join(stdlibRoot, "*.md"))
	if err != nil {
		return nil, err
	}

	goHints, err := parseStdlibFunctionHintsFromGoSource(repoRoot)
	if err != nil {
		return nil, err
	}
	hints := mergeFunctionHintMaps(goHints, builtinFunctionOverrides)

	fnMap := map[string]generatedFunction{}

	for _, path := range files {
		if strings.HasSuffix(path, "_index.md") {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		lines := strings.Split(string(content), "\n")

		namespace := strings.TrimSuffix(filepath.Base(path), ".md")
		baseDocURL := stdlibCanonicalURL(lines, namespace)
		foundFunctionInFile := false
		for i := 0; i < len(lines); i++ {
			trimmed := strings.TrimSpace(lines[i])
			if !strings.HasPrefix(trimmed, "## ") {
				continue
			}
			headingName := strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))
			name, ok := stdlibFunctionName(namespace, headingName)
			if !ok {
				continue
			}
			section := functionSection(lines, i+1)
			detail := functionDetailFromSection(section, name)
			fn := generatedFunction{
				Name:      name,
				Detail:    firstSentence(detail),
				Doc:       detail,
				DocURL:    functionDocURL(baseDocURL, headingName),
				Signature: functionSignatureFromSection(section, name),
			}
			fn = finalizeFunctionInfo(fn, hints)
			fnMap[name] = fn
			foundFunctionInFile = true
		}

		if namespace == "coalesce" && !foundFunctionInFile {
			fnMap["coalesce"] = finalizeFunctionInfo(generatedFunction{
				Name:   "coalesce",
				Detail: "Alloy stdlib function",
				Doc:    "Alloy stdlib function",
				DocURL: baseDocURL,
			}, hints)
		}
	}

	out := make([]generatedFunction, 0, len(fnMap))
	for _, fn := range fnMap {
		out = append(out, fn)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func stdlibCanonicalURL(lines []string, namespace string) string {
	inFrontMatter := false
	frontMatterDelimiters := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" {
			frontMatterDelimiters++
			if frontMatterDelimiters == 1 {
				inFrontMatter = true
				continue
			}
			break
		}
		if !inFrontMatter {
			continue
		}
		if strings.HasPrefix(trimmed, "canonical:") {
			url := strings.TrimSpace(strings.TrimPrefix(trimmed, "canonical:"))
			if url != "" {
				return strings.TrimRight(url, "/") + "/"
			}
		}
	}
	return "https://grafana.com/docs/alloy/latest/reference/stdlib/" + namespace + "/"
}

func parseStdlibConstants(repoRoot string) ([]generatedConstant, error) {
	path := filepath.Join(repoRoot, "docs", "sources", "reference", "stdlib", "constants.md")
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(content), "\n")
	baseDocURL := stdlibCanonicalURL(lines, "constants")
	constantPattern := regexp.MustCompile(`^\s*\*\s*` + "`" + `(constants\.[A-Za-z0-9_]+)` + "`" + `\s*:\s*(.+)$`)
	out := make([]generatedConstant, 0, 8)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		matches := constantPattern.FindStringSubmatch(trimmed)
		if len(matches) != 3 {
			continue
		}
		out = append(out, generatedConstant{
			Name:     matches[1],
			Detail:   strings.TrimSpace(matches[2]),
			Doc:      strings.TrimSpace(matches[2]),
			DocURL:   baseDocURL,
			TypeName: "string",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func stdlibFunctionName(namespace, heading string) (string, bool) {
	heading = cleanName(heading)
	if heading == "" || !functionNamePattern.MatchString(heading) {
		return "", false
	}
	if strings.EqualFold(heading, "example") || strings.EqualFold(heading, "examples") {
		return "", false
	}
	if strings.Contains(heading, ".") {
		return heading, true
	}
	switch namespace {
	case "coalesce", "constants", "json_path":
		return "", false
	default:
		return namespace + "." + heading, true
	}
}

func functionDocURL(baseURL, heading string) string {
	if baseURL == "" {
		return ""
	}
	heading = cleanName(heading)
	if heading == "" {
		return baseURL
	}
	anchor := slugifyStdlibAnchor(heading)
	if anchor == "" {
		return baseURL
	}
	return strings.TrimRight(baseURL, "/") + "/#" + anchor
}

func slugifyStdlibAnchor(raw string) string {
	raw = strings.ToLower(cleanName(raw))
	raw = strings.ReplaceAll(raw, ".", "")
	re := regexp.MustCompile(`[^a-z0-9_\-]+`)
	raw = re.ReplaceAllString(raw, "-")
	raw = strings.Trim(raw, "-")
	for strings.Contains(raw, "--") {
		raw = strings.ReplaceAll(raw, "--", "-")
	}
	return raw
}

func finalizeFunctionInfo(fn generatedFunction, hints map[string]functionHint) generatedFunction {
	if fn.Signature != "" {
		fn.Signature = normalizeFunctionSignature(fn.Signature, fn.Name)
		if params := parseFunctionParamsFromSignature(fn.Signature); len(params) > 0 {
			fn.Params = params
		}
		if ret := parseFunctionReturnType(fn.Signature); ret != "" {
			fn.ReturnType = ret
		}
	}

	if hint, ok := hints[fn.Name]; ok {
		if fn.Signature == "" && hint.Signature != "" {
			fn.Signature = hint.Signature
		}
		if len(fn.Params) == 0 {
			fn.Params = cloneFunctionParams(hint.Params)
		} else {
			fn.Params = mergeFunctionParams(fn.Params, hint.Params)
		}
		if fn.ReturnType == "" {
			fn.ReturnType = hint.ReturnType
		}
		if fn.Snippet == "" {
			fn.Snippet = hint.Snippet
		}
	}

	if fn.Detail == "" {
		fn.Detail = "Alloy stdlib function"
	}
	if fn.Doc == "" {
		fn.Doc = fn.Detail
	}
	if fn.Signature == "" {
		fn.Signature = fn.Name + "()"
	}
	if fn.ReturnType == "" {
		fn.ReturnType = "any"
	}
	fn.ReturnType = normalizeFunctionTypeName(fn.ReturnType)

	for i := range fn.Params {
		if fn.Params[i].Name == "" {
			fn.Params[i].Name = fmt.Sprintf("arg%d", i+1)
		}
		fn.Params[i].Type = normalizeFunctionTypeName(fn.Params[i].Type)
		if fn.Params[i].Type == "" {
			fn.Params[i].Type = "any"
		}
	}

	if fn.Snippet == "" {
		fn.Snippet = buildFunctionSnippet(fn.Name, fn.Params)
	}

	return fn
}

func mergeFunctionHintMaps(base, overrides map[string]functionHint) map[string]functionHint {
	merged := make(map[string]functionHint, len(base)+len(overrides))
	for name, hint := range base {
		merged[name] = hint
	}
	for name, hint := range overrides {
		merged[name] = hint
	}
	return merged
}

func parseStdlibFunctionHintsFromGoSource(repoRoot string) (map[string]functionHint, error) {
	stdlibPath := filepath.Join(repoRoot, "syntax", "internal", "stdlib", "stdlib.go")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, stdlibPath, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}

	importAliases := importAliasMap(file)
	mapVars := mapVariableLiterals(file)
	funcDecls := functionDeclarations(file)
	importCache := map[string]*types.Package{}

	out := map[string]functionHint{}
	rootIdentifiers, ok := mapVars["Identifiers"]
	if !ok {
		return out, nil
	}

	for name, expr := range rootIdentifiers {
		if ident, ok := expr.(*ast.Ident); ok {
			if nested, ok := mapVars[ident.Name]; ok {
				for childName, childExpr := range nested {
					fullName := name + "." + childName
					hint, ok := functionHintFromExpression(childExpr, funcDecls, importAliases, importCache)
					if !ok {
						continue
					}
					hint.Signature = signatureFromHint(fullName, hint)
					out[fullName] = hint
				}
				continue
			}
		}

		hint, ok := functionHintFromExpression(expr, funcDecls, importAliases, importCache)
		if !ok {
			continue
		}
		hint.Signature = signatureFromHint(name, hint)
		out[name] = hint
	}

	return out, nil
}

func importAliasMap(file *ast.File) map[string]string {
	aliases := map[string]string{}
	for _, imp := range file.Imports {
		importPath, err := strconv.Unquote(imp.Path.Value)
		if err != nil || importPath == "" {
			continue
		}
		alias := ""
		if imp.Name != nil {
			if imp.Name.Name == "_" || imp.Name.Name == "." {
				continue
			}
			alias = imp.Name.Name
		} else {
			alias = filepath.Base(importPath)
		}
		if alias != "" {
			aliases[alias] = importPath
		}
	}
	return aliases
}

func mapVariableLiterals(file *ast.File) map[string]map[string]ast.Expr {
	vars := map[string]map[string]ast.Expr{}
	for _, decl := range file.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.VAR {
			continue
		}
		for _, spec := range genDecl.Specs {
			valueSpec, ok := spec.(*ast.ValueSpec)
			if !ok || len(valueSpec.Names) == 0 || len(valueSpec.Values) == 0 {
				continue
			}
			for index, name := range valueSpec.Names {
				valueIndex := index
				if valueIndex >= len(valueSpec.Values) {
					valueIndex = len(valueSpec.Values) - 1
				}
				if valueIndex < 0 {
					continue
				}
				composite, ok := valueSpec.Values[valueIndex].(*ast.CompositeLit)
				if !ok {
					continue
				}
				entries := mapLiteralEntries(composite)
				if len(entries) == 0 {
					continue
				}
				vars[name.Name] = entries
			}
		}
	}
	return vars
}

func mapLiteralEntries(lit *ast.CompositeLit) map[string]ast.Expr {
	entries := map[string]ast.Expr{}
	for _, element := range lit.Elts {
		kv, ok := element.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		keyLit, ok := kv.Key.(*ast.BasicLit)
		if !ok || keyLit.Kind != token.STRING {
			continue
		}
		key, err := strconv.Unquote(keyLit.Value)
		if err != nil || key == "" {
			continue
		}
		entries[key] = kv.Value
	}
	return entries
}

func functionDeclarations(file *ast.File) map[string]*ast.FuncDecl {
	decls := map[string]*ast.FuncDecl{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name == nil || fn.Type == nil {
			continue
		}
		decls[fn.Name.Name] = fn
	}
	return decls
}

func functionHintFromExpression(
	expr ast.Expr,
	funcDecls map[string]*ast.FuncDecl,
	importAliases map[string]string,
	importCache map[string]*types.Package,
) (functionHint, bool) {
	switch value := expr.(type) {
	case *ast.Ident:
		decl, ok := funcDecls[value.Name]
		if !ok || decl.Type == nil {
			return functionHint{}, false
		}
		return functionHintFromFuncType(decl.Type), true
	case *ast.SelectorExpr:
		pkgIdent, ok := value.X.(*ast.Ident)
		if !ok {
			return functionHint{}, false
		}
		importPath, ok := importAliases[pkgIdent.Name]
		if !ok {
			return functionHint{}, false
		}
		hint, ok := functionHintFromImportedSymbol(importPath, value.Sel.Name, importCache)
		if !ok {
			return functionHint{}, false
		}
		return hint, true
	default:
		return functionHint{}, false
	}
}

func functionHintFromFuncType(fnType *ast.FuncType) functionHint {
	params := make([]generatedFunctionParam, 0, 4)
	argIndex := 1
	if fnType.Params != nil {
		for _, field := range fnType.Params.List {
			variadic := false
			fieldType := field.Type
			if ellipsis, ok := field.Type.(*ast.Ellipsis); ok {
				variadic = true
				fieldType = ellipsis.Elt
			}

			typeName := goASTTypeToAlloyType(fieldType)
			names := field.Names
			if len(names) == 0 {
				name := fmt.Sprintf("arg%d", argIndex)
				params = append(params, generatedFunctionParam{Name: name, Type: typeName, Variadic: variadic, Optional: variadic})
				argIndex++
				continue
			}
			for _, nameIdent := range names {
				name := strings.TrimSpace(nameIdent.Name)
				if name == "" {
					name = fmt.Sprintf("arg%d", argIndex)
				}
				params = append(params, generatedFunctionParam{Name: name, Type: typeName, Variadic: variadic, Optional: variadic})
				argIndex++
			}
		}
	}

	returnType := "any"
	if fnType.Results != nil {
		for _, field := range fnType.Results.List {
			if isErrorASTType(field.Type) {
				continue
			}
			candidate := goASTTypeToAlloyType(field.Type)
			if candidate != "" {
				returnType = candidate
				break
			}
		}
	}

	return functionHint{Params: params, ReturnType: returnType}
}

func isErrorASTType(expr ast.Expr) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == "error"
}

func functionHintFromImportedSymbol(importPath, symbol string, cache map[string]*types.Package) (functionHint, bool) {
	pkg, ok := cache[importPath]
	if !ok {
		importedPkg, err := importer.Default().Import(importPath)
		if err != nil {
			return functionHint{}, false
		}
		pkg = importedPkg
		cache[importPath] = importedPkg
	}

	obj := pkg.Scope().Lookup(symbol)
	fn, ok := obj.(*types.Func)
	if !ok {
		return functionHint{}, false
	}

	sig, ok := fn.Type().(*types.Signature)
	if !ok {
		return functionHint{}, false
	}

	return functionHintFromTypeSignature(sig), true
}

func functionHintFromTypeSignature(sig *types.Signature) functionHint {
	params := make([]generatedFunctionParam, 0, sig.Params().Len())
	for i := 0; i < sig.Params().Len(); i++ {
		param := sig.Params().At(i)
		name := strings.TrimSpace(param.Name())
		if name == "" {
			name = fmt.Sprintf("arg%d", i+1)
		}
		variadic := sig.Variadic() && i == sig.Params().Len()-1
		params = append(params, generatedFunctionParam{
			Name:     name,
			Type:     goTypesTypeToAlloyType(param.Type()),
			Variadic: variadic,
			Optional: variadic,
		})
	}

	returnType := "any"
	if results := sig.Results(); results != nil {
		for i := 0; i < results.Len(); i++ {
			candidate := results.At(i).Type()
			if isErrorTypesType(candidate) {
				continue
			}
			mapped := goTypesTypeToAlloyType(candidate)
			if mapped != "" {
				returnType = mapped
				break
			}
		}
	}

	return functionHint{Params: params, ReturnType: returnType}
}

func isErrorTypesType(t types.Type) bool {
	errorType := types.Universe.Lookup("error").Type()
	return types.Identical(t, errorType)
}

func goASTTypeToAlloyType(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.Ident:
		switch t.Name {
		case "string":
			return "string"
		case "bool":
			return "bool"
		case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "float32", "float64", "byte", "rune":
			return "number"
		case "any", "interface{}":
			return "any"
		default:
			return strings.ToLower(t.Name)
		}
	case *ast.ArrayType:
		if ident, ok := t.Elt.(*ast.Ident); ok && (ident.Name == "byte" || ident.Name == "uint8") {
			return "string"
		}
		inner := goASTTypeToAlloyType(t.Elt)
		if inner == "" {
			inner = "any"
		}
		return "list(" + inner + ")"
	case *ast.MapType:
		inner := goASTTypeToAlloyType(t.Value)
		if inner == "" {
			inner = "any"
		}
		return "map(" + inner + ")"
	case *ast.InterfaceType:
		return "any"
	case *ast.StarExpr:
		return goASTTypeToAlloyType(t.X)
	case *ast.SelectorExpr:
		if pkg, ok := t.X.(*ast.Ident); ok && pkg.Name == "alloytypes" && t.Sel.Name == "Secret" {
			return "secret"
		}
		return strings.ToLower(t.Sel.Name)
	default:
		return "any"
	}
}

func goTypesTypeToAlloyType(t types.Type) string {
	switch typeValue := t.(type) {
	case *types.Basic:
		switch typeValue.Kind() {
		case types.String:
			return "string"
		case types.Bool:
			return "bool"
		case types.Int, types.Int8, types.Int16, types.Int32, types.Int64,
			types.Uint, types.Uint8, types.Uint16, types.Uint32, types.Uint64,
			types.Float32, types.Float64, types.UntypedInt, types.UntypedFloat:
			return "number"
		default:
			return "any"
		}
	case *types.Slice:
		if basic, ok := typeValue.Elem().(*types.Basic); ok && (basic.Kind() == types.Byte || basic.Kind() == types.Uint8) {
			return "string"
		}
		inner := goTypesTypeToAlloyType(typeValue.Elem())
		if inner == "" {
			inner = "any"
		}
		return "list(" + inner + ")"
	case *types.Array:
		inner := goTypesTypeToAlloyType(typeValue.Elem())
		if inner == "" {
			inner = "any"
		}
		return "list(" + inner + ")"
	case *types.Map:
		inner := goTypesTypeToAlloyType(typeValue.Elem())
		if inner == "" {
			inner = "any"
		}
		return "map(" + inner + ")"
	case *types.Interface:
		return "any"
	case *types.Pointer:
		return goTypesTypeToAlloyType(typeValue.Elem())
	case *types.Named:
		if obj := typeValue.Obj(); obj != nil {
			if obj.Pkg() != nil && obj.Pkg().Path() == "github.com/grafana/alloy/syntax/alloytypes" && obj.Name() == "Secret" {
				return "secret"
			}
		}
		return goTypesTypeToAlloyType(typeValue.Underlying())
	default:
		return "any"
	}
}

func signatureFromHint(name string, hint functionHint) string {
	parts := make([]string, 0, len(hint.Params))
	for i, param := range hint.Params {
		paramName := strings.TrimSpace(param.Name)
		if paramName == "" {
			paramName = fmt.Sprintf("arg%d", i+1)
		}
		if param.Variadic {
			paramName += "..."
		}

		paramType := strings.TrimSpace(param.Type)
		if paramType == "" {
			paramType = "any"
		}
		parts = append(parts, paramName+" "+paramType)
	}

	signature := name + "(" + strings.Join(parts, ", ") + ")"
	if ret := strings.TrimSpace(hint.ReturnType); ret != "" {
		signature += " " + ret
	}
	return signature
}

func mergeFunctionParams(parsed, hinted []generatedFunctionParam) []generatedFunctionParam {
	out := cloneFunctionParams(parsed)
	if len(out) == 0 {
		return cloneFunctionParams(hinted)
	}

	for i := 0; i < len(out) && i < len(hinted); i++ {
		if out[i].Name == "" {
			out[i].Name = hinted[i].Name
		}
		if out[i].Type == "" {
			out[i].Type = hinted[i].Type
		}
		out[i].Optional = out[i].Optional || hinted[i].Optional
		out[i].Variadic = out[i].Variadic || hinted[i].Variadic
	}

	if len(out) < len(hinted) {
		out = append(out, cloneFunctionParams(hinted[len(out):])...)
	}

	return out
}

func cloneFunctionParams(in []generatedFunctionParam) []generatedFunctionParam {
	out := make([]generatedFunctionParam, len(in))
	copy(out, in)
	return out
}

func normalizeFunctionTypeName(typeName string) string {
	typeName = strings.ToLower(strings.TrimSpace(typeName))
	typeName = strings.Trim(typeName, "`")
	typeName = strings.ReplaceAll(typeName, " ", "")
	switch typeName {
	case "boolean":
		return "bool"
	case "integer", "int", "float", "float32", "float64", "uint", "uint32":
		return "number"
	default:
		return typeName
	}
}

func parseFunctionParamsFromSignature(signature string) []generatedFunctionParam {
	signature = strings.TrimSpace(signature)
	open := strings.Index(signature, "(")
	close := strings.LastIndex(signature, ")")
	if open < 0 || close <= open {
		return nil
	}

	rawArgs := strings.TrimSpace(signature[open+1 : close])
	if rawArgs == "" {
		return nil
	}

	parts := splitSignatureArguments(rawArgs)
	out := make([]generatedFunctionParam, 0, len(parts))
	for i, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}

		optional := strings.HasSuffix(item, "?")
		if optional {
			item = strings.TrimSuffix(item, "?")
		}

		fields := strings.Fields(item)
		name := ""
		typeName := ""
		switch len(fields) {
		case 0:
			continue
		case 1:
			name = fields[0]
		default:
			candidate := strings.TrimSuffix(fields[0], "...")
			if functionNamePattern.MatchString(candidate) {
				name = fields[0]
				typeName = strings.Join(fields[1:], "")
			} else {
				name = fields[len(fields)-1]
				typeName = strings.Join(fields[:len(fields)-1], "")
			}
		}

		variadic := strings.HasSuffix(name, "...")
		name = strings.TrimSuffix(name, "...")
		name = strings.TrimSuffix(name, "?")
		if name == "" || !functionNamePattern.MatchString(name) {
			name = fmt.Sprintf("arg%d", i+1)
		}

		out = append(out, generatedFunctionParam{
			Name:     name,
			Type:     normalizeFunctionTypeName(typeName),
			Optional: optional,
			Variadic: variadic,
		})
	}

	return out
}

func splitSignatureArguments(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	parts := make([]string, 0, 8)
	start := 0
	depth := 0
	inDouble := false
	inBacktick := false
	escaped := false

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inBacktick {
			if ch == '`' {
				inBacktick = false
			}
			continue
		}

		switch ch {
		case '"':
			inDouble = true
		case '`':
			inBacktick = true
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(raw[start:i]))
				start = i + 1
			}
		}
	}

	if start <= len(raw) {
		parts = append(parts, strings.TrimSpace(raw[start:]))
	}

	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func parseFunctionReturnType(signature string) string {
	signature = strings.TrimSpace(signature)
	close := strings.LastIndex(signature, ")")
	if close < 0 || close+1 >= len(signature) {
		return ""
	}
	ret := strings.TrimSpace(signature[close+1:])
	if ret == "" {
		return ""
	}
	return normalizeFunctionTypeName(ret)
}

func buildFunctionSnippet(name string, params []generatedFunctionParam) string {
	if len(params) == 0 {
		return name + "()"
	}

	included := make([]generatedFunctionParam, 0, len(params))
	for _, p := range params {
		if p.Optional {
			continue
		}
		included = append(included, p)
		if p.Variadic {
			break
		}
	}
	if len(included) == 0 {
		included = append(included, params[0])
	}

	parts := make([]string, 0, len(included))
	for i, p := range included {
		placeholder := snippetPlaceholderName(p.Name, i+1)
		parts = append(parts, fmt.Sprintf("${%d:%s}", i+1, placeholder))
		if p.Variadic {
			break
		}
	}

	return name + "(" + strings.Join(parts, ", ") + ")"
}

func snippetPlaceholderName(name string, index int) string {
	name = strings.TrimSpace(name)
	name = strings.TrimSuffix(name, "...")
	name = strings.TrimSuffix(name, "?")
	name = strings.ToLower(name)
	name = regexp.MustCompile(`[^a-z0-9_]+`).ReplaceAllString(name, "_")
	name = strings.Trim(name, "_")
	if name == "" {
		return fmt.Sprintf("arg%d", index)
	}
	return name
}

func functionSection(lines []string, start int) []string {
	if start < 0 || start >= len(lines) {
		return nil
	}
	end := len(lines)
	for i := start; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "## ") {
			end = i
			break
		}
	}
	return lines[start:end]
}

func functionDetailFromSection(section []string, functionName string) string {
	paragraph := collectFirstNarrativeParagraph(section, functionName)
	if paragraph == "" {
		return "Alloy stdlib function"
	}
	return paragraph
}

func functionSignatureFromSection(section []string, functionName string) string {
	shortName := functionShortName(functionName)

	inCode := false
	for _, raw := range section {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") {
			inCode = !inCode
			continue
		}
		if !inCode {
			continue
		}
		cleaned := cleanStdlibLine(line)
		if cleaned == "" {
			continue
		}
		if strings.HasPrefix(cleaned, ">") {
			continue
		}
		if looksLikeFunctionSignatureLine(cleaned, functionName) || looksLikeFunctionSignatureLine(cleaned, shortName) {
			return normalizeFunctionSignature(cleaned, functionName)
		}
	}
	return ""
}

func collectFirstNarrativeParagraph(section []string, functionName string) string {
	shortName := functionShortName(functionName)
	parts := make([]string, 0, 4)
	inCode := false

	for _, raw := range section {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "```") {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}

		if line == "" {
			if len(parts) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "{{<") || strings.HasPrefix(line, "{{%") {
			continue
		}
		if strings.HasPrefix(line, "### ") || strings.HasPrefix(line, "## ") {
			if len(parts) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(line, "|") {
			continue
		}

		cleaned := cleanStdlibLine(line)
		if cleaned == "" {
			continue
		}
		if looksLikeFunctionSignatureLine(cleaned, functionName) || looksLikeFunctionSignatureLine(cleaned, shortName) {
			continue
		}

		parts = append(parts, cleaned)
	}

	if len(parts) == 0 {
		return ""
	}
	return cleanInline(strings.Join(parts, " "))
}

func functionShortName(functionName string) string {
	if idx := strings.LastIndex(functionName, "."); idx >= 0 && idx+1 < len(functionName) {
		return functionName[idx+1:]
	}
	return functionName
}

func normalizeFunctionSignature(signature, functionName string) string {
	signature = strings.TrimSpace(strings.Trim(signature, "`"))
	shortName := functionShortName(functionName)
	if functionName != shortName && strings.HasPrefix(signature, shortName+"(") {
		return functionName + signature[len(shortName):]
	}
	if functionName != shortName && strings.HasPrefix(signature, "> "+shortName+"(") {
		return functionName + signature[len("> "+shortName):]
	}
	if strings.HasPrefix(signature, ">") {
		signature = strings.TrimSpace(strings.TrimPrefix(signature, ">"))
	}
	return signature
}

func looksLikeFunctionSignatureLine(line, functionName string) bool {
	line = strings.TrimSpace(strings.Trim(line, "`"))
	if line == "" || functionName == "" {
		return false
	}
	if strings.HasPrefix(line, ">") {
		line = strings.TrimSpace(strings.TrimPrefix(line, ">"))
	}
	if !strings.HasPrefix(line, functionName+"(") {
		return false
	}
	return functionSignaturePattern.MatchString(line)
}

var stdlibShortcodePattern = regexp.MustCompile(`\{\{<[^>]+>\}\}|\{\{%[^%]+%\}\}`)
var functionSignaturePattern = regexp.MustCompile(`^[A-Za-z0-9_.]+\([^\)]*\)(?:\s+[A-Za-z0-9_\[\]\(\),./]+)?$`)
var functionNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)

func cleanStdlibLine(line string) string {
	line = strings.TrimSpace(line)
	line = strings.ReplaceAll(line, `{{< param "PRODUCT_NAME" >}}`, "Alloy")
	line = strings.ReplaceAll(line, `{{< param "ALLOY_VERSION" >}}`, "Alloy")
	line = stdlibShortcodePattern.ReplaceAllString(line, "")
	line = markdownLinkText(line)
	line = cleanInline(line)
	return line
}

func referenceDocURL(root, path, referenceSection string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return ""
	}
	rel = filepath.ToSlash(rel)
	if !strings.HasSuffix(rel, ".md") {
		return ""
	}
	base := strings.TrimSuffix(rel, ".md")
	return "https://grafana.com/docs/alloy/latest/reference/" + referenceSection + "/" + base + "/"
}

func sharedLookups(lines []string) []string {
	re := regexp.MustCompile(`lookup="([^"]+)"`)
	var lookups []string
	for _, line := range lines {
		matches := re.FindAllStringSubmatch(line, -1)
		for _, match := range matches {
			lookups = append(lookups, match[1])
		}
	}
	return lookups
}

func markdownTitle(lines []string) string {
	for _, line := range lines {
		if title, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok {
			return strings.Trim(strings.TrimSpace(title), "`")
		}
	}
	return ""
}

func extractSummary(lines []string) string {
	start := -1
	for index, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "# `") {
			start = index + 1
			break
		}
	}
	if start < 0 {
		return ""
	}

	var paragraph []string
	inCodeBlock := false
	for _, rawLine := range lines[start:] {
		trimmed := strings.TrimSpace(rawLine)
		if strings.HasPrefix(trimmed, "## ") {
			break
		}
		if strings.HasPrefix(trimmed, "```") {
			inCodeBlock = !inCodeBlock
			continue
		}
		if inCodeBlock || trimmed == "" || strings.HasPrefix(trimmed, "{{<") || trimmed == "---" {
			if len(paragraph) > 0 && trimmed == "" {
				break
			}
			continue
		}
		paragraph = append(paragraph, trimmed)
	}
	return cleanInline(strings.Join(paragraph, " "))
}

func firstSentence(text string) string {
	if text == "" {
		return ""
	}
	for _, separator := range []string{". ", ".\n"} {
		if idx := strings.Index(text, separator); idx >= 0 {
			return text[:idx+1]
		}
	}
	return text
}

func sectionLines(lines []string, heading string) []string {
	start := -1
	for index, line := range lines {
		if strings.TrimSpace(line) == heading {
			start = index + 1
			break
		}
	}
	if start < 0 {
		return nil
	}
	end := len(lines)
	for index := start; index < len(lines); index++ {
		trimmed := strings.TrimSpace(lines[index])
		if strings.HasPrefix(trimmed, "## ") {
			end = index
			break
		}
	}
	return lines[start:end]
}

var blockHeading = regexp.MustCompile("^(#{3,6}) `([^`]+)`(.*)$")

// blockSections returns the sections whose heading is a block name, with the names of the enclosing ones.
// A section stops at the next heading, whatever its level.
func blockSections(lines []string) []section {
	var sections []section
	path := map[int]string{}
	inCode, open := false, false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCode = !inCode
		}
		if strings.HasPrefix(line, "## ") {
			inCode = false // some pages forget to close a code block
		}
		if inCode || !strings.HasPrefix(trimmed, "#") {
			if open {
				last := &sections[len(sections)-1]
				last.Lines = append(last.Lines, line)
			}
			continue
		}
		level := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
		for deeper := range path {
			if deeper >= level {
				delete(path, deeper)
			}
		}
		match := blockHeading.FindStringSubmatch(trimmed)
		if match == nil {
			// "#### Arguments" under a block still describes that block.
			open = open && level > 3 && len(path) > 0
			continue
		}
		open = true
		path[level] = match[2]
		sec := section{Heading: strings.TrimSpace(strings.TrimLeft(trimmed, "#"))}
		for l := 3; l <= level; l++ {
			if path[l] != "" {
				sec.Path = append(sec.Path, path[l])
			}
		}
		sections = append(sections, sec)
	}
	return sections
}

func firstTable(lines []string, matcher func([]string) bool) (*table, int) {
	for index := 0; index < len(lines); index++ {
		if !strings.HasPrefix(strings.TrimSpace(lines[index]), "|") {
			continue
		}
		end := index
		for end < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[end]), "|") {
			end++
		}
		parsed := parseTable(lines[index:end])
		if parsed != nil && matcher(parsed.Headers) {
			return parsed, index
		}
		index = end
	}
	return nil, -1
}

func parseTable(lines []string) *table {
	if len(lines) < 2 {
		return nil
	}
	headers := splitTableRow(lines[0])
	if len(headers) == 0 {
		return nil
	}
	rows := make([][]string, 0, len(lines)-2)
	for _, line := range lines[2:] {
		row := splitTableRow(line)
		if len(row) == 0 {
			continue
		}
		rows = append(rows, row)
	}
	return &table{Headers: headers, Rows: rows}
}

func splitTableRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	trimmed = strings.TrimPrefix(trimmed, "|")
	trimmed = strings.TrimSuffix(trimmed, "|")
	parts := strings.Split(trimmed, "|")
	for index, part := range parts {
		parts[index] = strings.TrimSpace(part)
	}
	return parts
}

func blockPathFromCell(cell string) []string {
	cleaned := cleanInline(cell)
	cleaned = markdownLinkText(cleaned)
	cleaned = strings.ReplaceAll(cleaned, "`", "")
	parts := strings.Split(cleaned, ">")
	path := make([]string, 0, len(parts))
	for _, part := range parts {
		name := cleanName(part)
		if name != "" {
			path = append(path, name)
		}
	}
	return path
}

func markdownLinkText(text string) string {
	re := regexp.MustCompile(`\[([^\]]+)\]\[[^\]]+\]`)
	text = re.ReplaceAllString(text, "$1")
	re = regexp.MustCompile(`\[([^\]]+)\]\([^\)]+\)`)
	return re.ReplaceAllString(text, "$1")
}

func cleanName(text string) string {
	text = cleanInline(text)
	text = markdownLinkText(text)
	text = strings.Trim(text, "`")
	text = strings.Trim(text, " ")
	return text
}

func cleanInline(text string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
}

func hasHeader(headers []string, want string) bool {
	for _, header := range headers {
		if strings.EqualFold(header, want) {
			return true
		}
	}
	return false
}

func cellByHeader(tbl table, row []string, want string) string {
	for index, header := range tbl.Headers {
		if strings.EqualFold(header, want) && index < len(row) {
			return row[index]
		}
	}
	return ""
}

func blockTableColumn(tbl table) string {
	if hasHeader(tbl.Headers, "block") {
		return "block"
	}
	if hasHeader(tbl.Headers, "name") {
		return "name"
	}
	return "block"
}

func sortedKeys[T any](input map[string]T) []string {
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func dedupePackageClause(content []byte) []byte {
	text := string(content)
	const doubled = "package registry\npackage registry\n"
	if strings.HasPrefix(text, doubled) {
		return []byte(strings.Replace(text, doubled, "package registry\n", 1))
	}
	return content
}
