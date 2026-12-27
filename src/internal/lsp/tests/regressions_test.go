package lsp_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/lsp"
)

type completionItemWithCommand struct {
	Label   string `json:"label"`
	Command *struct {
		Command string `json:"command"`
	} `json:"command"`
}

type expectedDiagnostic struct {
	line    int
	column  int
	endLine int
	endCol  int
	message string
}

func decodeCompletionItemsWithCommand(t *testing.T, response string) []completionItemWithCommand {
	t.Helper()

	var listResp struct {
		Result struct {
			Items []completionItemWithCommand `json:"items"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(response), &listResp); err == nil && listResp.Result.Items != nil {
		return listResp.Result.Items
	}

	var arrayResp struct {
		Result []completionItemWithCommand `json:"result"`
	}
	if err := json.Unmarshal([]byte(response), &arrayResp); err == nil && arrayResp.Result != nil {
		return arrayResp.Result
	}

	t.Fatalf("unable to decode completion response: %s", response)
	return nil
}

func diagnosticsForURIFromNotifications(t *testing.T, notificationsJSON, uri string) []map[string]any {
	t.Helper()

	trimmed := strings.TrimSpace(notificationsJSON)
	if trimmed == "" || trimmed == "[]" {
		return nil
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(trimmed), &notifications); err != nil {
		t.Fatalf("failed to decode notifications: %v\nraw=%s", err, notificationsJSON)
	}

	for i := len(notifications) - 1; i >= 0; i-- {
		method, _ := notifications[i]["method"].(string)
		if method != "textDocument/publishDiagnostics" {
			continue
		}
		params, ok := notifications[i]["params"].(map[string]any)
		if !ok {
			continue
		}
		if fmt.Sprint(params["uri"]) != uri {
			continue
		}

		rawDiagnostics, ok := params["diagnostics"].([]any)
		if !ok {
			return nil
		}
		diagnostics := make([]map[string]any, 0, len(rawDiagnostics))
		for _, raw := range rawDiagnostics {
			diagMap, ok := raw.(map[string]any)
			if ok {
				diagnostics = append(diagnostics, diagMap)
			}
		}
		return diagnostics
	}

	return nil
}

func diagnosticLineColumn(diag map[string]any) (int, int, bool) {
	rangeAny, ok := diag["range"].(map[string]any)
	if !ok {
		return 0, 0, false
	}
	startAny, ok := rangeAny["start"].(map[string]any)
	if !ok {
		return 0, 0, false
	}
	lineF, okLine := startAny["line"].(float64)
	columnF, okCol := startAny["character"].(float64)
	if !okLine || !okCol {
		return 0, 0, false
	}
	return int(lineF) + 1, int(columnF) + 1, true
}

func diagnosticEndLineColumn(diag map[string]any) (int, int, bool) {
	rangeAny, ok := diag["range"].(map[string]any)
	if !ok {
		return 0, 0, false
	}
	endAny, ok := rangeAny["end"].(map[string]any)
	if !ok {
		return 0, 0, false
	}
	lineF, okLine := endAny["line"].(float64)
	columnF, okCol := endAny["character"].(float64)
	if !okLine || !okCol {
		return 0, 0, false
	}
	return int(lineF) + 1, int(columnF) + 1, true
}

func formatDiagnostics(diagnostics []map[string]any) string {
	if len(diagnostics) == 0 {
		return "[]"
	}
	parts := make([]string, 0, len(diagnostics))
	for _, diag := range diagnostics {
		line, col, ok := diagnosticLineColumn(diag)
		msg := fmt.Sprint(diag["message"])
		if ok {
			parts = append(parts, fmt.Sprintf("%d:%d: %s", line, col, msg))
			continue
		}
		parts = append(parts, msg)
	}
	return strings.Join(parts, " | ")
}

func documentSymbolsStateAt(t *testing.T, ep *lsp.WasmEndpoint, uri string) string {
	t.Helper()

	response, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":99,"method":"textDocument/documentSymbol","params":{"textDocument":{"uri":%s}}}`, quoteJSON(uri)))
	if err != nil {
		t.Fatalf("documentSymbol failed: %v", err)
	}

	var decoded struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal([]byte(response), &decoded); err != nil {
		t.Fatalf("invalid documentSymbol response JSON: %v", err)
	}

	var normalized any
	if err := json.Unmarshal(decoded.Result, &normalized); err != nil {
		t.Fatalf("invalid documentSymbol result JSON: %v", err)
	}

	marshaled, err := json.Marshal(normalized)
	if err != nil {
		t.Fatalf("failed to normalize documentSymbol result: %v", err)
	}

	return string(marshaled)
}

