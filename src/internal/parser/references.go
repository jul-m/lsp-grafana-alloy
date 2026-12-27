package parser

import (
	"regexp"
	"strings"
)

var quotePattern = regexp.MustCompile(`(?s)"[^"]*"|'[^']*'`)
var refPattern = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_.-]*\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)`)
var identifierRefPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z0-9_-]+)*$`)

func IsBuiltinConstantReference(v string) bool {
	v = strings.TrimSpace(v)
	_, ok := BuiltinConstantByName(v)
	return ok
}

// StripInlineComment removes Alloy-style inline comments from a snippet.
func StripInlineComment(v string) string {
	inDouble := false
	inBacktick := false
	escaped := false
	for i := 0; i < len(v); i++ {
		ch := v[i]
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
		switch ch {
		case '"':
			inDouble = true
		case '`':
			inBacktick = true
		case '#':
			return strings.TrimSpace(v[:i])
		case '/':
			if i+1 < len(v) && v[i+1] == '/' {
				return strings.TrimSpace(v[:i])
			}
			if i+1 < len(v) && v[i+1] == '*' {
				return strings.TrimSpace(v[:i])
			}
		}
	}
	return strings.TrimSpace(v)
}

// IsIdentifierOrReference reports whether v looks like an Alloy identifier or dotted reference.
func IsIdentifierOrReference(v string) bool {
	v = strings.TrimSpace(v)
	return identifierRefPattern.MatchString(v)
}

// IsResolvableReference reports whether v looks like a reference that should be resolved against a block export.
func IsResolvableReference(v string) bool {
	v = strings.TrimSpace(v)
	return identifierRefPattern.MatchString(v) && strings.Count(v, ".") >= 2
}

func isNumberLiteral(v string) bool {
	v = strings.TrimSpace(v)
	return regexp.MustCompile(`^-?\d+(?:\.\d+)?$`).MatchString(v)
}

func looksLikeFunctionCall(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" || !strings.HasSuffix(v, ")") {
		return false
	}
	return strings.Contains(v, "(")
}

func isInlineFunctionCall(v string) bool {
	return looksLikeFunctionCall(v)
}

// IsNumberLiteral reports whether v is a numeric literal.
func IsNumberLiteral(v string) bool {
	return isNumberLiteral(v)
}

// ExtractRefs returns dotted references found in rhs, ignoring quoted strings and inline comments.
func ExtractRefs(rhs string) []string {
	rhs = StripInlineComment(rhs)
	parts := quotePattern.ReplaceAllString(rhs, "")
	matches := refPattern.FindAllStringSubmatch(parts, -1)
	out := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

// BareIdentifierReferenceDiagnostics reports unresolved bare identifiers used as map values.
// Keys starting with "__" are treated as raw string fields and are not flagged here.
func BareIdentifierReferenceDiagnostics(rhs string, rhsRange Range, blocks []Block) []Diagnostic {
	clean := StripInlineComment(rhs)
	lines := strings.Split(clean, "\n")
	var out []Diagnostic
	seen := map[string]bool{}

	for lineIndex, line := range lines {
		inDouble := false
		inBacktick := false
		escaped := false

		for eqIdx := 0; eqIdx < len(line); eqIdx++ {
			ch := line[eqIdx]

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

			if ch == '"' {
				inDouble = true
				continue
			}
			if ch == '`' {
				inBacktick = true
				continue
			}
			if ch != '=' {
				continue
			}

			keyStart := eqIdx - 1
			for keyStart >= 0 && (line[keyStart] == ' ' || line[keyStart] == '\t') {
				keyStart--
			}
			for keyStart >= 0 && line[keyStart] != ',' && line[keyStart] != '{' && line[keyStart] != '[' {
				keyStart--
			}

			keyPart := strings.TrimSpace(line[keyStart+1 : eqIdx])
			keyPart = strings.Trim(keyPart, "\"` \\t")
			if strings.HasPrefix(keyPart, "__") {
				continue
			}

			valueStart := eqIdx + 1
			for valueStart < len(line) && (line[valueStart] == ' ' || line[valueStart] == '\t') {
				valueStart++
			}

			valueEnd := valueStart
			valueInDouble := false
			valueInBacktick := false
			valueEscaped := false
			for valueEnd < len(line) {
				valueChar := line[valueEnd]
				if valueInDouble {
					if valueEscaped {
						valueEscaped = false
						valueEnd++
						continue
					}
					if valueChar == '\\' {
						valueEscaped = true
						valueEnd++
						continue
					}
					if valueChar == '"' {
						valueInDouble = false
					}
					valueEnd++
					continue
				}
				if valueInBacktick {
					if valueChar == '`' {
						valueInBacktick = false
					}
					valueEnd++
					continue
				}
				if valueChar == '"' {
					valueInDouble = true
					valueEnd++
					continue
				}
				if valueChar == '`' {
					valueInBacktick = true
					valueEnd++
					continue
				}
				if valueChar == ',' || valueChar == '}' || valueChar == ']' {
					break
				}
				valueEnd++
			}

			candidate := strings.TrimSpace(line[valueStart:valueEnd])
			candidate = strings.Trim(candidate, ",}] \t")
			if candidate == "" {
				continue
			}
			if strings.HasPrefix(candidate, "\"") || strings.HasPrefix(candidate, "`") {
				continue
			}
			if candidate == "true" || candidate == "false" || candidate == "null" {
				continue
			}
			if IsBuiltinConstantReference(candidate) {
				continue
			}
			if isNumberLiteral(candidate) || isInlineFunctionCall(candidate) {
				continue
			}
			if IsResolvableReference(candidate) {
				// Let the semantic reference stage own diagnostics for dotted
				// component references (existing, missing, and scope-aware checks)
				// to avoid duplicate or contradictory diagnostics here.
				continue
			}
			if !identifierRefPattern.MatchString(candidate) || seen[candidate] {
				continue
			}
			seen[candidate] = true
			if blockOrLabelExists(blocks, candidate) {
				continue
			}

			startLine := rhsRange.Start.Line + lineIndex
			startCharacter := valueStart
			if lineIndex == 0 {
				startCharacter += rhsRange.Start.Character
			}
			endCharacter := startCharacter + len(candidate)

			out = append(out, Diagnostic{
				Severity: 1,
				Message:  "component \"" + candidate + "\" does not exist or is out of scope",
				Range: Range{
					Start: Position{Line: startLine, Character: startCharacter},
					End:   Position{Line: startLine, Character: endCharacter},
				},
			})
		}
	}

	return out
}

func blockOrLabelExists(blocks []Block, candidate string) bool {
	for _, block := range blocks {
		if block.Name == candidate || block.Label == candidate {
			return true
		}
		if blockOrLabelExists(block.Children, candidate) {
			return true
		}
	}
	return false
}
