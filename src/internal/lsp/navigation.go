package lsp

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

var refPattern = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_.-]*\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)`)

func (h *Handler) hover(_ *glsp.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
	doc, ok := h.store.get(string(params.TextDocument.URI))
	if !ok {
		return nil, nil
	}

	line := int(params.Position.Line)
	char := int(params.Position.Character)
	word := wordAt(doc.text, line, char)
	if word == "" {
		return nil, nil
	}

	if comp, ok := doc.modulesAt(line, char).Lookup(word); ok {
		return &protocol.Hover{
			Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: buildCustomComponentHover(comp)},
		}, nil
	}

	// Check if word matches a known top-level block.
	if meta, ok := parser.TopLevelBlockMetaByName(word); ok {
		info := meta.Meta
		kindLabel := "Component"
		if meta.Kind == parser.TopLevelBlockConfigBlock {
			kindLabel = "Configuration Block"
		}
		displayName := parser.TopLevelBlockDisplay(word, meta)
		kind := protocol.MarkupKindMarkdown
		return &protocol.Hover{
			Contents: protocol.MarkupContent{Kind: kind, Value: buildComponentHover(kindLabel, displayName, info)},
		}, nil
	}

	if fn, ok := parser.BuiltinFunctionByName(word); ok {
		kind := protocol.MarkupKindMarkdown
		return &protocol.Hover{
			Contents: protocol.MarkupContent{Kind: kind, Value: buildFunctionHover(fn)},
		}, nil
	}

	if c, ok := parser.BuiltinConstantByName(word); ok {
		kind := protocol.MarkupKindMarkdown
		return &protocol.Hover{
			Contents: protocol.MarkupContent{Kind: kind, Value: buildConstantHover(c)},
		}, nil
	}

	if target, ok := resolveReferenceTarget(doc, word); ok {
		kind := protocol.MarkupKindMarkdown
		return &protocol.Hover{
			Contents: protocol.MarkupContent{Kind: kind, Value: buildReferenceHover(target)},
		}, nil
	}

	contextPath := contextPathInParserFile(doc.file, line, char)
	if len(contextPath) == 0 {
		contextPath = inferBlockContextFromEmptyBlock(doc.text, line, char)
	}
	if len(contextPath) > 0 {
		componentName, scopeKey := scopeForContext(contextPath)
		if info, ok := hoverAttrInfo(doc.schemaAt(line, char), componentName, scopeKey, word); ok {
			meta, _ := parser.ComponentMetaByName(componentName)
			docURL := info.DocURL
			if docURL == "" {
				docURL = meta.DocURL
			}
			kind := protocol.MarkupKindMarkdown
			return &protocol.Hover{
				Contents: protocol.MarkupContent{
					Kind:  kind,
					Value: buildAttrHover(word, componentName, info, docURL),
				},
			}, nil
		}
	}

	// Check if it matches any open document's block name (local symbol)
	if doc.file == nil {
		return nil, nil
	}
	flatBlocks := parser.FlatBlocks(doc.file.Blocks)
	for _, b := range flatBlocks {
		label := strings.TrimSpace(b.Label)
		qualified := b.Name
		if label != "" {
			qualified += "." + label
		}
		if label == word || qualified == word || b.Name == word {
			value := "**" + parserBlockDisplayName(b) + "**\n\nLocal Alloy block — line " + strconv.Itoa(b.NameRange.Start.Line+1)
			kind := protocol.MarkupKindMarkdown
			return &protocol.Hover{
				Contents: protocol.MarkupContent{Kind: kind, Value: value},
			}, nil
		}
	}

	return nil, nil
}

func buildConstantHover(c types.BuiltinConstant) string {
	var b strings.Builder
	b.WriteString(hoverTitle("Constant", c.Name))

	docText := cleanHoverDoc(c.Doc)
	if docText == "" {
		docText = cleanHoverDoc(c.Detail)
	}
	if docText != "" {
		b.WriteString(docText)
	}

	if strings.TrimSpace(c.TypeName) != "" {
		b.WriteString("\n\n**Type:** `")
		b.WriteString(c.TypeName)
		b.WriteString("`")
	}

	if strings.TrimSpace(c.DocURL) != "" {
		b.WriteString("\n\n[Grafana Alloy Documentation](")
		b.WriteString(c.DocURL)
		b.WriteString(")")
	}
	return b.String()
}

