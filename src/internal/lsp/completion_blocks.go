package lsp

// completion_blocks.go provides completion item builders for top-level blocks,
// nested blocks, and attribute declarations.
//
// Responsibilities:
//   - Top-level component and configuration block suggestions (topLevelCompletions).
//   - Attribute and nested-block suggestions inside an already-open block (attrCompletions).
//   - Builtin function suggestion builders (detail + documentation).
//   - Insert-text / TextEdit generation that handles prefix replacement, label hints,
//     and extra-newline insertion when following a closing brace.

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// Regex patterns for detecting existing prefixes on the current line so the
// insert-text TextEdit can replace the typed partial name rather than appending.
var blockPrefixRegex = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_.-]*)(?:\s+"([^"]*)")?\s*$`)
var attrPrefixRegex = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_.-]*)\s*$`)

// ---------------------------------------------------------------------------
// Attribute / nested-block completions (inside a block body)
// ---------------------------------------------------------------------------

// attrCompletions returns completion items for attributes and nested blocks
// available at the current cursor position inside the given contextPath.
// It uses duplicate_resolution.go to suppress already-declared items.
func (h *Handler) attrCompletions(doc *document, contextPath []string, cursorLine, cursorChar int, typed string, lineBeforeCursor string, triggerSuggestCmd *protocol.Command) []protocol.CompletionItem {
	componentName, scopeKey := scopeForContext(contextPath)
	attrs := doc.schemaAt(cursorLine, cursorChar).ResolvedAttrsForScope(componentName, scopeKey)
	if attrs == nil {
		return nil
	}

	items := []protocol.CompletionItem{}
	meta, _ := parser.ComponentMetaByName(componentName)
	type completionCandidate struct {
		name  string
		info  types.AttrInfo
		block bool
	}
	candidates := make([]completionCandidate, 0, len(attrs))
	for name, info := range attrs {
		if typed != "" && !strings.HasPrefix(name, typed) {
			continue
		}
		if info.IsBlock {
			if !shouldOfferNestedBlockDeclaration(doc, contextPath, cursorLine, cursorChar, name) {
				continue
			}
		} else {
			if !shouldOfferAttributeDeclaration(doc, contextPath, cursorLine, cursorChar, name) {
				continue
			}
		}
		candidates = append(candidates, completionCandidate{name: name, info: info, block: info.IsBlock})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].block != candidates[j].block {
			return !candidates[i].block
		}
		return candidates[i].name < candidates[j].name
	})

	appendItem := func(name string, info types.AttrInfo) {
		label := name
		detail := completionMeta(name, info)
		format := protocol.InsertTextFormatSnippet
		var insertText string

		kind := completionKindForAttribute()
		if info.IsBlock {
			kind = completionKindForNestedBlock()
		}
		insertText, textEdit, filterText := buildInsertTextAndEdit(lineBeforeCursor, cursorLine, cursorChar, name, info.IsBlock, !info.AllowsLabel, "", "", doc.text)
		item := protocol.CompletionItem{
			Label:            label,
			Kind:             &kind,
			Detail:           &detail,
			InsertText:       &insertText,
			InsertTextFormat: &format,
			FilterText:       &filterText,
		}
		if textEdit != nil {
			item.TextEdit = textEdit
		}

		item.Command = triggerSuggestCmd

		docURL := info.DocURL
		if docURL == "" {
			docURL = meta.DocURL
		}
		if documentation := completionDocumentation(info.Doc, docURL); documentation != nil {
			item.Documentation = documentation
		}
		items = append(items, item)
	}

	for _, candidate := range candidates {
		appendItem(candidate.name, candidate.info)
	}
	return items
}

// ---------------------------------------------------------------------------
// Documentation helpers
// ---------------------------------------------------------------------------

// completionDocumentation returns a MarkupContent documentation value for a
// completion item given raw doc text and an optional URL.
func completionDocumentation(docText, docURL string) any {
	docText = cleanHoverDoc(docText)
	if docText == "" && docURL == "" {
		return nil
	}
	if docURL == "" {
		return docText
	}
	if docText == "" {
		docText = "No documentation available."
	}
	kind := protocol.MarkupKindMarkdown
	return protocol.MarkupContent{
		Kind:  kind,
		Value: docText + "\n\n[Grafana Alloy Documentation](" + docURL + ")",
	}
}

// completionMeta formats the detail string shown next to a completion item.
func completionMeta(name string, info types.AttrInfo) string {
	typeName := info.TypeName
	typeName = strings.Trim(strings.TrimSpace(typeName), "`")
	if typeName == "" {
		typeName = "unknown"
	}

	required := "optional"
	if info.Required {
		required = "required"
	}

	if info.IsBlock {
		if info.Repeatable {
			return "Block | " + required + ", repeatable"
		}
		return "Block | " + required
	}

	if info.Required {
		return "Argument | " + typeName + " | required"
	}
	if defaultVal := strings.Trim(strings.TrimSpace(info.DefaultVal), "`"); defaultVal != "" {
		defaultVal = strings.ReplaceAll(defaultVal, "`", "")
		return "Argument | " + typeName + " | optional, default=" + defaultVal
	}
	return "Argument | " + typeName + " | optional"
}

