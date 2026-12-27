package parser

import (
	"strings"
	"sync/atomic"
)

// AttributeValueAndRange extracts and trims an attribute RHS using parser-provided ranges.
func AttributeValueAndRange(text string, attr Attribute) (string, Range, bool) {
	valueRange := attr.ValueRange
	if valueRange.Start.Line < 0 || valueRange.End.Line < 0 {
		return "", Range{}, false
	}

	lines := splitLines(text)
	if valueRange.Start.Line >= len(lines) || valueRange.End.Line >= len(lines) {
		return "", Range{}, false
	}

	raw := ExtractTextForRange(lines, valueRange)

	// Some malformed intermediate edits can collapse ValueRange on a single line,
	// even when the attribute spans multiple lines. In that case, fall back to the
	// full attribute range and slice RHS from the first '=' token.
	if valueRange.Start.Line == valueRange.End.Line && attr.Range.Start.Line != attr.Range.End.Line {
		if fallbackRaw, fallbackRange, ok := attributeRHSFromAttrRange(lines, attr.Range); ok {
			raw = fallbackRaw
			valueRange = fallbackRange
		}
	}

	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", Range{}, false
	}

	return raw, valueRange, true
}

// lastSplit keeps the lines of the last text: analyzing a document reads all its values one by one.
var lastSplit atomic.Pointer[struct {
	text  string
	lines []string
}]

// splitLines returns the lines of text. The result is shared and must not be modified.
func splitLines(text string) []string {
	if last := lastSplit.Load(); last != nil && last.text == text {
		return last.lines
	}
	split := &struct {
		text  string
		lines []string
	}{text, strings.Split(text, "\n")}
	lastSplit.Store(split)
	return split.lines
}

func attributeRHSFromAttrRange(lines []string, attrRange Range) (string, Range, bool) {
	if attrRange.Start.Line < 0 || attrRange.End.Line < 0 || attrRange.Start.Line >= len(lines) || attrRange.End.Line >= len(lines) {
		return "", Range{}, false
	}

	startLine := attrRange.Start.Line
	line := lines[startLine]
	startChar := clampInt(attrRange.Start.Character, 0, len(line))
	lineSuffix := line[startChar:]
	eqRel := strings.Index(lineSuffix, "=")
	if eqRel < 0 {
		return "", Range{}, false
	}

	rhsStartChar := startChar + eqRel + 1
	rhsRange := Range{
		Start: Position{Line: startLine, Character: rhsStartChar},
		End:   attrRange.End,
	}

	raw := ExtractTextForRange(lines, rhsRange)
	return raw, rhsRange, true
}

// ExtractTextForRange returns source text for a range.
func ExtractTextForRange(lines []string, r Range) string {
	if r.Start.Line == r.End.Line {
		line := lines[r.Start.Line]
		start := clampInt(r.Start.Character, 0, len(line))
		end := clampInt(r.End.Character+1, start, len(line))
		return line[start:end]
	}

	var b strings.Builder
	startLine := clampInt(r.Start.Line, 0, len(lines)-1)
	endLine := clampInt(r.End.Line, startLine, len(lines)-1)

	b.WriteString(lines[startLine][clampInt(r.Start.Character, 0, len(lines[startLine])):])
	for i := startLine + 1; i < endLine; i++ {
		b.WriteByte('\n')
		b.WriteString(lines[i])
	}
	b.WriteByte('\n')
	endText := lines[endLine]
	b.WriteString(endText[:clampInt(r.End.Character+1, 0, len(endText))])
	return b.String()
}
