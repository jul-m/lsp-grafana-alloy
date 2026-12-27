package lsp_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/lsp"
)

// quickFixes returns the titles of the fixes offered for the first diagnostic that contains message.
func quickFixes(t *testing.T, ep *lsp.WasmEndpoint, uri, src, message string) string {
	t.Helper()
	didOpenDoc(t, ep, uri, src, 1)
	for _, d := range diagnosticsForURIFromNotifications(t, drainNotifications(ep), uri) {
		if !strings.Contains(fmt.Sprint(d["message"]), message) {
			continue
		}
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		position, err := json.Marshal(d["range"])
		if err != nil {
			t.Fatal(err)
		}
		resp, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":"textDocument/codeAction","params":{"textDocument":{"uri":%s},"range":%s,"context":{"diagnostics":[%s]}}}`, quoteJSON(uri), position, raw))
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	t.Fatalf("no diagnostic contains %q", message)
	return ""
}

func TestQuickFixForMistypedArgument(t *testing.T) {
	src := "prometheus.scrape \"s\" {\n\ttargets = []\n\tforward_to = []\n\tscrape_intervall = \"10s\"\n}\n"
	if got := quickFixes(t, newEndpoint(t), "file:///typo.alloy", src, "scrape_intervall"); !strings.Contains(got, "'scrape_interval'") {
		t.Fatalf("expected scrape_interval to be suggested, got: %s", got)
	}
}

func TestQuickFixForMistypedCustomComponentArgument(t *testing.T) {
	src := "declare \"d\" {\n\targument \"receivers\" {}\n}\nd \"x\" {\n\treceivers = []\n\treceiver = []\n}\n"
	if got := quickFixes(t, newEndpoint(t), "file:///custom.alloy", src, "'receiver'"); !strings.Contains(got, "'receivers'") {
		t.Fatalf("expected receivers to be suggested, got: %s", got)
	}
}

func TestQuickFixesAreCloseToTheMistake(t *testing.T) {
	got := quickFixes(t, newEndpoint(t), "file:///far.alloy", "prometheus.scrap \"s\" {\n}\n", "prometheus.scrap")
	if !strings.Contains(got, "'prometheus.scrape'") || strings.Contains(got, "'prometheus.echo'") {
		t.Fatalf("only close names must be suggested, got: %s", got)
	}
}

func TestCompletionOffersModuleArguments(t *testing.T) {
	for name, value := range map[string]string{"list": "targets = ", "string": "job_name = "} {
		t.Run(name, func(t *testing.T) {
			src := "declare \"d\" {\n\targument \"input\" {}\n\tprometheus.scrape \"s\" {\n\t\t" + value + "\n\t}\n}\n"
			ep := newEndpoint(t)
			didOpenDoc(t, ep, "file:///argument.alloy", src, 1)
			items, raw := completionItemsAt(t, ep, "file:///argument.alloy", 3, len("\t\t"+value))
			if !hasLabel(items, "argument.input.value") {
				t.Fatalf("expected argument.input.value, got: %.600s", raw)
			}
		})
	}
}
