package lsp

import (
	"regexp"
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
)

var fallbackBlockHeaderPattern = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_.-]*)(?:\s+"([^"]*)")?\s*\{`)

type fallbackBlockHeader struct {
	componentType      string
	label              string
	hasLabel           bool
	componentStartByte int
	componentEndByte   int
	rawEndByte         int
}

type fallbackBlockHeaderOptions struct {
	requireLabel bool
}

type fallbackVirtualTopLevelClose struct {
	declarationLine      int
	insertionLine        int
	insertionLineIsBlank bool
	header               fallbackBlockHeader
}

func isValidFallbackTopLevelDeclaration(sourceLine string, header fallbackBlockHeader) bool {
	if strings.TrimLeft(sourceLine, " \t") != sourceLine {
		return false
	}

	componentType := strings.TrimSpace(header.componentType)
	if componentType == "" {
		return false
	}

	if header.hasLabel {
		return true
	}

	_, ok := parser.TopLevelBlockMetaByName(componentType)
	return ok
}

func shouldInsertVirtualTopLevelClosingBrace(depth int, previousRawLine, sourceLine string, header fallbackBlockHeader) bool {
	if depth <= 0 {
		return false
	}
	if !isValidFallbackTopLevelDeclaration(sourceLine, header) {
		return false
	}

	previous := strings.TrimSpace(previousRawLine)
	return previous == "" || !strings.HasSuffix(previous, "}")
}

func isMissingClosingBraceEOFMessage(message string) bool {
	normalized := strings.ToLower(strings.TrimSpace(message))
	return strings.Contains(normalized, "expected }, got eof")
}

func parseFallbackBlockHeaderWithOptions(line string, options fallbackBlockHeaderOptions) (fallbackBlockHeader, bool) {
	indexes := fallbackBlockHeaderPattern.FindStringSubmatchIndex(line)
	if len(indexes) < 6 {
		return fallbackBlockHeader{}, false
	}

	componentStart := indexes[2]
	componentEnd := indexes[3]
	if componentStart < 0 || componentEnd < componentStart || componentEnd > len(line) {
		return fallbackBlockHeader{}, false
	}

	componentType := strings.TrimSpace(line[componentStart:componentEnd])
	if componentType == "" {
		return fallbackBlockHeader{}, false
	}

	header := fallbackBlockHeader{
		componentType:      componentType,
		componentStartByte: componentStart,
		componentEndByte:   componentEnd,
		rawEndByte:         len(line),
	}

	labelStart := indexes[4]
	labelEnd := indexes[5]
	if labelStart >= 0 && labelEnd >= labelStart && labelEnd <= len(line) {
		header.label = strings.TrimSpace(line[labelStart:labelEnd])
		header.hasLabel = true
	}

	if options.requireLabel && !header.hasLabel {
		return fallbackBlockHeader{}, false
	}

	return header, true
}

func fallbackVirtualTopLevelClosures(text string) []fallbackVirtualTopLevelClose {
	if strings.TrimSpace(text) == "" {
		return nil
	}

	lines := strings.Split(text, "\n")
	depth := 0
	previousRawLine := ""
	events := make([]fallbackVirtualTopLevelClose, 0, len(lines)/8+1)

	for lineIndex, line := range lines {
		raw := parser.StripInlineComment(line)
		header, headerOK := parseFallbackBlockHeaderWithOptions(raw, fallbackBlockHeaderOptions{})
		if headerOK && shouldInsertVirtualTopLevelClosingBrace(depth, previousRawLine, line, header) {
			insertionLine := lineIndex
			insertionLineIsBlank := true
			if lineIndex > 0 {
				insertionLine = lineIndex - 1
			}

			if insertionLine >= 0 && insertionLine < len(lines) && strings.TrimSpace(lines[insertionLine]) == "" {
				for insertionLine > 0 && strings.TrimSpace(lines[insertionLine-1]) == "" {
					insertionLine--
				}
				insertionLineIsBlank = true
			} else {
				insertionLineIsBlank = false
			}

			events = append(events, fallbackVirtualTopLevelClose{
				declarationLine:      lineIndex,
				insertionLine:        insertionLine,
				insertionLineIsBlank: insertionLineIsBlank,
				header:               header,
			})

			if depth > 0 {
				depth--
			}
		}

		forEachBrace(raw, func(_ int, brace byte) bool {
			switch brace {
			case '{':
				depth++
			case '}':
				if depth > 0 {
					depth--
				}
			}
			return true
		})

		previousRawLine = raw
	}

	return events
}

func textWithFallbackVirtualTopLevelClosings(text string) (string, bool) {
	return textWithFallbackVirtualTopLevelClosingsWithPlacement(text, false)
}

func textWithFallbackVirtualTopLevelClosingsEarliestBlank(text string) (string, bool) {
	return textWithFallbackVirtualTopLevelClosingsWithPlacement(text, true)
}

func textWithFallbackVirtualTopLevelClosingsWithPlacement(text string, useEarliestBlank bool) (string, bool) {
	events := fallbackVirtualTopLevelClosures(text)
	if len(events) == 0 {
		return text, false
	}

	lines := strings.Split(text, "\n")
	modified := false

	for _, event := range events {
		insertionLine := event.insertionLine
		if useEarliestBlank && event.insertionLineIsBlank {
			for insertionLine > 0 && strings.TrimSpace(lines[insertionLine-1]) == "" {
				insertionLine--
			}
		}

		if insertionLine < 0 || insertionLine >= len(lines) {
			continue
		}

		line := lines[insertionLine]
		if strings.TrimSpace(line) == "" {
			if strings.TrimSpace(line) != "}" {
				lines[insertionLine] = "}"
				modified = true
			}
			continue
		}

		raw := parser.StripInlineComment(line)
		insertAt := len(raw)
		if insertAt < 0 || insertAt > len(line) {
			insertAt = len(line)
		}

		if strings.HasSuffix(strings.TrimSpace(raw), "}") {
			continue
		}

		lines[insertionLine] = line[:insertAt] + " }" + line[insertAt:]
		modified = true
	}

	if !modified {
		return text, false
	}

	return strings.Join(lines, "\n"), true
}

func forEachFallbackTopLevelBlockHeader(text string, options fallbackBlockHeaderOptions, visit func(lineIndex int, rawLine string, header fallbackBlockHeader) bool) {
	if strings.TrimSpace(text) == "" {
		return
	}

	lines := strings.Split(text, "\n")
	depth := 0
	previousRawLine := ""

	for lineIndex, line := range lines {
		raw := parser.StripInlineComment(line)

		rawHeader, rawHeaderOK := parseFallbackBlockHeaderWithOptions(raw, fallbackBlockHeaderOptions{})
		if rawHeaderOK && shouldInsertVirtualTopLevelClosingBrace(depth, previousRawLine, line, rawHeader) {
			if depth > 0 {
				depth--
			}
		}

		if rawHeaderOK && depth == 0 && isValidFallbackTopLevelDeclaration(line, rawHeader) {
			header := rawHeader
			if !options.requireLabel || header.hasLabel {
				if !visit(lineIndex, raw, header) {
					return
				}
			}
		}

		forEachBrace(raw, func(_ int, brace byte) bool {
			switch brace {
			case '{':
				depth++
			case '}':
				if depth > 0 {
					depth--
				}
			}
			return true
		})

		previousRawLine = raw
	}
}
