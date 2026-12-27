package lsp

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (h *Handler) codeAction(_ *glsp.Context, params *protocol.CodeActionParams) (any, error) {
	doc, ok := h.store.get(string(params.TextDocument.URI))
	if !ok {
		return nil, nil
	}

	var actions []protocol.CodeAction

	if bulkAction, ok := h.missingRequiredAttributesBulkAction(doc, params.Context.Diagnostics); ok {
		actions = append(actions, bulkAction)
	}

	// For each diagnostic in the requested range, offer quick fixes
	for _, diag := range params.Context.Diagnostics {
		actions = append(actions, h.codeActionsForDiag(doc, diag)...)
	}

	return actions, nil
}

func (h *Handler) codeActionsForDiag(doc *document, diag protocol.Diagnostic) []protocol.CodeAction {
	actions := h.semanticCodeActionsForDiag(doc, diag)
	return actions
}

func (h *Handler) semanticCodeActionsForDiag(doc *document, diag protocol.Diagnostic) []protocol.CodeAction {
	msg := strings.ToLower(diag.Message)
	var actions []protocol.CodeAction

	if attrName, expectedScope, ok := missingRequiredAttributeFromDiagnostic(diag.Message); ok {
		if edit, ok := missingRequiredAttributeInsertion(doc, diag.Range, attrName, expectedScope); ok {
			title := "Quick Fix: add missing required attribute '" + attrName + "'"
			h.appendQuickFix(&actions, doc, diag, edit.Range, edit.NewText, title)
		}
	}

	if key, argName, componentName, ok := missingRequiredMapKeyFromDiagnostic(diag.Message); ok {
		if edit, ok := missingRequiredMapKeyInsertion(doc, diag.Range, componentName, argName, key); ok {
			title := "Quick Fix: add missing required map key '" + key + "'"
			h.appendQuickFix(&actions, doc, diag, edit.Range, edit.NewText, title)
		}
	}

	if strings.Contains(msg, "duplicate map key") {
		if deleteRange, ok := duplicateMapKeyDeletionRange(doc, diag.Range); ok {
			h.appendQuickFix(&actions, doc, diag, deleteRange, "", "Quick Fix: remove duplicate declaration")
		}
	} else if strings.Contains(msg, "duplicate ") {
		if deleteRange, ok := duplicateDeclarationDeletionRange(doc, diag.Range); ok {
			h.appendQuickFix(&actions, doc, diag, deleteRange, "", "Quick Fix: remove duplicate declaration")
		}
	}

	if strings.Contains(msg, "does not accept a label") {
		if deleteRange, ok := blockLabelDeletionRange(doc, diag.Range); ok {
			h.appendQuickFix(&actions, doc, diag, deleteRange, "", "Quick Fix: remove block label")
		}
	}

	if strings.Contains(msg, "type mismatch: expected list") {
		oldValue := textInLSPRange(doc.text, diag.Range)
		if oldValue != "" && !strings.HasPrefix(strings.TrimSpace(oldValue), "[") {
			newText := "[" + strings.TrimSpace(oldValue) + "]"
			h.appendQuickFix(&actions, doc, diag, diag.Range, newText, "Quick Fix: wrap value in []")
		}
	}

	if strings.Contains(msg, "type mismatch: expected string") || strings.Contains(msg, "type mismatch: expected duration") || strings.Contains(msg, "invalid allowed value") {
		oldValue := strings.TrimSpace(textInLSPRange(doc.text, diag.Range))
		addedNonSensitiveFix := false
		if strings.Contains(msg, "type mismatch: expected string") {
			if wrapRange, wrapped, ok := nonsensitiveWrapForSecretReference(doc, diag.Range); ok {
				h.appendQuickFix(&actions, doc, diag, wrapRange, wrapped, "Quick Fix: wrap with convert.nonsensitive(...)")
				addedNonSensitiveFix = true
			}
		}
		if !addedNonSensitiveFix && oldValue != "" && !(strings.HasPrefix(oldValue, "\"") && strings.HasSuffix(oldValue, "\"")) {
			h.appendQuickFix(&actions, doc, diag, diag.Range, "\""+oldValue+"\"", "Quick Fix: wrap value in quotes")
		}
	}

	if strings.Contains(msg, "type mismatch: expected bool") {
		for _, literal := range []string{"true", "false"} {
			title := "Quick Fix: replace with '" + literal + "'"
			h.appendQuickFix(&actions, doc, diag, diag.Range, literal, title)
		}
	}

	if strings.Contains(msg, "type mismatch: expected number") {
		oldValue := strings.TrimSpace(textInLSPRange(doc.text, diag.Range))
		// If the value is a quoted number (e.g. "42" or "3.14"), propose removing quotes
		if strings.HasPrefix(oldValue, "\"") && strings.HasSuffix(oldValue, "\"") {
			inner := oldValue[1 : len(oldValue)-1]
			if parser.IsNumberLiteral(inner) {
				h.appendQuickFix(&actions, doc, diag, diag.Range, inner, "Quick Fix: remove quotes (use number literal)")
			}
		}
	}

	if strings.Contains(msg, "reference does not exist:") {
		invalidRef := strings.TrimSpace(diag.Message[strings.LastIndex(diag.Message, ":")+1:])
		editRange, ok := findTokenRangeInLSPRange(doc.text, diag.Range, invalidRef)
		if ok {
			expectedType, allowListElement := expectedReferenceTypeForDiagnostic(doc, diag)
			for _, candidate := range nearestRefs(doc, invalidRef, expectedType, allowListElement, 4) {
				title := "Quick Fix: replace with '" + candidate + "'"
				h.appendQuickFix(&actions, doc, diag, editRange, candidate, title)
			}
		}
	}

	line := int(diag.Range.Start.Line)
	char := int(diag.Range.Start.Character)
	word := wordAt(doc.text, line, char)
	if word != "" {
		if strings.Contains(msg, "invalid block type:") {
			actions = append(actions, h.replacementActions(doc, diag, word, parser.SortedTopLevelBlockTypes(), 4)...)
		}
		if strings.Contains(msg, "invalid nested block") {
			actions = append(actions, h.replacementActions(doc, diag, word, allowedNestedBlocksAt(doc, line, char), 4)...)
		}
		if strings.Contains(msg, "invalid attribute name") {
			actions = append(actions, h.replacementActions(doc, diag, word, allowedAttributesAt(doc, line, char), 4)...)
		}
	}

	if strings.Contains(msg, "missing ',' in") {
		insertRange := protocol.Range{
			Start: diag.Range.Start,
			End:   diag.Range.Start,
		}
		h.appendQuickFix(&actions, doc, diag, insertRange, ",", "Quick Fix: add missing comma")
	}

	if strings.Contains(msg, "expected }, got eof") {
		if edit, ok := missingClosingTopLevelBraceInsertion(doc, diag.Range); ok {
			h.appendQuickFix(&actions, doc, diag, edit.Range, edit.NewText, "Quick Fix: add missing closing '}'")
		}
	}

	return actions
}