func (h *Handler) definition(_ *glsp.Context, params *protocol.DefinitionParams) (any, error) {
	doc, ok := h.store.get(string(params.TextDocument.URI))
	if !ok {
		return nil, nil
	}

	line := int(params.Position.Line)
	char := int(params.Position.Character)
	word := wordAt(doc.text, line, char)
	if word == "" {
		return nil, nil
	}

	// word could be "loki.write.logs.receiver" — strip .receiver and last segment
	parts := strings.Split(word, ".")
	if doc.file == nil {
		return nil, nil
	}
	flatBlocks := parser.FlatBlocks(doc.file.Blocks)

	// Try longest match first
	for l := len(parts); l > 0; l-- {
		candidate := strings.Join(parts[:l], ".")
		if comp, ok := doc.modulesAt(line, char).Lookup(candidate); ok {
			return customDeclareLocation(comp), nil
		}
		for _, b := range flatBlocks {
			qualified := b.Name
			if strings.TrimSpace(b.Label) != "" {
				qualified += "." + b.Label
			}
			if qualified == candidate || b.Name == candidate || b.Label == candidate {
				return protocol.Location{
					URI:   protocol.DocumentUri(doc.uri),
					Range: lspRange(doc.text, b.NameRange),
				}, nil
			}
		}
	}

	return nil, nil
}

func (h *Handler) references(_ *glsp.Context, params *protocol.ReferenceParams) ([]protocol.Location, error) {
	doc, ok := h.store.get(string(params.TextDocument.URI))
	if !ok {
		return nil, nil
	}

	line := int(params.Position.Line)
	char := int(params.Position.Character)
	word := wordAt(doc.text, line, char)
	if word == "" {
		return nil, nil
	}
	if doc.file == nil {
		return nil, nil
	}

	var locs []protocol.Location

	if parser.IsResolvableReference(word) {
		locs = append(locs, referenceUsageLocations(doc, func(ref string) bool {
			return ref == word
		})...)
		if params.Context.IncludeDeclaration {
			if decl, ok := referenceDeclarationLocation(doc, word); ok {
				locs = append(locs, decl)
			}
		}
		return dedupeLocations(locs), nil
	}

	if block, ok := blockDeclarationAtPosition(doc.file.Blocks, doc.text, line, char); ok {
		label := strings.TrimSpace(block.Label)
		if label != "" {
			prefix := block.Name + "." + label + "."
			locs = append(locs, referenceUsageLocations(doc, func(ref string) bool {
				return strings.HasPrefix(ref, prefix)
			})...)
			if params.Context.IncludeDeclaration {
				locs = append(locs, protocol.Location{
					URI:   protocol.DocumentUri(doc.uri),
					Range: lspRange(doc.text, block.NameRange),
				})
			}
			return dedupeLocations(locs), nil
		}
	}

	return nil, nil
}

type referenceOccurrence struct {
	ref      string
	refRange parser.Range
}

func referenceUsageLocations(doc *document, match func(ref string) bool) []protocol.Location {
	if doc == nil {
		return nil
	}
	occurrences := scanReferenceOccurrences(doc.text)
	locs := make([]protocol.Location, 0, len(occurrences))
	for _, occ := range occurrences {
		if !match(occ.ref) {
			continue
		}
		locs = append(locs, protocol.Location{
			URI:   protocol.DocumentUri(doc.uri),
			Range: lspRange(doc.text, occ.refRange),
		})
	}
	return locs
}

// scanReferenceOccurrences lists the references of a text in order, without those in strings and comments.
func scanReferenceOccurrences(text string) []referenceOccurrence {
	code := parser.BlankStringsAndComments(text, true)
	out := make([]referenceOccurrence, 0, 32)
	line, lineStart := 0, 0
	for _, match := range refPattern.FindAllStringIndex(code, -1) {
		start, end := match[0], match[1]
		for next := strings.IndexByte(code[lineStart:start], '\n'); next >= 0; next = strings.IndexByte(code[lineStart:start], '\n') {
			line++
			lineStart += next + 1
		}
		out = append(out, referenceOccurrence{
			ref: text[start:end],
			refRange: parser.Range{
				Start: parser.Position{Line: line, Character: start - lineStart},
				End:   parser.Position{Line: line, Character: end - lineStart},
			},
		})
	}
	return out
}

func blockDeclarationAtPosition(blocks []parser.Block, source string, line, char int) (parser.Block, bool) {
	for _, block := range blocks {
		if rangeContainsPosition(block.NameRange, line, char) {
			return block, true
		}
		if block.Label != "" {
			if r, ok := parser.LabelRangeFromHeader(block, source); ok && rangeContainsPosition(r, line, char) {
				return block, true
			}
		}
		if child, ok := blockDeclarationAtPosition(block.Children, source, line, char); ok {
			return child, true
		}
	}
	return parser.Block{}, false
}

