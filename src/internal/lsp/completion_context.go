package lsp

// completion_context.go provides helpers that determine the semantic context at
// the cursor position for autocompletion purposes.
//
// Context detection is split into two complementary strategies:
//  1. Parser-tree traversal (accurate when the file is syntactically valid).
//  2. Textual brace-stack reconstruction (fallback for partially-invalid files).
//
// All text-position utilities consumed by the completion handler also live here
// to keep position arithmetic in a single place.

import (
	"regexp"
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
)

// ---------------------------------------------------------------------------
// Regex patterns used by context detection
// ---------------------------------------------------------------------------

var topLevelPrefixPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*(?:\s+"[^"]*")?$`)
var rhsValueContextPattern = regexp.MustCompile(`=\s*\S*$`)

// ---------------------------------------------------------------------------
// Parser-tree context detection
// ---------------------------------------------------------------------------

// contextPathInParserFile returns the nested component path at (cursorLine, cursorChar)
// by walking the live parser AST. Returns nil when the cursor is not inside any block.
func contextPathInParserFile(file *parser.File, cursorLine, cursorChar int) []string {
	if file == nil {
		return nil
	}
	path, _ := contextPathInParserBlocks(file.Blocks, cursorLine, cursorChar)
	return stripDeclarePrefix(path)
}

// stripDeclarePrefix makes a path relative to the innermost enclosing declare or
// foreach template: their body is a module scope that behaves like the top level.
func stripDeclarePrefix(path []string) []string {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == "declare" || (path[i] == "template" && i > 0 && path[i-1] == "foreach") {
			return path[i+1:]
		}
	}
	return path
}

// contextPathInParserBlocks is the recursive helper for contextPathInParserFile.
func contextPathInParserBlocks(blocks []parser.Block, cursorLine, cursorChar int) ([]string, bool) {
	for _, block := range blocks {
		if !rangeContainsPosition(block.Range, cursorLine, cursorChar) {
			continue
		}
		childPath, found := contextPathInParserBlocks(block.Children, cursorLine, cursorChar)
		path := []string{block.Name}
		if found {
			path = append(path, childPath...)
		}
		return path, true
	}
	return nil, false
}

// ---------------------------------------------------------------------------
// Textual (fallback) context detection
// ---------------------------------------------------------------------------

// inferBlockContextFromEmptyBlock scans the text up to (cursorLine, cursorChar)
// and rebuilds the open-block stack by counting braces. This is used when the
// parser yields no context (e.g. the user is actively typing and the file is
// temporarily incomplete).
//
// It delegates to forEachBrace so that braces inside strings or comments are
// correctly ignored.
func inferBlockContextFromEmptyBlock(text string, cursorLine, cursorChar int) []string {
	return stripDeclarePrefix(inferBlockContextFromEmptyBlockRaw(text, cursorLine, cursorChar))
}

func inferBlockContextFromEmptyBlockRaw(text string, cursorLine, cursorChar int) []string {
	lines := strings.Split(text, "\n")
	if cursorLine < 0 || cursorLine >= len(lines) {
		lspDebugf("inferBlockContextFromEmptyBlock: cursor out of range (line=%d, len=%d)", cursorLine, len(lines))
		return nil
	}

	stack := []string{}
	depth := 0
	previousRawLine := ""
	for i := 0; i <= cursorLine; i++ {
		line := lines[i]
		if i == cursorLine {
			if cursorChar < 0 {
				cursorChar = 0
			}
			if cursorChar > len(line) {
				cursorChar = len(line)
			}
			line = line[:cursorChar]
		}

		raw := parser.StripInlineComment(line)
		header, hasHeader := parseFallbackBlockHeaderWithOptions(raw, fallbackBlockHeaderOptions{})
		if hasHeader && shouldInsertVirtualTopLevelClosingBrace(depth, previousRawLine, line, header) {
			if depth > 0 {
				depth--
			}
			if len(stack) > 0 {
				popped := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				lspDebugf("inferBlockContextFromEmptyBlock: applied virtual '}' on line %d, popped=%q, stack=%v", i, popped, stack)
			} else {
				lspDebugf("inferBlockContextFromEmptyBlock: applied virtual '}' on line %d", i)
			}
		}

		// Use forEachBrace so that { or } inside strings/comments are ignored.
		forEachBrace(raw, func(idx int, brace byte) bool {
			switch brace {
			case '{':
				depth++
				prefix := raw[:idx+1]
				if path := extractBlockPathFromLine(prefix); len(path) > 0 {
					stack = append(stack, path[0])
					lspDebugf("inferBlockContextFromEmptyBlock: found '{' on line %d, blockType=%q, stack=%v", i, path[0], stack)
				}
			case '}':
				if depth > 0 {
					depth--
				}
				if len(stack) > 0 {
					popped := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					lspDebugf("inferBlockContextFromEmptyBlock: found '}' on line %d, popped=%q, stack=%v", i, popped, stack)
				}
			}
			return true
		})

		previousRawLine = raw
	}

	if len(stack) == 0 {
		lspDebugf("inferBlockContextFromEmptyBlock: final stack is empty, returning nil")
		return nil
	}
	out := make([]string, len(stack))
	copy(out, stack)
	lspDebugf("inferBlockContextFromEmptyBlock: final stack=%v", out)
	return out
}