// ---------------------------------------------------------------------------
// Top-level completions
// ---------------------------------------------------------------------------

// topLevelCompletions returns suggestions for top-level components and
// configuration blocks. It skips singletons that are already declared in the
// current parser tree (via shouldOfferTopLevelDeclaration).
func topLevelCompletions(doc *document, typed string, lineBeforeCursor string, line, char int, triggerSuggestCmd *protocol.Command) []protocol.CompletionItem {
	items := []protocol.CompletionItem{}
	seen := map[string]bool{}

	prefixToMatch := typed
	if fields := strings.Fields(typed); len(fields) > 0 {
		prefixToMatch = fields[0]
	}

	appendItem := func(name string, meta parser.TopLevelBlockCatalogInfo) {
		info := meta.Meta
		blockKind := meta.Kind
		singleton := meta.Singleton
		if seen[name] || (prefixToMatch != "" && !strings.HasPrefix(name, prefixToMatch)) {
			return
		}
		if !shouldOfferTopLevelDeclaration(doc, name, blockKind, singleton) {
			return
		}
		seen[name] = true
		label := name
		detailType := "Component"
		if blockKind == topLevelBlockConfigBlock {
			detailType = "Configuration Block"
		}
		detailName := parser.TopLevelBlockDisplay(name, meta)
		detail := detailType + " | " + detailName
		kind := completionKindForTopLevelBlock(blockKind)
		format := protocol.InsertTextFormatSnippet
		insertText, textEdit, filterText := buildInsertTextAndEdit(lineBeforeCursor, line, char, name, true, singleton, info.LabelHint, info.Snippet, doc.text)
		item := protocol.CompletionItem{
			Label:            label,
			Kind:             &kind,
			Detail:           &detail,
			InsertText:       &insertText,
			InsertTextFormat: &format,
			FilterText:       &filterText,
		}
		if textEdit != nil {
			item.TextEdit = textEdit
		}
		item.Command = triggerSuggestCmd
		if documentation := completionDocumentation(info.Doc, info.DocURL); documentation != nil {
			item.Documentation = documentation
		}
		items = append(items, item)
	}

	for _, name := range parser.SortedTopLevelBlockTypes() {
		meta, ok := parser.TopLevelBlockMetaByName(name)
		if !ok {
			continue
		}
		appendItem(name, meta)
	}

	modules := doc.modulesAt(line, char)
	for _, name := range modules.Names() {
		comp, ok := modules.Lookup(name)
		if !ok {
			continue
		}
		appendItem(name, parser.TopLevelBlockCatalogInfo{
			Kind: parser.TopLevelBlockComponent,
			Meta: types.ComponentInfo{
				Detail:    customComponentSummary(comp),
				Doc:       customComponentDoc(comp),
				LabelHint: "label",
			},
		})
	}

	return items
}

// ---------------------------------------------------------------------------
// Builtin function completion builders
// ---------------------------------------------------------------------------

// functionCompletionDetail returns the short one-line detail string for a
// builtin function completion item (e.g. "Fn [string] (a: string, b: int)").
func functionCompletionDetail(fn types.BuiltinFunction) string {
	returns := fn.ReturnType
	if returns == "" {
		returns = "any"
	}

	params := make([]string, 0, len(fn.Params))
	for index, p := range fn.Params {
		params = append(params, functionParamInlineName(p, index))
	}

	return "Fn [" + returns + "] (" + strings.Join(params, ", ") + ")"
}

// functionCompletionDocumentation returns the rich MarkupContent documentation
// shown in the hover widget for a builtin function completion item.
func functionCompletionDocumentation(fn types.BuiltinFunction) any {
	var b strings.Builder

	b.WriteString(functionHoverHeader(fn))

	if len(fn.Params) > 0 {
		b.WriteString("**Parameters :**\n")
		for index, p := range fn.Params {
			name := functionParamDisplayName(p, index)
			typeName := strings.TrimSpace(p.TypeName)
			if typeName == "" {
				typeName = "any"
			}
			b.WriteString("- `")
			b.WriteString(name)
			b.WriteString("`: `")
			b.WriteString(typeName)
			b.WriteString("`")
			if p.Optional {
				b.WriteString(" (optional)")
			}
			b.WriteString("\n")
		}
	}

	docText := cleanHoverDoc(fn.Doc)
	if docText == "" {
		docText = cleanHoverDoc(fn.Detail)
	}
	if docText == "" {
		docText = "No documentation available."
	}
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	b.WriteString(docText)

	if fn.DocURL != "" {
		b.WriteString("\n\n[Grafana Alloy Documentation](")
		b.WriteString(fn.DocURL)
		b.WriteString(")")
	}

	kind := protocol.MarkupKindMarkdown
	return protocol.MarkupContent{Kind: kind, Value: b.String()}
}