func missingClosingTopLevelBraceInsertion(doc *document, diagRange protocol.Range) (protocol.TextEdit, bool) {
	if doc == nil {
		return protocol.TextEdit{}, false
	}

	events := fallbackVirtualTopLevelClosures(doc.text)
	if len(events) == 0 {
		return protocol.TextEdit{}, false
	}

	diagLine := int(diagRange.Start.Line)
	matchedEvent, ok := fallbackVirtualCloseEventForDiagnosticLine(events, diagLine)
	if !ok {
		return protocol.TextEdit{}, false
	}

	if matchedEvent.insertionLineIsBlank {
		line := matchedEvent.insertionLine
		if line < 0 {
			line = 0
		}
		position := protocol.Position{Line: uint32(line), Character: 0}
		return protocol.TextEdit{
			Range:   protocol.Range{Start: position, End: position},
			NewText: "}\n",
		}, true
	}

	line := matchedEvent.declarationLine
	if line < 0 {
		line = 0
	}
	position := protocol.Position{Line: uint32(line), Character: 0}
	return protocol.TextEdit{
		Range:   protocol.Range{Start: position, End: position},
		NewText: "}\n\n",
	}, true
}

func fallbackVirtualCloseEventForDiagnosticLine(events []fallbackVirtualTopLevelClose, line int) (fallbackVirtualTopLevelClose, bool) {
	for _, event := range events {
		if event.insertionLine == line {
			return event, true
		}
	}

	if len(events) == 0 {
		return fallbackVirtualTopLevelClose{}, false
	}

	closest := events[0]
	closestDelta := absInt(closest.insertionLine - line)
	for _, event := range events[1:] {
		delta := absInt(event.insertionLine - line)
		if delta < closestDelta {
			closest = event
			closestDelta = delta
		}
	}

	return closest, true
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func (h *Handler) replacementActions(doc *document, diag protocol.Diagnostic, word string, candidates []string, limit int) []protocol.CodeAction {
	if len(candidates) == 0 {
		return nil
	}
	closest := similarWords(word, candidates, limit)
	if len(closest) == 0 {
		return nil
	}
	var actions []protocol.CodeAction
	for _, candidate := range closest {
		if candidate == word {
			continue
		}
		title := "Quick Fix: replace with '" + candidate + "'"
		h.appendQuickFix(&actions, doc, diag, diag.Range, candidate, title)
	}
	return actions
}

// similarWords keeps the candidates close enough to word for it to be a typo.
func similarWords(word string, candidates []string, limit int) []string {
	lastSegment := word[strings.LastIndex(word, ".")+1:]
	maxDistance := max(2, len(lastSegment)/3)
	nearest := nearestWords(word, candidates, limit)
	for i, candidate := range nearest {
		if levenshtein(word, candidate) > maxDistance {
			return nearest[:i]
		}
	}
	return nearest
}

func nearestWords(word string, candidates []string, limit int) []string {
	type scored struct {
		v string
		d int
	}
	scoredList := make([]scored, 0, len(candidates))
	for _, c := range candidates {
		scoredList = append(scoredList, scored{v: c, d: levenshtein(word, c)})
	}
	sort.Slice(scoredList, func(i, j int) bool {
		if scoredList[i].d == scoredList[j].d {
			return scoredList[i].v < scoredList[j].v
		}
		return scoredList[i].d < scoredList[j].d
	})
	out := make([]string, 0, limit)
	for _, item := range scoredList {
		if len(out) >= limit {
			break
		}
		out = append(out, item.v)
	}
	return out
}

func nearestRefs(doc *document, invalidRef, expectedType string, allowListElement bool, limit int) []string {
	if doc == nil {
		return nil
	}
	items := refCompletions(doc, "", expectedType, allowListElement, parser.BlockReferenceNode{}, false, nil)
	candidates := make([]string, 0, len(items))
	for _, item := range items {
		candidates = append(candidates, item.Label)
	}
	return nearestWords(invalidRef, candidates, limit)
}

func expectedReferenceTypeForDiagnostic(doc *document, diag protocol.Diagnostic) (string, bool) {
	if doc == nil || doc.file == nil {
		return "", false
	}

	line := int(diag.Range.Start.Line)
	char := int(diag.Range.Start.Character)
	before := textBeforePosition(doc.text, line, char)
	lineText := lineAt(doc.text, line)
	if char < 0 {
		char = 0
	}
	if char > len(lineText) {
		char = len(lineText)
	}
	attrName := attrNameBefore(before, lineText[:char])
	if attrName == "" {
		return "", false
	}

	contextPath := contextPathInParserFile(doc.file, line, char)
	if len(contextPath) == 0 {
		contextPath = inferBlockContextFromEmptyBlock(doc.text, line, char)
	}
	if len(contextPath) == 0 {
		return "", false
	}

	componentName, scopeKey := scopeForContext(contextPath)
	attrs := doc.schemaAt(line, char).ResolvedAttrsForScope(componentName, scopeKey)
	if attrs == nil {
		return "", false
	}
	info, ok := attrs[attrName]
	if !ok {
		return "", false
	}

	shape := parseTypeShape(info.TypeName)
	valuePrefix := valueContextPrefix(before)
	insideList := strings.Count(valuePrefix, "[") > strings.Count(valuePrefix, "]")
	if insideList && shape.kind == "list" {
		return shape.innerType, false
	}

	return info.TypeName, shape.kind == "list" && info.RequiresRef
}

func nonsensitiveWrapForSecretReference(doc *document, valueRange protocol.Range) (protocol.Range, string, bool) {
	if doc == nil || doc.file == nil {
		return protocol.Range{}, "", false
	}

	oldValue := strings.TrimSpace(textInLSPRange(doc.text, valueRange))
	if oldValue != "" && strings.HasPrefix(oldValue, "convert.nonsensitive(") {
		return protocol.Range{}, "", false
	}

	type refCandidate struct {
		ref       string
		line      int
		startHint int
	}
	candidates := make([]refCandidate, 0, 8)
	addCandidate := func(ref string, line, hint int) {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return
		}
		candidates = append(candidates, refCandidate{ref: ref, line: line, startHint: hint})
	}

	baseLine := int(valueRange.Start.Line)
	baseChar := int(valueRange.Start.Character)

	for _, ref := range parser.ExtractRefs(oldValue) {
		addCandidate(ref, baseLine, baseChar)
	}

	if token := strings.TrimSpace(wordAt(doc.text, baseLine, baseChar)); token != "" {
		addCandidate(token, baseLine, baseChar)
	}

	maxLine := lastLineIndex(doc.text)
	startLine := baseLine - 2
	if startLine < 0 {
		startLine = 0
	}
	endLine := int(valueRange.End.Line) + 2
	if endLine > maxLine {
		endLine = maxLine
	}
	for line := startLine; line <= endLine; line++ {
		lineText := lineAt(doc.text, line)
		for _, ref := range parser.ExtractRefs(lineText) {
			addCandidate(ref, line, 0)
		}
	}

	seen := map[string]bool{}
	for _, candidate := range candidates {
		ref := candidate.ref
		if seen[ref] {
			continue
		}
		seen[ref] = true

		parts := strings.Split(ref, ".")
		if len(parts) < 3 {
			continue
		}
		exportName := parts[len(parts)-1]
		label := parts[len(parts)-2]
		componentName := strings.Join(parts[:len(parts)-2], ".")

		if info, ok := parser.ReferenceAttrInfoForInstance(doc.file.Blocks, doc.text, componentName, label, exportName); ok {
			if parser.CanonicalTypeName(info.TypeName) == "secret" {
				if tokenRange, ok := findTokenRangeInLSPRange(doc.text, valueRange, ref); ok {
					return tokenRange, "convert.nonsensitive(" + ref + ")", true
				}
				if tokenRange, ok := findTokenRangeOnLine(doc.text, candidate.line, candidate.startHint, ref); ok {
					return tokenRange, "convert.nonsensitive(" + ref + ")", true
				}
				if tokenRange, ok := wordRangeAtPosition(doc.text, candidate.line, candidate.startHint); ok {
					if token := strings.TrimSpace(textInLSPRange(doc.text, tokenRange)); token == ref {
						return tokenRange, "convert.nonsensitive(" + ref + ")", true
					}
				}
				return valueRange, "convert.nonsensitive(" + ref + ")", true
			}
		}
	}

	return protocol.Range{}, "", false
}

