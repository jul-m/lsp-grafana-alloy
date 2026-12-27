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

type completionItem struct {
	Label      string `json:"label"`
	Detail     string `json:"detail"`
	SortText   string `json:"sortText"`
	InsertText string `json:"insertText"`
	TextEdit   *struct {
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
	} `json:"textEdit"`
	Documentation any `json:"documentation"`
}

func completionDocumentationText(item completionItem) string {
	switch value := item.Documentation.(type) {
	case string:
		return value
	case map[string]any:
		if markdown, ok := value["value"].(string); ok {
			return markdown
		}
	}
	return ""
}

// completionResponse decodes a textDocument/completion JSON-RPC response.
// The server now returns a CompletionList { isIncomplete, items } object;
// Items() also handles the legacy direct-array format for backwards compatibility.
type completionResponse struct {
	Result json.RawMessage `json:"result"`
}

func (r completionResponse) Items() []completionItem {
	if len(r.Result) == 0 || string(r.Result) == "null" {
		return nil
	}
	// New format: CompletionList { isIncomplete: bool, items: [...] }
	var list struct {
		Items []completionItem `json:"items"`
	}
	if err := json.Unmarshal(r.Result, &list); err == nil && list.Items != nil {
		return list.Items
	}
	// Legacy format: direct array
	var items []completionItem
	if err := json.Unmarshal(r.Result, &items); err == nil {
		return items
	}
	return nil
}

func TestWasmEndpointCompletionAndHoverUnderPartialEdit(t *testing.T) {
	ep := lsp.NewWasmEndpoint()

	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)
	if err != nil {
		t.Fatalf("initialize failed: %v", err)
	}

	valid := `prometheus.remote_write "default" {
  endpoint {
	    url = "http://localhost:9009/api/v1/write"
  }
}

prometheus.scrape "main" {
  targets = [{"__address__" = "localhost:9090"}]
	forward_to = [prometheus.remote_write.default.receiver]
}
`
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///test.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(valid) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	partial := strings.Replace(valid, "forward_to = [prometheus.remote_write.default.receiver]", "forward_to =", 1)
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///test.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(partial) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	completionResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///test.alloy"},"position":{"line":8,"character":14}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}
	if !strings.Contains(completionResp, "prometheus.remote_write.default.receiver") {
		t.Fatalf("expected reference completion, got: %s", completionResp)
	}

	hoverResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///test.alloy"},"position":{"line":2,"character":5}}}`)
	if err != nil {
		t.Fatalf("hover failed: %v", err)
	}
	if !strings.Contains(hoverResp, "Grafana Alloy Documentation") {
		t.Fatalf("expected hover documentation link, got: %s", hoverResp)
	}
}

func TestWasmEndpointHoverUsesStageMatchNestedScope(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///stage-match-hover.alloy"

	text := `loki.process "main" {
  stage.match {
    selector = "{app=\"example\"}"

    stage.json {
      expressions = { msg = "message" }
    }
  }
}
`
	didOpenDoc(t, ep, uri, text, 1)

	hoverResp := hoverAt(t, ep, uri, 2, 6)
	if !strings.Contains(hoverResp, "[Argument] selector") {
		t.Fatalf("expected stage.match attribute hover, got: %s", hoverResp)
	}
	if !strings.Contains(hoverResp, "Component: `loki.process`") {
		t.Fatalf("expected hover to resolve loki.process scope, got: %s", hoverResp)
	}
	if !strings.Contains(hoverResp, "Grafana Alloy Documentation") {
		t.Fatalf("expected hover to include documentation link, got: %s", hoverResp)
	}
}

func TestWasmEndpointEnumAndFunctionCompletions(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := "logging {\n  level = i\n}\n"
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///enum.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///enum.alloy"},"position":{"line":1,"character":10}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}
	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}
	foundInfo := false
	for _, item := range decoded.Items() {
		if item.Label == `"info"` {
			foundInfo = true
			break
		}
	}
	if !foundInfo {
		t.Fatalf("expected enum completion, got: %s", resp)
	}
	if !strings.Contains(resp, "sortText") {
		t.Fatalf("expected ordered completion metadata, got: %s", resp)
	}
}

func TestWasmEndpointIncrementalDidChangePreservesDocumentState(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := "logging {\n  level = \"info\"\n}\n"
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///incremental-change.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Incremental edit: replace "info" with "d" using a ranged change.
	// If incremental didChange is ignored, server state can collapse to empty text.
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///incremental-change.alloy","version":2},"contentChanges":[{"range":{"start":{"line":1,"character":11},"end":{"line":1,"character":15}},"text":"d"}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///incremental-change.alloy"},"position":{"line":1,"character":12}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	if !strings.Contains(resp, `\"debug\"`) {
		t.Fatalf("expected enum completion after incremental didChange, got: %s", resp)
	}
}

func TestWasmEndpointIncrementalDidChangeInvalidRangeIsVisibleAndNoFallbackApplied(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := "logging {\n  level = \"info\"\n}\n"
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///incremental-invalid-range.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	_ = ep.DrainNotifications()

	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///incremental-invalid-range.alloy","version":2},"contentChanges":[{"range":{"start":{"line":99,"character":0},"end":{"line":99,"character":1}},"text":"x"}]}}`)
	if err != nil {
		t.Fatalf("didChange transport failed: %v", err)
	}

	notifications := ep.DrainNotifications()
	if !strings.Contains(notifications, "window/showMessage") {
		t.Fatalf("expected visible showMessage notification on invalid didChange range, got: %s", notifications)
	}
	if !strings.Contains(notifications, "textDocument/publishDiagnostics") {
		t.Fatalf("expected diagnostics notification on invalid didChange range, got: %s", notifications)
	}
	if !strings.Contains(notifications, "invalid range edit") {
		t.Fatalf("expected invalid range message in notifications, got: %s", notifications)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///incremental-invalid-range.alloy"},"position":{"line":1,"character":12}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}
	if !strings.Contains(resp, `\"info\"`) {
		t.Fatalf("expected completion from pre-change document state, got: %s", resp)
	}
}

func TestWasmEndpointListCompletionAndAttrMeta(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	validText := `prometheus.scrape "main" {
  targets = [{"__address__" = "localhost:9090"}]
  forward_to = [loki.write.logs.receiver]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///list-comp.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(validText) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	attrResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///list-comp.alloy"},"position":{"line":1,"character":2}}}`)
	if err != nil {
		t.Fatalf("attribute completion failed: %v", err)
	}
	var attrDecoded completionResponse
	if err := json.Unmarshal([]byte(attrResp), &attrDecoded); err != nil {
		t.Fatalf("invalid attr completion JSON: %v", err)
	}
	foundTypedMeta := false
	for _, item := range attrDecoded.Items() {
		if item.Label == "forward_to" {
			t.Fatalf("did not expect duplicate forward_to suggestion, got: %s", attrResp)
		}
		if strings.Contains(item.Detail, "Argument |") && (strings.Contains(item.Detail, "optional") || strings.Contains(item.Detail, "required")) {
			foundTypedMeta = true
		}
	}
	if !foundTypedMeta {
		t.Fatalf("expected typed metadata on attribute completion, got: %s", attrResp)
	}

	partialText := strings.Replace(validText, "forward_to = [loki.write.logs.receiver]", "forward_to = ", 1)
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///list-comp.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(partialText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	valueResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///list-comp.alloy"},"position":{"line":2,"character":15}}}`)
	if err != nil {
		t.Fatalf("value completion failed: %v", err)
	}
	var valueDecoded completionResponse
	if err := json.Unmarshal([]byte(valueResp), &valueDecoded); err != nil {
		t.Fatalf("invalid value completion JSON: %v", err)
	}
	if len(valueDecoded.Items()) == 0 || valueDecoded.Items()[0].Label != "[]" {
		t.Fatalf("expected [] completion first for list values, got: %s", valueResp)
	}
}

func TestWasmEndpointHoverEndpointIsDocumented(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///hover-endpoint.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	hoverResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///hover-endpoint.alloy"},"position":{"line":1,"character":4}}}`)
	if err != nil {
		t.Fatalf("hover failed: %v", err)
	}
	if strings.Contains(hoverResp, "Local Alloy block") || !strings.Contains(hoverResp, "Grafana Alloy Documentation") {
		t.Fatalf("expected documented endpoint hover, got: %s", hoverResp)
	}
}

func TestWasmEndpointSemanticDiagnostics(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `logging {
  level = "invalid"
}

prometheus.scrape "main" {
  targets = "localhost:9090"
  forward_to = [prometheus.remote_write.ghost.receiver]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///semantic-errors.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(notifs, "invalid allowed value") {
		t.Fatalf("expected enum semantic diagnostic, got: %s", notifs)
	}
	if !strings.Contains(notifs, "type mismatch: expected list") {
		t.Fatalf("expected type semantic diagnostic, got: %s", notifs)
	}
	if !strings.Contains(notifs, "reference does not exist") {
		t.Fatalf("expected reference semantic diagnostic, got: %s", notifs)
	}
}

func TestWasmEndpointAcceptsMatchingExportedReferenceTypes(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

local.file_match "application_logs" {
  path_targets = [{"__path__" = "/var/log/*.log", "job" = "app"}]
}

loki.source.file "application_logs" {
  targets    = local.file_match.application_logs.targets
  forward_to = [loki.write.logs.receiver]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///typed-export-ref.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if strings.Contains(notifs, "type mismatch: expected list") {
		t.Fatalf("expected exported target reference to satisfy list(map(string)), got: %s", notifs)
	}
	if strings.Contains(notifs, "reference does not exist: local.file_match.application_logs.targets") {
		t.Fatalf("expected exported target reference to resolve, got: %s", notifs)
	}
}

func TestWasmEndpointMapValueValidation(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `prometheus.scrape "main" {
	targets = [{"app" = localhost}]
  forward_to = []
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///map-errors.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(notifs, `component \"localhost\" does not exist or is out of scope`) {
		t.Fatalf("expected bare identifier reference diagnostic in map value, got: %s", notifs)
	}
	if strings.Contains(notifs, "type mismatch: list element — map element — type mismatch: expected string") {
		t.Fatalf("did not expect generic string type mismatch when bare identifier can be diagnosed precisely, got: %s", notifs)
	}
}

