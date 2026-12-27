// Package lsp implements the Grafana Alloy Language Server Protocol handlers.
package lsp

// text_scan.go provides low-level text scanning utilities used by both the
// completion engine and the fallback block recovery logic.
//
// These helpers operate at the character level and are aware of Alloy string
// literals and comment syntax so brace / bracket counting stays correct even
// when a source file contains "{" or "}" inside a quoted string or a comment.

// scanOutsideStringsAndComments iterates over every byte of text that is NOT
// inside a double-quoted string, back-tick string, line comment (//), or block
// comment (/* */). For each such byte the visitor is called with its index and
// value. Returning false from the visitor stops the scan early.
func scanOutsideStringsAndComments(text string, visit func(index int, ch byte) bool) {
	inDouble := false
	inBacktick := false
	inLineComment := false
	inBlockComment := false
	escaped := false

	for i := 0; i < len(text); i++ {
		ch := text[i]

		if inLineComment {
			if ch == '\n' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			if ch == '*' && i+1 < len(text) && text[i+1] == '/' {
				inBlockComment = false
				i++
			}
			continue
		}
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inBacktick {
			if ch == '`' {
				inBacktick = false
			}
			continue
		}

		if ch == '/' && i+1 < len(text) {
			next := text[i+1]
			if next == '/' {
				inLineComment = true
				i++
				continue
			}
			if next == '*' {
				inBlockComment = true
				i++
				continue
			}
		}

		if ch == '"' {
			inDouble = true
			continue
		}
		if ch == '`' {
			inBacktick = true
			continue
		}

		if !visit(i, ch) {
			return
		}
	}
}

// forEachBrace calls visit for every '{' or '}' character that is outside of
// string literals and comments. Returning false from the visitor stops the
// iteration early.
func forEachBrace(text string, visit func(index int, brace byte) bool) {
	scanOutsideStringsAndComments(text, func(i int, ch byte) bool {
		if ch != '{' && ch != '}' {
			return true
		}
		return visit(i, ch)
	})
}
