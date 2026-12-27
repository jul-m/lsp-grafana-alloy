package lsp_test

import (
	"os"
	"testing"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/lsp"
)

func BenchmarkKeystroke(b *testing.B) {
	content, err := os.ReadFile("../../../../examples/complex-config.alloy")
	if err != nil {
		b.Fatal(err)
	}
	ep := lsp.NewWasmEndpoint()
	msg := `{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///p.alloy","languageId":"alloy","version":1,"text":` + quoteJSON(string(content)) + `}}}`
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ep.HandleMessage(msg); err != nil {
			b.Fatal(err)
		}
		ep.DrainNotifications()
	}
}