func TestWasmEndpointRejectsIncompatibleLocalFileMatchReferencesAndFiltersCompletion(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	validText := `loki.write "default" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

local.file_match "pandora_logs" {
  path_targets = [{"__path__" = "/var/log/*.log", "job" = "pandora"}]
}

loki.source.file "valid" {
  targets    = local.file_match.pandora_logs.targets
  forward_to = [loki.write.default.receiver]
}

loki.source.file "bad_exports" {
  targets    = local.file_match.pandora_logs.exports
  forward_to = [loki.write.default.receiver]
}

loki.source.file "bad_receiver" {
  targets    = local.file_match.pandora_logs.receiver
  forward_to = [loki.write.default.receiver]
}
`

	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///file-match-compatibility.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(validText) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if strings.Contains(notifs, "reference does not exist: local.file_match.pandora_logs.targets") {
		t.Fatalf("expected local.file_match.pandora_logs.targets to remain valid, got: %s", notifs)
	}
	if !strings.Contains(notifs, "reference does not exist: local.file_match.pandora_logs.exports") {
		t.Fatalf("expected .exports to be rejected for local.file_match targets assignment, got: %s", notifs)
	}
	if !strings.Contains(notifs, "reference does not exist: local.file_match.pandora_logs.receiver") {
		t.Fatalf("expected .receiver to be rejected for local.file_match targets assignment, got: %s", notifs)
	}

	partialText := strings.Replace(validText, "local.file_match.pandora_logs.targets", "local.file_match.pandora_logs.", 1)
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///file-match-compatibility.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(partialText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	completionResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///file-match-compatibility.alloy"},"position":{"line":11,"character":42}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(completionResp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	labels := make([]string, 0, len(decoded.Items()))
	for _, item := range decoded.Items() {
		labels = append(labels, item.Label)
	}
	joined := strings.Join(labels, "\n")
	if !strings.Contains(joined, "local.file_match.pandora_logs.targets") {
		t.Fatalf("expected compatible .targets reference in completion, got: %s", completionResp)
	}
	if strings.Contains(joined, "local.file_match.pandora_logs.exports") {
		t.Fatalf("did not expect incompatible .exports reference in completion, got: %s", completionResp)
	}
	if strings.Contains(joined, "local.file_match.pandora_logs.receiver") {
		t.Fatalf("did not expect incompatible .receiver reference in completion, got: %s", completionResp)
	}
}

func TestWasmEndpointCompletionAndHoverExposeReferenceMetadata(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	validText := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

local.file_match "application_logs" {
  path_targets = [{"__path__" = "/var/log/*.log", "job" = "app"}]
}

loki.source.file "application_logs" {
  targets    = local.file_match.application_logs.targets
  forward_to = [loki.write.logs.receiver]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///reference-metadata.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(validText) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	partialText := strings.Replace(validText, "loki.write.logs.receiver", "loki.write.logs.", 1)
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///reference-metadata.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(partialText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	completionResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///reference-metadata.alloy"},"position":{"line":12,"character":32}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(completionResp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	foundReceiverRef := false
	for _, item := range decoded.Items() {
		if item.Label != "loki.write.logs.receiver" {
			continue
		}
		foundReceiverRef = true
		if item.Detail != "Reference | LogsReceiver | loki.write, line 1" {
			t.Fatalf("expected formatted reference completion detail, got: %s", item.Detail)
		}

		docText := completionDocumentationText(item)
		if docText == "" {
			t.Fatalf("expected reference completion documentation, got empty documentation")
		}
		if !strings.HasPrefix(strings.TrimSpace(docText), "**Reference**") {
			t.Fatalf("expected documentation to start with reference metadata list, got: %s", docText)
		}
		if !strings.Contains(docText, "- Parent component: `loki.write`") {
			t.Fatalf("expected reference documentation to include parent component metadata, got: %s", docText)
		}
		if !strings.Contains(docText, "- Attribute type: `LogsReceiver`") {
			t.Fatalf("expected reference documentation to include attribute type metadata, got: %s", docText)
		}
		if !strings.Contains(docText, "[Grafana Alloy Documentation](") {
			t.Fatalf("expected reference documentation to include Alloy docs link, got: %s", docText)
		}
	}
	if !foundReceiverRef {
		t.Fatalf("expected receiver reference completion, got: %s", completionResp)
	}

	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///reference-metadata.alloy","version":3},"contentChanges":[{"text":` + quoteJSON(validText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange restore failed: %v", err)
	}

	hoverResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///reference-metadata.alloy"},"position":{"line":11,"character":40}}}`)
	if err != nil {
		t.Fatalf("hover failed: %v", err)
	}
	if !strings.Contains(hoverResp, "Parent component: `local.file_match`") {
		t.Fatalf("expected hover to include parent component metadata, got: %s", hoverResp)
	}
	if !strings.Contains(hoverResp, "Attribute type: `list(map(string))`") {
		t.Fatalf("expected hover to include attribute type metadata, got: %s", hoverResp)
	}
	if !strings.Contains(hoverResp, "Declared at: `line 7, column 1`") {
		t.Fatalf("expected hover to include declaration position, got: %s", hoverResp)
	}
	if !strings.Contains(hoverResp, "Object: `local.file_match") || !strings.Contains(hoverResp, "application_logs") {
		t.Fatalf("expected hover to include parent object display name, got: %s", hoverResp)
	}
}

func TestWasmEndpointComprehensiveSemanticValidationAndQuickFixes(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `invalid.block "x" {}

logging {
  bogus {}
  lvl = info
}

loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

prometheus.scrape "main" {
  targets = [{"__address__" = "localhost:9090"}]
  forward_to = loki.write.logs.receiver
}

discovery.dns "dns" {
  names = ["localhost"]
	type = 42
  port = "abc"
	refresh_interval = "30"
}

prometheus.scrape "secondary" {
  targets = [{"__address__" = "localhost:9091"}]
  forward_to = [prometheus.remote_write.ghost.receiver]
}
`

	openResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":99,"method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///comprehensive-errors.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
	if strings.Contains(openResp, `"error"`) {
		t.Fatalf("didOpen returned protocol error: %s", openResp)
	}

	notifs := ep.DrainNotifications()
	for _, expected := range []string{
		"invalid block type",
		"invalid nested block",
		"invalid attribute name",
		"type mismatch: expected string",
		"type mismatch: expected list",
		"type mismatch: expected number",
		"type mismatch: expected duration",
		"reference does not exist",
	} {
		if !strings.Contains(notifs, expected) {
			t.Fatalf("expected semantic diagnostic '%s', got: %s", expected, notifs)
		}
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list in notification params: %v", paramsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///comprehensive-errors.alloy"},
			"range": map[string]any{
				"start": map[string]any{"line": 0, "character": 0},
				"end":   map[string]any{"line": 30, "character": 0},
			},
			"context": map[string]any{"diagnostics": diagsAny},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	for _, expected := range []string{
		"wrap value in []",
		"wrap value in quotes",
		"replace with",
	} {
		if !strings.Contains(strings.ToLower(resp), expected) {
			t.Fatalf("expected quick fix containing '%s', got: %s", expected, resp)
		}
	}
}

func TestWasmEndpointNoFalsePositiveStringAndStageMatchNestedStages(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

discovery.dns "dns" {
  names = ["localhost"]
  type  = "A"
}

loki.process "main" {
  forward_to = [loki.write.logs.receiver]

  stage.match {
    selector = "{app=\"example\"}"

    stage.json {
      expressions = { msg = "message" }
    }

    stage.labels {
      values = { app = "app" }
    }
  }
}
`

	openResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":100,"method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///no-false-positives.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
	if strings.Contains(openResp, `"error"`) {
		t.Fatalf("didOpen returned protocol error: %s", openResp)
	}

	notifs := ep.DrainNotifications()
	if strings.Contains(notifs, "type mismatch: expected string") {
		t.Fatalf("unexpected false-positive string mismatch: %s", notifs)
	}
	if strings.Contains(notifs, "invalid nested block 'stage.") {
		t.Fatalf("stage.* blocks under stage.match should be accepted: %s", notifs)
	}
}

func TestWasmEndpointNoFalsePositiveOnMultilineStringValues(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.process "p" {
  forward_to = [loki.write.logs.receiver]

  stage.template {
    source = "out"
    template = ` + "`{{ if eq .Value \"200\" }}\n{{ Replace .Value \"200\" \"HttpStatusOk\" -1 }}\n{{ else }}\n{{ .Value | ToUpper }}\n{{ end }}`" + `
  }
}

loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}
`

	openResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":101,"method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///multiline-string-valid.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
	if strings.Contains(openResp, `"error"`) {
		t.Fatalf("didOpen returned protocol error: %s", openResp)
	}

	notifs := ep.DrainNotifications()
	if strings.Contains(notifs, "type mismatch: expected string") {
		t.Fatalf("unexpected false-positive expected-string mismatch on multiline string: %s", notifs)
	}
}

func TestWasmEndpointNoFalsePositiveOnCompactFormattingExample(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `prometheus.scrape    "fmt_me"      {
 targets=[{"__address__" = "localhost:9090"}]
forward_to=[prometheus.remote_write.default.receiver]
}

prometheus.remote_write "default"{ endpoint{url="http://localhost:9009/api/v1/write"}}
`

	openResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":102,"method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///compact-formatting-valid.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
	if strings.Contains(openResp, `"error"`) {
		t.Fatalf("didOpen returned protocol error: %s", openResp)
	}

	notifs := ep.DrainNotifications()
	if strings.Contains(notifs, "type mismatch: expected string") {
		t.Fatalf("unexpected false-positive expected-string mismatch on compact formatting: %s", notifs)
	}
}