func referenceDeclarationLocation(doc *document, ref string) (protocol.Location, bool) {
	if doc == nil || doc.file == nil {
		return protocol.Location{}, false
	}
	parts := strings.Split(ref, ".")
	if len(parts) < 3 {
		return protocol.Location{}, false
	}
	label := parts[len(parts)-2]
	component := strings.Join(parts[:len(parts)-2], ".")
	for _, block := range parser.FlatBlocks(doc.file.Blocks) {
		if block.Name == component && block.Label == label {
			return protocol.Location{
				URI:   protocol.DocumentUri(doc.uri),
				Range: lspRange(doc.text, block.NameRange),
			}, true
		}
	}
	return protocol.Location{}, false
}

func dedupeLocations(in []protocol.Location) []protocol.Location {
	if len(in) == 0 {
		return nil
	}
	seen := map[protocol.Location]bool{}
	out := make([]protocol.Location, 0, len(in))
	for _, loc := range in {
		if seen[loc] {
			continue
		}
		seen[loc] = true
		out = append(out, loc)
	}
	return out
}

var unresolvedRefLinkPattern = regexp.MustCompile(`\[([^\]]+)\]\[\]`)
var shortcodePattern = regexp.MustCompile(`\{\{<[^>]+>\}\}`)

func cleanHoverDoc(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	text = shortcodePattern.ReplaceAllString(text, "")
	text = unresolvedRefLinkPattern.ReplaceAllString(text, "$1")
	text = strings.TrimSpace(text)
	for strings.Contains(text, "\n\n\n") {
		text = strings.ReplaceAll(text, "\n\n\n", "\n\n")
	}
	return text
}

func buildComponentHover(kindLabel, name string, info types.ComponentInfo) string {
	var b strings.Builder
	b.WriteString(hoverTitle(kindLabel, name))

	docText := cleanHoverDoc(info.Doc)
	if docText == "" {
		docText = "No documentation available."
	}
	b.WriteString(docText)

	if info.DocURL != "" {
		b.WriteString("\n\n[Grafana Alloy Documentation](")
		b.WriteString(info.DocURL)
		b.WriteString(")")
	}

	return b.String()
}

func buildAttrHover(name, componentName string, info types.AttrInfo, componentDocURL string) string {
	var b strings.Builder
	entryKind := "Argument"
	titleName := name
	if info.IsBlock {
		entryKind = "Block"
		if componentName != "" {
			titleName = componentName + " / " + name
		}
	}
	b.WriteString(hoverTitle(entryKind, titleName))

	docText := cleanHoverDoc(info.Doc)
	if docText == "" {
		docText = "No documentation available."
	}
	b.WriteString(docText)
	b.WriteString("\n\n**Properties**\n")

	if componentName != "" {
		componentType := "Component"
		if meta, ok := parser.TopLevelBlockMetaByName(componentName); ok && meta.Kind == parser.TopLevelBlockConfigBlock {
			componentType = "Configuration Block"
		}
		b.WriteString("- ")
		b.WriteString(componentType)
		b.WriteString(": `")
		b.WriteString(componentName)
		b.WriteString("`\n")
	}

	if info.TypeName != "" {
		b.WriteString("- Type: `")
		b.WriteString(info.TypeName)
		b.WriteString("`\n")
	}

	b.WriteString("- Required: `")
	if info.Required {
		b.WriteString("yes")
	} else {
		b.WriteString("no")
	}
	b.WriteString("`\n")

	if info.IsBlock {
		b.WriteString("- Repeatable: `")
		if info.Repeatable {
			b.WriteString("yes")
		} else {
			b.WriteString("no")
		}
		b.WriteString("`\n")
	}

	if info.DefaultVal != "" {
		b.WriteString("- Default: `")
		b.WriteString(info.DefaultVal)
		b.WriteString("`\n")
	}

	if len(info.EnumValues) > 0 {
		b.WriteString("- Allowed values: `")
		b.WriteString(strings.Join(info.EnumValues, "`, `"))
		b.WriteString("`\n")
	}

	if componentDocURL != "" {
		b.WriteString("\n[Grafana Alloy Documentation](")
		b.WriteString(componentDocURL)
		b.WriteString(")")
	}

	return b.String()
}