func findTokenRangeOnLine(text string, line, startHint int, token string) (protocol.Range, bool) {
	lineText := lineAt(text, line)
	if lineText == "" || token == "" {
		return protocol.Range{}, false
	}

	bestStart := -1
	bestDistance := int(^uint(0) >> 1)
	for idx := strings.Index(lineText, token); idx >= 0; {
		distance := absInt(idx - startHint)
		if distance < bestDistance {
			bestDistance = distance
			bestStart = idx
		}
		nextOffset := idx + 1
		next := strings.Index(lineText[nextOffset:], token)
		if next < 0 {
			break
		}
		idx = nextOffset + next
	}

	if bestStart < 0 {
		return protocol.Range{}, false
	}

	return protocol.Range{
		Start: protocol.Position{Line: uint32(line), Character: uint32(bestStart)},
		End:   protocol.Position{Line: uint32(line), Character: uint32(bestStart + len(token))},
	}, true
}

func wordRangeAtPosition(text string, line, character int) (protocol.Range, bool) {
	lineText := lineAt(text, line)
	if lineText == "" {
		return protocol.Range{}, false
	}

	if character < 0 {
		character = 0
	}
	if character > len(lineText) {
		character = len(lineText)
	}

	start := character
	for start > 0 && isWordChar(lineText[start-1]) {
		start--
	}

	end := character
	for end < len(lineText) && isWordChar(lineText[end]) {
		end++
	}

	if end <= start {
		return protocol.Range{}, false
	}

	return protocol.Range{
		Start: protocol.Position{Line: uint32(line), Character: uint32(start)},
		End:   protocol.Position{Line: uint32(line), Character: uint32(end)},
	}, true
}

