package parser

import (
	"path"
	"sort"
	"strconv"
	"strings"

	types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"
)

// ModuleSource is the content of one module file.
type ModuleSource struct {
	// Filename identifies the file (absolute path or URI-derived path).
	Filename string
	Content  string
}

// ImportedModule is the target of an import block: a file, or a directory treated as one module.
type ImportedModule struct {
	// Path is the resolved target, set even when nothing could be loaded from it.
	Path string
	// Files is empty when the module could not be loaded.
	Files []ModuleSource
}

// ModuleResolver loads the module referenced by an import block.
// importerFilename is the file that holds the import; target is the evaluated filename.
type ModuleResolver func(importerFilename, target string) ImportedModule

// CustomComponent is a `declare` block usable as a component.
type CustomComponent struct {
	// Name is the declare name, e.g. "monitoring_tools".
	Name string
	// Namespace is the import label, empty for a declare of the analyzed file itself.
	Namespace string
	// Source is the file holding the declare.
	Source string
	// Content is the text of Source, used to read attribute values.
	Content string
	// Block is the declare block in Source.
	Block   Block
	Args    map[string]types.AttrInfo
	Exports map[string]types.AttrInfo
}

// QualifiedName is the block name used to instantiate the component.
func (c *CustomComponent) QualifiedName() string {
	if c.Namespace == "" {
		return c.Name
	}
	return c.Namespace + "." + c.Name
}

// ModuleNamespace describes one import block.
type ModuleNamespace struct {
	Name string
	// Kind is the import block type, e.g. "import.file".
	Kind string
	// Resolved is false when the module content could not be loaded.
	Resolved bool
	// Path is the file or directory the import points to, empty when it cannot be evaluated.
	Path     string
	Block    Block
	Declares map[string]*CustomComponent
}

// ModuleContext gathers everything a module scope can instantiate besides registry components.
// The file is the root scope; each declare body is a child scope that inherits from its parent.
type ModuleContext struct {
	Namespaces map[string]*ModuleNamespace
	// Local holds the declares of the scope, usable without namespace.
	Local map[string]*CustomComponent

	parent   *ModuleContext
	children []*ModuleContext
	// bounds is the range of the enclosing declare, unused for the root scope.
	bounds Range
}

// At returns the innermost scope that contains the position.
func (m *ModuleContext) At(line, character int) *ModuleContext {
	if m == nil {
		return nil
	}
	for _, child := range m.children {
		if RangeContainsPosition(child.bounds, line, character) {
			return child.At(line, character)
		}
	}
	return m
}

// ImportPaths returns the file or directory targeted by every import, nested scopes included.
func (m *ModuleContext) ImportPaths() []string {
	if m == nil {
		return nil
	}
	var out []string
	for _, ns := range m.Namespaces {
		if ns.Path != "" {
			out = append(out, ns.Path)
		}
	}
	for _, child := range m.children {
		out = append(out, child.ImportPaths()...)
	}
	return out
}

// Lookup resolves a block name to a custom component of the scope or its parents.
func (m *ModuleContext) Lookup(name string) (*CustomComponent, bool) {
	for scope := m; scope != nil; scope = scope.parent {
		if c, ok := scope.Local[name]; ok {
			return c, true
		}
	}
	if ns, member, ok := m.namespaceOf(name); ok {
		c, found := ns.Declares[member]
		return c, found
	}
	return nil, false
}

// namespaceOf splits a block name on its import namespace; the innermost import wins.
func (m *ModuleContext) namespaceOf(name string) (ns *ModuleNamespace, member string, ok bool) {
	prefix, member, found := strings.Cut(name, ".")
	if !found || prefix == "" {
		return nil, "", false
	}
	for scope := m; scope != nil; scope = scope.parent {
		if ns, ok := scope.Namespaces[prefix]; ok {
			return ns, member, true
		}
	}
	return nil, "", false
}

