package parser

import (
	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/parser"
	"github.com/grafana/alloy/syntax/token"
)

// isComputedValue reports whether an expression only has a type once evaluated, such as an index, an
// operation or a field of a function result. Checking such a value against a type would be a guess.
func isComputedValue(expression string) bool {
	expr, err := parser.ParseExpression(expression)
	if err != nil {
		return false
	}
	for {
		paren, ok := expr.(*ast.ParenExpr)
		if !ok {
			break
		}
		expr = paren.Inner
	}
	switch e := expr.(type) {
	case *ast.IndexExpr, *ast.BinaryExpr:
		return true
	case *ast.UnaryExpr:
		literal, ok := e.Value.(*ast.LiteralExpr)
		return !ok || (literal.Kind != token.NUMBER && literal.Kind != token.FLOAT)
	case *ast.AccessExpr:
		// component.label.export is a reference; anything else, like f().x or a[0].x, is computed.
		for {
			switch inner := e.Value.(type) {
			case *ast.AccessExpr:
				e = inner
				continue
			case *ast.IdentifierExpr:
				return false
			}
			return true
		}
	}
	return false
}

// blankStringsAndComments replaces the content of strings and comments with spaces, keeping offsets.
// It works on incomplete text, unlike the Alloy parser.
func blankStringsAndComments(text string, blankStrings bool) string {
	out := []byte(text)
	blank := func(from, to int) {
		for i := from; i < to && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	for i := 0; i < len(text); {
		end := i + 1
		switch {
		case text[i] == '"' || text[i] == '`':
			for end < len(text) && text[end] != text[i] {
				if text[i] == '"' && text[end] == '\n' {
					break // unterminated: a double-quoted string never spans lines
				}
				if text[i] == '"' && text[end] == '\\' {
					end++
				}
				end++
			}
			end++
			if blankStrings {
				blank(i, end)
			}
		case text[i] == '/' && end < len(text) && text[end] == '/':
			for end < len(text) && text[end] != '\n' {
				end++
			}
			blank(i, end)
		case text[i] == '/' && end < len(text) && text[end] == '*':
			for end++; end < len(text) && (text[end-1] != '*' || text[end] != '/' || end < i+3); {
				end++
			}
			end++
			blank(i, end)
		}
		i = end
	}
	return string(out)
}
