// Package lsp provides the Language Server Protocol handler for Grafana Alloy.
// This file contains helpers for building value-level completion items:
// boolean and enum literals, map/list literals, map-entry snippets, and the
// top-level valueCompletions dispatcher that orchestrates all of them.
package lsp

import (
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

var builtinConstants = parser.BuiltinConstantList()

// ---------------------------------------------------------------------------
// Map entry snippet helpers
// ---------------------------------------------------------------------------

// mapEntrySnippet returns a snippet string for a generic map entry where both
// key and value are tab stops.
func mapEntrySnippet(defaultVal string) string {
	var valueSnippet string
	if strings.HasPrefix(defaultVal, "\"") && strings.HasSuffix(defaultVal, "\"") && len(defaultVal) >= 2 {
		innerVal := defaultVal[1 : len(defaultVal)-1]
		if innerVal == "" {
			valueSnippet = "\"${2}\""
		} else {
			valueSnippet = "\"${2:" + innerVal + "}\""
		}
	} else {
		if defaultVal == "" {
			valueSnippet = "${2}"
		} else {
			valueSnippet = "${2:" + defaultVal + "}"
		}
	}
	return "\"${1:key}\" = " + valueSnippet
}

// mapEntrySnippetWithFixedKey returns a snippet string for a map entry whose
// key is fixed (known in advance) and whose value is a tab stop.
func mapEntrySnippetWithFixedKey(key, defaultVal string) string {
	var valueSnippet string
	if strings.HasPrefix(defaultVal, "\"") && strings.HasSuffix(defaultVal, "\"") && len(defaultVal) >= 2 {
		innerVal := defaultVal[1 : len(defaultVal)-1]
		if innerVal == "" {
			valueSnippet = "\"${1}\""
		} else {
			valueSnippet = "\"${1:" + innerVal + "}\""
		}
	} else {
		if defaultVal == "" {
			valueSnippet = "${1}"
		} else {
			valueSnippet = "${1:" + defaultVal + "}"
		}
	}
	return "\"" + key + "\" = " + valueSnippet
}

// ---------------------------------------------------------------------------
// Custom map key completions
// ---------------------------------------------------------------------------

// customMapKeyCompletions returns completion items for known fixed map keys
// (declared via parser.MapArgumentKeyInfos) that have not yet been inserted.
func customMapKeyCompletions(componentName, attrName, word string, multiline bool, existingKeys map[string]bool) []protocol.CompletionItem {
	infos := parser.MapArgumentKeyInfos(componentName, attrName)
	if len(infos) == 0 {
		return nil
	}

	typed := strings.TrimSpace(strings.Trim(word, "\"`"))
	kind := completionKindForLiteral()
	format := protocol.InsertTextFormatSnippet

	items := make([]protocol.CompletionItem, 0, len(infos))
	for idx, info := range infos {
		key := strings.TrimSpace(info.Key)
		if key == "" {
			continue
		}
		if len(existingKeys) > 0 && existingKeys[key] {
			continue
		}
		if typed != "" && !strings.HasPrefix(key, typed) {
			continue
		}

		detail := "Map key"
		if info.Required {
			detail = "Map key (required)"
		}

		defaultValue := info.DefaultValue
		if strings.TrimSpace(defaultValue) == "" {
			defaultValue = "\"\""
		}
		snippet := mapEntrySnippetWithFixedKey(key, defaultValue)
		if multiline {
			snippet += ","
		}

		sortText := "00_custom_" + formatCompletionSortIndex(idx)
		item := protocol.CompletionItem{
			Label:            key,
			Kind:             &kind,
			Detail:           &detail,
			SortText:         &sortText,
			InsertText:       &snippet,
			InsertTextFormat: &format,
		}
		if strings.TrimSpace(info.Description) != "" {
			doc := protocol.MarkupContent{
				Kind:  protocol.MarkupKindMarkdown,
				Value: info.Description,
			}
			item.Documentation = doc
		}
		items = append(items, item)
	}

	if len(items) == 0 {
		return nil
	}
	return items
}

// ---------------------------------------------------------------------------
// Map body parsing helpers
// ---------------------------------------------------------------------------

// mapKeysInCurrentOpenMap returns the set of keys already present in the
// innermost open map literal that surrounds the cursor.
func mapKeysInCurrentOpenMap(valuePrefix, valueSuffix string) map[string]bool {
	start, ok := innermostOpenMapStart(valuePrefix)
	if !ok || start+1 > len(valuePrefix) {
		return nil
	}
	body := valuePrefix[start+1:] + valueSuffix
	body = mapBodyUntilMatchingClose(body)
	return parseMapKeysFromBody(body)
}

// compositeContextFromPrefix reports whether the cursor is currently inside an
// open list literal, an open map literal, or neither.
func compositeContextFromPrefix(valuePrefix string) (insideList, insideMap bool) {
	stack := make([]byte, 0, 8)
	scanOutsideStringsAndComments(valuePrefix, func(_ int, ch byte) bool {
		switch ch {
		case '{':
			stack = append(stack, 'm')
		case '}':
			if len(stack) > 0 && stack[len(stack)-1] == 'm' {
				stack = stack[:len(stack)-1]
			}
		case '[':
			stack = append(stack, 'l')
		case ']':
			if len(stack) > 0 && stack[len(stack)-1] == 'l' {
				stack = stack[:len(stack)-1]
			}
		}
		return true
	})

	if len(stack) == 0 {
		return false, false
	}

	if stack[len(stack)-1] == 'm' {
		insideMap = true
		for j := len(stack) - 2; j >= 0; j-- {
			if stack[j] == 'l' {
				insideList = true
				break
			}
		}
		return insideList, insideMap
	}

	if stack[len(stack)-1] == 'l' {
		insideList = true
	}

	return insideList, insideMap
}

// mapBodyUntilMatchingClose returns the prefix of body up to (but not
// including) the closing brace that balances the outermost open brace.
func mapBodyUntilMatchingClose(body string) string {
	depth := 0
	end := len(body)
	scanOutsideStringsAndComments(body, func(i int, ch byte) bool {
		switch ch {
		case '{':
			depth++
		case '}':
			if depth == 0 {
				end = i
				return false
			}
			depth--
		}
		return true
	})

	return body[:end]
}

// innermostOpenMapStart returns the byte index of the opening `{` of the
// innermost unclosed map literal in valuePrefix.
func innermostOpenMapStart(valuePrefix string) (int, bool) {
	stack := make([]int, 0, 8)

	scanOutsideStringsAndComments(valuePrefix, func(i int, ch byte) bool {
		switch ch {
		case '{':
			stack = append(stack, i)
		case '}':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
		return true
	})

	if len(stack) == 0 {
		return 0, false
	}
	return stack[len(stack)-1], true
}

// parseMapKeysFromBody returns the set of keys already present in a raw map
// body string.
func parseMapKeysFromBody(body string) map[string]bool {
	entries := splitMapBodyEntries(body)
	if len(entries) == 0 {
		return nil
	}

	keys := make(map[string]bool, len(entries))
	for _, entry := range entries {
		key := mapEntryKey(entry)
		if key == "" {
			continue
		}
		keys[key] = true
	}
	if len(keys) == 0 {
		return nil
	}
	return keys
}

// splitMapBodyEntries splits a raw map body string into individual entry
// strings, respecting nested braces, brackets, strings, and comments.
func splitMapBodyEntries(body string) []string {
	items := make([]string, 0, 8)
	start := 0
	depth := 0

	flush := func(from, to int) {
		if to < from {
			return
		}
		piece := strings.TrimSpace(body[from:to])
		if piece == "" {
			return
		}
		items = append(items, piece)
	}

	scanOutsideStringsAndComments(body, func(i int, ch byte) bool {
		switch ch {
		case '{', '[', '(':
			depth++
		case '}', ']', ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				flush(start, i)
				start = i + 1
			}
		}
		return true
	})

	flush(start, len(body))
	return items
}

// firstMeaningfulMapEntryLine returns the first non-empty, non-comment line
// of a map entry string.
func firstMeaningfulMapEntryLine(entry string) string {
	lines := strings.Split(entry, "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(parser.StripInlineComment(raw))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "/*") {
			continue
		}
		return line
	}
	return ""
}

// mapEntryKey extracts the key portion of a raw map entry string.
func mapEntryKey(entry string) string {
	entry = firstMeaningfulMapEntryLine(entry)
	if entry == "" {
		return ""
	}
	sep := findMapEntrySeparator(entry)
	if sep <= 0 {
		return ""
	}

	key := strings.TrimSpace(entry[:sep])
	if len(key) >= 2 {
		if (strings.HasPrefix(key, "\"") && strings.HasSuffix(key, "\"")) ||
			(strings.HasPrefix(key, "`") && strings.HasSuffix(key, "`")) {
			key = key[1 : len(key)-1]
		}
	}
	return strings.TrimSpace(key)
}

// findMapEntrySeparator returns the byte index of the `=` or `:` separator in
// a map entry string, or -1 if none is found.
func findMapEntrySeparator(entry string) int {
	depth := 0
	separator := -1
	scanOutsideStringsAndComments(entry, func(i int, ch byte) bool {
		switch ch {
		case '{', '[', '(':
			depth++
		case '}', ']', ')':
			if depth > 0 {
				depth--
			}
		case '=', ':':
			if depth == 0 {
				separator = i
				return false
			}
		}
		return true
	})

	return separator
}

// ---------------------------------------------------------------------------
// Literal completions (bool, enum, map, list)
// ---------------------------------------------------------------------------

// boolLiteralCompletions returns true/false completion items filtered by
// word prefix.
func boolLiteralCompletions(word string) []protocol.CompletionItem {
	literals := []string{"true", "false"}
	items := make([]protocol.CompletionItem, 0, len(literals))
	for _, literal := range literals {
		if word != "" && !strings.HasPrefix(literal, word) {
			continue
		}
		kind := completionKindForLiteral()
		detail := "Boolean literal"
		sortText := "00_" + literal
		items = append(items, protocol.CompletionItem{
			Label:      literal,
			Kind:       &kind,
			Detail:     &detail,
			SortText:   &sortText,
			InsertText: &literal,
		})
	}
	return items
}

// enumCompletions returns completion items for every declared enum value of
// the attribute identified by attrName within the given component/scope, with
// quote-context awareness.
func enumCompletions(componentName, scopeKey, attrName, word, valuePrefix, lineAfterCursor string) []protocol.CompletionItem {
	if attrName == "" {
		return nil
	}
	attrs := parser.ResolvedAttrsForScope(componentName, scopeKey)
	if attrs == nil {
		return nil
	}
	info, ok := attrs[attrName]
	if !ok || len(info.EnumValues) == 0 {
		return nil
	}

	// Detect if we're already inside quotes or the quote is immediately after the cursor.
	quotedAhead := strings.HasPrefix(strings.TrimLeft(lineAfterCursor, "\t "), "\"") || strings.HasPrefix(strings.TrimLeft(lineAfterCursor, "\t "), "'")
	inSingleQuote := quotedAhead || strings.Count(valuePrefix, "'")%2 == 1
	inDoubleQuote := quotedAhead || strings.Count(valuePrefix, "\"")%2 == 1

	items := []protocol.CompletionItem{}
	for idx, v := range info.EnumValues {
		if word != "" && !strings.HasPrefix(strings.Trim(v, "\""), strings.Trim(word, "\"")) {
			continue
		}
		label := v
		insertText := v
		if inDoubleQuote || inSingleQuote {
			insertText = strings.Trim(v, "\"'")
		}

		kind := completionKindForEnumMember()
		sortText := "01_" + formatCompletionSortIndex(idx)
		item := protocol.CompletionItem{
			Label:      label,
			Kind:       &kind,
			SortText:   &sortText,
			InsertText: &insertText,
		}
		items = append(items, item)
	}
	return items
}

// mapLiteralCompletion returns a completion item that inserts an inline map
// literal snippet "{ }".
func (h *Handler) mapLiteralCompletion(beforeCursor string, triggerSuggestCmd *protocol.Command) protocol.CompletionItem {
	label := "{}"
	detail := "Map literal"
	snippet := "{${1}}"
	if isMultilineComposite(beforeCursor) {
		snippet += ","
	}
	if strings.HasSuffix(beforeCursor, "=") {
		snippet = " " + snippet
	}
	kind := completionKindForLiteral()
	format := protocol.InsertTextFormatSnippet
	sortText := "00_"
	return protocol.CompletionItem{
		Label:            label,
		Kind:             &kind,
		Detail:           &detail,
		SortText:         &sortText,
		InsertText:       &snippet,
		InsertTextFormat: &format,
		Command:          triggerSuggestCmd,
	}
}

// mapMultilineLiteralCompletion returns a completion item that inserts a
// multiline map literal snippet.
func (h *Handler) mapMultilineLiteralCompletion(beforeCursor string, triggerSuggestCmd *protocol.Command) protocol.CompletionItem {
	label := "{} (multiline)"
	detail := "Map literal"
	snippet := "{\n\t${1}\n}"
	if isMultilineComposite(beforeCursor) {
		snippet += ","
	}
	if strings.HasSuffix(beforeCursor, "=") {
		snippet = " " + snippet
	}
	kind := completionKindForLiteral()
	format := protocol.InsertTextFormatSnippet
	sortText := "00_multi_"
	return protocol.CompletionItem{
		Label:            label,
		Kind:             &kind,
		Detail:           &detail,
		SortText:         &sortText,
		InsertText:       &snippet,
		InsertTextFormat: &format,
		Command:          triggerSuggestCmd,
	}
}

// isMultilineComposite returns true when the cursor is on a blank line inside
// a collection literal that opened on a previous line (indicating multiline
// context).
func isMultilineComposite(beforeCursor string) bool {
	if prefix := valueContextPrefix(beforeCursor); prefix != "" {
		beforeCursor = prefix
	}

	// If the current line is just whitespace after an open bracket/brace,
	// and there's a newline before that, it's likely a multiline collection.
	lastNL := strings.LastIndex(beforeCursor, "\n")
	if lastNL == -1 {
		return false
	}
	lineBefore := beforeCursor[lastNL+1:]
	if strings.TrimSpace(lineBefore) != "" {
		return false
	}

	// Scan backwards for the opening bracket/brace of the current collection
	bracketCount := 0
	braceCount := 0
	for i := lastNL - 1; i >= 0; i-- {
		c := beforeCursor[i]
		if c == ']' {
			bracketCount++
		} else if c == '[' {
			bracketCount--
			if bracketCount < 0 {
				// We found the opening bracket. Is it on a previous line?
				remainingBefore := beforeCursor[:i]
				return strings.Contains(remainingBefore, "\n") || strings.LastIndex(beforeCursor, "\n") > i
			}
		} else if c == '}' {
			braceCount++
		} else if c == '{' {
			braceCount--
			if braceCount < 0 {
				return true // Opening brace found on a previous line (since we checked lastNL)
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Value completion helpers
// ---------------------------------------------------------------------------

// addCommaToItems appends a trailing comma (and/or a leading space after `=`)
// to each completion item's insert text based on cursor context.
func addCommaToItems(items []protocol.CompletionItem, beforeCursor string) []protocol.CompletionItem {
	needsSpace := strings.HasSuffix(beforeCursor, "=")
	isMultiline := isMultilineComposite(beforeCursor)

	if !isMultiline && !needsSpace {
		return items
	}

	for i := range items {
		var text string
		if items[i].InsertText != nil {
			text = *items[i].InsertText
		} else {
			text = items[i].Label
		}

		if needsSpace {
			text = " " + text
		}
		if isMultiline {
			text = text + ","
		}
		items[i].InsertText = &text
	}
	return items
}

// referencePrefixBeforeCursor extracts the identifier fragment immediately
// before the cursor, used for dot-triggered reference completions.
func referencePrefixBeforeCursor(beforeCursor string) string {
	if strings.TrimSpace(beforeCursor) == "" {
		return ""
	}

	end := len(beforeCursor)
	start := end
	for start > 0 && isWordChar(beforeCursor[start-1]) {
		start--
	}

	if start >= end {
		return ""
	}
	return strings.TrimSpace(beforeCursor[start:end])
}

// fallbackAttrInfoByName searches all registered components for attributes
// named attrName and returns a merged AttrInfo if all matches share the same
// semantic signature.
func fallbackAttrInfoByName(attrName string) (types.AttrInfo, bool) {
	if strings.TrimSpace(attrName) == "" {
		return types.AttrInfo{}, false
	}

	matches := []types.AttrInfo{}
	for _, info := range parser.FindAttrInfosByName(attrName) {
		matches = append(matches, info)
	}
	if len(matches) == 0 {
		return types.AttrInfo{}, false
	}
	for _, info := range matches {
		if len(info.EnumValues) > 0 {
			return info, true
		}
	}
	for _, info := range matches {
		shape := parseTypeShape(info.TypeName)
		if shape.kind == "map" {
			return info, true
		}
	}
	for _, info := range matches {
		shape := parseTypeShape(info.TypeName)
		if shape.kind == "list" {
			return info, true
		}
	}
	for _, info := range matches {
		if info.RequiresRef {
			return info, true
		}
	}

	baseSig := attrInfoSignature(matches[0])
	merged := matches[0]
	for _, info := range matches[1:] {
		if attrInfoSignature(info) != baseSig {
			return types.AttrInfo{}, false
		}
		if merged.TypeName == "" && info.TypeName != "" {
			merged.TypeName = info.TypeName
		}
		if len(merged.EnumValues) == 0 && len(info.EnumValues) > 0 {
			merged.EnumValues = append([]string(nil), info.EnumValues...)
		}
		if merged.Doc == "" && info.Doc != "" {
			merged.Doc = info.Doc
		}
	}
	return merged, true
}

// attrInfoSignature returns a stable string that identifies the semantic
// shape of an AttrInfo (used for deduplication in fallbackAttrInfoByName).
func attrInfoSignature(info types.AttrInfo) string {
	typeSig := parser.NormalizeTypeName(info.TypeName)
	enumSig := "0"
	if len(info.EnumValues) > 0 {
		enumSig = "1"
	}
	refSig := "0"
	if info.RequiresRef {
		refSig = "1"
	}
	blockSig := "0"
	if info.IsBlock {
		blockSig = "1"
	}
	return typeSig + "|" + enumSig + "|" + refSig + "|" + blockSig
}

func mapValueAllowsReferenceSuggestions(typeName string) bool {
	normalized := parser.NormalizeTypeName(typeName)
	switch normalized {
	case "any", "string", "secret", "string|secret":
		return true
	default:
		return false
	}
}

func quotedValueReplacementRange(beforeCursor, lineAfterCursor string, cursorLine, cursorChar int) (protocol.Range, bool) {
	lineBeforeCursor := beforeCursor
	if nl := strings.LastIndex(beforeCursor, "\n"); nl >= 0 {
		lineBeforeCursor = beforeCursor[nl+1:]
	}

	trimmedAfter := strings.TrimLeft(lineAfterCursor, "\t ")
	if !strings.HasPrefix(trimmedAfter, "\"") {
		return protocol.Range{}, false
	}

	openingQuote := strings.LastIndex(lineBeforeCursor, "\"")
	if openingQuote < 0 {
		return protocol.Range{}, false
	}

	// We only apply this quote replacement in assignment RHS contexts.
	eq := strings.LastIndex(lineBeforeCursor[:openingQuote], "=")
	if eq < 0 {
		return protocol.Range{}, false
	}

	spacesBeforeClosing := len(lineAfterCursor) - len(trimmedAfter)
	endChar := cursorChar + spacesBeforeClosing + 1
	if endChar <= openingQuote {
		return protocol.Range{}, false
	}

	return protocol.Range{
		Start: protocol.Position{Line: uint32(cursorLine), Character: uint32(openingQuote)},
		End:   protocol.Position{Line: uint32(cursorLine), Character: uint32(endChar)},
	}, true
}

func quotedValueFilterToken(beforeCursor, lineAfterCursor string) (string, bool) {
	lineBeforeCursor := beforeCursor
	if nl := strings.LastIndex(beforeCursor, "\n"); nl >= 0 {
		lineBeforeCursor = beforeCursor[nl+1:]
	}

	trimmedAfter := strings.TrimLeft(lineAfterCursor, "\t ")
	if !strings.HasPrefix(trimmedAfter, "\"") {
		return "", false
	}

	openingQuote := strings.LastIndex(lineBeforeCursor, "\"")
	if openingQuote < 0 {
		return "", false
	}

	eq := strings.LastIndex(lineBeforeCursor[:openingQuote], "=")
	if eq < 0 {
		return "", false
	}

	return lineBeforeCursor[openingQuote:] + "\"", true
}

func applyQuotedMapValueTextEdit(items []protocol.CompletionItem, replaceRange protocol.Range, filterToken string, newTextFromItem func(protocol.CompletionItem) string) []protocol.CompletionItem {
	if len(items) == 0 {
		return items
	}
	for i := range items {
		newText := newTextFromItem(items[i])
		if strings.TrimSpace(newText) == "" {
			continue
		}
		items[i].TextEdit = &protocol.TextEdit{Range: replaceRange, NewText: newText}
		if strings.TrimSpace(filterToken) != "" {
			ft := filterToken
			items[i].FilterText = &ft
		}
	}
	return items
}

// ---------------------------------------------------------------------------
// Top-level value completion dispatcher
// ---------------------------------------------------------------------------

// valueCompletions is the top-level dispatcher for attribute value completions.
// It resolves the attribute type, determines the composite context (inside
// list/map), and assembles the appropriate completion items.
func (h *Handler) valueCompletions(contextPath []string, attrName, word, beforeCursor, lineAfterCursor string, doc *document, triggerSuggestCmd *protocol.Command, cursorLine, cursorChar int, triggerCharacter string) []protocol.CompletionItem {
	items := []protocol.CompletionItem{}
	componentName, scopeKey := scopeForContext(contextPath)

	// Keep the full right-hand-side prefix so nested list/map context stays visible.
	valuePrefix := valueContextPrefix(beforeCursor)
	multilineMapContext := isMultilineComposite(beforeCursor) || strings.Contains(valuePrefix, "\n")

	insideList, insideMap := compositeContextFromPrefix(valuePrefix)

	existingMapKeys := map[string]bool{}
	if insideMap {
		mapSuffix := lineAfterCursor
		if doc != nil {
			mapSuffix = textAfterPosition(doc.text, cursorLine, cursorChar)
		}
		existingMapKeys = mapKeysInCurrentOpenMap(valuePrefix, mapSuffix)
	}

	attrs := doc.schemaAt(cursorLine, cursorChar).ResolvedAttrsForScope(componentName, scopeKey)
	attr := types.AttrInfo{}
	hasAttr := false
	requiresRef := false
	stringLike := false
	shape := typeShape{}
	referenceExpectedType := ""
	allowListElementRefs := false
	if attrs != nil {
		if info, ok := attrs[attrName]; ok {
			attr = info
			hasAttr = true
		}
	}
	if !hasAttr {
		if inferred, ok := fallbackAttrInfoByName(attrName); ok {
			attr = inferred
			hasAttr = true
		}
	}
	if !hasAttr && attrName == "values" && len(contextPath) > 0 && contextPath[len(contextPath)-1] == "stage.labels" {
		attr = types.AttrInfo{TypeName: "map(string)"}
		hasAttr = true
	}
	if hasAttr {
		requiresRef = attr.RequiresRef
		shape = parseTypeShape(attr.TypeName)
		normalizedType := parser.NormalizeTypeName(attr.TypeName)
		stringLike = normalizedType == "string" || normalizedType == "secret" || normalizedType == "string|secret"
		if insideList && shape.kind == "list" {
			referenceExpectedType = shape.innerType
		} else {
			referenceExpectedType = attr.TypeName
			allowListElementRefs = shape.kind == "list" && attr.RequiresRef
		}
	}

	mapValueReferenceType := ""
	if insideMap {
		if shape.kind == "map" {
			mapValueReferenceType = shape.innerType
		} else if shape.kind == "list" && isMapType(shape.innerType) {
			innerMapShape := parseTypeShape(shape.innerType)
			if innerMapShape.kind == "map" {
				mapValueReferenceType = innerMapShape.innerType
			}
		}
	}
	allowMapValueRefCompletions := insideMap && mapValueAllowsReferenceSuggestions(mapValueReferenceType)
	quotedValueReplaceRange, hasQuotedValueReplaceRange := quotedValueReplacementRange(beforeCursor, lineAfterCursor, cursorLine, cursorChar)
	quotedValueContext := hasQuotedValueReplaceRange
	quotedValueFilter := ""
	if quotedValueContext {
		if token, ok := quotedValueFilterToken(beforeCursor, lineAfterCursor); ok {
			quotedValueFilter = token
		}
	}
	currentLineBeforeCursor := beforeCursor
	if nl := strings.LastIndex(beforeCursor, "\n"); nl >= 0 {
		currentLineBeforeCursor = beforeCursor[nl+1:]
	}

	if hasAttr && len(attr.EnumValues) == 0 && isBooleanType(attr.TypeName) {
		items = append(items, boolLiteralCompletions(word)...)
	}

	if shape.kind == "list" && !insideList {
		label := "[]"
		detail := "List literal"
		snippet := "[${1}]"
		if isMultilineComposite(valuePrefix) {
			snippet += ","
		}
		if strings.HasSuffix(beforeCursor, "=") {
			snippet = " " + snippet
		}
		kind := completionKindForLiteral()
		format := protocol.InsertTextFormatSnippet
		sortText := "00_"
		items = append(items, protocol.CompletionItem{
			Label:            label,
			Kind:             &kind,
			Detail:           &detail,
			SortText:         &sortText,
			InsertText:       &snippet,
			InsertTextFormat: &format,
			Command:          triggerSuggestCmd,
		})

		// Multiline version
		labelMulti := "[] (multiline)"
		snippetMulti := "[\n\t${1}\n]"
		if isMultilineComposite(valuePrefix) {
			snippetMulti += ","
		}
		if strings.HasSuffix(beforeCursor, "=") {
			snippetMulti = " " + snippetMulti
		}
		sortTextMulti := "00_multi_"
		items = append(items, protocol.CompletionItem{
			Label:            labelMulti,
			Kind:             &kind,
			Detail:           &detail,
			SortText:         &sortTextMulti,
			InsertText:       &snippetMulti,
			InsertTextFormat: &format,
			Command:          triggerSuggestCmd,
		})
	}

	if shape.kind == "map" && !insideMap {
		items = append(items, h.mapLiteralCompletion(beforeCursor, triggerSuggestCmd))
		items = append(items, h.mapMultilineLiteralCompletion(beforeCursor, triggerSuggestCmd))
	}

	if shape.kind == "map" && insideMap {
		if strings.TrimSpace(currentLineBeforeCursor) == "" {
			defaultVal := defaultValueForType(shape.innerType, "")
			label := "\"key\" = value"
			detail := "Map entry"
			snippet := mapEntrySnippet(defaultVal)
			if multilineMapContext {
				snippet += ","
			}
			kind := completionKindForLiteral()
			format := protocol.InsertTextFormatSnippet
			sortText := "00_"
			items = append(items, protocol.CompletionItem{
				Label:            label,
				Kind:             &kind,
				Detail:           &detail,
				SortText:         &sortText,
				InsertText:       &snippet,
				InsertTextFormat: &format,
			})
		}
		items = append(items, customMapKeyCompletions(componentName, attrName, word, multilineMapContext, existingMapKeys)...)
	}

	if shape.kind == "list" && isMapType(shape.innerType) && insideList && !insideMap {
		items = append(items, h.mapLiteralCompletion(beforeCursor, triggerSuggestCmd))
		items = append(items, h.mapMultilineLiteralCompletion(beforeCursor, triggerSuggestCmd))
	}

	if shape.kind == "list" && isMapType(shape.innerType) && insideList && insideMap {
		innerMapShape := parseTypeShape(shape.innerType)
		if strings.TrimSpace(currentLineBeforeCursor) == "" {
			defaultVal := defaultValueForType(innerMapShape.innerType, "")
			label := "\"key\" = value"
			detail := "Map entry"
			snippet := mapEntrySnippet(defaultVal)
			if multilineMapContext {
				snippet += ","
			}
			kind := completionKindForLiteral()
			format := protocol.InsertTextFormatSnippet
			sortText := "00_"
			items = append(items, protocol.CompletionItem{
				Label:            label,
				Kind:             &kind,
				Detail:           &detail,
				SortText:         &sortText,
				InsertText:       &snippet,
				InsertTextFormat: &format,
			})
		}
		items = append(items, customMapKeyCompletions(componentName, attrName, word, multilineMapContext, existingMapKeys)...)
	}

	numericWord := parser.IsNumberLiteral(word)
	suppressBareSuggestions := stringLike && numericWord && !requiresRef

	var existingElements map[string]bool
	if insideList {
		existingElements = make(map[string]bool)
		// Try to extract already referenced items
		for _, ref := range parser.ExtractRefs(valuePrefix) {
			existingElements[ref] = true
		}
	}

	filterExisting := func(items []protocol.CompletionItem) []protocol.CompletionItem {
		if !insideList || len(existingElements) == 0 {
			return items
		}
		typedWord := strings.TrimSpace(word)
		filtered := make([]protocol.CompletionItem, 0, len(items))
		for _, item := range items {
			if existingElements[item.Label] {
				if typedWord == "" || !strings.HasPrefix(item.Label, typedWord) {
					continue
				}
			}
			filtered = append(filtered, item)
		}
		return filtered
	}

	owner := parser.BlockReferenceNode{}
	hasOwner := false
	refEdges := map[parser.BlockReferenceNode]map[parser.BlockReferenceNode]bool{}
	referenceContextLoaded := false
	ensureReferenceContext := func() {
		if referenceContextLoaded {
			return
		}
		referenceContextLoaded = true
		if doc == nil {
			return
		}
		owner, hasOwner = parser.EnclosingTopLevelReferenceNode(doc.file, cursorLine, cursorChar)
		if !hasOwner {
			owner, hasOwner = fallbackEnclosingTopLevelReferenceNode(doc.text, cursorLine, cursorChar)
		}
		refEdges = parser.BuildReferenceEdgeMap(doc.file, doc.text, parser.NewGeneratedSemanticSchema())
		refEdges = mergeReferenceEdgeMaps(refEdges, fallbackReferenceEdgeMap(doc.text))
	}

	if requiresRef {
		ensureReferenceContext()
		refItems := addCommaToItems(refCompletions(doc, word, referenceExpectedType, allowListElementRefs, owner, hasOwner, refEdges), beforeCursor)
		if quotedValueContext {
			refItems = applyQuotedMapValueTextEdit(refItems, quotedValueReplaceRange, quotedValueFilter, func(item protocol.CompletionItem) string {
				return item.Label
			})
		}
		items = append(items, filterExisting(refItems)...)
		items = append(items, filterExisting(addCommaToItems(enumCompletions(componentName, scopeKey, attrName, word, valuePrefix, lineAfterCursor), beforeCursor))...)
	} else {
		items = append(items, filterExisting(addCommaToItems(enumCompletions(componentName, scopeKey, attrName, word, valuePrefix, lineAfterCursor), beforeCursor))...)
		if !suppressBareSuggestions && (!insideMap || allowMapValueRefCompletions || quotedValueContext) {
			refExpectedType := referenceExpectedType
			refAllowListElement := allowListElementRefs
			if insideMap {
				refExpectedType = mapValueReferenceType
				refAllowListElement = false
			}
			ensureReferenceContext()
			refItems := addCommaToItems(refCompletions(doc, word, refExpectedType, refAllowListElement, owner, hasOwner, refEdges), beforeCursor)
			if quotedValueContext {
				refItems = applyQuotedMapValueTextEdit(refItems, quotedValueReplaceRange, quotedValueFilter, func(item protocol.CompletionItem) string {
					return item.Label
				})
			}
			items = append(items, filterExisting(refItems)...)
		}
	}

	if !suppressBareSuggestions && (!insideMap || allowMapValueRefCompletions || quotedValueContext) {
		for _, c := range builtinConstants {
			if word != "" && !strings.HasPrefix(c.Name, word) {
				continue
			}
			label := c.Name
			detail := "Constant | " + strings.Join(strings.Fields(c.Detail), " ")
			kind := completionKindForConstant()
			insertText := label
			if strings.HasSuffix(beforeCursor, "=") {
				insertText = " " + insertText
			}
			sortText := "02_" + c.Name
			item := protocol.CompletionItem{
				Label:      label,
				Kind:       &kind,
				Detail:     &detail,
				SortText:   &sortText,
				InsertText: &insertText,
			}
			item.Documentation = protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: buildConstantHover(c)}
			items = append(items, item)
		}
	}

	if len(items) == 0 && triggerCharacter == "." && (!insideMap || allowMapValueRefCompletions || quotedValueContext) {
		ensureReferenceContext()
		prefix := strings.TrimSpace(word)
		if prefix == "" {
			prefix = referencePrefixBeforeCursor(beforeCursor)
		}
		refExpectedType := referenceExpectedType
		refAllowListElement := allowListElementRefs
		if insideMap {
			refExpectedType = mapValueReferenceType
			refAllowListElement = false
		}
		refItems := addCommaToItems(refCompletions(doc, prefix, refExpectedType, refAllowListElement, owner, hasOwner, refEdges), beforeCursor)
		if quotedValueContext {
			refItems = applyQuotedMapValueTextEdit(refItems, quotedValueReplaceRange, quotedValueFilter, func(item protocol.CompletionItem) string {
				return item.Label
			})
		}
		items = append(items, filterExisting(refItems)...)
	}

	if !suppressBareSuggestions && (!insideMap || allowMapValueRefCompletions || quotedValueContext) {
		for _, fn := range builtinFunctions {
			if word != "" && !strings.HasPrefix(fn.Name, word) {
				continue
			}
			label := fn.Name
			detail := functionCompletionDetail(fn)
			kind := completionKindForFunction()
			snippet := fn.Snippet
			if isMultilineComposite(beforeCursor) {
				snippet += ","
			}
			if strings.HasSuffix(beforeCursor, "=") {
				snippet = " " + snippet
			}
			format := protocol.InsertTextFormatSnippet
			sortText := "03_" + fn.Name
			item := protocol.CompletionItem{
				Label:            label,
				Kind:             &kind,
				Detail:           &detail,
				SortText:         &sortText,
				InsertText:       &snippet,
				InsertTextFormat: &format,
			}
			if quotedValueContext {
				item.TextEdit = &protocol.TextEdit{Range: quotedValueReplaceRange, NewText: snippet}
				if strings.TrimSpace(quotedValueFilter) != "" {
					ft := quotedValueFilter
					item.FilterText = &ft
				}
			}
			if documentation := functionCompletionDocumentation(fn); documentation != nil {
				item.Documentation = documentation
			}
			items = append(items, item)
		}
	}

	return items
}