func TestCompletionConfigBlockWithoutLabelHasTriggerSuggestCommand(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	if _, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1,"clientInfo":{"name":"Visual Studio Code"}}}`); err != nil {
		t.Fatalf("initialize failed: %v", err)
	}

	uri := "file:///config-block-trigger-suggest.alloy"
	didOpenDoc(t, ep, uri, "imp\n", 1)

	response, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///config-block-trigger-suggest.alloy"},"position":{"line":0,"character":3}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	items := decodeCompletionItemsWithCommand(t, response)
	for _, item := range items {
		if item.Label != "import.file" {
			continue
		}
		if item.Command == nil {
			t.Fatalf("expected import.file completion to include triggerSuggest command, got: %s", response)
		}
		if item.Command.Command != "editor.action.triggerSuggest" {
			t.Fatalf("expected triggerSuggest command for import.file completion, got: %s", response)
		}
		return
	}

	t.Fatalf("import.file completion item not found, got: %s", response)
}

func TestDocumentSymbolsRemainAvailableAfterUnterminatedLineEdit(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///symbols-unterminated-line.alloy"

	validText := `loki.source.file "application_logs" {
  targets = local.file_match.application_logs.targets
}

loki.process "main_pipeline" {
  forward_to = [loki.write.logs.receiver]
}
`
	didOpenDoc(t, ep, uri, validText, 1)

	invalidText := strings.Replace(validText,
		"  forward_to = [loki.write.logs.receiver]",
		"  forward_to = [loki.write.logs.receiver\n  stage.regex {",
		1,
	)
	didChangeDoc(t, ep, uri, invalidText, 2)

	response, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/documentSymbol","params":{"textDocument":{"uri":"file:///symbols-unterminated-line.alloy"}}}`)
	if err != nil {
		t.Fatalf("documentSymbol failed: %v", err)
	}

	var decoded struct {
		Result []struct {
			Name string `json:"name"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(response), &decoded); err != nil {
		t.Fatalf("invalid documentSymbol response JSON: %v", err)
	}

	if len(decoded.Result) == 0 {
		t.Fatalf("expected non-empty document symbols after unterminated-line edit, got: %s", response)
	}

	foundSource := false
	for _, symbol := range decoded.Result {
		if symbol.Name == `loki.source.file "application_logs"` {
			foundSource = true
			break
		}
	}
	if !foundSource {
		t.Fatalf("expected previous valid symbols to stay available during temporary invalid edit, got: %s", response)
	}
}

func stripDocumentSymbolRanges(nodes []any) {
	for _, raw := range nodes {
		node, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		delete(node, "range")
		delete(node, "selectionRange")
		if children, ok := node["children"].([]any); ok {
			stripDocumentSymbolRanges(children)
		}
	}
}

func normalizeDocumentSymbolsForComparison(value string) string {
	var symbols []any
	if err := json.Unmarshal([]byte(value), &symbols); err != nil {
		return value
	}
	stripDocumentSymbolRanges(symbols)
	encoded, err := json.Marshal(symbols)
	if err != nil {
		return value
	}
	return string(encoded)
}

func TestComplexConfigSymbolsRemainIdenticalAfterRemovingLine27ClosingBrace(t *testing.T) {
	ep := newEndpoint(t)

	content, err := os.ReadFile(filepath.Join("../../../../examples", "complex-config.alloy"))
	if err != nil {
		t.Fatalf("failed to read complex-config example: %v", err)
	}

	uri := "file:///examples/complex-config-symbols-missing-brace.alloy"
	initialText := string(content)
	didOpenDoc(t, ep, uri, initialText, 1)

	baselineSymbols := documentSymbolsStateAt(t, ep, uri)

	lines := strings.Split(initialText, "\n")
	closingBraceIdx := -1
	for idx, line := range lines {
		if strings.Contains(line, `loki.source.api "loki_push_api"`) {
			depth := 1
			for j := idx + 1; j < len(lines); j++ {
				trimmed := strings.TrimSpace(lines[j])
				if strings.Contains(trimmed, "{") {
					depth++
				}
				if strings.Contains(trimmed, "}") {
					depth--
					if depth == 0 {
						closingBraceIdx = j
						break
					}
				}
			}
			break
		}
	}
	if closingBraceIdx < 0 {
		t.Fatalf("could not find closing brace of loki.source.api in complex-config")
	}

	lines[closingBraceIdx] = strings.Replace(lines[closingBraceIdx], "}", "", 1)
	editedText := strings.Join(lines, "\n")
	didChangeDoc(t, ep, uri, editedText, 2)

	editedSymbols := documentSymbolsStateAt(t, ep, uri)
	if normalizeDocumentSymbolsForComparison(baselineSymbols) != normalizeDocumentSymbolsForComparison(editedSymbols) {
		t.Fatalf("expected identical document symbols before/after removing line 27 closing brace; before=%s after=%s", baselineSymbols, editedSymbols)
	}
}

func TestComplexConfigMissingClosingBraceDiagnosticAndQuickFixPlacement(t *testing.T) {
	ep := newEndpoint(t)

	content, err := os.ReadFile(filepath.Join("../../../../examples", "complex-config.alloy"))
	if err != nil {
		t.Fatalf("failed to read complex-config example: %v", err)
	}

	uri := "file:///examples/complex-config-missing-brace-quickfix.alloy"
	initialText := string(content)
	didOpenDoc(t, ep, uri, initialText, 1)
	_ = drainNotifications(ep)

	lines := strings.Split(initialText, "\n")
	closingBraceIdx := -1
	for idx, line := range lines {
		if strings.Contains(line, `loki.source.api "loki_push_api"`) {
			depth := 1
			for j := idx + 1; j < len(lines); j++ {
				trimmed := strings.TrimSpace(lines[j])
				if strings.Contains(trimmed, "{") {
					depth++
				}
				if strings.Contains(trimmed, "}") {
					depth--
					if depth == 0 {
						closingBraceIdx = j
						break
					}
				}
			}
			break
		}
	}
	if closingBraceIdx < 0 {
		t.Fatalf("could not find closing brace of loki.source.api in complex-config")
	}

	lines[closingBraceIdx] = strings.Replace(lines[closingBraceIdx], "}", "", 1)
	editedText := strings.Join(lines, "\n")
	didChangeDoc(t, ep, uri, editedText, 2)

	notifications := drainNotifications(ep)
	diagnostics := diagnosticsForURIFromNotifications(t, notifications, uri)
	if len(diagnostics) == 0 {
		t.Fatalf("expected diagnostics for complex-config missing brace, got none")
	}

	var missingDiag map[string]any
	for _, diag := range diagnostics {
		message := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(message, "expected }, got eof") {
			missingDiag = diag
			break
		}
	}
	if missingDiag == nil {
		t.Fatalf("missing closing-brace diagnostic not found in diagnostics: %s", formatDiagnostics(diagnostics))
	}

	line, column, ok := diagnosticLineColumn(missingDiag)
	if !ok {
		t.Fatalf("missing closing-brace diagnostic has no position: %v", missingDiag)
	}

	expectedDiagLine := -1
	for idx, lineStr := range lines {
		if strings.Contains(lineStr, `loki.source.azure_event_hubs`) {
			expectedDiagLine = idx
			break
		}
	}
	if expectedDiagLine < 0 {
		t.Fatalf("could not find loki.source.azure_event_hubs line in complex-config")
	}

	if line != expectedDiagLine && line != expectedDiagLine-1 {
		t.Fatalf("expected complex-config missing-brace diagnostic around line %d, column 1, got line %d, column %d", expectedDiagLine, line, column)
	}
	expectedDiagLine = line

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      101,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"range":        missingDiag["range"],
			"context":      map[string]any{"diagnostics": []any{missingDiag}},
		},
	}
	requestBody, _ := json.Marshal(codeActionReq)
	response, err := ep.HandleMessage(string(requestBody))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	var decoded struct {
		Result []struct {
			Title string `json:"title"`
			Edit  struct {
				Changes map[string][]struct {
					Range struct {
						Start struct {
							Line      int `json:"line"`
							Character int `json:"character"`
						} `json:"start"`
						End struct {
							Line      int `json:"line"`
							Character int `json:"character"`
						} `json:"end"`
					} `json:"range"`
					NewText string `json:"newText"`
				} `json:"changes"`
			} `json:"edit"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(response), &decoded); err != nil {
		t.Fatalf("invalid codeAction response JSON: %v", err)
	}

	found := false
	for _, action := range decoded.Result {
		if !strings.Contains(strings.ToLower(action.Title), "add missing closing '}'") {
			continue
		}
		edits := action.Edit.Changes[uri]
		if len(edits) == 0 {
			continue
		}
		edit := edits[0]
		expectedEditLine := expectedDiagLine - 1
		if edit.Range.Start.Line != expectedEditLine || edit.Range.Start.Character != 0 || edit.Range.End.Line != expectedEditLine || edit.Range.End.Character != 0 {
			t.Fatalf("expected complex-config missing-brace quick fix insertion at line %d, column 1, got range=%+v", expectedDiagLine, edit.Range)
		}
		if edit.NewText != "}\n" {
			t.Fatalf("expected complex-config missing-brace quick fix to insert only \"}\\n\" (no blank line before), got %q", edit.NewText)
		}
		found = true
		break
	}

	if !found {
		t.Fatalf("expected missing-closing-brace quick fix edit, got response: %s", response)
	}
}