// ---------------------------------------------------------------------------
// Insert-text / TextEdit construction
// ---------------------------------------------------------------------------

// buildInsertTextAndEdit returns the insert text, an optional replacing TextEdit,
// and a filterText for a block or attribute completion item. When an existing
// partial prefix is detected on lineBeforeCursor the TextEdit replaces it so the
// editor does not double-insert the typed characters.
func buildInsertTextAndEdit(lineBeforeCursor string, cursorLine, cursorChar int, name string, isBlock bool, singleton bool, labelHint, snippet string, textContext string) (string, *protocol.TextEdit, string) {
	if snippet != "" {
		return snippet, nil, name
	}
	var insertText string
	var textEdit *protocol.TextEdit
	editStartByte := -1

	// Check if the previous non-empty line was a block closure '}'
	lines := strings.Split(textContext, "\n")
	needsExtraNewline := false
	for i := cursorLine - 1; i >= 0; i-- {
		l := strings.TrimSpace(parser.StripInlineComment(lines[i]))
		if l == "" {
			continue
		}
		if strings.HasSuffix(l, "}") {
			// Only add newline if there isn't already a blank line between
			// the block closure and the current line.
			if i == cursorLine-1 {
				needsExtraNewline = true
			}
		}
		break
	}

	if isBlock {
		loc := blockPrefixRegex.FindStringIndex(lineBeforeCursor)
		matches := blockPrefixRegex.FindStringSubmatch(lineBeforeCursor)
		if loc != nil && strings.HasPrefix(name, matches[1]) {
			startChar := uint32(loc[0])
			if c, ok := lspCharacterForLineByteOffset(textContext, cursorLine, loc[0]); ok {
				startChar = c
			}
			existingLabel := matches[2]
			if singleton {
				insertText = name + " {\n\t$0\n}"
			} else if existingLabel != "" {
				insertText = name + " \"" + existingLabel + "\" {\n\t$0\n}"
			} else {
				hint := strings.TrimSpace(labelHint)
				if hint == "" {
					hint = "label"
				}
				insertText = name + " \"${1:" + hint + "}\" {\n\t$2\n}"
			}
			textEdit = &protocol.TextEdit{
				Range: protocol.Range{
					Start: protocol.Position{Line: uint32(cursorLine), Character: startChar},
					End:   protocol.Position{Line: uint32(cursorLine), Character: uint32(cursorChar)},
				},
				NewText: insertText,
			}
			editStartByte = loc[0]
		} else {
			if singleton {
				insertText = name + " {\n\t$0\n}"
			} else {
				hint := strings.TrimSpace(labelHint)
				if hint == "" {
					hint = "label"
				}
				insertText = name + " \"${1:" + hint + "}\" {\n\t$2\n}"
			}
		}
	} else {
		loc := attrPrefixRegex.FindStringIndex(lineBeforeCursor)
		matches := attrPrefixRegex.FindStringSubmatch(lineBeforeCursor)
		insertText = name + " = $0"
		if loc != nil && strings.HasPrefix(name, matches[1]) {
			startChar := uint32(loc[0])
			if c, ok := lspCharacterForLineByteOffset(textContext, cursorLine, loc[0]); ok {
				startChar = c
			}
			textEdit = &protocol.TextEdit{
				Range: protocol.Range{
					Start: protocol.Position{Line: uint32(cursorLine), Character: startChar},
					End:   protocol.Position{Line: uint32(cursorLine), Character: uint32(cursorChar)},
				},
				NewText: insertText,
			}
			editStartByte = loc[0]
		}
	}

	if needsExtraNewline {
		insertText = "\n" + insertText
		if textEdit != nil {
			textEdit.NewText = "\n" + textEdit.NewText
		}
	}

	filterText := name
	if editStartByte >= 0 && editStartByte <= len(lineBeforeCursor) {
		filterText = lineBeforeCursor[editStartByte:]
	}
	return insertText, textEdit, filterText
}

// formatCompletionSortIndex formats a numeric index as a zero-padded 3-digit
// string for use in SortText fields, giving predictable alphabetical ordering
// of indexed items.
func formatCompletionSortIndex(index int) string {
	if index < 0 {
		index = 0
	}
	value := strconv.Itoa(index)
	for len(value) < 3 {
		value = "0" + value
	}
	return value
}