func buildReferenceHover(target referenceTarget) string {
	var b strings.Builder
	b.WriteString(hoverTitle("Reference", target.ref))

	docText := cleanHoverDoc(target.doc)
	if docText == "" {
		docText = "Reference to an exported Alloy field."
	}
	b.WriteString(docText)
	b.WriteString("\n\n**Reference**\n")
	b.WriteString("- Parent component: `")
	b.WriteString(target.componentType)
	b.WriteString("`\n")
	b.WriteString("- Attribute type: `")
	b.WriteString(target.attributeType)
	b.WriteString("`\n")
	b.WriteString("- Declared at: `line ")
	b.WriteString(strconv.Itoa(target.block.NameRange.Start.Line + 1))
	b.WriteString(", column ")
	b.WriteString(strconv.Itoa(target.block.NameRange.Start.Character + 1))
	b.WriteString("`\n")
	b.WriteString("- Object: `")
	b.WriteString(referenceTargetDisplayName(target.block))
	b.WriteString("`\n")

	if target.docURL != "" {
		b.WriteString("\n[Grafana Alloy Documentation](")
		b.WriteString(target.docURL)
		b.WriteString(")")
	}

	return b.String()
}

func referenceTargetDisplayName(block parser.Block) string {
	if strings.TrimSpace(block.Label) == "" {
		return block.Name
	}
	return block.Name + " \"" + block.Label + "\""
}

func buildFunctionHover(fn types.BuiltinFunction) string {
	var b strings.Builder
	b.WriteString(functionHoverHeader(fn))

	docText := cleanHoverDoc(fn.Doc)
	if docText == "" {
		docText = cleanHoverDoc(fn.Detail)
	}
	if docText != "" {
		b.WriteString("\n\n")
		b.WriteString(docText)
	}

	if len(fn.Params) > 0 {
		b.WriteString("\n\n**Parameters:**\n")
		for index, p := range fn.Params {
			name := functionParamDisplayName(p, index)
			pType := p.TypeName
			if pType == "" {
				pType = "any"
			}
			b.WriteString("- ")
			b.WriteString(hoverArgumentTag(name))
			b.WriteString(": ")
			b.WriteString(hoverTypeTag(pType))
			if p.Optional {
				b.WriteString(" (optional)")
			}
			b.WriteString("\n")
		}
	}

	if fn.DocURL != "" {
		b.WriteString("\n\n[Grafana Alloy Documentation](")
		b.WriteString(fn.DocURL)
		b.WriteString(")")
	}

	return b.String()
}

func hoverTitle(kind, name string) string {
	// Format: [Kind] Name (one line, using standard alloy language tagged block)
	return "```alloy\n[" + kind + "] " + name + "\n```\n\n"
}

func hoverArgumentTag(name string) string {
	return "`" + name + "`"
}

func hoverTypeTag(typeName string) string {
	return "`" + typeName + "`"
}

func functionHoverHeader(fn types.BuiltinFunction) string {
	returns := fn.ReturnType
	if strings.TrimSpace(returns) == "" {
		returns = "any"
	}

	params := make([]string, 0, len(fn.Params))
	for index, p := range fn.Params {
		params = append(params, functionParamInlineName(p, index))
	}

	return "```alloy\n[Function] " + fn.Name +
		"(" + strings.Join(params, ", ") + ") -> " + returns + "\n```\n\n"
}

func functionParamInlineName(p types.BuiltinFunctionParam, index int) string {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = "arg" + strconv.Itoa(index+1)
	}
	if p.Variadic {
		name += "..."
	}
	if p.Optional {
		name += "?"
	}
	return name
}

func functionParamDisplayName(p types.BuiltinFunctionParam, index int) string {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = "arg" + strconv.Itoa(index+1)
	}
	if p.Variadic {
		name += "..."
	}
	return name
}

func hoverAttrInfo(schema parser.SemanticSchema, componentName, scopeKey, word string) (types.AttrInfo, bool) {
	if attrs := schema.ResolvedAttrsForScope(componentName, scopeKey); attrs != nil {
		if info, ok := attrs[word]; ok {
			return info, true
		}
	}

	// Walk parent scopes for block names that may be declared on parent level.
	if scopeKey != "" {
		parts := strings.Split(scopeKey, "/")
		for i := len(parts) - 1; i >= 0; i-- {
			candidateScope := strings.Join(parts[:i], "/")
			if attrs := schema.ResolvedAttrsForScope(componentName, candidateScope); attrs != nil {
				if info, ok := attrs[word]; ok {
					return info, true
				}
			}
		}
	}

	return types.AttrInfo{}, false
}