func TestMissingClosingBraceDiagnosticIsRelocatedAndHasQuickFix(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///missing-closing-brace-relocated.alloy"

	text := `prometheus.scrape "broken" {
  targets = ["localhost:9090"]
  forward_to = [prometheus.remote_write.default.receiver]

prometheus.remote_write "default" {
  endpoint {
    url = "http://localhost:9009/api/v1/write"
  }
}
`
	didOpenDoc(t, ep, uri, text, 1)

	notifications := drainNotifications(ep)
	diagnostics := diagnosticsForURIFromNotifications(t, notifications, uri)
	if len(diagnostics) == 0 {
		t.Fatalf("expected diagnostics for missing closing brace, got none")
	}

	var missingDiag map[string]any
	for _, diag := range diagnostics {
		message := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(message, "expected }, got eof") {
			missingDiag = diag
			break
		}
	}
	if missingDiag == nil {
		t.Fatalf("missing closing-brace diagnostic not found in diagnostics: %s", formatDiagnostics(diagnostics))
	}

	line, column, ok := diagnosticLineColumn(missingDiag)
	if !ok {
		t.Fatalf("missing closing-brace diagnostic has no position: %v", missingDiag)
	}
	if line != 4 || column != 1 {
		t.Fatalf("expected missing closing-brace diagnostic at line 4, column 1 (just before next top-level), got line %d, column %d", line, column)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      100,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"range":        missingDiag["range"],
			"context":      map[string]any{"diagnostics": []any{missingDiag}},
		},
	}
	requestBody, _ := json.Marshal(codeActionReq)
	response, err := ep.HandleMessage(string(requestBody))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	if !strings.Contains(strings.ToLower(response), "add missing closing '}'") {
		t.Fatalf("expected missing-closing-brace quick fix title, got: %s", response)
	}

	var decoded struct {
		Result []struct {
			Title string `json:"title"`
			Edit  struct {
				Changes map[string][]struct {
					Range struct {
						Start struct {
							Line      int `json:"line"`
							Character int `json:"character"`
						} `json:"start"`
						End struct {
							Line      int `json:"line"`
							Character int `json:"character"`
						} `json:"end"`
					} `json:"range"`
					NewText string `json:"newText"`
				} `json:"changes"`
			} `json:"edit"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(response), &decoded); err != nil {
		t.Fatalf("invalid codeAction response JSON: %v", err)
	}

	found := false
	for _, action := range decoded.Result {
		if !strings.Contains(strings.ToLower(action.Title), "add missing closing '}'") {
			continue
		}
		edits := action.Edit.Changes[uri]
		if len(edits) == 0 {
			continue
		}
		edit := edits[0]
		if edit.Range.Start.Line != 3 || edit.Range.Start.Character != 0 || edit.Range.End.Line != 3 || edit.Range.End.Character != 0 {
			t.Fatalf("expected missing-closing-brace quick fix insertion at line 4, column 1, got range=%+v", edit.Range)
		}
		if edit.NewText != "}\n" {
			t.Fatalf("expected missing-closing-brace quick fix to insert \"}\\n\" (brace plus blank line gap), got %q", edit.NewText)
		}
		found = true
		break
	}

	if !found {
		t.Fatalf("expected missing-closing-brace quick fix edit, got response: %s", response)
	}
}

func TestCompletionAtEndOfReceiverInComplexExampleIsNotEmpty(t *testing.T) {
	ep := newEndpoint(t)
	text := `loki.source.file "application_logs" {
  targets = local.file_match.application_logs.targets
  forward_to = [
    loki.process.main_pipeline.receiver,
  ]
}

loki.process "main_pipeline" {
}
`

	uri := "file:///receiver-completion-multiline-list.alloy"
	didOpenDoc(t, ep, uri, text, 1)

	items, response := completionItemsAt(t, ep, uri, 3, 39)
	if len(items) == 0 {
		t.Fatalf("expected completion items at receiver position in multiline forward_to list, got empty response: %s", response)
	}

	foundReceiverRef := false
	for _, item := range items {
		if strings.Contains(item.Label, ".receiver") {
			foundReceiverRef = true
			break
		}
	}
	if !foundReceiverRef {
		t.Fatalf("expected receiver-oriented completion candidates at receiver position, got: %s", response)
	}
}

func TestLocalFileMatchListAndMapCompletionDoNotSuggestListLiteralInInnerContexts(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///local-file-match-literals.alloy"

	listContextText := `local.file_match "application_logs" {
  path_targets = [
    {
      "__path__" = "/var/log/service-a/*.log",
      "job"      = "service_a",
      "app"      = "collector_a",
    },
    
  ]
}
`
	didOpenDoc(t, ep, uri, listContextText, 1)

	listItems, listResp := completionItemsAt(t, ep, uri, 7, 4)
	listLabels := make(map[string]bool, len(listItems))
	mapSnippetWithComma := false
	for _, item := range listItems {
		listLabels[item.Label] = true
		if item.Label == "{}" && strings.HasSuffix(item.InsertText, ",") {
			mapSnippetWithComma = true
		}
	}
	if !listLabels["{}"] {
		t.Fatalf("expected {} completion inside path_targets list context after existing map entries, got: %s", listResp)
	}
	if !mapSnippetWithComma {
		t.Fatalf("expected {} map snippet to end with a trailing comma inside multiline list context, got: %s", listResp)
	}
	if listLabels["[]"] {
		t.Fatalf("did not expect [] completion inside path_targets list context after existing map entries, got: %s", listResp)
	}

	mapContextText := `local.file_match "application_logs" {
  path_targets = [
    {
      "__path__" = "/var/log/service-a/*.log",
      "job"      = "service_a",
      "app"      = "collector_a",
      
    }
  ]
}
`
	didChangeDoc(t, ep, uri, mapContextText, 2)

	mapItems, mapResp := completionItemsAt(t, ep, uri, 6, 6)
	mapLabels := make(map[string]bool, len(mapItems))
	for _, item := range mapItems {
		mapLabels[item.Label] = true
	}
	if !mapLabels[`"key" = value`] {
		t.Fatalf("expected map entry snippet completion inside path_targets map context after existing entries, got: %s", mapResp)
	}
	if mapLabels["[]"] {
		t.Fatalf("did not expect [] completion inside path_targets map context after existing entries, got: %s", mapResp)
	}
}

func TestExamplesIncludeAllValidAndExpectedInvalidDiagnostics(t *testing.T) {
	ep := newEndpoint(t)
	examplesDir := filepath.Join("../../../../examples")
	invalidDir := filepath.Join(examplesDir, "invalid")

	entries, err := os.ReadDir(examplesDir)
	if err != nil {
		t.Fatalf("failed to read examples directory: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".alloy") {
			continue
		}

		name := entry.Name()
		t.Run("Valid/"+name, func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join(examplesDir, name))
			if err != nil {
				t.Fatalf("failed to read valid example %s: %v", name, err)
			}

			uri := "file:///examples/" + name
			didOpenDoc(t, ep, uri, string(content), 1)
			notifications := drainNotifications(ep)
			diagnostics := diagnosticsForURIFromNotifications(t, notifications, uri)
			if len(diagnostics) > 0 {
				t.Fatalf("expected valid example to have no diagnostics, got: %s", formatDiagnostics(diagnostics))
			}
		})
	}

	expectedByFile := map[string][]expectedDiagnostic{
		"invalid-map.alloy": {
			{line: 22, column: 17, message: `component "collector_a" does not exist or is out of scope`},
			{line: 26, column: 19, message: `type mismatch: expected string`},
			{line: 28, column: 4, message: `missing required map key '__path__' for argument 'path_targets' in component 'local.file_match'`},
		},
		"invalid-types.alloy": {
			{line: 14, column: 12, endLine: 14, endCol: 42, message: `type mismatch: expected string`},
		},
		"duplicates.alloy": {
			{line: 16, column: 1, message: "duplicate configuration block: logging already declared at line 11, column 1"},
			{line: 32, column: 3, message: "duplicate nested block 'discover_config' under scope 'discovery.process' already declared at line 30, column 3"},
			{line: 41, column: 1, message: "duplicate component: loki.relabel already declared at line 36, column 1"},
			{line: 47, column: 3, message: "duplicate attribute 'path_targets' under scope 'local.file_match' already declared at line 46, column 3"},
		},
		"invalid-syntax.alloy": {
			{line: 13, column: 6, message: "missing ',' in expression list"},
			{line: 20, column: 1, message: "expected }, got EOF"},
		},
	}

	strictDiagnosticsByFile := map[string]bool{
		"duplicates.alloy":    true,
		"invalid-map.alloy":   true,
		"invalid-types.alloy": true,
	}

	for fileName, expectedDiagnostics := range expectedByFile {
		fileName := fileName
		expectedDiagnostics := expectedDiagnostics
		t.Run("Invalid/"+fileName, func(t *testing.T) {
			content, err := os.ReadFile(filepath.Join(invalidDir, fileName))
			if err != nil {
				t.Fatalf("failed to read invalid example %s: %v", fileName, err)
			}

			uri := "file:///examples/invalid/" + fileName
			didOpenDoc(t, ep, uri, string(content), 1)
			notifications := drainNotifications(ep)
			diagnostics := diagnosticsForURIFromNotifications(t, notifications, uri)
			if len(diagnostics) == 0 {
				t.Fatalf("expected diagnostics for invalid example %s, got none", fileName)
			}

			if strictDiagnosticsByFile[fileName] && len(diagnostics) != len(expectedDiagnostics) {
				t.Fatalf(
					"expected exactly %d diagnostics for %s, got %d: %s",
					len(expectedDiagnostics),
					fileName,
					len(diagnostics),
					formatDiagnostics(diagnostics),
				)
			}

			for _, expected := range expectedDiagnostics {
				matched := false
				for _, diag := range diagnostics {
					line, column, ok := diagnosticLineColumn(diag)
					if !ok {
						continue
					}
					if expected.endLine > 0 || expected.endCol > 0 {
						endLine, endCol, okEnd := diagnosticEndLineColumn(diag)
						if !okEnd || endLine != expected.endLine || endCol != expected.endCol {
							continue
						}
					}
					message := fmt.Sprint(diag["message"])
					if line == expected.line && column == expected.column && strings.Contains(message, expected.message) {
						matched = true
						break
					}
				}
				if !matched {
					t.Fatalf(
						"missing expected diagnostic %d:%d containing %q in %s. actual diagnostics: %s",
						expected.line,
						expected.column,
						expected.message,
						fileName,
						formatDiagnostics(diagnostics),
					)
				}
			}

			if strictDiagnosticsByFile[fileName] {
				for _, diag := range diagnostics {
					line, column, ok := diagnosticLineColumn(diag)
					if !ok {
						t.Fatalf("diagnostic without position for %s: %v", fileName, diag)
					}
					message := fmt.Sprint(diag["message"])

					if expectedLineColMatchesRange := func() bool {
						for _, expected := range expectedDiagnostics {
							if line != expected.line || column != expected.column || !strings.Contains(message, expected.message) {
								continue
							}
							if expected.endLine > 0 || expected.endCol > 0 {
								endLine, endCol, okEnd := diagnosticEndLineColumn(diag)
								if !okEnd || endLine != expected.endLine || endCol != expected.endCol {
									return false
								}
							}
							return true
						}
						return false
					}(); expectedLineColMatchesRange {
						continue
					}

					t.Fatalf(
						"unexpected diagnostic for %s: %d:%d: %s (all diagnostics: %s)",
						fileName,
						line,
						column,
						message,
						formatDiagnostics(diagnostics),
					)
				}
			}
		})
	}
}

func TestComplexConfigEmptyStringAutocompleteBetweenQuotesOnLine20And63(t *testing.T) {
	ep := newEndpoint(t)

	content, err := os.ReadFile(filepath.Join("../../../../examples", "complex-config.alloy"))
	if err != nil {
		t.Fatalf("failed to read complex-config example: %v", err)
	}

	uri := "file:///examples/complex-config-empty-string-autocomplete.alloy"
	text := string(content)
	didOpenDoc(t, ep, uri, text, 1)

	lines := strings.Split(text, "\n")
	marker := "// Empty string autocomplete test"
	targetLines := make([]int, 0, 2)
	for i, line := range lines {
		if strings.Contains(line, marker) {
			targetLines = append(targetLines, i)
		}
	}

	if len(targetLines) != 2 {
		t.Fatalf("expected exactly 2 marker lines in complex-config example, got %d", len(targetLines))
	}
	if targetLines[0]+1 != 25 || targetLines[1]+1 != 68 {
		t.Fatalf("expected marker lines to be 25 and 68, got %d and %d", targetLines[0]+1, targetLines[1]+1)
	}

	blankLine := -1
	for i, line := range lines {
		if strings.Contains(line, "// 7. Normalize log level") {
			blankLine = i - 1
			break
		}
	}
	if blankLine < 0 {
		t.Fatal("failed to locate blank line after the 314-331 template block")
	}
	if strings.TrimSpace(lines[blankLine]) != "" {
		t.Fatalf("expected a blank line after the 314-331 template block, got line %d: %q", blankLine+1, lines[blankLine])
	}

	blankItems, blankRaw := completionItemsAt(t, ep, uri, blankLine, 0)
	if len(blankItems) == 0 {
		t.Fatalf("expected non-empty completion list on the blank line before typing, got: %s", blankRaw)
	}
	blankLabels := make([]string, 0, len(blankItems))
	for _, item := range blankItems {
		blankLabels = append(blankLabels, item.Label)
	}
	if !containsString(blankLabels, "stage.template") && !containsString(blankLabels, "stage.regex") {
		t.Fatalf("expected stage block suggestions on the blank line before typing, got: %s", blankRaw)
	}

	typedLines := append([]string(nil), lines...)
	typedLines[blankLine] = "\t\ts"
	didChangeDoc(t, ep, uri, strings.Join(typedLines, "\n"), 2)

	items, raw := completionItemsAt(t, ep, uri, blankLine, 3)
	if len(items) == 0 {
		t.Fatalf("expected non-empty completion list after typing a prefix on line %d, got: %s", blankLine+1, raw)
	}

	labels := make([]string, 0, len(items))
	for _, item := range items {
		labels = append(labels, item.Label)
	}
	if !containsString(labels, "stage.template") && !containsString(labels, "stage.regex") {
		t.Fatalf("expected stage block suggestions after typing prefix on line %d, got: %s", blankLine+1, raw)
	}
}

func containsString(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

func TestReferenceValidationRejectsSelfReference(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///self-reference.invalid.alloy"

	text := `loki.process "self" {
  forward_to = [loki.process.self.receiver]
}
`
	didOpenDoc(t, ep, uri, text, 1)

	notifications := drainNotifications(ep)
	diagnostics := diagnosticsForURIFromNotifications(t, notifications, uri)
	if len(diagnostics) == 0 {
		t.Fatalf("expected diagnostics for self reference, got none")
	}

	found := false
	for _, diag := range diagnostics {
		message := fmt.Sprint(diag["message"])
		if strings.Contains(message, "cannot reference self") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected self-reference diagnostic, got: %s", formatDiagnostics(diagnostics))
	}
}

func TestReferenceValidationRejectsMutualCycle(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///mutual-cycle.invalid.alloy"

	text := `loki.process "a" {
  forward_to = [loki.process.b.receiver]
}

loki.process "b" {
  forward_to = [loki.process.a.receiver]
}
`
	didOpenDoc(t, ep, uri, text, 1)

	notifications := drainNotifications(ep)
	diagnostics := diagnosticsForURIFromNotifications(t, notifications, uri)
	if len(diagnostics) == 0 {
		t.Fatalf("expected diagnostics for mutual cycle, got none")
	}

	found := false
	for _, diag := range diagnostics {
		message := fmt.Sprint(diag["message"])
		if strings.Contains(message, "cannot create cyclic reference between loki.process.a and loki.process.b") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected mutual cycle diagnostic, got: %s", formatDiagnostics(diagnostics))
	}
}
