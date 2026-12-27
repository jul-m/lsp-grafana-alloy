package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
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
	"os/exec"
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
	Name  string
	Lines []string
}

type repeatabilityCatalog struct {
	Components   map[string]map[string]bool `json:"components"`
	ConfigBlocks map[string]map[string]bool `json:"config_blocks"`
}

const alloyRepeatabilityHelperFastSource = `package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/grafana/alloy/internal/component"
	"github.com/grafana/alloy/internal/nodeconf/argument"
	"github.com/grafana/alloy/internal/nodeconf/export"
	"github.com/grafana/alloy/internal/nodeconf/foreach"
	"github.com/grafana/alloy/internal/nodeconf/importsource"
	"github.com/grafana/alloy/internal/runtime/logging"
	"github.com/grafana/alloy/internal/runtime/tracing"
	"github.com/grafana/alloy/internal/service"
	"github.com/grafana/alloy/internal/service/cluster"
	"github.com/grafana/alloy/internal/service/http"
	"github.com/grafana/alloy/internal/service/labelstore"
	"github.com/grafana/alloy/internal/service/livedebugging"
	"github.com/grafana/alloy/internal/service/otel"
	"github.com/grafana/alloy/internal/service/remotecfg"
	"github.com/grafana/alloy/internal/service/ui"

	_ "github.com/grafana/alloy/internal/component/all"
)

type output struct {
	Components   map[string]map[string]bool
	ConfigBlocks map[string]map[string]bool
}

type alloyTaggedField struct {
	Name    []string
	Index   []int
	IsBlock bool
	IsEnum  bool
}

var alloyTagOptionSet = map[string]bool{
	"attr":       true,
	"block":      true,
	"enum":       true,
	"optional":   true,
	"required":   true,
	"label":      true,
	"inline":     true,
	"squash":     true,
	"deprecated": true,
	"secret":     true,
}

func main() {
	out := output{
		Components:   map[string]map[string]bool{},
		ConfigBlocks: map[string]map[string]bool{},
	}

	componentNames := component.AllNames()
	sort.Strings(componentNames)
	for _, name := range componentNames {
		reg, ok := component.Get(name)
		if !ok || reg.Args == nil {
			continue
		}
		paths := collectPathsForType(reflect.TypeOf(reg.Args))
		if len(paths) == 0 {
			continue
		}
		out.Components[name] = paths
	}

	configTypes := map[string]any{
		"logging":                    &logging.Options{},
		"tracing":                    &tracing.Options{},
		foreach.BlockName:             &foreach.Arguments{},
		argument.BlockName:            &argument.Arguments{},
		export.BlockName:              &export.Arguments{},
		importsource.BlockNameFile:    &importsource.FileArguments{},
		importsource.BlockNameString:  &importsource.StringArguments{},
		importsource.BlockNameHTTP:    &importsource.HTTPArguments{},
		importsource.BlockNameGit:     &importsource.GitArguments{},
	}

	for _, def := range getServiceDefinitions(
		&cluster.Service{},
		&http.Service{},
		&labelstore.Service{},
		&livedebugging.Service{},
		&otel.Service{},
		&remotecfg.Service{},
		&ui.Service{},
	) {
		if def.ConfigType == nil {
			continue
		}
		if _, exists := configTypes[def.Name]; !exists {
			configTypes[def.Name] = def.ConfigType
		}
	}

	for name, cfgType := range configTypes {
		paths := collectPathsForType(reflect.TypeOf(cfgType))
		if len(paths) == 0 {
			continue
		}
		out.ConfigBlocks[name] = paths
	}

	if _, ok := out.ConfigBlocks["declare"]; !ok {
		out.ConfigBlocks["declare"] = map[string]bool{}
	}
	out.ConfigBlocks["declare"]["argument"] = true
	out.ConfigBlocks["declare"]["export"] = true

	payload := map[string]any{
		"components":    out.Components,
		"config_blocks": out.ConfigBlocks,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(b))
}

func getServiceDefinitions(services ...service.Service) []service.Definition {
	definitions := make([]service.Definition, 0, len(services))
	for _, svc := range services {
		definitions = append(definitions, svc.Definition())
	}
	return definitions
}

func collectPathsForType(t reflect.Type) map[string]bool {
	paths := map[string]bool{}
	collectBlocks(derefType(t), nil, paths, map[reflect.Type]bool{})
	return paths
}

func collectBlocks(structType reflect.Type, prefix []string, out map[string]bool, visiting map[reflect.Type]bool) {
	if !isStruct(structType) {
		return
	}
	if visiting[structType] {
		return
	}
	visiting[structType] = true
	defer delete(visiting, structType)

	fields := collectTaggedFields(structType)
	for _, field := range fields {
		switch {
		case field.IsBlock:
			fullPath := appendPath(prefix, []string{strings.Join(field.Name, ".")})
			nestedType, repeatable := blockFieldType(structType.FieldByIndex(field.Index).Type)
			out[strings.Join(fullPath, "/")] = repeatable
			collectBlocks(nestedType, fullPath, out, visiting)
		case field.IsEnum:
			enumPrefix := strings.Join(field.Name, ".")
			enumFieldType := derefType(structType.FieldByIndex(field.Index).Type)
			if enumFieldType.Kind() != reflect.Slice && enumFieldType.Kind() != reflect.Array {
				continue
			}
			enumElementType := derefType(enumFieldType.Elem())
			if !isStruct(enumElementType) {
				continue
			}
			enumRepeatable := true
			for _, enumField := range collectTaggedFields(enumElementType) {
				if !enumField.IsBlock {
					continue
				}
				enumLeaf := strings.Join(enumField.Name, ".")
				fullPath := appendPath(prefix, []string{enumPrefix + "." + enumLeaf})
				nestedType, _ := blockFieldType(enumElementType.FieldByIndex(enumField.Index).Type)
				out[strings.Join(fullPath, "/")] = enumRepeatable
				collectBlocks(nestedType, fullPath, out, visiting)
			}
		}
	}
}

func collectTaggedFields(structType reflect.Type) []alloyTaggedField {
	fields := make([]alloyTaggedField, 0, structType.NumField())
	for i := 0; i < structType.NumField(); i++ {
		field := structType.Field(i)
		names, isBlock, isEnum := parseAlloyTag(field.Tag.Get("alloy"))
		if len(names) == 0 || (!isBlock && !isEnum) {
			continue
		}
		fields = append(fields, alloyTaggedField{
			Name:    names,
			Index:   field.Index,
			IsBlock: isBlock,
			IsEnum:  isEnum,
		})
	}
	return fields
}

func parseAlloyTag(raw string) ([]string, bool, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "-" {
		return nil, false, false
	}

	parts := strings.Split(raw, ",")
	names := make([]string, 0, 2)
	isBlock := false
	isEnum := false

	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		switch token {
		case "block":
			isBlock = true
			continue
		case "enum":
			isEnum = true
			continue
		}
		if alloyTagOptionSet[token] {
			continue
		}
		names = append(names, token)
	}

	if len(names) == 0 {
		return nil, isBlock, isEnum
	}
	return names, isBlock, isEnum
}

func appendPath(base, tail []string) []string {
	if len(base) == 0 {
		out := make([]string, len(tail))
		copy(out, tail)
		return out
	}
	out := make([]string, 0, len(base)+len(tail))
	out = append(out, base...)
	out = append(out, tail...)
	return out
}

func blockFieldType(fieldType reflect.Type) (reflect.Type, bool) {
	t := derefType(fieldType)
	repeatable := false
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		repeatable = true
		t = derefType(t.Elem())
	}
	return t, repeatable
}

func derefType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func isStruct(t reflect.Type) bool {
	return t != nil && t.Kind() == reflect.Struct
}
`

