package lsp_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const customModuleSource = `declare "monitoring_tools" {
	argument "forward_to" {
		optional = false
	}

	argument "extra" {
		optional = true
		default  = "x"
	}

	local.file_match "tail" {
		path_targets = [{"__path__" = sys.env("LOG_DIR") + "/*.log"}]
	}

	loki.source.file "tail" {
		targets    = local.file_match.tail.targets
		forward_to = [loki.process.tail.receiver]
	}

	loki.process "tail" {
		stage.match {
			selector = "{a=\"b\"}"
			stage.regex {
				expression = "^(?P<a>.*)$"
			}
		}
		forward_to = argument.forward_to.value
	}

	export "receiver" {
		value = loki.process.tail.receiver
	}
}
`

func writeModuleFixture(t *testing.T, main string) (mainURI, modURI string) {
	t.Helper()
	dir := t.TempDir()
	modPath := filepath.Join(dir, "monitoring-tools.alloy")
	mainPath := filepath.Join(dir, "main.alloy")
	if err := os.WriteFile(modPath, []byte(customModuleSource), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainPath, []byte(main), 0o600); err != nil {
		t.Fatal(err)
	}
	return "file://" + mainPath, "file://" + modPath
}

const customMainOK = `import.file "acme" {
	filename = file.path_join(module_path, "monitoring-tools.alloy")
}

acme.monitoring_tools "default" {
	forward_to = [loki.write.loki.receiver]
}

loki.write "loki" {
	endpoint {
		url = "http://localhost:3100/loki/api/v1/push"
	}
}
`

func diagnosticsFor(t *testing.T, uri, text string) string {
	t.Helper()
	ep := newEndpoint(t)
	didOpenDoc(t, ep, uri, text, 1)
	return formatDiagnostics(diagnosticsForURIFromNotifications(t, drainNotifications(ep), uri))
}

func TestDeclareBodyAcceptsComponentsWithoutDiagnostics(t *testing.T) {
	_, modURI := writeModuleFixture(t, customMainOK)
	if got := diagnosticsFor(t, modURI, customModuleSource); got != "[]" {
		t.Fatalf("expected no diagnostics in declare module, got: %s", got)
	}
}

func TestImportedCustomComponentUsageHasNoDiagnostics(t *testing.T) {
	mainURI, _ := writeModuleFixture(t, customMainOK)
	if got := diagnosticsFor(t, mainURI, customMainOK); got != "[]" {
		t.Fatalf("expected no diagnostics for imported custom component, got: %s", got)
	}
}

func TestImportedCustomComponentChecks(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"missing required argument", "acme.monitoring_tools \"default\" {\n}\n", "missing required attribute 'forward_to'"},
		{"unknown argument", "acme.monitoring_tools \"default\" {\n\tforward_to = []\n\tnope = 1\n}\n", "invalid attribute name 'nope'"},
		{"unknown component", "acme.unknown_thing \"default\" {\n}\n", "unknown component 'unknown_thing' in module 'acme'"},
		{"missing label", "acme.monitoring_tools {\n\tforward_to = []\n}\n", "must have a label"},
		{"unknown export", "acme.monitoring_tools \"default\" {\n\tforward_to = []\n}\nloki.write \"w\" {\n\tendpoint {\n\t\turl = \"http://x\"\n\t}\n\texternal_labels = acme.monitoring_tools.default.nope\n}\n", "reference does not exist: acme.monitoring_tools.default.nope"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			main := "import.file \"acme\" {\n\tfilename = file.path_join(module_path, \"monitoring-tools.alloy\")\n}\n" + tc.body
			mainURI, _ := writeModuleFixture(t, main)
			got := diagnosticsFor(t, mainURI, main)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("expected diagnostic %q, got: %s", tc.want, got)
			}
		})
	}
}

func TestImportedCustomComponentExportReferenceResolves(t *testing.T) {
	main := customMainOK + "\nloki.process \"after\" {\n\tforward_to = [acme.monitoring_tools.default.receiver]\n}\n"
	mainURI, _ := writeModuleFixture(t, main)
	if got := diagnosticsFor(t, mainURI, main); got != "[]" {
		t.Fatalf("expected export reference to resolve, got: %s", got)
	}
}