func (h *Handler) appendQuickFix(actions *[]protocol.CodeAction, doc *document, diag protocol.Diagnostic, editRange protocol.Range, newText, title string) {
	if !h.quickFixEditIsValid(doc, diag, editRange, newText) {
		lspDebugf("quick-fix filtered: title=%q reason=invalid_candidate message=%q replacement=%q range=%+v", title, diag.Message, newText, editRange)
		return
	}

	kind := protocol.CodeActionKindQuickFix
	d := diag
	*actions = append(*actions, protocol.CodeAction{
		Title:       title,
		Kind:        &kind,
		Diagnostics: []protocol.Diagnostic{d},
		Edit: &protocol.WorkspaceEdit{
			Changes: map[protocol.DocumentUri][]protocol.TextEdit{
				protocol.DocumentUri(doc.uri): {{Range: editRange, NewText: newText}},
			},
		},
	})
}

type missingRequiredCandidate struct {
	attrName string
	diag     protocol.Diagnostic
	edit     protocol.TextEdit
}

func (h *Handler) missingRequiredAttributesBulkAction(doc *document, diagnostics []protocol.Diagnostic) (protocol.CodeAction, bool) {
	if doc == nil || len(diagnostics) == 0 {
		return protocol.CodeAction{}, false
	}

	candidates := make([]missingRequiredCandidate, 0, len(diagnostics))
	for _, diag := range diagnostics {
		attrName, expectedScope, ok := missingRequiredAttributeFromDiagnostic(diag.Message)
		if !ok {
			continue
		}
		edit, ok := missingRequiredAttributeInsertion(doc, diag.Range, attrName, expectedScope)
		if !ok {
			continue
		}
		candidates = append(candidates, missingRequiredCandidate{attrName: attrName, diag: diag, edit: edit})
	}
	if len(candidates) < 2 {
		return protocol.CodeAction{}, false
	}

	grouped := map[string][]missingRequiredCandidate{}
	for _, candidate := range candidates {
		key := textEditRangeKey(candidate.edit.Range)
		grouped[key] = append(grouped[key], candidate)
	}

	edits := make([]protocol.TextEdit, 0, len(grouped))
	relatedDiagnostics := make([]protocol.Diagnostic, 0, len(candidates))
	for _, group := range grouped {
		sort.Slice(group, func(i, j int) bool {
			return group[i].attrName < group[j].attrName
		})
		for _, candidate := range group {
			relatedDiagnostics = append(relatedDiagnostics, candidate.diag)
		}

		seen := map[string]bool{}
		var textBuilder strings.Builder
		for _, candidate := range group {
			if seen[candidate.attrName] {
				continue
			}
			seen[candidate.attrName] = true
			textBuilder.WriteString(candidate.edit.NewText)
		}

		edits = append(edits, protocol.TextEdit{
			Range:   group[0].edit.Range,
			NewText: textBuilder.String(),
		})
	}

	sortTextEditsDescending(edits)
	if !h.quickFixEditsAreValid(doc, diagnostics, edits) {
		return protocol.CodeAction{}, false
	}

	kind := protocol.CodeActionKindQuickFix
	title := "Quick Fix: add all " + strconv.Itoa(len(candidates)) + " missing required attributes"
	return protocol.CodeAction{
		Title:       title,
		Kind:        &kind,
		Diagnostics: relatedDiagnostics,
		Edit: &protocol.WorkspaceEdit{
			Changes: map[protocol.DocumentUri][]protocol.TextEdit{
				protocol.DocumentUri(doc.uri): edits,
			},
		},
	}, true
}