const alloyRepeatabilityHelperSource = `package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/grafana/alloy/internal/component"
	"github.com/grafana/alloy/internal/featuregate"
	"github.com/grafana/alloy/internal/nodeconf/argument"
	"github.com/grafana/alloy/internal/nodeconf/export"
	"github.com/grafana/alloy/internal/nodeconf/foreach"
	"github.com/grafana/alloy/internal/nodeconf/importsource"
	"github.com/grafana/alloy/internal/runtime/logging"
	"github.com/grafana/alloy/internal/runtime/tracing"
	"github.com/grafana/alloy/internal/service"
	"github.com/grafana/alloy/internal/service/cluster"
	"github.com/grafana/alloy/internal/service/http"
	"github.com/grafana/alloy/internal/service/labelstore"
	"github.com/grafana/alloy/internal/service/livedebugging"
	"github.com/grafana/alloy/internal/service/otel"
	"github.com/grafana/alloy/internal/service/remotecfg"
	"github.com/grafana/alloy/internal/service/ui"
	"github.com/grafana/alloy/internal/validator"
	"github.com/grafana/alloy/syntax/diag"

	_ "github.com/grafana/alloy/internal/component/all"
)

type output struct {
	Components   map[string]map[string]bool
	ConfigBlocks map[string]map[string]bool
}

type alloyTaggedField struct {
	Name    []string
	Index   []int
	IsBlock bool
	IsEnum  bool
}

var alloyTagOptionSet = map[string]bool{
	"attr":       true,
	"block":      true,
	"enum":       true,
	"optional":   true,
	"required":   true,
	"label":      true,
	"inline":     true,
	"squash":     true,
	"deprecated": true,
	"secret":     true,
}

var (
	validateServiceDefinitions = getServiceDefinitions(
		&cluster.Service{},
		&http.Service{},
		&labelstore.Service{},
		&livedebugging.Service{},
		&otel.Service{},
		&remotecfg.Service{},
		&ui.Service{},
	)
	validateRegistry = component.NewDefaultRegistry(featuregate.StabilityExperimental, true)
)

func main() {
	out := output{
		Components:   map[string]map[string]bool{},
		ConfigBlocks: map[string]map[string]bool{},
	}

	componentNames := component.AllNames()
	sort.Strings(componentNames)
	for _, name := range componentNames {
		reg, ok := component.Get(name)
		if !ok || reg.Args == nil {
			continue
		}
		paths := collectPathsForType(reflect.TypeOf(reg.Args))
		if len(paths) == 0 {
			continue
		}
		out.Components[name] = paths
	}

	configTypes := map[string]any{
		"logging":               &logging.Options{},
		"tracing":               &tracing.Options{},
		foreach.BlockName:        &foreach.Arguments{},
		argument.BlockName:       &argument.Arguments{},
		export.BlockName:         &export.Arguments{},
		importsource.BlockNameFile:   &importsource.FileArguments{},
		importsource.BlockNameString: &importsource.StringArguments{},
		importsource.BlockNameHTTP:   &importsource.HTTPArguments{},
		importsource.BlockNameGit:    &importsource.GitArguments{},
	}

	for _, def := range getServiceDefinitions(
		&cluster.Service{},
		&http.Service{},
		&labelstore.Service{},
		&livedebugging.Service{},
		&otel.Service{},
		&remotecfg.Service{},
		&ui.Service{},
	) {
		if def.ConfigType == nil {
			continue
		}
		if _, exists := configTypes[def.Name]; !exists {
			configTypes[def.Name] = def.ConfigType
		}
	}

	for name, cfgType := range configTypes {
		paths := collectPathsForType(reflect.TypeOf(cfgType))
		if len(paths) == 0 {
			continue
		}
		out.ConfigBlocks[name] = paths
	}

	probeEnabled := strings.TrimSpace(os.Getenv("ALLOY_REPEATABILITY_VALIDATE_PROBE")) == "1"
	if probeEnabled {
		componentDocPaths, configDocPaths := collectDocBlockPaths()
		for componentName, paths := range componentDocPaths {
			if _, ok := out.Components[componentName]; !ok {
				out.Components[componentName] = map[string]bool{}
			}
			for _, pathParts := range paths {
				key := strings.Join(pathParts, "/")
				existing, exists := out.Components[componentName][key]
				leaf := pathParts[len(pathParts)-1]
				shouldProbe := exists && !existing && leaf == "rule"
				if !shouldProbe {
					continue
				}
				if repeatable, ok := probeRepeatable(componentName, pathParts, false); ok {
					out.Components[componentName][key] = repeatable
				}
			}
		}

		for configName, paths := range configDocPaths {
			if _, ok := out.ConfigBlocks[configName]; !ok {
				out.ConfigBlocks[configName] = map[string]bool{}
			}
			for _, pathParts := range paths {
				key := strings.Join(pathParts, "/")
				existing, exists := out.ConfigBlocks[configName][key]
				leaf := pathParts[len(pathParts)-1]
				shouldProbe := exists && !existing && leaf == "rule"
				if !shouldProbe {
					continue
				}
				if repeatable, ok := probeRepeatable(configName, pathParts, true); ok {
					out.ConfigBlocks[configName][key] = repeatable
				}
			}
		}
	}

	// declare is validated with custom logic in Alloy validator; nested blocks can repeat.
	if _, ok := out.ConfigBlocks["declare"]; !ok {
		out.ConfigBlocks["declare"] = map[string]bool{}
	}
	out.ConfigBlocks["declare"]["argument"] = true
	out.ConfigBlocks["declare"]["export"] = true

	payload := map[string]any{
		"components":    out.Components,
		"config_blocks": out.ConfigBlocks,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(b))
}

func getServiceDefinitions(services ...service.Service) []service.Definition {
	definitions := make([]service.Definition, 0, len(services))
	for _, svc := range services {
		definitions = append(definitions, svc.Definition())
	}
	return definitions
}

func collectPathsForType(t reflect.Type) map[string]bool {
	paths := map[string]bool{}
	collectBlocks(derefType(t), nil, paths, map[reflect.Type]bool{})
	return paths
}

func collectBlocks(structType reflect.Type, prefix []string, out map[string]bool, visiting map[reflect.Type]bool) {
	if !isStruct(structType) {
		return
	}
	if visiting[structType] {
		return
	}
	visiting[structType] = true
	defer delete(visiting, structType)

	fields := collectTaggedFields(structType)
	for _, field := range fields {
		switch {
		case field.IsBlock:
			fullPath := appendPath(prefix, []string{strings.Join(field.Name, ".")})
			nestedType, repeatable := blockFieldType(structType.FieldByIndex(field.Index).Type)
			out[strings.Join(fullPath, "/")] = repeatable
			collectBlocks(nestedType, fullPath, out, visiting)
		case field.IsEnum:
			enumPrefix := strings.Join(field.Name, ".")
			enumFieldType := derefType(structType.FieldByIndex(field.Index).Type)
			if enumFieldType.Kind() != reflect.Slice && enumFieldType.Kind() != reflect.Array {
				continue
			}
			enumElementType := derefType(enumFieldType.Elem())
			if !isStruct(enumElementType) {
				continue
			}
			enumRepeatable := true
			for _, enumField := range collectTaggedFields(enumElementType) {
				if !enumField.IsBlock {
					continue
				}
				enumLeaf := strings.Join(enumField.Name, ".")
				fullPath := appendPath(prefix, []string{enumPrefix + "." + enumLeaf})
				nestedType, _ := blockFieldType(enumElementType.FieldByIndex(enumField.Index).Type)
				out[strings.Join(fullPath, "/")] = enumRepeatable
				collectBlocks(nestedType, fullPath, out, visiting)
			}
		}
	}
}

func collectTaggedFields(structType reflect.Type) []alloyTaggedField {
	fields := make([]alloyTaggedField, 0, structType.NumField())
	for i := 0; i < structType.NumField(); i++ {
		field := structType.Field(i)
		names, isBlock, isEnum := parseAlloyTag(field.Tag.Get("alloy"))
		if len(names) == 0 || (!isBlock && !isEnum) {
			continue
		}
		fields = append(fields, alloyTaggedField{
			Name:    names,
			Index:   field.Index,
			IsBlock: isBlock,
			IsEnum:  isEnum,
		})
	}
	return fields
}

func parseAlloyTag(raw string) ([]string, bool, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "-" {
		return nil, false, false
	}

	parts := strings.Split(raw, ",")
	names := make([]string, 0, 2)
	isBlock := false
	isEnum := false

	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		switch token {
		case "block":
			isBlock = true
			continue
		case "enum":
			isEnum = true
			continue
		}
		if alloyTagOptionSet[token] {
			continue
		}
		names = append(names, token)
	}

	if len(names) == 0 {
		return nil, isBlock, isEnum
	}
	return names, isBlock, isEnum
}

func appendPath(base, tail []string) []string {
	if len(base) == 0 {
		out := make([]string, len(tail))
		copy(out, tail)
		return out
	}
	out := make([]string, 0, len(base)+len(tail))
	out = append(out, base...)
	out = append(out, tail...)
	return out
}

func blockFieldType(fieldType reflect.Type) (reflect.Type, bool) {
	t := derefType(fieldType)
	repeatable := false
	if t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		repeatable = true
		t = derefType(t.Elem())
	}
	return t, repeatable
}

func derefType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func isStruct(t reflect.Type) bool {
	return t != nil && t.Kind() == reflect.Struct
}

func collectDocBlockPaths() (map[string][][]string, map[string][][]string) {
	components := collectBlockPathsInDir(filepath.Join("docs", "sources", "reference", "components"), true)
	configBlocks := collectBlockPathsInDir(filepath.Join("docs", "sources", "reference", "config-blocks"), false)
	return components, configBlocks
}

func collectBlockPathsInDir(root string, requireDottedTitle bool) map[string][][]string {
	pathsByTopLevel := map[string][][]string{}
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() || filepath.Ext(path) != ".md" || entry.Name() == "_index.md" {
			return nil
		}

		content, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		lines := strings.Split(string(content), "\n")
		title := helperMarkdownTitle(lines)
		if title == "" {
			return nil
		}
		if requireDottedTitle && !strings.Contains(title, ".") {
			return nil
		}

		blocksSection := helperSectionLines(lines, "## Blocks")
		if len(blocksSection) == 0 {
			return nil
		}

		tbl, _ := helperFirstTable(blocksSection, func(headers []string) bool {
			return (helperHasHeader(headers, "block") || helperHasHeader(headers, "name")) && helperHasHeader(headers, "description")
		})
		if tbl == nil {
			return nil
		}

		blockColumn := helperBlockTableColumn(*tbl)
		for _, row := range tbl.Rows {
			pathParts := helperBlockPathFromCell(helperCellByHeader(*tbl, row, blockColumn))
			if len(pathParts) == 0 {
				continue
			}
			pathsByTopLevel[title] = append(pathsByTopLevel[title], pathParts)
		}

		return nil
	})
	return pathsByTopLevel
}

func probeRepeatable(topLevelName string, pathParts []string, isConfigBlock bool) (bool, bool) {
	if len(pathParts) == 0 {
		return false, false
	}

	leaf := pathParts[len(pathParts)-1]
	candidates := make([]string, 0, 2)
	if isConfigBlock {
		candidates = append(candidates, buildProbeSource(topLevelName, pathParts, true, false))
		candidates = append(candidates, buildProbeSource(topLevelName, pathParts, true, true))
	} else {
		candidates = append(candidates, buildProbeSource(topLevelName, pathParts, false, true))
	}

	for _, source := range candidates {
		messages, recognized := validateProbe(source, leaf)
		if !recognized {
			continue
		}
		if hasDuplicateBlockDiagnostic(messages, leaf) {
			return false, true
		}
		return true, true
	}

	return false, false
}

func buildProbeSource(topLevelName string, pathParts []string, isConfigBlock bool, withLabel bool) string {
	if len(pathParts) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(topLevelName)
	if withLabel {
		b.WriteString(" \"probe\"")
	}
	b.WriteString(" {\n")
	b.WriteString(renderDuplicatePath(pathParts, "  "))
	b.WriteString("}\n")

	return b.String()
}

func renderDuplicatePath(pathParts []string, indent string) string {
	if len(pathParts) == 0 {
		return ""
	}

	var b strings.Builder
	currentIndent := indent
	for _, part := range pathParts[:len(pathParts)-1] {
		b.WriteString(currentIndent)
		b.WriteString(part)
		b.WriteString(" {\n")
		currentIndent += "  "
	}

	leaf := pathParts[len(pathParts)-1]
	b.WriteString(currentIndent)
	b.WriteString(leaf)
	b.WriteString(" {}\n")
	b.WriteString(currentIndent)
	b.WriteString(leaf)
	b.WriteString(" {}\n")

	for i := len(pathParts) - 2; i >= 0; i-- {
		if len(currentIndent) >= 2 {
			currentIndent = currentIndent[:len(currentIndent)-2]
		}
		b.WriteString(currentIndent)
		b.WriteString("}\n")
	}

	return b.String()
}

func validateProbe(source, leaf string) ([]string, bool) {
	err := validator.Validate(validator.Options{
		Sources: map[string][]byte{
			"probe.alloy": []byte(source),
		},
		ServiceDefinitions: validateServiceDefinitions,
		ComponentRegistry:  validateRegistry,
		MinStability:       featuregate.StabilityExperimental,
	})

	if err == nil {
		return nil, true
	}

	diagnostics, ok := err.(diag.Diagnostics)
	if !ok {
		msg := err.Error()
		if strings.TrimSpace(msg) == "" {
			return nil, false
		}
		return []string{msg}, true
	}

	messages := make([]string, 0, len(diagnostics))
	recognized := true
	for _, d := range diagnostics {
		msg := strings.TrimSpace(d.Message)
		if msg == "" {
			continue
		}
		messages = append(messages, msg)
		if strings.Contains(msg, "unrecognized block name") {
			recognized = false
		}
		if strings.Contains(msg, "must have a label") || strings.Contains(msg, "requires empty label") {
			recognized = false
		}
		if strings.Contains(msg, "missing required block") && !strings.Contains(msg, "\""+leaf+"\"") {
			recognized = true
		}
	}

	return messages, recognized
}

func hasDuplicateBlockDiagnostic(messages []string, leaf string) bool {
	for _, msg := range messages {
		if strings.Contains(msg, "block \""+leaf+"\" may only be specified once") {
			return true
		}
		if strings.Contains(msg, "block \""+leaf+"\" must be specified exactly") {
			return true
		}
	}
	return false
}

type helperTable struct {
	Headers []string
	Rows    [][]string
}

func helperMarkdownTitle(lines []string) string {
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# "+"\\x60") && strings.HasSuffix(trimmed, "\\x60") {
			return strings.TrimSuffix(strings.TrimPrefix(trimmed, "# "+"\\x60"), "\\x60")
		}
	}
	return ""
}

func helperSectionLines(lines []string, heading string) []string {
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == heading {
			start = i + 1
			break
		}
	}
	if start < 0 {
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

func helperFirstTable(lines []string, matcher func([]string) bool) (*helperTable, int) {
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
			continue
		}
		end := i
		for end < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[end]), "|") {
			end++
		}
		parsed := helperParseTable(lines[i:end])
		if parsed != nil && matcher(parsed.Headers) {
			return parsed, i
		}
		i = end
	}
	return nil, -1
}

func helperParseTable(lines []string) *helperTable {
	if len(lines) < 2 {
		return nil
	}
	headers := helperSplitTableRow(lines[0])
	if len(headers) == 0 {
		return nil
	}
	rows := make([][]string, 0, len(lines)-2)
	for _, line := range lines[2:] {
		row := helperSplitTableRow(line)
		if len(row) == 0 {
			continue
		}
		rows = append(rows, row)
	}
	return &helperTable{Headers: headers, Rows: rows}
}

func helperSplitTableRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	trimmed = strings.TrimPrefix(trimmed, "|")
	trimmed = strings.TrimSuffix(trimmed, "|")
	parts := strings.Split(trimmed, "|")
	for i, part := range parts {
		parts[i] = strings.TrimSpace(part)
	}
	return parts
}

func helperHasHeader(headers []string, want string) bool {
	for _, header := range headers {
		if strings.EqualFold(header, want) {
			return true
		}
	}
	return false
}

func helperCellByHeader(tbl helperTable, row []string, want string) string {
	for i, header := range tbl.Headers {
		if strings.EqualFold(header, want) && i < len(row) {
			return row[i]
		}
	}
	return ""
}

func helperBlockTableColumn(tbl helperTable) string {
	if helperHasHeader(tbl.Headers, "block") {
		return "block"
	}
	if helperHasHeader(tbl.Headers, "name") {
		return "name"
	}
	return "block"
}

func helperBlockPathFromCell(cell string) []string {
	cleaned := helperCleanInline(cell)
	cleaned = helperMarkdownLinkText(cleaned)
	cleaned = strings.ReplaceAll(cleaned, "\\x60", "")
	parts := strings.Split(cleaned, ">")
	path := make([]string, 0, len(parts))
	for _, part := range parts {
		name := helperCleanName(part)
		if name != "" {
			path = append(path, name)
		}
	}
	return path
}

func helperMarkdownLinkText(text string) string {
	refRe := regexp.MustCompile("\\[([^\\]]+)\\]\\[[^\\]]+\\]")
	text = refRe.ReplaceAllString(text, "$1")
	linkRe := regexp.MustCompile("\\[([^\\]]+)\\]\\([^\\)]+\\)")
	return linkRe.ReplaceAllString(text, "$1")
}

func helperCleanName(text string) string {
	text = helperCleanInline(text)
	text = helperMarkdownLinkText(text)
	text = strings.Trim(text, "\\x60")
	text = strings.TrimSpace(text)
	return text
}

func helperCleanInline(text string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
}
`

