package lsp_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/lsp"
)

const addModuleSource = `declare "add" {
	argument "a" {}

	export "sum" {
		value = argument.a.value
	}
}
`

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func fileURIFor(dir, name string) string {
	return pathURI(filepath.Join(dir, name))
}

func notifyWatchedFile(t *testing.T, ep *lsp.WasmEndpoint, uri string) {
	t.Helper()
	msg := fmt.Sprintf(`{"jsonrpc":"2.0","method":"workspace/didChangeWatchedFiles","params":{"changes":[{"uri":%s,"type":2}]}}`, quoteJSON(uri))
	if _, err := ep.HandleMessage(msg); err != nil {
		t.Fatal(err)
	}
}

func TestDeclareScopeDiagnostics(t *testing.T) {
	const importMath = "import.file \"math\" {\n\tfilename = \"math.alloy\"\n}\n"
	const inner = "declare \"inner\" {\n\targument \"a\" {}\n}\n"
	cases := []struct {
		name, main, want string
	}{
		{"import inside a declare", "declare \"outer\" {\n" + importMath + "math.add \"x\" {\n\ta = 1\n}\n}\n", ""},
		{"nested declare", "declare \"outer\" {\n" + inner + "inner \"x\" {\n\ta = 1\n}\n}\n", ""},
		{"parent scope is inherited", importMath + "declare \"outer\" {\nmath.add \"x\" {\n\ta = 1\n}\n}\n", ""},
		{"export of an import inside a declare", "declare \"outer\" {\n" + importMath + "math.add \"x\" {\n\ta = 1\n}\nmath.add \"y\" {\n\ta = math.add.x.sum\n}\n}\n", ""},
		{"arguments are checked inside a declare", "declare \"outer\" {\n" + importMath + "math.add \"x\" {}\n}\n", "missing required attribute 'a'"},
		{"nested declare does not leak", "declare \"outer\" {\n" + inner + "}\ninner \"x\" {\n\ta = 1\n}\n", "invalid block type: inner"},
		{"nested import does not leak", "declare \"outer\" {\n" + importMath + "}\nmath.add \"x\" {\n\ta = 1\n}\n", "invalid block type: math.add"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeFiles(t, map[string]string{"math.alloy": addModuleSource})
			got := diagnosticsFor(t, fileURIFor(dir, "main.alloy"), tc.main)
			if tc.want == "" && got != "[]" {
				t.Fatalf("expected no diagnostics, got: %s", got)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected %q, got: %s", tc.want, got)
			}
		})
	}
}

func TestDeclareScopeEditorFeatures(t *testing.T) {
	main := "declare \"outer\" {\n\timport.file \"math\" {\n\t\tfilename = \"math.alloy\"\n\t}\n\n\tmath.add \"x\" {\n\t\t\n\t}\n}\n\n\n"
	dir := writeFiles(t, map[string]string{"math.alloy": addModuleSource})
	uri := fileURIFor(dir, "main.alloy")
	ep := newEndpoint(t)
	didOpenDoc(t, ep, uri, main, 1)

	line, col := positionOf(t, main, "math.add", 6)
	if got := hoverAt(t, ep, uri, line, col); !strings.Contains(got, "Custom component") {
		t.Fatalf("expected custom component hover inside declare, got: %s", got)
	}
	resp, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"textDocument/definition","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d}}}`, quoteJSON(uri), line, col))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp, "math.alloy") {
		t.Fatalf("expected definition in math.alloy, got: %s", resp)
	}
	if items, raw := completionItemsAt(t, ep, uri, line+1, 2); !hasLabel(items, "a") {
		t.Fatalf("expected argument completion inside declare, got: %s", raw)
	}
	if items, raw := completionItemsAt(t, ep, uri, line+3, 0); hasLabel(items, "math.add") {
		t.Fatalf("import of a declare must not be offered at the top level, got: %s", raw)
	}
}

func TestImportFileDirectory(t *testing.T) {
	main := "import.file \"lib\" {\n\tfilename = \"modules\"\n}\n\nlib.add \"x\" {\n\ta = 1\n}\n\nlib.other \"y\" {}\n\nlib.nope \"z\" {}\n"
	dir := writeFiles(t, map[string]string{
		"modules/add.alloy":        addModuleSource,
		"modules/other.alloy":      "declare \"other\" {}\n",
		"modules/ignored.txt":      "declare \"nope\" {}\n",
		"modules/nested/sub.alloy": "declare \"nope\" {}\n",
	})
	got := diagnosticsFor(t, fileURIFor(dir, "main.alloy"), main)
	if want := "11:1: unknown component 'nope' in module 'lib'"; got != want {
		t.Fatalf("expected only lib.nope to be unknown, got: %s", got)
	}
}

