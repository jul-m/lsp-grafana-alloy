package lsp

import (
	"sort"
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func innermostBlockAtPosition(blocks []parser.Block, line, char int) (parser.Block, bool) {
	for _, block := range blocks {
		if !(rangeContainsPosition(block.Range, line, char) || rangeContainsPosition(block.NameRange, line, char)) {
			continue
		}
		if child, ok := innermostBlockAtPosition(block.Children, line, char); ok {
			return child, true
		}
		return block, true
	}
	return parser.Block{}, false
}

func blockClosingLine(lines []string, block parser.Block) (int, bool) {
	if len(lines) == 0 {
		return 0, false
	}
	start := block.Range.Start.Line
	if start < 0 {
		start = 0
	}
	end := block.Range.End.Line
	if end >= len(lines) {
		end = len(lines) - 1
	}
	if end < start {
		end = start
	}

	for i := end; i >= start; i-- {
		if strings.Contains(lines[i], "}") {
			return i, true
		}
	}
	return 0, false
}

func blockEntryIndent(lines []string, block parser.Block, closingLine int) string {
	baseIndent := ""
	typeLine := block.NameRange.Start.Line
	if typeLine >= 0 && typeLine < len(lines) {
		baseIndent = leadingWhitespace(lines[typeLine])
	}

	if closingLine >= 0 && closingLine < len(lines) {
		closingIndent := leadingWhitespace(lines[closingLine])
		if closingIndent != "" && baseIndent == "" {
			baseIndent = closingIndent
		}
	}

	indentUnit := indentUnitFromBlockEntries(lines, block, baseIndent)
	return baseIndent + indentUnit
}

func indentUnitFromBlockEntries(lines []string, block parser.Block, baseIndent string) string {
	if strings.Contains(baseIndent, "\t") {
		return "\t"
	}

	best := ""
	considerIndent := func(line int) {
		if line < 0 || line >= len(lines) {
			return
		}
		indent := leadingWhitespace(lines[line])
		if indent == "" {
			return
		}
		indent = strings.TrimPrefix(indent, baseIndent)
		if indent == "" {
			return
		}
		if strings.Contains(indent, "\t") {
			best = "\t"
			return
		}
		if best == "\t" {
			return
		}
		if best == "" || len(indent) < len(best) {
			best = indent
		}
	}

	for _, attr := range block.Attributes {
		considerIndent(attr.Range.Start.Line)
		if best == "\t" {
			return best
		}
	}
	for _, child := range block.Children {
		considerIndent(child.NameRange.Start.Line)
		if best == "\t" {
			return best
		}
	}

	if best != "" {
		return best
	}
	return "  "
}

func leadingWhitespace(line string) string {
	idx := firstNonWhitespace(line)
	if idx <= 0 {
		return ""
	}
	return line[:idx]
}

func firstNonWhitespace(line string) int {
	for i := 0; i < len(line); i++ {
		if line[i] != ' ' && line[i] != '\t' {
			return i
		}
	}
	if len(line) == 0 {
		return 0
	}
	return len(line)
}

func applyTextEdit(text string, r protocol.Range, newText string) (string, bool) {
	start, end, ok := rangeIndexesInText(text, r)
	if !ok {
		return "", false
	}

	return text[:start] + newText + text[end:], true
}

func rangesOverlap(a, b protocol.Range) bool {
	if a.End.Line < b.Start.Line || b.End.Line < a.Start.Line {
		return false
	}
	if a.End.Line == b.Start.Line && a.End.Character <= b.Start.Character {
		return false
	}
	if b.End.Line == a.Start.Line && b.End.Character <= a.Start.Character {
		return false
	}
	return true
}

func allowedNestedBlocksAt(doc *document, line, char int) []string {
	if doc == nil || doc.file == nil {
		return nil
	}
	ctx := contextPathInParserFile(doc.file, line, char)
	if len(ctx) == 0 {
		ctx = inferBlockContextFromEmptyBlock(doc.text, line, char)
	}
	if len(ctx) < 2 {
		return nil
	}
	component := ctx[0]
	parentScope := parser.PathKey(ctx[1 : len(ctx)-1])
	attrs := doc.schemaAt(line, char).ResolvedAttrsForScope(component, parentScope)
	if attrs == nil {
		return nil
	}
	out := make([]string, 0)
	for name, info := range attrs {
		if info.IsBlock {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func allowedAttributesAt(doc *document, line, char int) []string {
	if doc == nil || doc.file == nil {
		return nil
	}
	ctx := contextPathInParserFile(doc.file, line, char)
	if len(ctx) == 0 {
		ctx = inferBlockContextFromEmptyBlock(doc.text, line, char)
	}
	if len(ctx) == 0 {
		return nil
	}
	component, scopeKey := scopeForContext(ctx)
	attrs := doc.schemaAt(line, char).ResolvedAttrsForScope(component, scopeKey)
	if attrs == nil {
		return nil
	}
	out := make([]string, 0, len(attrs))
	for name := range attrs {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func textInLSPRange(text string, r protocol.Range) string {
	if int(r.Start.Line) != int(r.End.Line) {
		return ""
	}
	value, ok := textInRange(text, r)
	if !ok || value == "" {
		return ""
	}
	return value
}

func textInRange(text string, r protocol.Range) (string, bool) {
	start, end, ok := rangeIndexesInText(text, r)
	if !ok {
		return "", false
	}

	return text[start:end], true
}

func findTokenRangeInLSPRange(text string, r protocol.Range, token string) (protocol.Range, bool) {
	if token == "" {
		return protocol.Range{}, false
	}

	start, end, ok := rangeIndexesInText(text, r)
	if !ok {
		return protocol.Range{}, false
	}

	segment := text[start:end]
	idx := strings.Index(segment, token)
	if idx < 0 {
		return protocol.Range{}, false
	}

	from := start + idx
	to := from + len(token)
	fromPos, ok := positionForIndex(text, from)
	if !ok {
		return protocol.Range{}, false
	}
	toPos, ok := positionForIndex(text, to)
	if !ok {
		return protocol.Range{}, false
	}

	return protocol.Range{
		Start: fromPos,
		End:   toPos,
	}, true
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	dp := make([]int, lb+1)
	for j := range dp {
		dp[j] = j
	}
	for i := 1; i <= la; i++ {
		prev := dp[0]
		dp[0] = i
		for j := 1; j <= lb; j++ {
			tmp := dp[j]
			if a[i-1] == b[j-1] {
				dp[j] = prev
			} else {
				dp[j] = 1 + min3(prev, dp[j], dp[j-1])
			}
			prev = tmp
		}
	}
	return dp[lb]
}

func min3(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}