func TestWasmEndpointRejectsBareUnquotedStrings(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

loki.process "main" {
  forward_to = [loki.write.logs.receiver]

  stage.template {
    source = "out"
    template = hello
  }
}
`
	openResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":103,"method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///bare-unquoted-string.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
	if strings.Contains(openResp, `"error"`) {
		t.Fatalf("didOpen returned protocol error: %s", openResp)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(strings.ToLower(notifs), "type mismatch: expected string") {
		t.Fatalf("expected bare unquoted string to diagnose as expected string, got: %s", notifs)
	}
}

func TestWasmEndpointNumericStringFieldOnlyOffersQuoteFix(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

loki.process "main" {
  forward_to = [loki.write.logs.receiver]

  stage.template {
    source = "out"
    template = 42
  }
}
`
	openResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":103,"method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///numeric-string-field.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
	if strings.Contains(openResp, `"error"`) {
		t.Fatalf("didOpen returned protocol error: %s", openResp)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(strings.ToLower(notifs), "type mismatch: expected string") {
		t.Fatalf("expected string mismatch diagnostic, got: %s", notifs)
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	paramsAny := notifications[0]["params"].(map[string]any)
	diagsAny := paramsAny["diagnostics"].([]any)

	var stringDiag any
	for _, raw := range diagsAny {
		diag := raw.(map[string]any)
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "type mismatch: expected string") {
			stringDiag = diag
			break
		}
	}
	if stringDiag == nil {
		t.Fatalf("missing expected-string diagnostic in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      104,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///numeric-string-field.alloy"},
			"range":        stringDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{stringDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(resp), "wrap value in quotes") {
		t.Fatalf("expected quote fix, got: %s", resp)
	}
	if strings.Contains(strings.ToLower(resp), "replace with") {
		t.Fatalf("did not expect replacement quick fixes for numeric string field, got: %s", resp)
	}
}

func TestWasmEndpointSecretToStringMismatchOffersConvertNonsensitiveQuickFix(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `local.file "cfg" {
  filename  = "/tmp/config.env"
  is_secret = true
}

loki.write "logs" {
  endpoint {
    url = local.file.cfg.content
  }
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///secret-to-string-quickfix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(strings.ToLower(notifs), "type mismatch: expected string") {
		t.Fatalf("expected secret-to-string mismatch diagnostic, got: %s", notifs)
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny := notifications[0]["params"].(map[string]any)
	diagsAny := paramsAny["diagnostics"].([]any)

	var stringDiag any
	for _, raw := range diagsAny {
		diag := raw.(map[string]any)
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "type mismatch: expected string") {
			stringDiag = diag
			break
		}
	}
	if stringDiag == nil {
		t.Fatalf("missing expected-string diagnostic in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      204,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///secret-to-string-quickfix.alloy"},
			"range":        stringDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{stringDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	if !strings.Contains(strings.ToLower(resp), "convert.nonsensitive") {
		t.Fatalf("expected convert.nonsensitive quick fix, got: %s", resp)
	}
}

func TestWasmEndpointDetectsSecretToStringMismatchInsideMapValue(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `local.file "secret_mode" {
  filename  = "/tmp/secret.env"
  is_secret = true
}

local.file_match "pandora_kapp_logs" {
  path_targets = [
    {
      "hostname" = local.file.secret_mode.content,
    },
  ]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///secret-to-string-map-value.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(strings.ToLower(notifs), "type mismatch: expected string") {
		t.Fatalf("expected secret->string mismatch diagnostic inside map value, got: %s", notifs)
	}
}

func TestWasmEndpointSecretToStringMapQuickFixReplacesFullReferenceWithoutTrailingChar(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `local.file "secret_mode" {
  filename  = "/tmp/secret.env"
  is_secret = true
}

local.file_match "pandora_kapp_logs" {
  path_targets = [
    {
      "hostname" = local.file.secret_mode.content,
    },
  ]
}
`
	uri := "file:///secret-to-string-map-quickfix.alloy"
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"` + uri + `","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny := notifications[0]["params"].(map[string]any)
	diagsAny := paramsAny["diagnostics"].([]any)

	var stringDiag any
	for _, raw := range diagsAny {
		diag := raw.(map[string]any)
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "type mismatch: expected string") {
			stringDiag = diag
			break
		}
	}
	if stringDiag == nil {
		t.Fatalf("missing expected-string diagnostic in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      205,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"range":        stringDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{stringDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	if !strings.Contains(resp, "convert.nonsensitive(local.file.secret_mode.content)") {
		t.Fatalf("expected full convert.nonsensitive wrap without truncated token, got: %s", resp)
	}
	if strings.Contains(resp, "content)t") {
		t.Fatalf("did not expect trailing residual character after quickfix replacement, got: %s", resp)
	}
}

func TestWasmEndpointMapAndNestedListMapCompletions(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.process "main" {
  forward_to = [loki.write.logs.receiver]

  stage.labels {
    values = { env = "" }
  }
}

database_observability.mysql "targets" {
  targets = [{"__address__" = "localhost:9090"}]
}
`
	openResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":104,"method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///map-and-list-map-completion.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
	if strings.Contains(openResp, `"error"`) {
		t.Fatalf("didOpen returned protocol error: %s", openResp)
	}

	partialMapText := strings.Replace(text, "    values = { env = \"\" }", "    values = ", 1)
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///map-and-list-map-completion.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(partialMapText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	mapResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":105,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///map-and-list-map-completion.alloy"},"position":{"line":4,"character":12}}}`)
	if err != nil {
		t.Fatalf("map completion failed: %v", err)
	}
	if !strings.Contains(mapResp, "{}") {
		t.Fatalf("expected {} completion for map types, got: %s", mapResp)
	}

	partialListText := strings.Replace(text, "  targets = [{\"__address__\" = \"localhost:9090\"}]", "  targets =", 1)
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///map-and-list-map-completion.alloy","version":3},"contentChanges":[{"text":` + quoteJSON(partialListText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	listResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":106,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///map-and-list-map-completion.alloy"},"position":{"line":9,"character":11}}}`)
	if err != nil {
		t.Fatalf("list completion failed: %v", err)
	}
	if !strings.Contains(listResp, `"label":"[]"`) {
		t.Fatalf("expected [] completion for list(map(...)) at list start, got: %s", listResp)
	}
	if strings.Contains(listResp, `"label":"{}"`) {
		t.Fatalf("did not expect {} completion before opening list(map(...)), got: %s", listResp)
	}

	listInsideText := strings.Replace(text, "  targets = [{\"__address__\" = \"localhost:9090\"}]", "  targets = []", 1)
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///map-and-list-map-completion.alloy","version":4},"contentChanges":[{"text":` + quoteJSON(listInsideText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}
	innerResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":107,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///map-and-list-map-completion.alloy"},"position":{"line":9,"character":13}}}`)
	if err != nil {
		t.Fatalf("nested list completion failed: %v", err)
	}
	if !strings.Contains(innerResp, `"label":"{}"`) {
		t.Fatalf("expected {} completion inside list(map(...)), got: %s", innerResp)
	}
}

func TestWasmEndpointMultilineLiteralContexts(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

loki.process "main" {
  forward_to = [loki.write.logs.receiver]

  stage.labels {
    values = {

    }
  }
}

database_observability.mysql "targets" {
	targets = [

	]
}
`
	openResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":105,"method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///multiline-literal-contexts.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
	if strings.Contains(openResp, `"error"`) {
		t.Fatalf("didOpen returned protocol error: %s", openResp)
	}

	mapResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":106,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///multiline-literal-contexts.alloy"},"position":{"line":11,"character":4}}}`)
	if err != nil {
		t.Fatalf("multiline map completion failed: %v", err)
	}
	if strings.Contains(mapResp, `"label":"values"`) {
		t.Fatalf("did not expect parent attribute completion inside multiline map literal, got: %s", mapResp)
	}

	listResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":107,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///multiline-literal-contexts.alloy"},"position":{"line":18,"character":2}}}`)
	if err != nil {
		t.Fatalf("multiline list completion failed: %v", err)
	}
	if !strings.Contains(listResp, `"label":"{}"`) {
		t.Fatalf("expected {} completion inside multiline list(map(...)), got: %s", listResp)
	}
	if strings.Contains(listResp, `"label":"[]"`) {
		t.Fatalf("did not expect [] completion inside multiline list(map(...)), got: %s", listResp)
	}
	if strings.Contains(listResp, `"label":"targets"`) {
		t.Fatalf("did not expect parent attribute completion inside multiline list(map(...)), got: %s", listResp)
	}
}

func TestWasmEndpointListElementQuickFixesArePerElement(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

loki.process "main" {
  forward_to = [loki.write.logs.receiver]

  stage.label_keep {
    values = [1, 2, "env"]
  }
}
`
	openResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":103,"method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///list-elements-quickfix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
	if strings.Contains(openResp, `"error"`) {
		t.Fatalf("didOpen returned protocol error: %s", openResp)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(notifs, "type mismatch: list element — type mismatch: expected string") {
		t.Fatalf("expected list element mismatch diagnostic, got: %s", notifs)
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}
	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) < 2 {
		t.Fatalf("expected at least two list-element diagnostics, got: %v", paramsAny)
	}

	var listDiags []map[string]any
	for _, raw := range diagsAny {
		diag, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "list element") && strings.Contains(msg, "expected string") {
			listDiags = append(listDiags, diag)
		}
	}
	if len(listDiags) < 2 {
		t.Fatalf("expected two separate list element diagnostics, got: %v", diagsAny)
	}

	r1 := listDiags[0]["range"].(map[string]any)["start"].(map[string]any)
	r2 := listDiags[1]["range"].(map[string]any)["start"].(map[string]any)
	if r1["character"] == r2["character"] {
		t.Fatalf("expected distinct diagnostic ranges per list element, got same start char: %v vs %v", r1, r2)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      104,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///list-elements-quickfix.alloy"},
			"range": map[string]any{
				"start": map[string]any{"line": 9, "character": 0},
				"end":   map[string]any{"line": 9, "character": 40},
			},
			"context": map[string]any{"diagnostics": diagsAny},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}
	if strings.Count(strings.ToLower(resp), "wrap value in quotes") < 2 {
		t.Fatalf("expected one quick fix per invalid element, got: %s", resp)
	}
}

func TestWasmEndpointTopLevelCompletionRecoversAfterPartialManualComponentEdit(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	valid := `logging {
  level  = "info"
  format = "logfmt"
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///top-level-partial.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(valid) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	partial := "l"
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///top-level-partial.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(partial) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	completionResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///top-level-partial.alloy"},"position":{"line":0,"character":1}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}
	if !strings.Contains(completionResp, `"label":"logging"`) {
		t.Fatalf("expected top-level logging completion after partial edit, got: %s", completionResp)
	}
	if strings.Contains(completionResp, `"label":"level"`) {
		t.Fatalf("did not expect stale attribute completion at top-level, got: %s", completionResp)
	}
	if !strings.Contains(completionResp, "https://grafana.com/docs/alloy/latest/reference/config-blocks/logging/") {
		t.Fatalf("expected manual component completion to expose config-block documentation link, got: %s", completionResp)
	}

	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///top-level-partial.alloy","version":3},"contentChanges":[{"text":` + quoteJSON(valid) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange restore failed: %v", err)
	}

	hoverResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///top-level-partial.alloy"},"position":{"line":0,"character":0}}}`)
	if err != nil {
		t.Fatalf("hover failed: %v", err)
	}
	if !strings.Contains(hoverResp, "https://grafana.com/docs/alloy/latest/reference/config-blocks/logging/") {
		t.Fatalf("expected hover to include manual config-block documentation link, got: %s", hoverResp)
	}
}