func TestImportStringLiteral(t *testing.T) {
	imported := func(content, body string) string {
		return "// é\nimport.string \"math\" {\n\tcontent = " + content + "\n}\n\n" + body
	}
	raw := "`" + addModuleSource + "`"
	cases := []struct {
		name, main, want string
	}{
		{"valid use", imported(raw, "math.add \"x\" {\n\ta = 1\n}\n"), "[]"},
		{"missing argument", imported(raw, "math.add \"x\" {}\n"), "missing required attribute 'a'"},
		{"unknown component", imported(raw, "math.nope \"x\" {}\n"), "unknown component 'nope' in module 'math'"},
		{"unknown export", imported(raw, "math.add \"x\" {\n\ta = 1\n}\nmath.add \"y\" {\n\ta = math.add.x.nope\n}\n"), "nope"},
		{"module being typed", imported("`declare \"add\" {`", "math.nope \"x\" {}\n"), "[]"},
		{"computed content", imported("`declare \"add\" ` + `{}`", "math.nope \"x\" {}\n"), "[]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := diagnosticsFor(t, fileURIFor(t.TempDir(), "main.alloy"), tc.main)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected %q, got: %s", tc.want, got)
			}
		})
	}
}

func TestImportStringDefinition(t *testing.T) {
	main := "import.string \"math\" {\n\tcontent = `" + addModuleSource + "`\n}\n\nmath.add \"x\" {\n\ta = 1\n}\n"
	uri := fileURIFor(t.TempDir(), "main.alloy")
	ep := newEndpoint(t)
	didOpenDoc(t, ep, uri, main, 1)

	line, col := positionOf(t, main, "math.add", 6)
	resp, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"textDocument/definition","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d}}}`, quoteJSON(uri), line, col))
	if err != nil {
		t.Fatal(err)
	}
	wantLine, wantCol := positionOf(t, main, `add" {`, 0)
	if want := fmt.Sprintf(`"start":{"line":%d,"character":%d}`, wantLine, wantCol); !strings.Contains(resp, want) {
		t.Fatalf("expected the declare label at %s, got: %s", want, resp)
	}
}

// The WASM build runs with Unix path rules even when the editor runs on Windows.
func TestWindowsDriveURIs(t *testing.T) {
	const uri, modURI = "file:///c%3A/my%20conf/main.alloy", "file:///c%3A/my%20conf/math.alloy"
	for _, filename := range []string{`"math.alloy"`, `file.path_join(module_path, "math.alloy")`} {
		main := "import.file \"math\" {\n\tfilename = " + filename + "\n}\n\nmath.add \"x\" {}\n"
		ep := newEndpoint(t)
		didOpenDoc(t, ep, modURI, addModuleSource, 1)
		didOpenDoc(t, ep, uri, main, 1)
		got := formatDiagnostics(diagnosticsForURIFromNotifications(t, drainNotifications(ep), uri))
		if !strings.Contains(got, "missing required attribute 'a'") {
			t.Fatalf("%s: the module should be resolved, got: %s", filename, got)
		}
		line, col := positionOf(t, main, "math.add", 6)
		resp, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"textDocument/definition","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d}}}`, quoteJSON(uri), line, col))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(resp, `"file:///c:/my%20conf/math.alloy"`) {
			t.Fatalf("%s: unexpected definition: %s", filename, resp)
		}
	}
}

func TestModuleChangedOnDiskRefreshesImporter(t *testing.T) {
	main := "import.file \"math\" {\n\tfilename = \"math.alloy\"\n}\n\nmath.add \"x\" {\n\ta = 1\n}\n"
	dir := writeFiles(t, map[string]string{"main.alloy": main})
	uri, modURI := fileURIFor(dir, "main.alloy"), fileURIFor(dir, "math.alloy")
	ep := newEndpoint(t)
	didOpenDoc(t, ep, uri, main, 1)
	drainNotifications(ep)

	steps := []struct{ name, source, want string }{
		{"created", strings.Replace(addModuleSource, `"add"`, `"sub"`, 1), "unknown component 'add' in module 'math'"},
		{"fixed", addModuleSource, "[]"},
	}
	for _, step := range steps {
		if err := os.WriteFile(filepath.Join(dir, "math.alloy"), []byte(step.source), 0o600); err != nil {
			t.Fatal(err)
		}
		notifyWatchedFile(t, ep, modURI)
		got := formatDiagnostics(diagnosticsForURIFromNotifications(t, drainNotifications(ep), uri))
		if !strings.Contains(got, step.want) {
			t.Fatalf("%s: expected %q, got: %s", step.name, step.want, got)
		}
	}
}

func TestClosingModuleRevertsImporterToDiskContent(t *testing.T) {
	main := "import.file \"math\" {\n\tfilename = \"math.alloy\"\n}\n\nmath.add \"x\" {\n\ta = 1\n}\n"
	dir := writeFiles(t, map[string]string{"math.alloy": addModuleSource})
	uri, modURI := fileURIFor(dir, "main.alloy"), fileURIFor(dir, "math.alloy")
	ep := newEndpoint(t)
	didOpenDoc(t, ep, uri, main, 1)
	didOpenDoc(t, ep, modURI, strings.Replace(addModuleSource, `"add"`, `"sub"`, 1), 1)
	drainNotifications(ep)

	if _, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didClose","params":{"textDocument":{"uri":%s}}}`, quoteJSON(modURI))); err != nil {
		t.Fatal(err)
	}
	raw := drainNotifications(ep)
	if !strings.Contains(raw, "main.alloy") {
		t.Fatalf("closing the module should refresh the importer, got: %s", raw)
	}
	if got := formatDiagnostics(diagnosticsForURIFromNotifications(t, raw, uri)); got != "[]" {
		t.Fatalf("importer should use the disk content again, got: %s", got)
	}
}
