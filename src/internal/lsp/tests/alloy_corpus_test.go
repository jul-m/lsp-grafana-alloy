package lsp_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Errors that Alloy reports too: these files are expected outputs of its converters, never loaded by it.
var corpusExpectedErrors = map[string]string{
	"otelcolconvert/testdata/fileexporter.alloy":    "missing required block",
	"otelcolconvert/testdata/filelog.alloy":         "missing required block 'output'",
	"otelcolconvert/testdata/fluentforwarder.alloy": "missing required block 'output'",
	"otelcolconvert/testdata/syslog.alloy":          "missing required block 'output'",
	"otelcolconvert/testdata/tcplog.alloy":          "missing required block 'output'",
}

// The configurations shipped with Alloy are valid, so any other error on them is a false positive.
func TestAlloyConfigurationsHaveNoFalseErrors(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..", "submodules", "alloy")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skip("the Alloy submodule is not checked out")
	}
	checked := 0
	for _, dir := range []string{"internal/converter", "internal/component", "integration-tests", "example", "operations"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || filepath.Ext(path) != ".alloy" || strings.HasPrefix(entry.Name(), "Dockerfile") {
				return err
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			checked++
			abs, err := filepath.Abs(path)
			if err != nil {
				return err
			}
			got := diagnosticsFor(t, "file://"+filepath.ToSlash(abs), string(content))
			for _, message := range strings.Split(got, " | ") {
				if message != "[]" && !isExpectedCorpusError(filepath.ToSlash(path), message) {
					t.Errorf("%s:%s", filepath.ToSlash(path), message)
				}
			}
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if checked < 100 {
		t.Fatalf("only %d configurations found, the layout of the Alloy repository must have changed", checked)
	}
}

func isExpectedCorpusError(path, message string) bool {
	for suffix, expected := range corpusExpectedErrors {
		if strings.HasSuffix(path, suffix) {
			return strings.Contains(message, expected)
		}
	}
	return false
}

func TestExpressionsAreNotFalselyRejected(t *testing.T) {
	const scrape = "prometheus.scrape \"s\" {\n\tforward_to = []\n\ttargets = %s\n}\n"
	const discovery = "discovery.kubernetes \"k\" {\n\trole = \"pod\"\n}\n"
	cases := map[string]string{
		"function returning a list":   discovery + strings.Replace(scrape, "%s", "array.concat(discovery.kubernetes.k.targets, [{\"__address__\" = \"a\"}])", 1),
		"comment inside a list":       strings.Replace(scrape, "%s", "[\n\t\t// first, \"quoted\"\n\t\t{\"__address__\" = \"a\"}, /* second */\n\t]", 1),
		"index of an exported object": "remote.http \"h\" {\n\turl = \"http://x\"\n}\nlocal.file \"f\" {\n\tfilename = encoding.from_json(remote.http.h.content)[\"path\"]\n}\n",
		"loki.enrich receiver":        "loki.enrich \"e\" {\n\ttargets = []\n\ttarget_to_log_match = {}\n\tforward_to = []\n}\nloki.source.file \"f\" {\n\ttargets = []\n\tforward_to = [loki.enrich.e.receiver]\n}\n",
		"dotted text in a string":     "local.file \"f\" {\n\tfilename = \"say \\\"a.b.c\\\" and d.e.f\"\n}\n",
		"components in a foreach":     "foreach \"f\" {\n\tcollection = [1]\n\tvar = \"each\"\n\ttemplate {\n\t\tlocal.file \"a\" {\n\t\t\tfilename = \"x\"\n\t\t}\n\t}\n}\n",
		"recursive stages":            "loki.process \"p\" {\n\tforward_to = []\n\tstage.match {\n\t\tselector = \"{}\"\n\t\tstage.match {\n\t\t\tselector = \"{}\"\n\t\t\tstage.metrics {\n\t\t\t\tmetric.counter {\n\t\t\t\t\tname = \"n\"\n\t\t\t\t\taction = \"inc\"\n\t\t\t\t}\n\t\t\t}\n\t\t}\n\t}\n}\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if got := diagnosticsFor(t, "file:///expression.alloy", src); got != "[]" {
				t.Fatalf("unexpected diagnostics: %s", got)
			}
		})
	}
}

func TestWrongValuesAreStillRejected(t *testing.T) {
	cases := map[string]string{
		"prometheus.scrape \"s\" {\n\tforward_to = []\n\ttargets = \"x\"\n}\n":                                        "expected list",
		"prometheus.scrape \"s\" {\n\tforward_to = []\n\ttargets = string.to_lower(\"x\")\n}\n":                       "type mismatch",
		"prometheus.scrape \"s\" {\n\tforward_to = [loki.write.nope.receiver]\n\ttargets = []\n}\n":                   "reference does not exist",
		"loki.write \"w\" {}\nprometheus.scrape \"s\" {\n\tforward_to = [loki.write.w.receiver]\n\ttargets = []\n}\n": "type mismatch",
		"local.file \"f\" {\n\tfilename = [\"x\"]\n}\n":                                                               "expected string",
	}
	for src, want := range cases {
		if got := diagnosticsFor(t, "file:///wrong.alloy", src); !strings.Contains(got, want) {
			t.Errorf("expected %q for:\n%s\ngot: %s", want, src, got)
		}
	}
}