func main() {
	var (
		repoPath = flag.String("repo", "submodules/alloy", "Path to a local grafana/alloy checkout (git submodule)")
		outPath  = flag.String("out", "src/registry/alloy_generated.go", "Generated Go output path")
	)
	flag.Parse()

	resolvedRepo, cleanup, err := resolveRepo(*repoPath)
	if err != nil {
		fatalf("resolve repo: %v", err)
	}
	defer cleanup()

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

	repeatability, err := loadRepeatabilityCatalog(repoRoot)
	if err != nil {
		return nil, nil, nil, err
	}

	components, err := parseComponentDocs(repoRoot, sharedSchemas, repeatability)
	if err != nil {
		return nil, nil, nil, err
	}

	configBlocks, configBlockSingletons, err := parseConfigBlockDocs(repoRoot, sharedSchemas, repeatability)
	if err != nil {
		return nil, nil, nil, err
	}

	return components, configBlocks, configBlockSingletons, nil
}

func parseComponentDocs(repoRoot string, sharedSchemas map[string]map[string]generatedAttr, repeatability repeatabilityCatalog) (map[string]generatedComponent, error) {
	components := map[string]generatedComponent{}
	componentRoot := filepath.Join(repoRoot, "docs", "sources", "reference", "components")
	err := filepath.WalkDir(componentRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(path) != ".md" || entry.Name() == "_index.md" {
			return nil
		}
		component, ok, err := parseComponentDoc(path, componentRoot, sharedSchemas, repeatability)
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

func parseConfigBlockDocs(repoRoot string, sharedSchemas map[string]map[string]generatedAttr, repeatability repeatabilityCatalog) (map[string]generatedComponent, map[string]bool, error) {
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
		block, singleton, ok, err := parseConfigBlockDoc(path, configBlockRoot, sharedSchemas, repeatability)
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

//go:embed repeatability_cache.json
var embeddedRepeatabilityCache []byte

func loadRepeatabilityCatalog(repoRoot string) (repeatabilityCatalog, error) {
	catalog := repeatabilityCatalog{
		Components:   map[string]map[string]bool{},
		ConfigBlocks: map[string]map[string]bool{},
	}

	forceRebuild := os.Getenv("ALLOY_REPEATABILITY_FORCE_REBUILD") == "1"
	if !forceRebuild {
		if len(embeddedRepeatabilityCache) > 0 {
			if err := json.Unmarshal(embeddedRepeatabilityCache, &catalog); err == nil && len(catalog.Components) > 0 {
				return catalog, nil
			}
		}
	}

	cachePaths := []string{
		filepath.Join(repoRoot, "..", "..", "src", "cmd", "generate-alloy-registry", "repeatability_cache.json"),
		filepath.Join("src", "cmd", "generate-alloy-registry", "repeatability_cache.json"),
		"repeatability_cache.json",
		"../generate-alloy-registry/repeatability_cache.json",
		"../../src/cmd/generate-alloy-registry/repeatability_cache.json",
	}

	if !forceRebuild {
		for _, cp := range cachePaths {
			if data, err := os.ReadFile(cp); err == nil {
				if err := json.Unmarshal(data, &catalog); err == nil && len(catalog.Components) > 0 {
					return catalog, nil
				}
			}
		}
	}

	helperFile, err := os.CreateTemp(repoRoot, "alloy-repeatability-*.go")
	if err != nil {
		return catalog, fmt.Errorf("create repeatability helper: %w", err)
	}
	helperPath := helperFile.Name()
	defer os.Remove(helperPath)
	absHelperPath := helperPath
	if !filepath.IsAbs(absHelperPath) {
		resolved, err := filepath.Abs(absHelperPath)
		if err != nil {
			return catalog, fmt.Errorf("resolve repeatability helper path: %w", err)
		}
		absHelperPath = resolved
	}

	helperSource := alloyRepeatabilityHelperFastSource
	if strings.TrimSpace(os.Getenv("ALLOY_REPEATABILITY_VALIDATE_PROBE")) == "1" {
		helperSource = alloyRepeatabilityHelperSource
	}

	if _, err := helperFile.WriteString(helperSource); err != nil {
		helperFile.Close()
		return catalog, fmt.Errorf("write repeatability helper: %w", err)
	}
	if err := helperFile.Close(); err != nil {
		return catalog, fmt.Errorf("close repeatability helper: %w", err)
	}

	overlayPath, overlayCleanup, err := repeatabilityHelperOverlayPath(repoRoot)
	if err != nil {
		return catalog, err
	}
	defer overlayCleanup()

	args := []string{"run"}
	if overlayPath != "" {
		args = append(args, "-overlay", overlayPath)
	}
	args = append(args, absHelperPath)

	cmd := exec.Command("go", args...)
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		return catalog, fmt.Errorf("run repeatability helper: %w\n%s", err, strings.TrimSpace(string(out)))
	}
	jsonOut, err := extractJSONPayload(out)
	if err != nil {
		return catalog, fmt.Errorf("extract repeatability helper json: %w\n%s", err, strings.TrimSpace(string(out)))
	}

	if err := json.Unmarshal(jsonOut, &catalog); err != nil {
		return catalog, fmt.Errorf("decode repeatability helper output: %w", err)
	}

	if catalog.Components == nil {
		catalog.Components = map[string]map[string]bool{}
	}
	if catalog.ConfigBlocks == nil {
		catalog.ConfigBlocks = map[string]map[string]bool{}
	}

	// Write back to cache files.
	if len(catalog.Components) > 0 {
		if data, err := json.MarshalIndent(catalog, "", "  "); err == nil {
			for _, cp := range cachePaths {
				_ = os.MkdirAll(filepath.Dir(cp), 0o755)
				if err := os.WriteFile(cp, data, 0o644); err == nil {
					break
				}
			}
		}
	}

	return catalog, nil
}

func extractJSONPayload(out []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(out)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty output")
	}
	if json.Valid(trimmed) {
		return trimmed, nil
	}

	start := bytes.IndexByte(trimmed, '{')
	end := bytes.LastIndexByte(trimmed, '}')
	if start >= 0 && end > start {
		candidate := bytes.TrimSpace(trimmed[start : end+1])
		if json.Valid(candidate) {
			return candidate, nil
		}
	}

	return nil, fmt.Errorf("no valid json payload found")
}

func repeatabilityHelperOverlayPath(repoRoot string) (string, func(), error) {
	noop := func() {}
	targetPath := filepath.Join(repoRoot, "syntax", "test_typecheck.go")
	if !filepath.IsAbs(targetPath) {
		resolved, err := filepath.Abs(targetPath)
		if err != nil {
			return "", noop, fmt.Errorf("resolve overlay target path: %w", err)
		}
		targetPath = resolved
	}

	content, err := os.ReadFile(targetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", noop, nil
		}
		return "", noop, fmt.Errorf("read overlay target %s: %w", targetPath, err)
	}

	if !bytes.Contains(content, []byte("package main")) {
		return "", noop, nil
	}
	if bytes.Contains(content, []byte("//go:build")) || bytes.Contains(content, []byte("// +build")) {
		return "", noop, nil
	}

	replacementFile, err := os.CreateTemp("", "alloy-repeatability-overlay-target-*.go")
	if err != nil {
		return "", noop, fmt.Errorf("create overlay replacement: %w", err)
	}
	replacementPath := replacementFile.Name()
	patched := append([]byte("//go:build ignore\n// +build ignore\n\n"), content...)
	if _, err := replacementFile.Write(patched); err != nil {
		replacementFile.Close()
		os.Remove(replacementPath)
		return "", noop, fmt.Errorf("write overlay replacement: %w", err)
	}
	if err := replacementFile.Close(); err != nil {
		os.Remove(replacementPath)
		return "", noop, fmt.Errorf("close overlay replacement: %w", err)
	}

	overlayFile, err := os.CreateTemp("", "alloy-repeatability-overlay-*.json")
	if err != nil {
		os.Remove(replacementPath)
		return "", noop, fmt.Errorf("create go overlay file: %w", err)
	}
	overlayPath := overlayFile.Name()
	payload := map[string]map[string]string{
		"Replace": {
			targetPath: replacementPath,
		},
	}
	encoder := json.NewEncoder(overlayFile)
	if err := encoder.Encode(payload); err != nil {
		overlayFile.Close()
		os.Remove(overlayPath)
		os.Remove(replacementPath)
		return "", noop, fmt.Errorf("write go overlay file: %w", err)
	}
	if err := overlayFile.Close(); err != nil {
		os.Remove(overlayPath)
		os.Remove(replacementPath)
		return "", noop, fmt.Errorf("close go overlay file: %w", err)
	}

	cleanup := func() {
		os.Remove(overlayPath)
		os.Remove(replacementPath)
	}

	return overlayPath, cleanup, nil
}