func TestLocalDeclareUsage(t *testing.T) {
	src := "declare \"wrap\" {\n\targument \"to\" {\n\t\toptional = false\n\t}\n\tloki.process \"p\" {\n\t\tforward_to = argument.to.value\n\t}\n}\n\nwrap \"one\" {\n\tto = []\n}\n\nwrap \"two\" {\n}\n"
	got := diagnosticsFor(t, "file:///local-declare.alloy", src)
	if !strings.Contains(got, "missing required attribute 'to'") || strings.Count(got, "|") != 0 {
		t.Fatalf("expected only the missing-argument diagnostic for wrap \"two\", got: %s", got)
	}
}

func TestUnresolvedImportIsLenient(t *testing.T) {
	src := "import.file \"acme\" {\n\tfilename = \"/does/not/exist.alloy\"\n}\n\nacme.anything \"x\" {\n\tfoo = 1\n}\n"
	if got := diagnosticsFor(t, "file:///unresolved.alloy", src); got != "[]" {
		t.Fatalf("expected no diagnostics for unresolvable import, got: %s", got)
	}
}

func positionOf(t *testing.T, text, needle string, delta int) (int, int) {
	t.Helper()
	idx := strings.Index(text, needle)
	if idx < 0 {
		t.Fatalf("%q not found", needle)
	}
	before := text[:idx]
	line := strings.Count(before, "\n")
	col := idx - (strings.LastIndex(before, "\n") + 1)
	return line, col + delta
}

