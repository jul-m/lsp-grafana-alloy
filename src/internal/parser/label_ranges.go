package parser

import "strings"

// LabelRangeFromHeader locates the quoted label content in a block header.
func LabelRangeFromHeader(block Block, source string) (Range, bool) {
	if block.Label == "" {
		return Range{}, false
	}
	lines := strings.Split(source, "\n")
	lineIndex := block.NameRange.Start.Line
	if lineIndex < 0 || lineIndex >= len(lines) {
		return Range{}, false
	}
	line := lines[lineIndex]
	searchStart := block.NameRange.End.Character
	if searchStart < 0 || searchStart >= len(line) {
		return Range{}, false
	}
	segment := line[searchStart:]
	openQuote := strings.Index(segment, "\"")
	if openQuote < 0 {
		return Range{}, false
	}
	closeQuote := strings.Index(segment[openQuote+1:], "\"")
	if closeQuote < 0 {
		return Range{}, false
	}
	startChar := searchStart + openQuote + 1
	endChar := startChar + closeQuote
	if endChar <= startChar {
		return Range{}, false
	}
	return Range{
		Start: Position{Line: lineIndex, Character: startChar},
		End:   Position{Line: lineIndex, Character: endChar},
	}, true
}
