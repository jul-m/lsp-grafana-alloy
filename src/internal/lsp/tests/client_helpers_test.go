package lsp_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/lsp"
)

func newEndpoint(t *testing.T) *lsp.WasmEndpoint {
	t.Helper()
	ep := lsp.NewWasmEndpoint()
	if _, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1}}`); err != nil {
		t.Fatalf("initialize failed: %v", err)
	}
	return ep
}

// pathURI returns the URI an editor sends for a file, on every operating system.
func pathURI(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func didOpenDoc(t *testing.T, ep *lsp.WasmEndpoint, uri, text string, version int) {
	t.Helper()
	_, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%s,"languageId":"grafana-alloy","version":%d,"text":%s}}}`, quoteJSON(uri), version, quoteJSON(text)))
	if err != nil {
		t.Fatalf("didOpen failed: %v", err)
	}
}

func didChangeDoc(t *testing.T, ep *lsp.WasmEndpoint, uri, text string, version int) {
	t.Helper()
	_, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%s,"version":%d},"contentChanges":[{"text":%s}]}}`, quoteJSON(uri), version, quoteJSON(text)))
	if err != nil {
		t.Fatalf("didChange failed: %v", err)
	}
}

func completionItemsAt(t *testing.T, ep *lsp.WasmEndpoint, uri string, line, character int) ([]completionItem, string) {
	t.Helper()
	resp, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d}}}`, quoteJSON(uri), line, character))
	if err != nil {
		t.Fatalf("completion failed: %v", err)
	}
	var decoded completionResponse
	if err := json.Unmarshal([]byte(resp), &decoded); err != nil {
		t.Fatalf("invalid completion response JSON: %v", err)
	}
	return decoded.Items(), resp
}

func hoverAt(t *testing.T, ep *lsp.WasmEndpoint, uri string, line, character int) string {
	t.Helper()
	resp, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"textDocument/hover","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d}}}`, quoteJSON(uri), line, character))
	if err != nil {
		t.Fatalf("hover failed: %v", err)
	}
	return resp
}

func drainNotifications(ep *lsp.WasmEndpoint) string {
	return ep.DrainNotifications()
}