func textEditRangeKey(r protocol.Range) string {
	return strconv.Itoa(int(r.Start.Line)) + ":" + strconv.Itoa(int(r.Start.Character)) + "-" + strconv.Itoa(int(r.End.Line)) + ":" + strconv.Itoa(int(r.End.Character))
}

func sortTextEditsDescending(edits []protocol.TextEdit) {
	sort.SliceStable(edits, func(i, j int) bool {
		a := edits[i].Range.Start
		b := edits[j].Range.Start
		if a.Line != b.Line {
			return a.Line > b.Line
		}
		return a.Character > b.Character
	})
}

func applyTextEdits(text string, edits []protocol.TextEdit) (string, bool) {
	if len(edits) == 0 {
		return text, true
	}

	ordered := append([]protocol.TextEdit(nil), edits...)
	sortTextEditsDescending(ordered)

	updated := text
	for _, edit := range ordered {
		next, ok := applyTextEdit(updated, edit.Range, edit.NewText)
		if !ok {
			return "", false
		}
		updated = next
	}
	return updated, true
}

func (h *Handler) quickFixEditsAreValid(doc *document, diagnostics []protocol.Diagnostic, edits []protocol.TextEdit) bool {
	if doc == nil || len(edits) == 0 {
		return false
	}

	updatedText, ok := applyTextEdits(doc.text, edits)
	if !ok {
		return false
	}

	analysis := parser.Analyze(uriToFilename(doc.uri), updatedText, parser.NewGeneratedSemanticSchema())
	if analysis == nil || analysis.File == nil {
		return false
	}

	tmpDoc := &document{uri: doc.uri, text: updatedText, file: analysis.File, analysis: analysis}

	originalMissing := map[string]bool{}
	for _, diag := range diagnostics {
		if quickFixCategory(diag.Message) != "missing-required-attribute" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(diag.Message))
		if key != "" {
			originalMissing[key] = true
		}
	}

	for _, diag := range semanticDiagnostics(tmpDoc) {
		key := strings.ToLower(strings.TrimSpace(diag.Message))
		if originalMissing[key] {
			return false
		}
	}

	return true
}

func (h *Handler) quickFixEditIsValid(doc *document, diag protocol.Diagnostic, editRange protocol.Range, newText string) bool {
	if doc == nil {
		return false
	}

	updatedText, ok := applyTextEdit(doc.text, editRange, newText)
	if !ok {
		return false
	}

	analysis := parser.Analyze(uriToFilename(doc.uri), updatedText, parser.NewGeneratedSemanticSchema())
	if analysis == nil || analysis.File == nil {
		return false
	}

	tmpDoc := &document{uri: doc.uri, text: updatedText, file: analysis.File, analysis: analysis}

	category := quickFixCategory(diag.Message)
	for _, d := range semanticDiagnostics(tmpDoc) {
		if category == "missing-required-attribute" {
			if strings.EqualFold(strings.TrimSpace(d.Message), strings.TrimSpace(diag.Message)) {
				return false
			}
			continue
		}
		if !rangesOverlap(editRange, d.Range) {
			continue
		}
		if category == "" {
			if strings.EqualFold(strings.TrimSpace(d.Message), strings.TrimSpace(diag.Message)) {
				return false
			}
			continue
		}
		if quickFixCategory(d.Message) == category {
			return false
		}
	}

	return true
}

func quickFixCategory(msg string) string {
	msg = strings.ToLower(msg)
	switch {
	case strings.Contains(msg, "duplicate component"),
		strings.Contains(msg, "duplicate configuration block"),
		strings.Contains(msg, "duplicate nested block"),
		strings.Contains(msg, "duplicate attribute"),
		strings.Contains(msg, "duplicate map key"):
		return "duplicate-declaration"
	case strings.Contains(msg, "does not accept a label"), strings.Contains(msg, "must have a label"):
		return "block-label"
	case strings.Contains(msg, "missing required attribute"):
		return "missing-required-attribute"
	case strings.Contains(msg, "missing required map key"):
		return "missing-required-map-key"
	case strings.Contains(msg, "reference does not exist"):
		return "reference-missing"
	case strings.Contains(msg, "invalid block type"):
		return "invalid-block"
	case strings.Contains(msg, "invalid nested block"):
		return "invalid-nested-block"
	case strings.Contains(msg, "invalid attribute name"):
		return "invalid-attribute"
	case strings.Contains(msg, "invalid allowed value"):
		return "invalid-allowed-value"
	case strings.Contains(msg, "type mismatch: expected list"):
		return "type-list"
	case strings.Contains(msg, "type mismatch: expected map"):
		return "type-map"
	case strings.Contains(msg, "type mismatch: expected duration"):
		return "type-duration"
	case strings.Contains(msg, "type mismatch: expected string"):
		return "type-string"
	case strings.Contains(msg, "type mismatch: expected number"):
		return "type-number"
	case strings.Contains(msg, "type mismatch: expected bool"):
		return "type-bool"
	default:
		return ""
	}
}