func TestWasmEndpointReportsMissingRequiredAttributesInNestedBlocks(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
  }
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///missing-required-attrs.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(notifs, "missing required attribute 'url' for scope 'loki.write/endpoint'") {
		t.Fatalf("expected missing required nested attribute diagnostic, got: %s", notifs)
	}
}

func TestWasmEndpointQuickFixForMissingRequiredAttribute(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
  }
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///missing-required-quickfix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list in notification params: %v", paramsAny)
	}

	var missingDiag any
	for _, raw := range diagsAny {
		diag, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "missing required attribute 'url'") {
			missingDiag = diag
			break
		}
	}
	if missingDiag == nil {
		t.Fatalf("missing required-attribute diagnostic not found in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///missing-required-quickfix.alloy"},
			"range":        missingDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{missingDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	if !strings.Contains(strings.ToLower(resp), "add missing required attribute 'url'") {
		t.Fatalf("expected missing-required quick fix title, got: %s", resp)
	}
	if !strings.Contains(resp, "url = \\\"\\\"") {
		t.Fatalf("expected quick fix to insert default-valued url, got: %s", resp)
	}
}

func TestWasmEndpointReportsMissingRequiredMapKeyForPathTargets(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `local.file_match "logs" {
	  path_targets = [{"job" = "app"}]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///missing-required-map-key.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(notifs, "missing required map key '__path__' for argument 'path_targets' in component 'local.file_match'") {
		t.Fatalf("expected missing required map key diagnostic, got: %s", notifs)
	}
}

func TestWasmEndpointDoesNotReportMissingRequiredMapKeyWhenCommentPrecedesKey(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `local.file_match "application_logs" {
  path_targets = [
    {
      // test
      "__path__" = "/var/log/service-a/*.log",
      "app"      = "collector_a",
    },
  ]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///missing-required-map-key-comment-precedes-key.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if strings.Contains(notifs, "missing required map key '__path__'") {
		t.Fatalf("did not expect missing required map key diagnostic when key is present after comment, got: %s", notifs)
	}
}

func TestWasmEndpointQuickFixForMissingRequiredMapKey(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `local.file_match "logs" {
  path_targets = [{"job" = "app"}]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///missing-required-map-key-quickfix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list in notification params: %v", paramsAny)
	}

	var missingDiag any
	for _, raw := range diagsAny {
		diag, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "missing required map key '__path__'") {
			missingDiag = diag
			break
		}
	}
	if missingDiag == nil {
		t.Fatalf("missing required map-key diagnostic not found in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///missing-required-map-key-quickfix.alloy"},
			"range":        missingDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{missingDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	if !strings.Contains(strings.ToLower(resp), "add missing required map key '__path__'") {
		t.Fatalf("expected missing-required map key quick fix title, got: %s", resp)
	}
	if !strings.Contains(resp, `\"__path__\"`) || !strings.Contains(resp, `/var/**/*.log`) {
		t.Fatalf("expected quick fix to insert __path__ default value, got: %s", resp)
	}
}

func TestWasmEndpointQuickFixForMissingRequiredMapKeyMultilinePlacement(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	uri := "file:///missing-required-map-key-quickfix-multiline.alloy"
	text := `local.file_match "application_logs" {
  path_targets = [
    {
      "app"      = collector_a,
    },
  ]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"` + uri + `","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list in notification params: %v", paramsAny)
	}

	var missingDiag any
	for _, raw := range diagsAny {
		diag, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "missing required map key '__path__'") {
			missingDiag = diag
			break
		}
	}
	if missingDiag == nil {
		t.Fatalf("missing required map-key diagnostic not found in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"range":        missingDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{missingDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	if !strings.Contains(strings.ToLower(resp), "add missing required map key '__path__'") {
		t.Fatalf("expected missing-required map key quick fix title, got: %s", resp)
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
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid codeAction response JSON: %v", err)
	}

	found := false
	for _, action := range decoded.Result {
		if !strings.Contains(strings.ToLower(action.Title), "missing required map key '__path__'") {
			continue
		}
		edits := action.Edit.Changes[uri]
		if len(edits) == 0 {
			continue
		}
		edit := edits[0]
		found = true

		if edit.Range.Start.Line != 4 || edit.Range.Start.Character != 0 || edit.Range.End.Line != 4 || edit.Range.End.Character != 0 {
			t.Fatalf("expected insertion at start of closing map-brace line (line 4, char 0), got range=%+v", edit.Range)
		}
		expectedNewText := "      \"__path__\" = \"/var/**/*.log\",\n"
		if edit.NewText != expectedNewText {
			t.Fatalf("unexpected quick fix text: got=%q want=%q", edit.NewText, expectedNewText)
		}
		if strings.HasPrefix(strings.TrimSpace(edit.NewText), ",") {
			t.Fatalf("quick fix text must not start with a standalone comma, got: %q", edit.NewText)
		}
		break
	}

	if !found {
		t.Fatalf("expected a quick fix edit for missing required map key, got response: %s", resp)
	}
}

func TestWasmEndpointQuickFixForAllMissingRequiredAttributes(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `prometheus.scrape "main" {
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///missing-required-bulk-quickfix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list in notification params: %v", paramsAny)
	}

	missingDiags := make([]any, 0, len(diagsAny))
	for _, raw := range diagsAny {
		diag, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "missing required attribute") {
			missingDiags = append(missingDiags, diag)
		}
	}
	if len(missingDiags) < 2 {
		t.Fatalf("expected at least two missing-required diagnostics, got: %v", missingDiags)
	}

	firstDiag, ok := missingDiags[0].(map[string]any)
	if !ok {
		t.Fatalf("first missing diagnostic has invalid shape: %T", missingDiags[0])
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///missing-required-bulk-quickfix.alloy"},
			"range":        firstDiag["range"],
			"context":      map[string]any{"diagnostics": missingDiags},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	if !strings.Contains(strings.ToLower(resp), "add all") || !strings.Contains(strings.ToLower(resp), "missing required attributes") {
		t.Fatalf("expected bulk missing-required quick fix title, got: %s", resp)
	}
	if !strings.Contains(resp, "forward_to = []") {
		t.Fatalf("expected bulk quick fix to insert forward_to with [] default, got: %s", resp)
	}
	if !strings.Contains(resp, "targets = []") {
		t.Fatalf("expected bulk quick fix to insert targets with [] default, got: %s", resp)
	}
}

func TestWasmEndpointFunctionValidationChecksArgsAndReturnType(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "bad_args" {
  endpoint {
    url = sys.env(123)
  }
}

loki.write "bad_return" {
  endpoint {
    url = string.split("a,b", ",")
  }
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///function-validation.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(strings.ToLower(notifs), "function 'sys.env' argument 'key': type mismatch: expected string") {
		t.Fatalf("expected function argument type diagnostic, got: %s", notifs)
	}
	if !strings.Contains(strings.ToLower(notifs), "type mismatch: expected string") {
		t.Fatalf("expected function return type mismatch diagnostic, got: %s", notifs)
	}
}

func TestWasmEndpointCompletionAndHoverShowSymbolKinds(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  
  endpoint {
    
  }
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///symbol-kinds.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	blockResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///symbol-kinds.alloy"},"position":{"line":1,"character":2}}}`)
	if err != nil {
		t.Fatalf("block completion failed: %v", err)
	}

	var blockDecoded completionResponse
	if err := json.Unmarshal([]byte(blockResp), &blockDecoded); err != nil {
		t.Fatalf("invalid block completion JSON: %v", err)
	}
	foundBlockKind := false
	for _, item := range blockDecoded.Items() {
		if item.Label == "wal" && strings.Contains(item.Detail, "Block | optional") {
			foundBlockKind = true
			break
		}
	}
	if !foundBlockKind {
		t.Fatalf("expected optional block completion with block detail format, got: %s", blockResp)
	}

	argResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///symbol-kinds.alloy"},"position":{"line":3,"character":4}}}`)
	if err != nil {
		t.Fatalf("argument completion failed: %v", err)
	}

	var argDecoded completionResponse
	if err := json.Unmarshal([]byte(argResp), &argDecoded); err != nil {
		t.Fatalf("invalid argument completion JSON: %v", err)
	}
	foundArgumentKind := false
	for _, item := range argDecoded.Items() {
		if item.Label == "url" && strings.Contains(item.Detail, "Argument | string | required") {
			foundArgumentKind = true
			break
		}
	}
	if !foundArgumentKind {
		t.Fatalf("expected url completion with argument detail format, got: %s", argResp)
	}

	fullCallText := `loki.write "logs" {
  endpoint {
    url = string.tr
  }
}
`
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///symbol-kinds.alloy","version":3},"contentChanges":[{"text":` + quoteJSON(fullCallText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	fnResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":4,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///symbol-kinds.alloy"},"position":{"line":2,"character":19}}}`)
	if err != nil {
		t.Fatalf("function completion failed: %v", err)
	}

	var fnDecoded completionResponse
	if err := json.Unmarshal([]byte(fnResp), &fnDecoded); err != nil {
		t.Fatalf("invalid function completion JSON: %v", err)
	}
	foundFunctionKind := false
	for _, item := range fnDecoded.Items() {
		if item.Label == "string.trim" && strings.HasPrefix(item.Detail, "Fn [string] (") {
			foundFunctionKind = true
			break
		}
	}
	if !foundFunctionKind {
		t.Fatalf("expected string.trim completion with function kind and return type, got: %s", fnResp)
	}

	fullCallText = strings.Replace(fullCallText, "url = string.tr", "url = string.trim(\"abc\", \"a\")", 1)
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///symbol-kinds.alloy","version":4},"contentChanges":[{"text":` + quoteJSON(fullCallText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	hoverResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":5,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///symbol-kinds.alloy"},"position":{"line":2,"character":15}}}`)
	if err != nil {
		t.Fatalf("hover failed: %v", err)
	}
	if !strings.Contains(hoverResp, "[Function]") {
		t.Fatalf("expected function hover kind suffix in title, got: %s", hoverResp)
	}
	if !strings.Contains(hoverResp, "[Function] string.trim(") || (!strings.Contains(hoverResp, "-> string") && !strings.Contains(hoverResp, "-\\u003e string")) || !strings.Contains(hoverResp, "Parameters:**") {
		t.Fatalf("expected function hover typed signature line, got: %s", hoverResp)
	}
}