func parseComponentDoc(path, componentRoot string, sharedSchemas map[string]map[string]generatedAttr, repeatability repeatabilityCatalog) (generatedComponent, bool, error) {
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

	blockPathsByLeaf := map[string][][]string{}
	if blocksSection := sectionLines(lines, "## Blocks"); len(blocksSection) > 0 {
		if tbl, _ := firstTable(blocksSection, func(headers []string) bool {
			return (hasHeader(headers, "block") || hasHeader(headers, "name")) && hasHeader(headers, "description")
		}); tbl != nil {
			blockColumn := blockTableColumn(*tbl)
			for _, row := range tbl.Rows {
				blockCell := cellByHeader(*tbl, row, blockColumn)
				pathParts := blockPathFromCell(blockCell)
				if len(pathParts) == 0 {
					continue
				}
				description := cleanInline(cellByHeader(*tbl, row, "description"))
				repeatable := repeatabilityForPath(repeatability.Components[name], pathParts)
				docURL := component.DocURL + "#blocks"
				if anchor := blockAnchorFromCell(blockCell, linkRefs); anchor != "" {
					docURL = component.DocURL + "#" + anchor
				}
				addBlockPath(component.Scopes, pathParts, description, docURL, repeatable)
				leaf := pathParts[len(pathParts)-1]
				blockPathsByLeaf[leaf] = append(blockPathsByLeaf[leaf], pathParts)
			}
		}
	}

	for _, sec := range levelThreeSections(lines) {
		targetPaths := blockPathsByLeaf[sec.Name]
		if len(targetPaths) == 0 {
			continue
		}

		sectionAnchor := slugifyAnchor(sec.Name)
		sectionURL := component.DocURL
		if sectionAnchor != "" {
			sectionURL += "#" + sectionAnchor
		}

		attrs := map[string]generatedAttr{}
		if tbl, _ := firstTable(sec.Lines, func(headers []string) bool {
			return hasHeader(headers, "name") && hasHeader(headers, "type") && hasHeader(headers, "description")
		}); tbl != nil {
			attrs = attrsFromTable(*tbl, sectionURL)
		} else {
			for _, lookup := range sharedLookups(sec.Lines) {
				if sharedAttrs, ok := sharedSchemas[lookup]; ok {
					attrs = cloneAttrs(sharedAttrs)
					for name, attr := range attrs {
						attr.DocURL = sectionURL
						attrs[name] = attr
					}
					break
				}
			}
		}

		if len(attrs) == 0 {
			continue
		}
		for _, pathParts := range targetPaths {
			scope := pathKey(pathParts)
			ensureScope(component.Scopes, scope)
			mergeAttrs(component.Scopes[scope], attrs)
		}
	}

	return component, true, nil
}