func duplicateDeclarationDeletionRange(doc *document, diagRange protocol.Range) (protocol.Range, bool) {
	if doc == nil || doc.file == nil {
		return protocol.Range{}, false
	}

	if attrRange, ok := duplicateAttributeRangeByNameRange(doc.file.Blocks, diagRange); ok {
		return fullLineDeletionRange(doc.text, attrRange), true
	}
	if blockRange, ok := duplicateBlockRangeByNameRange(doc.file.Blocks, diagRange); ok {
		return fullLineDeletionRange(doc.text, blockRange), true
	}

	return protocol.Range{}, false
}

func duplicateMapKeyDeletionRange(doc *document, diagRange protocol.Range) (protocol.Range, bool) {
	if doc == nil {
		return protocol.Range{}, false
	}

	return fullLineDeletionRange(doc.text, parser.Range{
		Start: parser.Position{Line: int(diagRange.End.Line), Character: int(diagRange.End.Character)},
		End:   parser.Position{Line: int(diagRange.End.Line), Character: int(diagRange.End.Character)},
	}), true
}

func blockLabelDeletionRange(doc *document, diagRange protocol.Range) (protocol.Range, bool) {
	if doc == nil || doc.file == nil {
		return protocol.Range{}, false
	}

	labelRange, ok := blockLabelRangeByDiagnosticRange(doc.file.Blocks, doc.text, diagRange)
	if !ok {
		return protocol.Range{}, false
	}

	deleteRange := labelTokenDeletionRange(doc.text, labelRange)
	return lspRange(deleteRange), true
}

func blockLabelRangeByDiagnosticRange(blocks []parser.Block, source string, diagRange protocol.Range) (parser.Range, bool) {
	for _, block := range blocks {
		if block.Label != "" {
			if labelRange, ok := parser.LabelRangeFromHeader(block, source); ok {
				if parserRangeEqualsLSPRange(block.NameRange, diagRange) {
					return labelRange, true
				}
				if parserRangeEqualsLSPRange(labelRange, diagRange) {
					return labelRange, true
				}
			}
		}
		if childRange, ok := blockLabelRangeByDiagnosticRange(block.Children, source, diagRange); ok {
			return childRange, true
		}
	}
	return parser.Range{}, false
}

func labelTokenDeletionRange(text string, labelRange parser.Range) parser.Range {
	line := lineAt(text, labelRange.Start.Line)
	if line == "" {
		return labelRange
	}

	start := labelRange.Start.Character
	end := labelRange.End.Character
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if start > len(line) {
		start = len(line)
	}
	if end > len(line) {
		end = len(line)
	}

	if start > 0 && line[start-1] == '"' {
		start--
	}
	if end < len(line) && line[end] == '"' {
		end++
	}
	for start > 0 {
		ch := line[start-1]
		if ch != ' ' && ch != '\t' {
			break
		}
		start--
	}

	return parser.Range{
		Start: parser.Position{Line: labelRange.Start.Line, Character: start},
		End:   parser.Position{Line: labelRange.End.Line, Character: end},
	}
}

func duplicateAttributeRangeByNameRange(blocks []parser.Block, diagRange protocol.Range) (parser.Range, bool) {
	for _, block := range blocks {
		for _, attr := range block.Attributes {
			if parserRangeEqualsLSPRange(attr.NameRange, diagRange) {
				return attr.Range, true
			}
		}
		if childRange, ok := duplicateAttributeRangeByNameRange(block.Children, diagRange); ok {
			return childRange, true
		}
	}
	return parser.Range{}, false
}

func duplicateBlockRangeByNameRange(blocks []parser.Block, diagRange protocol.Range) (parser.Range, bool) {
	for _, block := range blocks {
		if parserRangeEqualsLSPRange(block.NameRange, diagRange) {
			return block.Range, true
		}
		if childRange, ok := duplicateBlockRangeByNameRange(block.Children, diagRange); ok {
			return childRange, true
		}
	}
	return parser.Range{}, false
}

func parserRangeEqualsLSPRange(r parser.Range, l protocol.Range) bool {
	return r.Start.Line == int(l.Start.Line) &&
		r.Start.Character == int(l.Start.Character) &&
		r.End.Line == int(l.End.Line) &&
		r.End.Character == int(l.End.Character)
}