func TestWasmEndpointCompletionOrdersArgumentsBeforeBlocks(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.process "main" {
  
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///completion-order.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///completion-order.alloy"},"position":{"line":1,"character":2}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	firstBlockIndex := -1
	for i, item := range decoded.Items() {
		if strings.HasPrefix(item.Detail, "Block | ") {
			firstBlockIndex = i
			break
		}
	}
	if firstBlockIndex < 0 {
		t.Fatalf("expected at least one block completion item, got: %s", resp)
	}

	for i := firstBlockIndex + 1; i < len(decoded.Items()); i++ {
		if strings.HasPrefix(decoded.Items()[i].Detail, "Argument | ") {
			t.Fatalf("expected all arguments before blocks, but found argument %q after blocks in: %s", decoded.Items()[i].Label, resp)
		}
	}
}

func TestWasmEndpointBoolCompletionAndQuickFixes(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	completionText := `beyla.ebpf "agent" {
	  debug = false
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///bool-completion.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(completionText) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	completionResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bool-completion.alloy"},"position":{"line":1,"character":10}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(completionResp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}
	if len(decoded.Items()) < 2 {
		t.Fatalf("expected at least two completion items for bool field, got: %s", completionResp)
	}
	if decoded.Items()[0].Label != "true" || decoded.Items()[1].Label != "false" {
		t.Fatalf("expected true/false first in bool completion, got: %s", completionResp)
	}

	invalidBoolText := `beyla.ebpf "agent" {
  debug = "wrong"
}
`
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///bool-quickfix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(invalidBoolText) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(strings.ToLower(notifs), "type mismatch: expected bool") {
		t.Fatalf("expected bool diagnostic, got: %s", notifs)
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}
	var diagsAny []any
	for _, notif := range notifications {
		paramsAny, ok := notif["params"].(map[string]any)
		if !ok {
			continue
		}
		if fmt.Sprint(paramsAny["uri"]) != "file:///bool-quickfix.alloy" {
			continue
		}
		diagnostics, ok := paramsAny["diagnostics"].([]any)
		if !ok || len(diagnostics) == 0 {
			continue
		}
		diagsAny = diagnostics
		break
	}
	if len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list for bool quick-fix document: %v", notifications)
	}

	var boolDiag any
	for _, raw := range diagsAny {
		diag, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "type mismatch: expected bool") {
			boolDiag = diag
			break
		}
	}
	if boolDiag == nil {
		t.Fatalf("missing expected bool diagnostic in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///bool-quickfix.alloy"},
			"range":        boolDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{boolDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(resp), "replace with 'true'") || !strings.Contains(strings.ToLower(resp), "replace with 'false'") {
		t.Fatalf("expected true/false quick fixes for bool mismatch, got: %s", resp)
	}
}

func TestWasmEndpointForwardToQuickFixFiltersInvalidReferenceCandidates(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
  }
}

local.file_match "app" {
  path_targets = [{"__path__" = "/var/log/*.log", "job" = "app"}]
}

loki.source.file "main" {
	targets = local.file_match.app.targets
  forward_to = [loki.write.logs.reciever]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///forward-to-fix-filter.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(strings.ToLower(notifs), "reference does not exist") {
		t.Fatalf("expected reference diagnostic, got: %s", notifs)
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	paramsAny := notifications[0]["params"].(map[string]any)
	diagsAny := paramsAny["diagnostics"].([]any)

	var refDiag any
	for _, raw := range diagsAny {
		diag, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		msg := strings.ToLower(fmt.Sprint(diag["message"]))
		if strings.Contains(msg, "reference does not exist") {
			refDiag = diag
			break
		}
	}
	if refDiag == nil {
		t.Fatalf("missing reference diagnostic in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///forward-to-fix-filter.alloy"},
			"range":        refDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{refDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}

	if strings.Contains(strings.ToLower(resp), "local.file_match.app.targets") {
		t.Fatalf("did not expect non-receiver quick-fix candidate for forward_to, got: %s", resp)
	}
	if !strings.Contains(strings.ToLower(resp), "loki.write.logs.receiver") {
		t.Fatalf("expected receiver replacement quick-fix, got: %s", resp)
	}
}

func TestWasmEndpointReferencesResolveUsagesInsteadOfHomonymousBlocks(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `prometheus.remote_write "default" {
  endpoint {
    url = "http://localhost:9009/api/v1/write"
  }
}

prometheus.scrape "main" {
  targets = [{"__address__" = "localhost:9090"}]
  forward_to = [prometheus.remote_write.default.receiver]
}

prometheus.scrape "backup" {
  targets = [{"__address__" = "localhost:9091"}]
  forward_to = [prometheus.remote_write.default.receiver]
}

prometheus.remote_write "other" {
  endpoint {
    url = "http://localhost:9010/api/v1/write"
  }
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///references-usage-resolution.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	referencesResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/references","params":{"textDocument":{"uri":"file:///references-usage-resolution.alloy"},"position":{"line":0,"character":12},"context":{"includeDeclaration":true}}}`)
	if err != nil {
		t.Fatalf("references failed: %v", err)
	}

	var decoded struct {
		Result []struct {
			Range struct {
				Start struct {
					Line int `json:"line"`
				} `json:"start"`
			} `json:"range"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(referencesResp), &decoded); err != nil {
		t.Fatalf("invalid references response JSON: %v", err)
	}
	if len(decoded.Result) < 3 {
		t.Fatalf("expected declaration + usages in references, got: %s", referencesResp)
	}

	lines := map[int]bool{}
	for _, loc := range decoded.Result {
		lines[loc.Range.Start.Line] = true
	}
	if !lines[0] || !lines[8] || !lines[13] {
		t.Fatalf("expected references on declaration and both usage lines, got lines=%v response=%s", lines, referencesResp)
	}
	if lines[16] {
		t.Fatalf("did not expect homonymous block declaration as a reference, got lines=%v response=%s", lines, referencesResp)
	}
}

func TestWasmEndpointDuplicateAttributeDiagnosticAndDeleteQuickFix(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.write "logs" {
  endpoint {
    url = "http://localhost:3100/loki/api/v1/push"
    url = "http://localhost:3100/loki/api/v1/push"
  }
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///duplicate-attr-fix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(notifs, "duplicate attribute 'url'") {
		t.Fatalf("expected duplicate attribute diagnostic, got: %s", notifs)
	}
	if !strings.Contains(notifs, "already declared at line") {
		t.Fatalf("expected duplicate diagnostic to include first declaration position, got: %s", notifs)
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list in notification params: %v", paramsAny)
	}

	var duplicateDiag any
	for _, raw := range diagsAny {
		d := raw.(map[string]any)
		if strings.Contains(strings.ToLower(fmt.Sprint(d["message"])), "duplicate attribute") {
			duplicateDiag = d
			break
		}
	}
	if duplicateDiag == nil {
		t.Fatalf("missing duplicate-attribute diagnostic in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///duplicate-attr-fix.alloy"},
			"range":        duplicateDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{duplicateDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(resp), "remove duplicate declaration") {
		t.Fatalf("expected duplicate removal quick fix, got: %s", resp)
	}
	if !strings.Contains(resp, `"newText":""`) {
		t.Fatalf("expected duplicate removal quick fix to delete text, got: %s", resp)
	}
}

func TestWasmEndpointDuplicateBlockDiagnosticAndDeleteQuickFix(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `logging {
  level = "info"
}

logging {
  level = "debug"
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///duplicate-block-fix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(notifs, "duplicate configuration block: logging") {
		t.Fatalf("expected duplicate block diagnostic, got: %s", notifs)
	}
	if !strings.Contains(notifs, "already declared at line") {
		t.Fatalf("expected duplicate diagnostic to include first declaration position, got: %s", notifs)
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list in notification params: %v", paramsAny)
	}

	var duplicateDiag any
	for _, raw := range diagsAny {
		d := raw.(map[string]any)
		if strings.Contains(strings.ToLower(fmt.Sprint(d["message"])), "duplicate configuration block") {
			duplicateDiag = d
			break
		}
	}
	if duplicateDiag == nil {
		t.Fatalf("missing duplicate-block diagnostic in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///duplicate-block-fix.alloy"},
			"range":        duplicateDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{duplicateDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(resp), "remove duplicate declaration") {
		t.Fatalf("expected duplicate removal quick fix, got: %s", resp)
	}
	if !strings.Contains(resp, `"newText":""`) {
		t.Fatalf("expected duplicate removal quick fix to delete text, got: %s", resp)
	}
}

func TestWasmEndpointDuplicateMapKeyDiagnosticAndDeleteQuickFix(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `local.file_match "logs" {
  path_targets = [
    {
      "__path__" = "/var/log/service-a/*.log",
      "job" = "service_a",
      "__path__" = "/var/log/service-b/*.log",
    },
  ]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///duplicate-map-key-fix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(strings.ToLower(notifs), "duplicate map key '__path__'") {
		t.Fatalf("expected duplicate map key diagnostic, got: %s", notifs)
	}
	if !strings.Contains(notifs, "already declared at line") {
		t.Fatalf("expected duplicate map key diagnostic to include first declaration position, got: %s", notifs)
	}

	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list in notification params: %v", paramsAny)
	}

	var duplicateDiag any
	for _, raw := range diagsAny {
		d := raw.(map[string]any)
		if strings.Contains(strings.ToLower(fmt.Sprint(d["message"])), "duplicate map key") {
			duplicateDiag = d
			break
		}
	}
	if duplicateDiag == nil {
		t.Fatalf("missing duplicate-map-key diagnostic in %v", diagsAny)
	}
	if !strings.HasSuffix(strings.TrimSpace(fmt.Sprint(duplicateDiag.(map[string]any)["message"])), ".") {
		t.Fatalf("expected duplicate map key diagnostic message to end with punctuation, got: %s", fmt.Sprint(duplicateDiag.(map[string]any)["message"]))
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///duplicate-map-key-fix.alloy"},
			"range":        duplicateDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{duplicateDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(resp), "remove duplicate declaration") {
		t.Fatalf("expected duplicate removal quick fix, got: %s", resp)
	}
	if !strings.Contains(resp, `"newText":""`) {
		t.Fatalf("expected duplicate removal quick fix to delete text, got: %s", resp)
	}
	var decoded struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid codeAction response JSON-RPC envelope: %v", err)
	}
	var actions []map[string]any
	if err := json.Unmarshal(decoded.Result, &actions); err != nil {
		t.Fatalf("invalid codeAction response JSON: %v", err)
	}
	var duplicateAction map[string]any
	for _, action := range actions {
		if strings.Contains(strings.ToLower(fmt.Sprint(action["title"])), "remove duplicate declaration") {
			duplicateAction = action
			break
		}
	}
	if duplicateAction == nil {
		t.Fatalf("missing duplicate removal quick fix in %v", actions)
	}
	edit, ok := duplicateAction["edit"].(map[string]any)
	if !ok {
		t.Fatalf("missing edit in duplicate quick fix: %v", duplicateAction)
	}
	changes, ok := edit["changes"].(map[string]any)
	if !ok {
		t.Fatalf("missing changes in duplicate quick fix edit: %v", edit)
	}
	uriChanges, ok := changes["file:///duplicate-map-key-fix.alloy"].([]any)
	if !ok || len(uriChanges) != 1 {
		t.Fatalf("expected one text edit for duplicate quick fix, got: %v", changes)
	}
	textEdit := uriChanges[0].(map[string]any)
	rangeObj := textEdit["range"].(map[string]any)
	start := rangeObj["start"].(map[string]any)
	end := rangeObj["end"].(map[string]any)
	if int(start["line"].(float64)) != 5 || int(end["line"].(float64)) != 6 {
		t.Fatalf("expected duplicate quick fix to delete only the duplicate line, got range=%v", rangeObj)
	}
}

func TestWasmEndpointReportsMissingAndForbiddenTopLevelLabels(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `import.file {
  filename = "module.alloy"
}

logging "custom" {
  level = "info"
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///labels-validation.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(notifs, `block 'import.file' must have a label`) || !strings.Contains(notifs, `NAMESPACE`) {
		t.Fatalf("expected missing-label diagnostic for import.file, got: %s", notifs)
	}
	if !strings.Contains(notifs, "block 'logging' does not accept a label") {
		t.Fatalf("expected forbidden-label diagnostic for logging, got: %s", notifs)
	}
}

func TestWasmEndpointForbiddenLabelQuickFixRemovesLabel(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `logging "custom" {
  level = "info"
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///forbidden-label-fix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	var notifications []map[string]any
	if err := json.Unmarshal([]byte(notifs), &notifications); err != nil {
		t.Fatalf("invalid notifications JSON: %v", err)
	}
	if len(notifications) == 0 {
		t.Fatalf("expected diagnostics notification, got empty list")
	}

	paramsAny, ok := notifications[0]["params"].(map[string]any)
	if !ok {
		t.Fatalf("missing diagnostics params in notification: %v", notifications[0])
	}
	diagsAny, ok := paramsAny["diagnostics"].([]any)
	if !ok || len(diagsAny) == 0 {
		t.Fatalf("missing diagnostics list in notification params: %v", paramsAny)
	}

	var labelDiag any
	for _, raw := range diagsAny {
		d := raw.(map[string]any)
		if strings.Contains(strings.ToLower(fmt.Sprint(d["message"])), "does not accept a label") {
			labelDiag = d
			break
		}
	}
	if labelDiag == nil {
		t.Fatalf("missing forbidden-label diagnostic in %v", diagsAny)
	}

	codeActionReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "textDocument/codeAction",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///forbidden-label-fix.alloy"},
			"range":        labelDiag.(map[string]any)["range"],
			"context":      map[string]any{"diagnostics": []any{labelDiag}},
		},
	}
	b, _ := json.Marshal(codeActionReq)
	resp, err := ep.HandleMessage(string(b))
	if err != nil {
		t.Fatalf("codeAction failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(resp), "remove block label") {
		t.Fatalf("expected label-removal quick fix, got: %s", resp)
	}
	if !strings.Contains(resp, `"newText":""`) {
		t.Fatalf("expected label-removal quick fix to delete text, got: %s", resp)
	}
}

func TestWasmEndpointDuplicateArgumentLabelDiagnostic(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `declare "mod" {
  argument "token" {}
  argument "token" {}
  argument "env" {}
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///duplicate-argument-label.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	notifs := ep.DrainNotifications()
	if !strings.Contains(notifs, `duplicate nested block 'argument \"token\"'`) {
		t.Fatalf("expected duplicate argument-label diagnostic, got: %s", notifs)
	}
	if strings.Contains(notifs, `duplicate nested block 'argument "env"'`) {
		t.Fatalf("did not expect duplicate diagnostic for distinct argument label, got: %s", notifs)
	}
	if !strings.Contains(notifs, "already declared at line") {
		t.Fatalf("expected duplicate diagnostic to include first declaration position, got: %s", notifs)
	}
}

func TestWasmEndpointConfigBlockLabelPlaceholderInCompletionAndHover(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := "imp\n"
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///config-label-placeholder.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	completionResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///config-label-placeholder.alloy"},"position":{"line":0,"character":3}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}
	if !strings.Contains(completionResp, `"label":"import.file"`) {
		t.Fatalf("expected import.file completion, got: %s", completionResp)
	}
	if !strings.Contains(completionResp, `Configuration Block | import.file`) || !strings.Contains(completionResp, `NAMESPACE`) {
		t.Fatalf("expected placeholder in completion detail, got: %s", completionResp)
	}
	if !strings.Contains(completionResp, `"label":"import.file"`) || !strings.Contains(completionResp, `${1:`) || !strings.Contains(completionResp, `NAMESPACE`) {
		t.Fatalf("expected placeholder in completion snippet, got: %s", completionResp)
	}

	valid := `import.file "local" {
  filename = "module.alloy"
}
`
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///config-label-placeholder.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(valid) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	hoverResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///config-label-placeholder.alloy"},"position":{"line":0,"character":2}}}`)
	if err != nil {
		t.Fatalf("hover failed: %v", err)
	}
	if !strings.Contains(hoverResp, `[Configuration Block] import.file`) || !strings.Contains(hoverResp, `NAMESPACE`) {
		t.Fatalf("expected placeholder in hover title, got: %s", hoverResp)
	}
}

func TestWasmEndpointDocumentStructurePreservedOnIncompleteEdit(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	// Start with complete, valid document
	valid := `prometheus.scrape "default" {
  targets = [{"__address__" = "localhost:9090"}]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///test-incomplete.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(valid) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Get completions at end to verify document structure is loaded
	completionResp1, _ := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///test-incomplete.alloy"},"position":{"line":3,"character":0}}}`)
	if !strings.Contains(completionResp1, `prometheus`) {
		t.Fatalf("expected top-level completions for prometheus components, got: %s", completionResp1)
	}

	// Now type an incomplete new block (opening brace without closing)
	incomplete := valid + "logging {"
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///test-incomplete.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(incomplete) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	// Completions should still offer prometheus, not just logging block contents
	// This tests that the previous structure is preserved even though current parse is incomplete
	completionResp2, _ := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///test-incomplete.alloy"},"position":{"line":4,"character":0}}}`)
	if !strings.Contains(completionResp2, `prometheus`) && !strings.Contains(completionResp2, `logging`) {
		t.Fatalf("expected top-level completions after incomplete edit, got: %s", completionResp2)
	}
}

func TestWasmEndpointDocumentSymbolsRemainAvailableDuringIncrementalIncompleteEdit(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.source.file "condor" {
	targets = local.file_match.condor.targets
	tail_from_end = true
}

loki.source.file "bitvize" {
	forward_to = [loki.process.condor.receiver]
}
`

	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///symbols-incomplete-incremental.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Incremental in-line edit that keeps an unfinished token on the second block line.
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///symbols-incomplete-incremental.alloy","version":2},"contentChanges":[{"range":{"start":{"line":6,"character":1},"end":{"line":6,"character":11}},"text":"forw"}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/documentSymbol","params":{"textDocument":{"uri":"file:///symbols-incomplete-incremental.alloy"}}}`)
	if err != nil {
		t.Fatalf("documentSymbol failed: %v", err)
	}

	if !strings.Contains(resp, `"loki.source.file \"condor\""`) || !strings.Contains(resp, `"loki.source.file \"bitvize\""`) {
		t.Fatalf("expected document symbols to remain available during incomplete incremental edit, got: %s", resp)
	}
}

func TestWasmEndpointStaleValueContextAfterDeletion(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	// BUG #3 TEST: Value context should reset after deleting value
	// Start with format = "logfmt"
	initialText := `loki.source.file "local" {
  targets = ["/var/logs/app.log"]
  format = "logfmt"
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///bug3.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(initialText) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Get completions when format is assigned (should only show string-related completions)
	resp1, _ := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bug3.alloy"},"position":{"line":2,"character":33}}}`)
	var dec1 completionResponse
	json.Unmarshal([]byte(resp1), &dec1)

	// Now delete the value, leaving just "format = "
	deletedText := `loki.source.file "local" {
  targets = ["/var/logs/app.log"]
  format = 
}
`
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug3.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(deletedText) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	// After deletion, cursor at "format = |" should offer block arguments, not value suggestions
	resp2, _ := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bug3.alloy"},"position":{"line":2,"character":10}}}`)
	var dec2 completionResponse
	json.Unmarshal([]byte(resp2), &dec2)

	// BUG #3: If stale value context exists, we get enum/format suggestions instead of block args
	// After fix, we should get block argument suggestions like "tail_from_end"
	foundBlockArg := false
	foundEnumValue := false
	for _, item := range dec2.Items() {
		if strings.Contains(item.Label, "tail_from_end") || strings.Contains(item.Label, "relabel_rules") {
			foundBlockArg = true
		}
		if item.Label == `"logfmt"` || item.Label == `"raw"` {
			foundEnumValue = true
		}
	}

	if foundEnumValue && !foundBlockArg {
		t.Fatalf("BUG #3 DETECTED: Stale value context - got enum values instead of block args. Response: %s", resp2)
	}
}

func TestWasmEndpointCompletionInEmptySiblingBlockUsesComponentArgs(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `loki.source.file "condor" {
	targets = local.file_match.condor.targets
	tail_from_end = true
	forward_to    = [loki.process.condor.receiver]
}
loki.source.file "bitvize" {
	
}
`

	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///sibling-empty-block.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Cursor on the blank indented line inside the second loki.source.file block.
	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///sibling-empty-block.alloy"},"position":{"line":6,"character":1}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	if !strings.Contains(resp, `"label":"targets"`) ||
		!strings.Contains(resp, `"label":"tail_from_end"`) ||
		!strings.Contains(resp, `"label":"forward_to"`) {
		t.Fatalf("expected loki.source.file args inside empty sibling block, got: %s", resp)
	}
}

func TestWasmEndpointCompletionAfterIncrementalSiblingAddUsesComponentArgs(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	initial := `loki.source.file "condor" {
	targets = local.file_match.condor.targets
	tail_from_end = true
	forward_to    = [loki.process.condor.receiver]
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///incremental-sibling-add.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(initial) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	updated := initial + `
loki.source.file "bitvize" {
	
}
`
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///incremental-sibling-add.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(updated) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///incremental-sibling-add.alloy"},"position":{"line":7,"character":1}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	if !strings.Contains(resp, `"label":"targets"`) ||
		!strings.Contains(resp, `"label":"tail_from_end"`) ||
		!strings.Contains(resp, `"label":"forward_to"`) {
		t.Fatalf("expected loki.source.file args after incremental sibling add, got: %s", resp)
	}
}

func TestWasmEndpointCompletionAfterDeletingWholeEnumLineFallsBackToArguments(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	initial := `logging {
	format = "logfmt"
	level  = "info"
}
`

	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///stale-enum-line.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(initial) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Delete the whole "format = ..." line.
	updated := `logging {
	
	level  = "info"
}
`
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///stale-enum-line.alloy","version":2},"contentChanges":[{"text":` + quoteJSON(updated) + `}]}}`)
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///stale-enum-line.alloy"},"position":{"line":1,"character":1}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}
	foundFormat := false
	foundEnumValueItem := false
	for _, item := range decoded.Items() {
		if item.Label == "format" {
			foundFormat = true
		}
		if item.Label == `"logfmt"` || item.Label == `"json"` {
			foundEnumValueItem = true
		}
	}
	if foundEnumValueItem {
		t.Fatalf("expected argument completion after deleting enum line, but enum value items are still proposed: %s", resp)
	}
	if !foundFormat {
		t.Fatalf("expected logging arguments after deleting enum line, got: %s", resp)
	}
}

func TestWasmEndpointCompletionAfterClearingFormatLineByRangeEditFallsBackToArguments(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `logging {
	
	level  = "info"
}
	`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///stale-enum-range-edit.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Simulate typing "format = " on the indented line.
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///stale-enum-range-edit.alloy","version":2},"contentChanges":[{"range":{"start":{"line":1,"character":1},"end":{"line":1,"character":1}},"text":"format = "}]}}`)
	if err != nil {
		t.Fatalf("didChange insert failed: %v", err)
	}

	enumResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///stale-enum-range-edit.alloy"},"position":{"line":1,"character":10}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}
	if !strings.Contains(enumResp, `"label":"\"logfmt\""`) && !strings.Contains(enumResp, `"label":"\"json\""`) {
		t.Fatalf("expected enum value suggestions after typing format =, got: %s", enumResp)
	}

	// Simulate clearing that line content while keeping indentation.
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///stale-enum-range-edit.alloy","version":3},"contentChanges":[{"range":{"start":{"line":1,"character":1},"end":{"line":1,"character":10}},"text":""}]}}`)
	if err != nil {
		t.Fatalf("didChange delete failed: %v", err)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///stale-enum-range-edit.alloy"},"position":{"line":1,"character":1}}}`)
	if err != nil {
		t.Fatalf("completion after clearing line failed: %v", err)
	}

	if strings.Contains(resp, `"label":"\"logfmt\""`) || strings.Contains(resp, `"label":"\"json\""`) {
		t.Fatalf("expected argument completion after clearing format line, still got stale enum values: %s", resp)
	}
	if !strings.Contains(resp, `"label":"format"`) {
		t.Fatalf("expected logging arguments after clearing line content, got: %s", resp)
	}
}

func TestWasmEndpointCompletionAfterDeletingWholeFormatLineAndReTabFallsBackToArguments(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `logging {
	
	level  = "info"
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///stale-enum-delete-line-retab.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///stale-enum-delete-line-retab.alloy","version":2},"contentChanges":[{"range":{"start":{"line":1,"character":1},"end":{"line":1,"character":1}},"text":"format = "}]}}`)
	if err != nil {
		t.Fatalf("didChange insert failed: %v", err)
	}

	enumResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///stale-enum-delete-line-retab.alloy"},"position":{"line":1,"character":10}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}
	if !strings.Contains(enumResp, `"label":"\"logfmt\""`) && !strings.Contains(enumResp, `"label":"\"json\""`) {
		t.Fatalf("expected enum value suggestions after typing format =, got: %s", enumResp)
	}

	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///stale-enum-delete-line-retab.alloy","version":3},"contentChanges":[{"range":{"start":{"line":1,"character":0},"end":{"line":2,"character":0}},"text":""}]}}`)
	if err != nil {
		t.Fatalf("didChange delete whole line failed: %v", err)
	}
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///stale-enum-delete-line-retab.alloy","version":4},"contentChanges":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":0}},"text":"\t\n"}]}}`)
	if err != nil {
		t.Fatalf("didChange retab failed: %v", err)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///stale-enum-delete-line-retab.alloy"},"position":{"line":1,"character":1}}}`)
	if err != nil {
		t.Fatalf("completion after delete+retab failed: %v", err)
	}

	if strings.Contains(resp, `"label":"\"logfmt\""`) || strings.Contains(resp, `"label":"\"json\""`) {
		t.Fatalf("expected argument completion after deleting whole line and retab, still got stale enum values: %s", resp)
	}
	if !strings.Contains(resp, `"label":"format"`) {
		t.Fatalf("expected logging arguments after deleting whole line and retab, got: %s", resp)
	}
}

func TestWasmEndpointEnumCompletionWithPreTypedQuotesUsesUnquotedInsertText(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	text := `logging {
	format = "
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///quote-prefix.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///quote-prefix.alloy"},"position":{"line":1,"character":10}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	// With a pre-typed opening quote, enum insert text must not contain extra quotes.
	if strings.Contains(resp, `"label":"\"json\""`) && strings.Contains(resp, `"insertText":"\"json\""`) {
		t.Fatalf("expected unquoted enum insert text when quote is already typed, got: %s", resp)
	}
}

func TestWasmEndpointEnumCompletionWithPreQuotedString(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	// BUG #1 DETAILED: Test that document structure is truly preserved
	// When user has valid config and types an incomplete block
	text := `prometheus.scrape "default" {
  targets = [{"__address__" = "localhost:9090"}]
}
logging {
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///bug1.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Request completion at line 5 (after the incomplete logging block)
	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bug1.alloy"},"position":{"line":4,"character":0}}}`)
	if err != nil {
		t.Fatalf("completion after incomplete edit failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	// Should have top-level completions (prometheus components)
	// If BUG #1 exists, structure collapsed and we get wrong context
	foundPrometheus := false
	for _, item := range decoded.Items() {
		if strings.Contains(item.Label, "prometheus") {
			foundPrometheus = true
			break
		}
	}

	if !foundPrometheus {
		t.Fatalf("BUG #1 DETECTED: Expected prometheus completions after incomplete block, got: %s", resp)
	}
}

func TestWasmEndpointEnumCompletionWithPreQuotedString_Bug4(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	// BUG #4: Test that when user types level = "" and triggers completion,
	// the enum suggestions use proper format without extra quotes
	// Before fix: accepting "info" between "" would create ""info""
	text := `logging {
  level = ""
}
`
	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///enum-quote.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(text) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Request completion between the two quotes: level = "|"
	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///enum-quote.alloy"},"position":{"line":1,"character":11}}}`)
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	// Find "info" completion - it should show as "info" not with extra quotes
	foundInfo := false
	for _, item := range decoded.Items() {
		if item.Label == `"info"` {
			foundInfo = true
			if strings.Contains(resp, `"label":"\"info\""`) && strings.Contains(resp, `"insertText":"\"info\""`) {
				t.Fatalf("BUG #4: expected unquoted insertText when cursor is inside quotes, got: %s", resp)
			}
			break
		}
	}
	if !foundInfo {
		t.Fatalf("BUG #4: expected 'info' enum completion, got: %s", resp)
	}
}

// TestWasmEndpointCompletionAfterIncrementalAttrDeletionFromSiblingBlock tests Bug 1:
// A "bitvize" block initially has all 3 attrs. The user deletes their content one-by-one
// via incremental range edits (leaving the indented blank line). After each deletion,
// the newly-absent attr must reappear in completions; when all three are gone ALL should be offered.
func TestWasmEndpointCompletionAfterIncrementalAttrDeletionFromSiblingBlock(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	// Both blocks initially have all their attrs.
	// Lines:
	//  0: loki.source.file "condor" {
	//  1:   \ttargets = local.file_match.condor.targets                   (len=42)
	//  2:   \ttail_from_end = true                                        (len=21)
	//  3:   \tforward_to    = [loki.process.condor.receiver]              (len=47)
	//  4: }
	//  5: loki.source.file "bitvize" {
	//  6:   \ttargets = local.file_match.bitvize.targets                  (len=43)
	//  7:   \ttail_from_end = false                                       (len=22)
	//  8:   \tforward_to    = [loki.process.bitvize.receiver]             (len=48)
	//  9: }
	initial := "loki.source.file \"condor\" {\n\ttargets = local.file_match.condor.targets\n\ttail_from_end = true\n\tforward_to    = [loki.process.condor.receiver]\n}\nloki.source.file \"bitvize\" {\n\ttargets = local.file_match.bitvize.targets\n\ttail_from_end = false\n\tforward_to    = [loki.process.bitvize.receiver]\n}\n"

	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///bug1-incremental-delete.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(initial) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// --- Step 0: All 3 attrs present in bitvize → none of the 3 should be offered. ---
	resp0, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":10,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bug1-incremental-delete.alloy"},"position":{"line":6,"character":1}}}`)
	if err != nil {
		t.Fatalf("step0 completion failed: %v", err)
	}
	var dec0 completionResponse
	if err := json.Unmarshal([]byte(resp0), &dec0); err != nil {
		t.Fatalf("step0 JSON: %v", err)
	}
	for _, item := range dec0.Items() {
		if item.Label == "targets" || item.Label == "tail_from_end" || item.Label == "forward_to" {
			t.Fatalf("step0: did not expect %q when all attrs still declared, got: %s", item.Label, resp0)
		}
	}

	// --- Step 1: Delete forward_to content from line 8 (keep leading \t). ---
	// Line 8: "\tforward_to    = [loki.process.bitvize.receiver]" — len=48
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug1-incremental-delete.alloy","version":2},"contentChanges":[{"range":{"start":{"line":8,"character":1},"end":{"line":8,"character":48}},"text":""}]}}`)
	if err != nil {
		t.Fatalf("step1 didChange failed: %v", err)
	}
	resp1, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":11,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bug1-incremental-delete.alloy"},"position":{"line":6,"character":1}}}`)
	if err != nil {
		t.Fatalf("step1 completion failed: %v", err)
	}
	var dec1 completionResponse
	if err := json.Unmarshal([]byte(resp1), &dec1); err != nil {
		t.Fatalf("step1 JSON: %v", err)
	}
	labels1 := make(map[string]bool)
	for _, item := range dec1.Items() {
		labels1[item.Label] = true
	}
	if !labels1["forward_to"] {
		t.Fatalf("step1: expected 'forward_to' after deleting it, got: %s", resp1)
	}
	if labels1["targets"] || labels1["tail_from_end"] {
		t.Fatalf("step1: must not offer already-present targets/tail_from_end, got: %s", resp1)
	}

	// --- Step 2: Delete tail_from_end content from line 7 (keep leading \t). ---
	// Line 7: "\ttail_from_end = false" — len=22
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug1-incremental-delete.alloy","version":3},"contentChanges":[{"range":{"start":{"line":7,"character":1},"end":{"line":7,"character":22}},"text":""}]}}`)
	if err != nil {
		t.Fatalf("step2 didChange failed: %v", err)
	}
	resp2, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":12,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bug1-incremental-delete.alloy"},"position":{"line":6,"character":1}}}`)
	if err != nil {
		t.Fatalf("step2 completion failed: %v", err)
	}
	var dec2 completionResponse
	if err := json.Unmarshal([]byte(resp2), &dec2); err != nil {
		t.Fatalf("step2 JSON: %v", err)
	}
	labels2 := make(map[string]bool)
	for _, item := range dec2.Items() {
		labels2[item.Label] = true
	}
	if !labels2["forward_to"] || !labels2["tail_from_end"] {
		t.Fatalf("step2: expected both 'forward_to' and 'tail_from_end' after deleting them, got: %s", resp2)
	}
	if labels2["targets"] {
		t.Fatalf("step2: must not offer still-present 'targets', got: %s", resp2)
	}

	// --- Step 3: Delete targets content from line 6 (keep leading \t). ---
	// Line 6: "\ttargets = local.file_match.bitvize.targets" — len=43
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug1-incremental-delete.alloy","version":4},"contentChanges":[{"range":{"start":{"line":6,"character":1},"end":{"line":6,"character":43}},"text":""}]}}`)
	if err != nil {
		t.Fatalf("step3 didChange failed: %v", err)
	}
	resp3, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":13,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bug1-incremental-delete.alloy"},"position":{"line":6,"character":1}}}`)
	if err != nil {
		t.Fatalf("step3 completion failed: %v", err)
	}
	var dec3 completionResponse
	if err := json.Unmarshal([]byte(resp3), &dec3); err != nil {
		t.Fatalf("step3 JSON: %v", err)
	}
	labels3 := make(map[string]bool)
	for _, item := range dec3.Items() {
		labels3[item.Label] = true
	}
	if !labels3["targets"] {
		t.Fatalf("BUG 1: expected 'targets' after deleting all bitvize attrs, got: %s", resp3)
	}
	if !labels3["tail_from_end"] {
		t.Fatalf("BUG 1: expected 'tail_from_end' after deleting all bitvize attrs, got: %s", resp3)
	}
	if !labels3["forward_to"] {
		t.Fatalf("BUG 1: expected 'forward_to' after deleting all bitvize attrs, got: %s", resp3)
	}
}

// TestWasmEndpointCompletionAfterIncrementalCharDeletionFromValidEnumValue tests Bug 2:
// The user types "format = \"logfmt\"" in a logging block (valid state, parser context available),
// then deletes char-by-char going through invalid intermediate states, back to "\t".
// At the final "\t" state the attr completions must include "format" and "level",
// NOT stale enum values like "\"logfmt\"" / "\"json\"".
func TestWasmEndpointCompletionAfterIncrementalCharDeletionFromValidEnumValue(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	// Start with valid logging block containing format = "logfmt".
	initial := "logging {\n\tformat = \"logfmt\"\n}\n"

	_, err := ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","languageId":"grafana-alloy","version":1,"text":` + quoteJSON(initial) + `}}}`)
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}

	// Verify baseline: cursor in value position shows enum completions.
	baseResp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy"},"position":{"line":1,"character":17}}}`)
	if err != nil {
		t.Fatalf("baseline completion failed: %v", err)
	}
	if !strings.Contains(baseResp, `"logfmt"`) && !strings.Contains(baseResp, "logfmt") {
		t.Fatalf("expected enum completions at baseline, got: %s", baseResp)
	}

	// Simulate char-by-char deletion of "logfmt" (from end) using range edits.
	// Line 1: "\tformat = \"logfmt\""
	// Characters: 0=\t, 1=f, 2=o, 3=r, 4=m, 5=a, 6=t, 7= , 8==, 9= , 10=", 11=l, 12=o, 13=g, 14=f, 15=m, 16=t, 17="
	version := 3
	// Delete closing "  (char 17)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":17},"end":{"line":1,"character":18}},"text":""}]}}`)
	version++
	// Delete t (char 16)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":16},"end":{"line":1,"character":17}},"text":""}]}}`)
	version++
	// Delete m (char 15)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":15},"end":{"line":1,"character":16}},"text":""}]}}`)
	version++
	// Delete f (char 14)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":14},"end":{"line":1,"character":15}},"text":""}]}}`)
	version++
	// Delete g (char 13)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":13},"end":{"line":1,"character":14}},"text":""}]}}`)
	version++
	// Delete o (char 12)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":12},"end":{"line":1,"character":13}},"text":""}]}}`)
	version++
	// Delete l (char 11)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":11},"end":{"line":1,"character":12}},"text":""}]}}`)
	version++
	// Delete opening " (char 10) — now line is "\tformat = "
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":10},"end":{"line":1,"character":11}},"text":""}]}}`)
	version++
	// Delete trailing space (char 9) — now line is "\tformat ="
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":9},"end":{"line":1,"character":10}},"text":""}]}}`)
	version++
	// Delete = (char 8) — now line is "\tformat "
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":8},"end":{"line":1,"character":9}},"text":""}]}}`)
	version++
	// Delete space (char 7) — now line is "\tformat"
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":7},"end":{"line":1,"character":8}},"text":""}]}}`)
	version++
	// Delete t (char 6)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":6},"end":{"line":1,"character":7}},"text":""}]}}`)
	version++
	// Delete a (char 5)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":5},"end":{"line":1,"character":6}},"text":""}]}}`)
	version++
	// Delete m (char 4)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":4},"end":{"line":1,"character":5}},"text":""}]}}`)
	version++
	// Delete r (char 3)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":3},"end":{"line":1,"character":4}},"text":""}]}}`)
	version++
	// Delete o (char 2)
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":2},"end":{"line":1,"character":3}},"text":""}]}}`)
	version++
	// Delete f (char 1) — now line is just "\t"
	_, err = ep.HandleMessage(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy","version":` + fmt.Sprintf("%d", version) + `},"contentChanges":[{"range":{"start":{"line":1,"character":1},"end":{"line":1,"character":2}},"text":""}]}}`)
	if err != nil {
		t.Fatalf("final char deletion failed: %v", err)
	}

	// After char-by-char deletion, line 1 is now just "\t".
	// The server must return attr completions (format, level), NOT stale enum values.
	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":3,"method":"textDocument/completion","params":{"textDocument":{"uri":"file:///bug2-char-delete.alloy"},"position":{"line":1,"character":1}}}`)
	if err != nil {
		t.Fatalf("completion after char deletion failed: %v", err)
	}

	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}

	labels := make(map[string]bool, len(decoded.Items()))
	for _, item := range decoded.Items() {
		labels[item.Label] = true
	}

	if labels[`"logfmt"`] || labels[`"json"`] {
		t.Fatalf("BUG 2: stale enum values still shown after char-by-char deletion back to '\\t': got %v in %s", labels, resp)
	}
	if !labels["format"] {
		t.Fatalf("BUG 2: 'format' attribute not offered after char-by-char deletion back to '\\t': got %s", resp)
	}
	if !labels["level"] {
		t.Fatalf("BUG 2: 'level' attribute not offered after char-by-char deletion back to '\\t': got %s", resp)
	}
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestExamplesDiagnostics(t *testing.T) {
	ep := lsp.NewWasmEndpoint()
	_, _ = ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`)

	examplesDir := "../../../../examples"
	invalidExamplesDir := filepath.Join(examplesDir, "invalid")

	// Test valid examples
	entries, err := os.ReadDir(examplesDir)
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".alloy") {
				continue
			}
			t.Run("Valid/"+entry.Name(), func(t *testing.T) {
				content, err := os.ReadFile(filepath.Join(examplesDir, entry.Name()))
				if err != nil {
					t.Fatalf("failed to read file: %v", err)
				}
				uri := "file:///" + entry.Name()
				_, err = ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"languageId":"grafana-alloy","version":1,"text":%s}}}`, uri, quoteJSON(string(content))))
				if err != nil {
					t.Fatalf("didOpen failed: %v", err)
				}
				notifs := ep.DrainNotifications()
				if strings.Contains(notifs, "publishDiagnostics") && !strings.Contains(notifs, `"diagnostics":[]`) {
					t.Errorf("expected 0 diagnostics for valid example, got diagnostics: %s", notifs)
				}
			})
		}
	}

	// Test invalid examples
	entries, err = os.ReadDir(invalidExamplesDir)
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".alloy") {
				continue
			}
			t.Run("Invalid/"+entry.Name(), func(t *testing.T) {
				content, err := os.ReadFile(filepath.Join(invalidExamplesDir, entry.Name()))
				if err != nil {
					t.Fatalf("failed to read file: %v", err)
				}
				uri := "file:///" + entry.Name()
				_, err = ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"languageId":"grafana-alloy","version":1,"text":%s}}}`, uri, quoteJSON(string(content))))
				if err != nil {
					t.Fatalf("didOpen failed: %v", err)
				}
				notifs := ep.DrainNotifications()
				if !strings.Contains(notifs, "publishDiagnostics") || strings.Contains(notifs, `"diagnostics":[]`) {
					t.Errorf("expected diagnostics for invalid example, got empty or no diagnostics: %s", notifs)
				}
			})
		}
	}
}