// extractBlockPathFromLine parses a partial line like `prometheus.scrape "label" {`
// and returns the component type name as a single-element slice.
func extractBlockPathFromLine(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimRight(line, "{ \t")
	if line == "" {
		return nil
	}

	parts := strings.FieldsFunc(line, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '"'
	})
	if len(parts) == 0 {
		return nil
	}

	blockType := parts[0]
	if blockType != "" {
		return []string{blockType}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Top-level prefix detection
// ---------------------------------------------------------------------------

// looksLikeTopLevelPrefix returns true when lineBeforeCursor starts at column 0
// and looks like the beginning of a top-level block declaration (e.g. "prometheus" or
// `prometheus.scrape "myLabel"`).
func looksLikeTopLevelPrefix(lineBeforeCursor string) bool {
	if strings.TrimLeft(lineBeforeCursor, "\t ") != lineBeforeCursor {
		return false
	}
	trimmed := strings.TrimSpace(lineBeforeCursor)
	if trimmed == "" {
		return false
	}
	return topLevelPrefixPattern.MatchString(trimmed)
}

// shouldPreferTopLevelCompletion returns true when the cursor is at a position
// where top-level block suggestions should take priority over block-interior
// suggestions.
func shouldPreferTopLevelCompletion(lineBeforeCursor string, parserContext, inferredContext []string) bool {
	if len(parserContext) != 0 {
		lspDebugf("shouldPreferTopLevelCompletion: parserContext not empty, returning false")
		return false
	}
	trimmed := strings.TrimSpace(lineBeforeCursor)
	if trimmed == "" {
		if len(lineBeforeCursor) == 0 {
			lspDebugf("shouldPreferTopLevelCompletion: blank at column 0, returning true")
			return true
		}
		if len(inferredContext) != 0 {
			lspDebugf("shouldPreferTopLevelCompletion: blank but indented with inferredContext, returning false")
			return false
		}
		lspDebugf("shouldPreferTopLevelCompletion: trimmed empty without inferredContext, returning true")
		return true
	}
	if len(inferredContext) != 0 {
		lspDebugf("shouldPreferTopLevelCompletion: inferredContext not empty, returning false")
		return false
	}
	result := looksLikeTopLevelPrefix(lineBeforeCursor)
	lspDebugf("shouldPreferTopLevelCompletion: looksLikeTopLevelPrefix=%v", result)
	return result
}

// contextPathWithBlankedLine reparses text with the current line blanked out and
// returns the parser context at that blank position. This is a fallback for the
// case where typing a bare prefix on an otherwise empty line causes the live
// parser tree to lose the surrounding block context.
func contextPathWithBlankedLine(text string, cursorLine int) []string {
	lines := strings.Split(text, "\n")
	if cursorLine < 0 || cursorLine >= len(lines) {
		return nil
	}

	blanked := append([]string(nil), lines...)
	blanked[cursorLine] = ""
	reparsed := parser.Parse("completion-context.alloy", strings.Join(blanked, "\n"))
	if reparsed == nil {
		return nil
	}
	return contextPathInParserFile(reparsed, cursorLine, 0)
}

// ---------------------------------------------------------------------------
// Text-position utilities
// ---------------------------------------------------------------------------

// textBeforePosition returns all text in the document up to (line, character).
func textBeforePosition(text string, line, character int) string {
	if line < 0 {
		return ""
	}
	if !lineExists(text, line) {
		line = lastLineIndex(text)
		character = 1 << 30
	}

	index, ok := indexForPosition(text, line, character)
	if !ok {
		return ""
	}
	if index < 0 || index > len(text) {
		return ""
	}

	return text[:index]
}

// textAfterPosition returns all text in the document from (line, character) onwards.
func textAfterPosition(text string, line, character int) string {
	if line < 0 || !lineExists(text, line) {
		return ""
	}

	index, ok := indexForPosition(text, line, character)
	if !ok {
		return ""
	}
	if index < 0 || index > len(text) {
		return ""
	}

	return text[index:]
}

// ---------------------------------------------------------------------------
// Value / assignment context detection
// ---------------------------------------------------------------------------

// compositeAwareAssignmentIndex scans backwards through beforeCursor handling
// brace depth and returns the index of the `=` that introduced the current value
// context. This is used to correctly find the RHS prefix even inside nested
// list/map literals.
func compositeAwareAssignmentIndex(beforeCursor string) (int, bool) {
	depth := 0
	inQuotes := false
	for i := len(beforeCursor) - 1; i >= 0; i-- {
		c := beforeCursor[i]
		if c == '"' {
			if i == 0 || beforeCursor[i-1] != '\\' {
				inQuotes = !inQuotes
			}
			continue
		}
		if inQuotes {
			continue
		}
		switch c {
		case '}':
			depth++
		case ']':
			depth++
		case '{':
			depth--
		case '[':
			depth--
		case '=':
			if depth < 0 {
				return i, true
			}
		}
	}
	return 0, false
}

// valueContextPrefix returns the text between the last `=` and the cursor,
// which is the prefix the user has typed for the current attribute value.
func valueContextPrefix(beforeCursor string) string {
	if inOpenCompositeValue(beforeCursor) {
		if eq, ok := compositeAwareAssignmentIndex(beforeCursor); ok {
			return beforeCursor[eq+1:]
		}
	}

	eq := strings.LastIndex(beforeCursor, "=")
	if eq < 0 {
		return ""
	}
	return beforeCursor[eq+1:]
}

// isValueContext reports whether the cursor is positioned inside an attribute
// value (right-hand side of `=`), including multiline lists and maps.
func isValueContext(beforeCursor, lineBeforeCursor string) bool {
	lastLine := beforeCursor
	if nl := strings.LastIndex(beforeCursor, "\n"); nl >= 0 {
		lastLine = beforeCursor[nl+1:]
	}
	if rhsValueContextPattern.MatchString(lastLine) {
		return true
	}
	eq := strings.LastIndex(lineBeforeCursor, "=")
	if eq >= 0 {
		// Keep value completion active when the cursor is on an empty RHS
		// (e.g. "values = ") so literals like {} and [] are suggested.
		rhs := lineBeforeCursor[eq+1:]
		if strings.TrimSpace(rhs) == "" {
			return true
		}
	}

	// Inside a composite literal (list/map), we are always in value context.
	return inOpenCompositeValue(beforeCursor)
}

// attrNameBefore extracts the attribute name immediately before the `=` sign
// at the current cursor position, handling multiline composites correctly.
func attrNameBefore(beforeCursor, lineBeforeCursor string) string {
	if inOpenCompositeValue(beforeCursor) {
		if eq, ok := compositeAwareAssignmentIndex(beforeCursor); ok {
			left := strings.TrimSpace(beforeCursor[:eq])
			if left == "" {
				return ""
			}
			end := len(left) - 1
			for end >= 0 && isWordChar(left[end]) {
				end--
			}
			if end+1 >= len(left) {
				return ""
			}
			return left[end+1:]
		}
		return ""
	}

	return attrNameFromLine(lineBeforeCursor)
}

// attrNameFromLine extracts the attribute name from a single line with a `=`.
func attrNameFromLine(line string) string {
	eq := strings.LastIndex(line, "=")
	if eq < 0 {
		return ""
	}
	left := strings.TrimSpace(line[:eq])
	if left == "" {
		return ""
	}
	end := len(left) - 1
	for end >= 0 && isWordChar(left[end]) {
		end--
	}
	if end+1 >= len(left) {
		return ""
	}
	return left[end+1:]
}

// inOpenCompositeValue reports whether beforeCursor ends inside an unclosed
// `{…}` or `[…]` that is itself the right-hand side of an assignment.
func inOpenCompositeValue(beforeCursor string) bool {
	braceCount := 0
	bracketCount := 0
	for i := len(beforeCursor) - 1; i >= 0; i-- {
		c := beforeCursor[i]
		switch c {
		case '}':
			braceCount++
		case '{':
			if braceCount > 0 {
				braceCount--
			} else {
				return isPrecededByRHSToken(beforeCursor[:i])
			}
		case ']':
			bracketCount++
		case '[':
			if bracketCount > 0 {
				bracketCount--
			} else {
				return isPrecededByRHSToken(beforeCursor[:i])
			}
		}
	}
	return false
}

// isPrecededByRHSToken returns true when the last non-whitespace byte before
// prefix is a token that introduces a value context (`=`, `[`, `{`, `,`, `:`).
func isPrecededByRHSToken(prefix string) bool {
	for j := len(prefix) - 1; j >= 0; j-- {
		c := prefix[j]
		switch c {
		case ' ', '\t', '\n', '\r':
			continue
		case '=', '[', '{', ',', ':':
			return true
		default:
			return false
		}
	}
	return false
}