func fullLineDeletionRange(text string, r parser.Range) protocol.Range {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 {
		return protocol.Range{}
	}

	startLine := r.Start.Line
	if startLine < 0 {
		startLine = 0
	}
	if startLine >= len(lines) {
		startLine = len(lines) - 1
	}

	endLine := r.End.Line
	if endLine < startLine {
		endLine = startLine
	}
	if endLine >= len(lines) {
		endLine = len(lines) - 1
	}

	endCharacter := uint32(len(lines[endLine]))
	if c, ok := lspCharacterForLineByteOffset(text, endLine, len(lines[endLine])); ok {
		endCharacter = c
	}
	end := protocol.Position{Line: uint32(endLine), Character: endCharacter}
	if endLine+1 < len(lines) {
		end = protocol.Position{Line: uint32(endLine + 1), Character: 0}
	}

	return protocol.Range{
		Start: protocol.Position{Line: uint32(startLine), Character: 0},
		End:   end,
	}
}

var missingRequiredAttributePattern = regexp.MustCompile(`missing required attribute '([^']+)' for scope '([^']+)'`)
var missingRequiredMapKeyPattern = regexp.MustCompile(`missing required map key '([^']+)' for argument '([^']+)' in component '([^']+)'`)

func missingRequiredAttributeFromDiagnostic(message string) (attrName, scope string, ok bool) {
	m := missingRequiredAttributePattern.FindStringSubmatch(message)
	if len(m) != 3 {
		return "", "", false
	}
	return strings.TrimSpace(m[1]), strings.TrimSpace(m[2]), true
}

func missingRequiredMapKeyFromDiagnostic(message string) (key, argName, componentName string, ok bool) {
	m := missingRequiredMapKeyPattern.FindStringSubmatch(message)
	if len(m) != 4 {
		return "", "", "", false
	}
	return strings.TrimSpace(m[1]), strings.TrimSpace(m[2]), strings.TrimSpace(m[3]), true
}

func missingRequiredAttributeInsertion(doc *document, diagRange protocol.Range, attrName, expectedScope string) (protocol.TextEdit, bool) {
	if doc == nil || doc.file == nil || attrName == "" {
		return protocol.TextEdit{}, false
	}

	block, ok := innermostBlockAtPosition(doc.file.Blocks, int(diagRange.Start.Line), int(diagRange.Start.Character))
	if !ok {
		return protocol.TextEdit{}, false
	}

	componentName := ""
	scopeKey := ""
	context := contextPathInParserFile(doc.file, block.NameRange.Start.Line, block.NameRange.Start.Character)
	if len(context) == 0 {
		context = inferBlockContextFromEmptyBlock(doc.text, block.NameRange.Start.Line, block.NameRange.Start.Character)
	}
	if len(context) > 0 {
		componentName, scopeKey = scopeForContext(context)
	}
	if expectedScope != "" && len(context) > 0 {
		if parser.ScopeDisplay(componentName, scopeKey) != expectedScope {
			return protocol.TextEdit{}, false
		}
	}

	lines := strings.Split(doc.text, "\n")
	if len(lines) == 0 {
		return protocol.TextEdit{}, false
	}

	closeLine, ok := blockClosingLine(lines, block)
	if !ok {
		return protocol.TextEdit{}, false
	}

	insertChar := 0

	indent := blockEntryIndent(lines, block, closeLine)
	defaultValue := "\"\""
	start := block.NameRange.Start
	if attrs := doc.schemaAt(start.Line, start.Character).ResolvedAttrsForScope(componentName, scopeKey); attrs != nil {
		if info, ok := attrs[attrName]; ok {
			defaultValue = defaultValueForType(info.TypeName, info.DefaultVal)
		}
	}
	newText := indent + attrName + " = " + defaultValue + "\n"

	return protocol.TextEdit{
		Range: protocol.Range{
			Start: protocol.Position{Line: uint32(closeLine), Character: uint32(insertChar)},
			End:   protocol.Position{Line: uint32(closeLine), Character: uint32(insertChar)},
		},
		NewText: newText,
	}, true
}

func missingRequiredMapKeyInsertion(doc *document, diagRange protocol.Range, componentName, argName, key string) (protocol.TextEdit, bool) {
	if doc == nil || strings.TrimSpace(key) == "" {
		return protocol.TextEdit{}, false
	}

	defaultValue := "\"\""
	if info, ok := parser.MapArgumentKeyInfoForKey(componentName, argName, key); ok {
		if strings.TrimSpace(info.DefaultValue) != "" {
			defaultValue = info.DefaultValue
		}
	}

	insertRange, insertText, ok := mapKeyInsertionInRange(doc.text, diagRange, key, defaultValue)
	if !ok {
		return protocol.TextEdit{}, false
	}

	return protocol.TextEdit{Range: insertRange, NewText: insertText}, true
}