func parseConfigBlockDoc(path, configBlockRoot string, sharedSchemas map[string]map[string]generatedAttr, repeatability repeatabilityCatalog) (generatedComponent, bool, bool, error) {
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

	blockPathsByLeaf := map[string][][]string{}
	if blocksSection := sectionLines(lines, "## Blocks"); len(blocksSection) > 0 {
		if tbl, _ := firstTable(blocksSection, func(headers []string) bool {
			return (hasHeader(headers, "block") || hasHeader(headers, "name")) && hasHeader(headers, "description")
		}); tbl != nil {
			blockColumn := blockTableColumn(*tbl)
			for _, row := range tbl.Rows {
				blockCell := cellByHeader(*tbl, row, blockColumn)
				pathParts := blockPathFromCell(blockCell)
				if len(pathParts) == 0 {
					continue
				}
				description := cleanInline(cellByHeader(*tbl, row, "description"))
				repeatable := repeatabilityForPath(repeatability.ConfigBlocks[name], pathParts)
				docURL := block.DocURL + "#blocks"
				if anchor := blockAnchorFromCell(blockCell, linkRefs); anchor != "" {
					docURL = block.DocURL + "#" + anchor
				}
				addBlockPath(block.Scopes, pathParts, description, docURL, repeatable)
				leaf := pathParts[len(pathParts)-1]
				blockPathsByLeaf[leaf] = append(blockPathsByLeaf[leaf], pathParts)
			}
		}
	}

	for _, sec := range levelThreeSections(lines) {
		targetPaths := blockPathsByLeaf[sec.Name]
		if len(targetPaths) == 0 {
			continue
		}

		sectionAnchor := slugifyAnchor(sec.Name)
		sectionURL := block.DocURL
		if sectionAnchor != "" {
			sectionURL += "#" + sectionAnchor
		}

		attrs := map[string]generatedAttr{}
		if tbl, _ := firstTable(sec.Lines, func(headers []string) bool {
			return hasHeader(headers, "name") && hasHeader(headers, "type") && hasHeader(headers, "description")
		}); tbl != nil {
			attrs = attrsFromTable(*tbl, sectionURL)
		} else {
			for _, lookup := range sharedLookups(sec.Lines) {
				if sharedAttrs, ok := sharedSchemas[lookup]; ok {
					attrs = cloneAttrs(sharedAttrs)
					for name, attr := range attrs {
						attr.DocURL = sectionURL
						attrs[name] = attr
					}
					break
				}
			}
		}

		if len(attrs) == 0 {
			continue
		}
		for _, pathParts := range targetPaths {
			scope := pathKey(pathParts)
			ensureScope(block.Scopes, scope)
			mergeAttrs(block.Scopes[scope], attrs)
		}
	}

	labelHint, hasLabel := configBlockUsageLabel(name, lines)
	block.LabelHint = labelHint
	singleton := !hasLabel
	return block, singleton, true, nil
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

	buf.WriteString("var ComponentAttrs = map[string]map[string]map[string]types.AttrInfo{\n")
	for _, name := range componentNames {
		component := components[name]
		fmt.Fprintf(&buf, "\t%q: {\n", name)
		scopeNames := sortedKeys(component.Scopes)
		for _, scope := range scopeNames {
			fmt.Fprintf(&buf, "\t\t%q: {\n", scope)
			attrNames := sortedKeys(component.Scopes[scope])
			for _, attrName := range attrNames {
				attr := component.Scopes[scope][attrName]
				fmt.Fprintf(&buf, "\t\t\t%q: {Doc: %q", attrName, attr.Doc)
				if attr.DocURL != "" {
					fmt.Fprintf(&buf, ", DocURL: %q", attr.DocURL)
				}
				if attr.Type != "" {
					fmt.Fprintf(&buf, ", TypeName: %q", attr.Type)
				}
				if attr.Default != "" {
					fmt.Fprintf(&buf, ", DefaultVal: %q", attr.Default)
				}
				if attr.Required {
					buf.WriteString(", Required: true")
				}
				if attr.RequiresRef {
					buf.WriteString(", RequiresRef: true")
				}
				if len(attr.EnumValues) > 0 {
					buf.WriteString(", EnumValues: []string{")
					for index, value := range attr.EnumValues {
						if index > 0 {
							buf.WriteString(", ")
						}
						fmt.Fprintf(&buf, "%q", value)
					}
					buf.WriteString("}")
				}
				if attr.IsBlock {
					buf.WriteString(", IsBlock: true")
				}
				if attr.AllowsLabel {
					buf.WriteString(", AllowsLabel: true")
				}
				if attr.Repeatable {
					buf.WriteString(", Repeatable: true")
				}
				buf.WriteString("},\n")
			}
			buf.WriteString("\t\t},\n")
		}
		buf.WriteString("\t},\n")
	}
	buf.WriteString("}\n")

	buf.WriteString("\nvar ComponentExports = map[string]map[string]types.AttrInfo{\n")
	for _, name := range componentNames {
		component := components[name]
		fmt.Fprintf(&buf, "\t%q: {\n", name)
		exportNames := sortedKeys(component.Exports)
		for _, exportName := range exportNames {
			export := component.Exports[exportName]
			fmt.Fprintf(&buf, "\t\t%q: {Doc: %q", exportName, export.Doc)
			if export.DocURL != "" {
				fmt.Fprintf(&buf, ", DocURL: %q", export.DocURL)
			}
			if export.Type != "" {
				fmt.Fprintf(&buf, ", TypeName: %q", export.Type)
			}
			if export.Default != "" {
				fmt.Fprintf(&buf, ", DefaultVal: %q", export.Default)
			}
			if export.Required {
				buf.WriteString(", Required: true")
			}
			if export.RequiresRef {
				buf.WriteString(", RequiresRef: true")
			}
			if len(export.EnumValues) > 0 {
				buf.WriteString(", EnumValues: []string{")
				for index, value := range export.EnumValues {
					if index > 0 {
						buf.WriteString(", ")
					}
					fmt.Fprintf(&buf, "%q", value)
				}
				buf.WriteString("}")
			}
			if export.IsBlock {
				buf.WriteString(", IsBlock: true")
			}
			if export.AllowsLabel {
				buf.WriteString(", AllowsLabel: true")
			}
			if export.Repeatable {
				buf.WriteString(", Repeatable: true")
			}
			buf.WriteString("},\n")
		}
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

	buf.WriteString("\nvar ConfigurationBlockAttrs = map[string]map[string]map[string]types.AttrInfo{\n")
	for _, name := range configBlockNames {
		block := configBlocks[name]
		fmt.Fprintf(&buf, "\t%q: {\n", name)
		scopeNames := sortedKeys(block.Scopes)
		for _, scope := range scopeNames {
			fmt.Fprintf(&buf, "\t\t%q: {\n", scope)
			attrNames := sortedKeys(block.Scopes[scope])
			for _, attrName := range attrNames {
				attr := block.Scopes[scope][attrName]
				fmt.Fprintf(&buf, "\t\t\t%q: {Doc: %q", attrName, attr.Doc)
				if attr.DocURL != "" {
					fmt.Fprintf(&buf, ", DocURL: %q", attr.DocURL)
				}
				if attr.Type != "" {
					fmt.Fprintf(&buf, ", TypeName: %q", attr.Type)
				}
				if attr.Default != "" {
					fmt.Fprintf(&buf, ", DefaultVal: %q", attr.Default)
				}
				if attr.Required {
					buf.WriteString(", Required: true")
				}
				if attr.RequiresRef {
					buf.WriteString(", RequiresRef: true")
				}
				if len(attr.EnumValues) > 0 {
					buf.WriteString(", EnumValues: []string{")
					for index, value := range attr.EnumValues {
						if index > 0 {
							buf.WriteString(", ")
						}
						fmt.Fprintf(&buf, "%q", value)
					}
					buf.WriteString("}")
				}
				if attr.IsBlock {
					buf.WriteString(", IsBlock: true")
				}
				if attr.AllowsLabel {
					buf.WriteString(", AllowsLabel: true")
				}
				if attr.Repeatable {
					buf.WriteString(", Repeatable: true")
				}
				buf.WriteString("},\n")
			}
			buf.WriteString("\t\t},\n")
		}
		buf.WriteString("\t},\n")
	}
	buf.WriteString("}\n")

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

func addBlockPath(scopes map[string]map[string]generatedAttr, parts []string, description, docURL string, repeatable bool) {
	parentScope := pathKey(parts[:len(parts)-1])
	ensureScope(scopes, parentScope)
	ensureScope(scopes, pathKey(parts))
	leaf := parts[len(parts)-1]
	attr := scopes[parentScope][leaf]
	attr.IsBlock = true
	attr.Repeatable = repeatable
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
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# `") && strings.HasSuffix(trimmed, "`") {
			return strings.TrimSuffix(strings.TrimPrefix(trimmed, "# `"), "`")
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

func levelThreeSections(lines []string) []section {
	var sections []section
	var current *section
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			if current != nil {
				sections = append(sections, *current)
				current = nil
			}
			continue
		}
		if strings.HasPrefix(trimmed, "### ") {
			if current != nil {
				sections = append(sections, *current)
			}
			current = &section{Name: cleanName(strings.TrimSpace(strings.TrimPrefix(trimmed, "### ")))}
			continue
		}
		if current != nil {
			current.Lines = append(current.Lines, line)
		}
	}
	if current != nil {
		sections = append(sections, *current)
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

func repeatabilityForPath(pathRepeatability map[string]bool, pathParts []string) bool {
	if len(pathParts) == 0 || pathRepeatability == nil {
		return false
	}
	return pathRepeatability[pathKey(pathParts)]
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
