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

func TestPositionsAfterAccentedCharacters(t *testing.T) {
	// LSP positions count UTF-16 code units: "é" is one unit and two bytes, "😀" two units and four bytes.
	src := "/* é😀 */ prometheus.scrap \"s\" {\n}\n/* é */ local.file \"f\" {\n\tfilename = \"x\"\n}\nlocal.file \"g\" { filename = /* é */ local.file.f.content }\n"
	ep := newEndpoint(t)
	didOpenDoc(t, ep, "file:///accents.alloy", src, 1)
	for _, d := range diagnosticsForURIFromNotifications(t, drainNotifications(ep), "file:///accents.alloy") {
		if !strings.Contains(fmt.Sprint(d["message"]), "prometheus.scrap") {
			continue
		}
		position := d["range"].(map[string]any)
		start := position["start"].(map[string]any)["character"].(float64)
		end := position["end"].(map[string]any)["character"].(float64)
		if start != 10 || end != 26 {
			t.Fatalf("expected columns 10-26, got %v-%v", start, end)
		}
		if got := quickFixes(t, ep, "file:///accents.alloy", src, "prometheus.scrap"); !strings.Contains(got, "'prometheus.scrape'") {
			t.Fatalf("expected a quick fix, got: %s", got)
		}
	}
	line, col := 5, len("local.file \"g\" { filename = /* e */ local")
	resp, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"textDocument/definition","params":{"textDocument":{"uri":"file:///accents.alloy"},"position":{"line":%d,"character":%d}}}`, line, col))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp, `"start":{"line":2,"character":8}`) {
		t.Fatalf("expected the definition at 2:8, got: %s", resp)
	}
}

func TestReferenceCountIgnoresStringsAndComments(t *testing.T) {
	src := "local.file \"f\" {\n\tfilename = \"x\"\n}\n// local.file.f.content\nlocal.file \"g\" {\n\tfilename = \"local.file.f.content\"\n}\nlocal.file \"h\" {\n\tfilename = local.file.f.content\n}\n"
	ep := lsp.NewWasmEndpoint()
	if _, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":1,"clientInfo":{"name":"Visual Studio Code"}}}`); err != nil {
		t.Fatal(err)
	}
	didOpenDoc(t, ep, "file:///count.alloy", src, 1)
	resp, err := ep.HandleMessage(`{"jsonrpc":"2.0","id":2,"method":"textDocument/codeLens","params":{"textDocument":{"uri":"file:///count.alloy"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(resp, "reference") < 1 || !strings.Contains(resp, `"1 reference"`) {
		t.Fatalf("expected a single reference, got: %s", resp)
	}
}

func TestWindowsLineEndings(t *testing.T) {
	src := "local.file_match \"f\" {\r\n\tpath_targets = [\r\n\t\t{\"__path__\" = \"a\"}\r\n\t]\r\n}\r\n"
	got := quickFixes(t, newEndpoint(t), "file:///crlf.alloy", src, "missing ','")
	if !strings.Contains(got, `"range":{"start":{"line":2,"character":20},"end":{"line":2,"character":20}},"newText":","`) {
		t.Fatalf("the comma must be added before the line break, got: %s", got)
	}
}