func mapKeyInsertionInRange(text string, mapRange protocol.Range, key, defaultValue string) (protocol.Range, string, bool) {
	segment, ok := textInRange(text, mapRange)
	if !ok {
		return protocol.Range{}, "", false
	}

	trimmed := strings.TrimSpace(segment)
	if len(trimmed) < 2 || !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
		if mapRange.Start.Character > 0 {
			fallback := protocol.Range{
				Start: protocol.Position{Line: mapRange.Start.Line, Character: mapRange.Start.Character - 1},
				End:   mapRange.End,
			}
			fallbackSegment, ok := textInRange(text, fallback)
			if ok {
				fallbackTrimmed := strings.TrimSpace(fallbackSegment)
				if len(fallbackTrimmed) >= 2 && strings.HasPrefix(fallbackTrimmed, "{") && strings.HasSuffix(fallbackTrimmed, "}") {
					mapRange = fallback
					segment = fallbackSegment
					trimmed = fallbackTrimmed
				}
			}
		}
	}

	if len(trimmed) < 2 || !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
		return protocol.Range{}, "", false
	}

	openIndex, closeIndex, ok := mapBracesInRange(text, mapRange)
	if !ok {
		return protocol.Range{}, "", false
	}
	openPos, ok := positionForIndex(text, openIndex)
	if !ok {
		return protocol.Range{}, "", false
	}
	closePos, ok := positionForIndex(text, closeIndex)
	if !ok {
		return protocol.Range{}, "", false
	}
	openLine := int(openPos.Line)
	closeLine := int(closePos.Line)
	closeChar := int(closePos.Character)

	baseIndent := leadingWhitespace(lineAt(text, openLine))
	entryIndent := mapEntryIndentBetweenBraces(text, openLine, closeLine, baseIndent)
	multiline := strings.Contains(segment, "\n") || openLine != closeLine
	hasEntries := strings.TrimSpace(trimmed[1:len(trimmed)-1]) != ""
	trailingComma := false
	if hasEntries {
		trailingComma = mapEntryListHasTrailingComma(text, closeIndex)
	}

	entryText := "\"" + key + "\" = " + defaultValue
	insertText := ""
	insertAt := protocol.Position{Line: uint32(closeLine), Character: uint32(closeChar)}

	if !hasEntries {
		if multiline {
			insertAt = protocol.Position{Line: uint32(closeLine), Character: 0}
			insertText = entryIndent + entryText + ",\n"
		} else {
			insertText = " " + entryText + " "
		}
	} else {
		if multiline {
			if trailingComma {
				insertAt = protocol.Position{Line: uint32(closeLine), Character: 0}
				insertText = entryIndent + entryText + ",\n"
			} else {
				appendAt, ok := mapEntryAppendPosition(text, closeIndex)
				if !ok {
					return protocol.Range{}, "", false
				}
				insertAt = appendAt
				insertText = ",\n" + entryIndent + entryText + ","
			}
		} else {
			if trailingComma {
				insertText = " " + entryText
			} else {
				insertText = ", " + entryText
			}
		}
	}

	return protocol.Range{Start: insertAt, End: insertAt}, insertText, true
}

func mapEntryAppendPosition(text string, closeBraceIndex int) (protocol.Position, bool) {
	_, index, ok := previousNonWhitespaceBeforeIndex(text, closeBraceIndex)
	if !ok {
		return protocol.Position{}, false
	}
	return positionForIndex(text, index+1)
}

func mapEntryListHasTrailingComma(text string, closeBraceIndex int) bool {
	ch, _, ok := previousNonWhitespaceBeforeIndex(text, closeBraceIndex)
	return ok && ch == ','
}

func previousNonWhitespaceBeforeIndex(text string, index int) (byte, int, bool) {
	if index < 0 {
		return 0, 0, false
	}
	if index > len(text) {
		index = len(text)
	}

	for i := index - 1; i >= 0; i-- {
		ch := text[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			continue
		}
		return ch, i, true
	}

	return 0, 0, false
}

func mapEntryIndentBetweenBraces(text string, openLine, closeLine int, baseIndent string) string {
	for line := openLine + 1; line <= closeLine; line++ {
		current := lineAt(text, line)
		trimmed := strings.TrimSpace(current)
		if trimmed == "" || strings.HasPrefix(trimmed, "}") {
			continue
		}
		indent := leadingWhitespace(current)
		if indent != "" {
			return indent
		}
	}

	if strings.Contains(baseIndent, "\t") {
		return baseIndent + "\t"
	}
	return baseIndent + "  "
}

func mapBracesInRange(text string, r protocol.Range) (int, int, bool) {
	start, end, ok := rangeIndexesInText(text, r)
	if !ok || start < 0 || end < start || end > len(text) {
		return 0, 0, false
	}

	segment := text[start:end]
	openRel := strings.IndexByte(segment, '{')
	if openRel < 0 {
		return 0, 0, false
	}
	closeRel := strings.LastIndexByte(segment, '}')
	if closeRel < 0 || closeRel < openRel {
		return 0, 0, false
	}

	return start + openRel, start + closeRel, true
}
