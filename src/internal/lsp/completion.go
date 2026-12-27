package lsp

import (
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// ---------------------------------------------------------------------------
// Built-in functions
// ---------------------------------------------------------------------------

var builtinFunctions = parser.BuiltinFunctionList()

// ---------------------------------------------------------------------------
// Completion handler entry point
// ---------------------------------------------------------------------------

func (h *Handler) completion(_ *glsp.Context, params *protocol.CompletionParams) (any, error) {
	doc, ok := h.store.get(string(params.TextDocument.URI))
	if !ok {
		return nil, nil
	}

	ideConfig := h.getIDEConfig()
	var triggerSuggestCmd *protocol.Command
	if ideConfig.TriggerSuggestCommand != nil {
		triggerSuggestCmd = &protocol.Command{
			Title:   "Suggest",
			Command: *ideConfig.TriggerSuggestCommand,
		}
	}

	line := int(params.Position.Line)
	char := int(params.Position.Character)
	lineText := lineAt(doc.text, line)
	if char < 0 {
		char = 0
	}
	if char > len(lineText) {
		char = len(lineText)
	}
	lineBeforeCursor := lineText[:char]
	lineAfterCursor := lineText[char:]
	trimmed := strings.TrimSpace(lineBeforeCursor)
	documentBeforeCursor := textBeforePosition(doc.text, line, char)
	triggerCharacter := ""

	if params.Context != nil && params.Context.TriggerKind == protocol.CompletionTriggerKindTriggerCharacter && params.Context.TriggerCharacter != nil {
		tc := *params.Context.TriggerCharacter
		triggerCharacter = tc
		if tc == "\n" {
			if line > 0 {
				// Strip comments and spaces to find real end character
				prevRaw := parser.StripInlineComment(lineAt(doc.text, line-1))
				prevLineText := strings.TrimSpace(prevRaw)
				if !strings.HasSuffix(prevLineText, "{") && !strings.HasSuffix(prevLineText, "[") && !strings.HasSuffix(prevLineText, ",") && !strings.Contains(prevLineText, "=") {
					return nil, nil
				}
			} else {
				return nil, nil
			}
		} else if tc == " " {
			// Keep completion active if we just typed a space after '=', ',' or '['
			if !strings.HasSuffix(lineBeforeCursor, ", ") && !strings.HasSuffix(lineBeforeCursor, "= ") && !strings.HasSuffix(lineBeforeCursor, "[ ") {
				// We also want to keep completion active if we just typed a space after a top-level block component prefix
				if !looksLikeTopLevelPrefix(lineBeforeCursor) {
					return nil, nil
				}
			}
		} else if tc == "," || tc == "[" {
			return nil, nil
		}
	}

	lspDebugf("completion: line=%d, char=%d, lineText=%q, lineBeforeCursor=%q", line, char, lineText, lineBeforeCursor)

	// Alloy parser context is always fresh; use it to detect top-level vs nested.
	parserContext := contextPathInParserFile(doc.file, line, char)
	if len(parserContext) == 0 {
		if char > 0 {
			if previousContext := contextPathInParserFile(doc.file, line, char-1); len(previousContext) > 0 {
				parserContext = previousContext
			}
		}
		if len(parserContext) == 0 && line > 0 {
			previousLineText := lineAt(doc.text, line-1)
			previousLineChar := len(previousLineText)
			if previousLineChar > 0 {
				previousLineChar--
			}
			if previousContext := contextPathInParserFile(doc.file, line-1, previousLineChar); len(previousContext) > 0 {
				parserContext = previousContext
			}
		}
		if len(parserContext) == 0 && strings.TrimSpace(lineBeforeCursor) != "" {
			if recoveredContext := contextPathWithBlankedLine(doc.text, line); len(recoveredContext) > 0 {
				parserContext = recoveredContext
			}
		}
	}
	word := wordAt(doc.text, line, char)

	lspDebugf("completion: parserContext=%v, word=%q", parserContext, word)

	// Prefer parser context. If empty during intermediate edits, infer context from
	// the textual open-block stack.
	contextPath := parserContext

	inValueContext := isValueContext(documentBeforeCursor, lineBeforeCursor)
	lspDebugf("completion: inValueContext=%v", inValueContext)

	// Special handling for nested editing states where parser context can be
	// temporarily empty while the user is typing incomplete lines.
	// Apply inferBlockContextFromEmptyBlock not only for whitespace-only lines,
	// but also when parser context is empty (e.g., after deleting "=").
	inferredContext := inferBlockContextFromEmptyBlock(doc.text, line, char)
	if len(contextPath) == 0 {
		lspDebugf("completion: contextPath empty, inferBlockContextFromEmptyBlock returned=%v", inferredContext)
		contextPath = inferredContext
	}

	// Check shouldPreferTopLevelCompletion AFTER inferring context, so that
	// a valid inferred context will prevent defaulting to top-level suggestions.
	if shouldPreferTopLevelCompletion(lineBeforeCursor, parserContext, inferredContext) {
		lspDebugf("completion: returning topLevelCompletions (shouldPreferTopLevel=true)")
		return completionList(topLevelCompletions(doc, trimmed, lineBeforeCursor, line, char, triggerSuggestCmd)), nil
	}

	if inValueContext {
		attrName := attrNameBefore(documentBeforeCursor, lineBeforeCursor)
		lspDebugf("completion: returning valueCompletions, attrName=%q", attrName)
		items := h.valueCompletions(contextPath, attrName, word, documentBeforeCursor, lineAfterCursor, doc, triggerSuggestCmd, line, char, triggerCharacter)
		lspDebugf("completion: valueCompletions returned %d items", len(items))
		return completionList(items), nil
	}

	if len(contextPath) > 0 {
		lspDebugf("completion: returning attrCompletions, contextPath=%v", contextPath)
		items := h.attrCompletions(doc, contextPath, line, char, trimmed, lineBeforeCursor, triggerSuggestCmd)
		if len(items) == 0 && len(inferredContext) > 0 && (len(parserContext) == 0 || strings.Join(parserContext, "/") != strings.Join(inferredContext, "/")) {
			lspDebugf("completion: attrCompletions empty with parserContext=%v, retrying with inferredContext=%v", parserContext, inferredContext)
			items = h.attrCompletions(doc, inferredContext, line, char, trimmed, lineBeforeCursor, triggerSuggestCmd)
		}
		lspDebugf("completion: attrCompletions returned %d items", len(items))
		if len(items) == 0 && looksLikeTopLevelPrefix(lineBeforeCursor) {
			lspDebugf("completion: attrCompletions empty with top-level-like prefix, falling back to topLevelCompletions")
			return completionList(topLevelCompletions(doc, trimmed, lineBeforeCursor, line, char, triggerSuggestCmd)), nil
		}
		return completionList(items), nil
	}

	lspDebugf("completion: returning topLevelCompletions (fallback)")
	return completionList(topLevelCompletions(doc, trimmed, lineBeforeCursor, line, char, triggerSuggestCmd)), nil
}

// completionList wraps items in a CompletionList with IsIncomplete: true so that
// VS Code re-queries the server on every document change rather than re-filtering
// a stale cached widget list. This prevents stale enum values (e.g. "logfmt") from
// appearing on a blank line after the user deletes an accepted enum assignment.
func completionList(items []protocol.CompletionItem) protocol.CompletionList {
	if items == nil {
		items = []protocol.CompletionItem{}
	}
	return protocol.CompletionList{IsIncomplete: false, Items: items}
}