// UnknownInNamespace reports the namespace when name targets a resolved import without that declare.
func (m *ModuleContext) UnknownInNamespace(name string) (ns, member string, ok bool) {
	n, member, found := m.namespaceOf(name)
	if !found || !n.Resolved {
		return "", "", false
	}
	if _, has := n.Declares[member]; has {
		return "", "", false
	}
	return n.Name, member, true
}

// IsUnresolvedNamespaceMember reports whether name targets an import whose content is unknown.
func (m *ModuleContext) IsUnresolvedNamespaceMember(name string) bool {
	n, _, found := m.namespaceOf(name)
	return found && !n.Resolved
}

// Names returns every custom component name instantiable from the scope, sorted.
func (m *ModuleContext) Names() []string {
	seen := map[string]bool{}
	for scope := m; scope != nil; scope = scope.parent {
		for _, c := range scope.Local {
			seen[c.QualifiedName()] = true
		}
		for prefix, ns := range scope.Namespaces {
			if visible, _, _ := m.namespaceOf(prefix + "."); visible != ns {
				continue
			}
			for _, c := range ns.Declares {
				seen[c.QualifiedName()] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// parseIgnoringErrorLines re-parses a file whose syntax is broken (typically while the user is
// typing) with the offending lines blanked, so imports and declares stay known during edits.
func parseIgnoringErrorLines(file *File, filename, content string) *File {
	if file == nil || len(file.Diagnostics) == 0 {
		return file
	}
	lines := strings.Split(content, "\n")
	current := file
	for pass := 0; pass < 4 && len(current.Diagnostics) > 0; pass++ {
		for _, d := range current.Diagnostics {
			// An error reported on an empty line (EOF), or on the brace that follows an attribute without
			// value, belongs to the nearest line above.
			missingValue := strings.HasPrefix(d.Message, "expected expression")
			for i := d.Range.Start.Line; i >= 0; i-- {
				if i < len(lines) && strings.TrimSpace(lines[i]) != "" && (!missingValue || strings.Trim(lines[i], "}]), \t\r") != "") {
					lines[i] = ""
					break
				}
			}
		}
		current = Parse(filename, strings.Join(lines, "\n"))
	}
	if len(current.Blocks) < len(file.Blocks) {
		return file
	}
	return current
}

// BuildModuleContext extracts declares and resolves imports of a parsed file.
func BuildModuleContext(file *File, filename, content string, resolver ModuleResolver) *ModuleContext {
	var blocks []Block
	if file != nil {
		blocks = file.Blocks
	}
	return buildModuleScope(blocks, nil, filename, content, resolver)
}

func buildModuleScope(blocks []Block, parent *ModuleContext, filename, content string, resolver ModuleResolver) *ModuleContext {
	ctx := &ModuleContext{
		Namespaces: map[string]*ModuleNamespace{},
		Local:      map[string]*CustomComponent{},
		parent:     parent,
	}
	for _, c := range extractDeclares(blocks, "", filename, content) {
		ctx.Local[c.Name] = c
	}
	for _, block := range blocks {
		switch {
		case block.Name == "declare":
			child := buildModuleScope(block.Children, ctx, filename, content, resolver)
			child.bounds = block.Range
			ctx.children = append(ctx.children, child)
		case strings.HasPrefix(block.Name, "import.") && block.Label != "":
			ctx.Namespaces[block.Label] = buildModuleNamespace(block, filename, content, resolver)
		}
	}
	return ctx
}

func buildModuleNamespace(block Block, filename, content string, resolver ModuleResolver) *ModuleNamespace {
	ns := &ModuleNamespace{Name: block.Label, Kind: block.Name, Block: block, Declares: map[string]*CustomComponent{}}
	if block.Name == "import.string" {
		module, ok := parseModuleLiteral(block, content)
		if !ok {
			return ns
		}
		ns.Resolved = true
		ns.addDeclares(module, filename, content)
		return ns
	}
	if block.Name != "import.file" || resolver == nil {
		return ns
	}
	target, ok := evalImportFilename(block, content, filename)
	if !ok {
		return ns
	}
	module := resolver(filename, target)
	ns.Path = module.Path
	ns.Resolved = len(module.Files) > 0
	for _, src := range module.Files {
		ns.addDeclares(Parse(src.Filename, src.Content), src.Filename, src.Content)
	}
	return ns
}

func (n *ModuleNamespace) addDeclares(module *File, filename, content string) {
	for _, c := range extractDeclares(module.Blocks, n.Name, filename, content) {
		if _, exists := n.Declares[c.Name]; !exists {
			n.Declares[c.Name] = c
		}
	}
}

// parseModuleLiteral parses the module an import.string block holds in a raw string. Positions are
// those of the enclosing file: everything around the module is blanked, not removed.
func parseModuleLiteral(block Block, content string) (*File, bool) {
	for _, attr := range block.Attributes {
		if attr.Name != "content" {
			continue
		}
		value, valueRange, ok := AttributeValueAndRange(content, attr)
		if !ok || len(value) < 2 || value[0] != '`' || strings.IndexByte(value[1:], '`') != len(value)-2 {
			return nil, false
		}
		start := valueRange.Start.Character
		for _, line := range Lines(content)[:valueRange.Start.Line] {
			start += len(line) + 1
		}
		start += strings.IndexByte(content[start:], '`') + 1
		end := start + len(value) - 2

		blanked := []byte(content[:end])
		for i := range blanked[:start] {
			if blanked[i] != '\n' {
				blanked[i] = ' '
			}
		}
		module := Parse("", string(blanked))
		return module, len(module.Diagnostics) == 0
	}
	return nil, false
}

func extractDeclares(blocks []Block, namespace, source, content string) []*CustomComponent {
	var out []*CustomComponent
	for _, block := range blocks {
		if block.Name != "declare" || block.Label == "" {
			continue
		}
		comp := &CustomComponent{
			Name:      block.Label,
			Namespace: namespace,
			Source:    source,
			Content:   content,
			Block:     block,
			Args:      map[string]types.AttrInfo{},
			Exports:   map[string]types.AttrInfo{},
		}
		for _, child := range block.Children {
			switch child.Name {
			case "argument":
				comp.Args[child.Label] = argumentAttrInfo(child, content)
			case "export":
				comp.Exports[child.Label] = types.AttrInfo{
					Doc:      "Export `" + child.Label + "` of custom component `" + comp.QualifiedName() + "`.",
					TypeName: "`any`",
				}
			}
		}
		out = append(out, comp)
	}
	return out
}

func argumentAttrInfo(block Block, content string) types.AttrInfo {
	info := types.AttrInfo{Doc: "Argument `" + block.Label + "` of the custom component.", Required: true}
	for _, attr := range block.Attributes {
		value, _, ok := AttributeValueAndRange(content, attr)
		if !ok {
			continue
		}
		value = strings.TrimSpace(StripInlineComment(value))
		switch attr.Name {
		case "optional":
			info.Required = value != "true"
		case "default":
			info.DefaultVal = "`" + value + "`"
			info.Required = false
		case "comment":
			if s, err := strconv.Unquote(value); err == nil && s != "" {
				info.Doc = s
			}
		}
	}
	return info
}

// evalImportFilename statically evaluates the `filename` attribute of an import.file block.
// It understands string literals, `+` concatenation, `module_path` and `file.path_join(...)`.
func evalImportFilename(block Block, content, importer string) (string, bool) {
	for _, attr := range block.Attributes {
		if attr.Name != "filename" {
			continue
		}
		expr, _, ok := AttributeValueAndRange(content, attr)
		if !ok {
			return "", false
		}
		return evalPathExpr(strings.TrimSpace(StripInlineComment(expr)), importerDir(importer))
	}
	return "", false
}

func importerDir(importer string) string {
	return path.Dir(strings.ReplaceAll(importer, "\\", "/"))
}

func evalPathExpr(expr, moduleDir string) (string, bool) {
	expr = strings.TrimSpace(expr)
	if parts := splitTopLevel(expr, '+'); len(parts) > 1 {
		var sb strings.Builder
		for _, p := range parts {
			v, ok := evalPathExpr(p, moduleDir)
			if !ok {
				return "", false
			}
			sb.WriteString(v)
		}
		return sb.String(), true
	}
	if expr == "module_path" {
		return moduleDir, true
	}
	if strings.HasPrefix(expr, "\"") || strings.HasPrefix(expr, "`") {
		s, err := strconv.Unquote(expr)
		if err != nil {
			return "", false
		}
		return s, true
	}
	if call, ok := parseFunctionCallExpr(expr); ok && call.name == "file.path_join" {
		elems := make([]string, 0, len(call.args))
		for _, a := range call.args {
			v, ok := evalPathExpr(a, moduleDir)
			if !ok {
				return "", false
			}
			elems = append(elems, v)
		}
		return path.Join(elems...), true
	}
	return "", false
}

// splitTopLevel splits on sep outside of strings and brackets.
func splitTopLevel(expr string, sep byte) []string {
	var parts []string
	depth := 0
	start := 0
	var quote byte
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if quote != 0 {
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		default:
			if c == sep && depth == 0 {
				parts = append(parts, expr[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, expr[start:])
}

// moduleSchema decorates a base schema with the custom components of one file.
type moduleSchema struct {
	SemanticSchema
	ctx *ModuleContext
}

// NewModuleSchema returns a schema that also knows declares and imported modules.
func NewModuleSchema(base SemanticSchema, ctx *ModuleContext) SemanticSchema {
	if ctx == nil {
		return base
	}
	return moduleSchema{SemanticSchema: base, ctx: ctx}
}

// ModuleContextOf returns the module context behind a schema, if any.
func ModuleContextOf(schema SemanticSchema) *ModuleContext {
	if m, ok := schema.(moduleSchema); ok {
		return m.ctx
	}
	return nil
}

// SchemaAt narrows a schema to the module scope that contains the position.
func SchemaAt(schema SemanticSchema, pos Position) SemanticSchema {
	if m, ok := schema.(moduleSchema); ok {
		return moduleSchema{SemanticSchema: m.SemanticSchema, ctx: m.ctx.At(pos.Line, pos.Character)}
	}
	return schema
}

func (s moduleSchema) isCustom(name string) bool {
	_, ok := s.ctx.Lookup(name)
	return ok || s.ctx.IsUnresolvedNamespaceMember(name)
}

func (s moduleSchema) TopLevelBlockMeta(name string) (TopLevelBlockMeta, bool) {
	if meta, ok := s.SemanticSchema.TopLevelBlockMeta(name); ok {
		return meta, true
	}
	if s.isCustom(name) {
		return TopLevelBlockMeta{Kind: TopLevelBlockComponent, LabelHint: "label"}, true
	}
	return TopLevelBlockMeta{}, false
}

func (s moduleSchema) ResolvedAttrsForScope(componentName, scopeKey string) map[string]types.AttrInfo {
	if c, ok := s.ctx.Lookup(componentName); ok {
		if scopeKey != "" {
			return nil
		}
		return c.Args
	}
	if s.ctx.IsUnresolvedNamespaceMember(componentName) {
		return nil
	}
	return s.SemanticSchema.ResolvedAttrsForScope(componentName, scopeKey)
}

func (s moduleSchema) IsAllowedNestedBlock(componentName, parentScope, blockType string) bool {
	if s.isCustom(componentName) {
		return s.ctx.IsUnresolvedNamespaceMember(componentName)
	}
	return s.SemanticSchema.IsAllowedNestedBlock(componentName, parentScope, blockType)
}

func (s moduleSchema) ReferenceAttrInfo(componentName, exportName string) (types.AttrInfo, bool) {
	if c, ok := s.ctx.Lookup(componentName); ok {
		info, found := c.Exports[exportName]
		return info, found
	}
	if s.ctx.IsUnresolvedNamespaceMember(componentName) {
		return types.AttrInfo{TypeName: "`any`"}, true
	}
	if componentName == "argument" && exportName == "value" {
		return types.AttrInfo{Doc: "Value passed to the module argument.", TypeName: "`any`"}, true
	}
	return s.SemanticSchema.ReferenceAttrInfo(componentName, exportName)
}