func TestImportedCustomComponentHoverAndDefinition(t *testing.T) {
	mainURI, modURI := writeModuleFixture(t, customMainOK)
	ep := newEndpoint(t)
	didOpenDoc(t, ep, mainURI, customMainOK, 1)

	line, col := positionOf(t, customMainOK, "acme.monitoring_tools", 8)
	hover := hoverAt(t, ep, mainURI, line, col)
	for _, want := range []string{"Custom component", "forward_to", "(required)", "extra", "receiver"} {
		if !strings.Contains(hover, want) {
			t.Fatalf("hover should contain %q, got: %s", want, hover)
		}
	}

	line, col = positionOf(t, customMainOK, "forward_to = [loki", 2)
	if got := hoverAt(t, ep, mainURI, line, col); !strings.Contains(got, "forward_to") || !strings.Contains(got, "Required") {
		t.Fatalf("argument hover should describe forward_to, got: %s", got)
	}

	line, col = positionOf(t, customMainOK, "acme.monitoring_tools", 8)
	resp, err := ep.HandleMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"textDocument/definition","params":{"textDocument":{"uri":%s},"position":{"line":%d,"character":%d}}}`, quoteJSON(mainURI), line, col))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp, modURI) {
		t.Fatalf("definition should point into the imported module %s, got: %s", modURI, resp)
	}
}

func TestImportedCustomComponentCompletion(t *testing.T) {
	prefix := "import.file \"acme\" {\n\tfilename = file.path_join(module_path, \"monitoring-tools.alloy\")\n}\n\n"

	t.Run("component names", func(t *testing.T) {
		text := prefix + "acme.\n"
		mainURI, _ := writeModuleFixture(t, text)
		ep := newEndpoint(t)
		didOpenDoc(t, ep, mainURI, text, 1)
		items, raw := completionItemsAt(t, ep, mainURI, strings.Count(prefix, "\n"), len("acme."))
		if !hasLabel(items, "acme.monitoring_tools") {
			t.Fatalf("expected acme.monitoring_tools completion, got: %s", raw)
		}
	})

	t.Run("argument names", func(t *testing.T) {
		text := prefix + "acme.monitoring_tools \"d\" {\n\t\n}\n"
		mainURI, _ := writeModuleFixture(t, text)
		ep := newEndpoint(t)
		didOpenDoc(t, ep, mainURI, text, 1)
		items, raw := completionItemsAt(t, ep, mainURI, strings.Count(prefix, "\n")+1, 1)
		if !hasLabel(items, "forward_to") || !hasLabel(items, "extra") {
			t.Fatalf("expected argument completions, got: %s", raw)
		}
	})

	t.Run("export references", func(t *testing.T) {
		text := customMainOK + "\nloki.process \"after\" {\n\tforward_to = [acme.monitoring_tools.default.]\n}\n"
		mainURI, _ := writeModuleFixture(t, text)
		ep := newEndpoint(t)
		didOpenDoc(t, ep, mainURI, text, 1)
		line, col := positionOf(t, text, "default.]", len("default."))
		items, raw := completionItemsAt(t, ep, mainURI, line, col)
		if !hasLabel(items, "acme.monitoring_tools.default.receiver") {
			t.Fatalf("expected export reference completion, got: %s", raw)
		}
	})

	t.Run("components inside declare body", func(t *testing.T) {
		text := "declare \"m\" {\n\tloki.proc\n}\n"
		ep := newEndpoint(t)
		didOpenDoc(t, ep, "file:///decl-body.alloy", text, 1)
		items, raw := completionItemsAt(t, ep, "file:///decl-body.alloy", 1, len("\tloki.proc"))
		if !hasLabel(items, "loki.process") {
			t.Fatalf("expected registry components inside declare, got: %s", raw)
		}
	})

	t.Run("nested attributes inside declare component", func(t *testing.T) {
		text := "declare \"m\" {\n\tloki.process \"p\" {\n\t\t\n\t}\n}\n"
		ep := newEndpoint(t)
		didOpenDoc(t, ep, "file:///decl-attrs.alloy", text, 1)
		items, raw := completionItemsAt(t, ep, "file:///decl-attrs.alloy", 2, 2)
		if !hasLabel(items, "forward_to") {
			t.Fatalf("expected loki.process attributes inside declare, got: %s", raw)
		}
	})
}

func hasLabel(items []completionItem, label string) bool {
	for _, it := range items {
		if it.Label == label {
			return true
		}
	}
	return false
}

func TestStageTruncateAcceptsRuleBlocks(t *testing.T) {
	src := "loki.process \"p\" {\n\tstage.truncate {\n\t\trule {\n\t\t\tlimit  = \"200KiB\"\n\t\t\tsuffix = \"...\"\n\t\t}\n\t}\n\tforward_to = []\n}\n"
	if got := diagnosticsFor(t, "file:///truncate.alloy", src); got != "[]" {
		t.Fatalf("expected stage.truncate rule block to be valid, got: %s", got)
	}
}

func TestRepeatableBlocksAreNotDuplicates(t *testing.T) {
	cases := map[string]string{
		"discovery.aws filter":          "discovery.aws \"d\" {\n\tfilter {\n\t}\n\tfilter {\n\t}\n}\n",
		"loki.process stage.split_json": "loki.process \"p\" {\n\tforward_to = []\n\tstage.split_json {\n\t}\n\tstage.split_json {\n\t}\n}\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if got := diagnosticsFor(t, "file:///repeatable.alloy", src); strings.Contains(got, "duplicate nested block") {
				t.Fatalf("repeatable block reported as duplicate: %s", got)
			}
		})
	}
}

func TestEditingModuleRefreshesImporterDiagnostics(t *testing.T) {
	mainURI, modURI := writeModuleFixture(t, customMainOK)
	ep := newEndpoint(t)
	didOpenDoc(t, ep, mainURI, customMainOK, 1)
	drainNotifications(ep)

	changed := strings.Replace(customModuleSource, "monitoring_tools", "renamed_tools", 1)
	didOpenDoc(t, ep, modURI, changed, 1)
	got := formatDiagnostics(diagnosticsForURIFromNotifications(t, drainNotifications(ep), mainURI))
	if !strings.Contains(got, "unknown component 'monitoring_tools' in module 'acme'") {
		t.Fatalf("importer should be re-analyzed against the edited module, got: %s", got)
	}
}
