package lsp

import (
	"strings"
	"testing"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
)

func TestNonsensitiveWrapForSecretReferenceFindsFullTokenInMapValue(t *testing.T) {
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

	s := newStore()
	doc := s.set("file:///internal-secret-map-quickfix.alloy", text, 1)
	if doc == nil || doc.analysis == nil {
		t.Fatal("expected analyzed document")
	}

	info, ok := parser.ReferenceAttrInfoForInstance(doc.file.Blocks, doc.text, "local.file", "secret_mode", "content")
	if !ok {
		t.Fatalf("expected to resolve local.file.secret_mode.content export")
	}
	if parser.CanonicalTypeName(info.TypeName) != "secret" {
		t.Fatalf("expected secret export type for local.file.secret_mode.content, got %q", info.TypeName)
	}

	var mismatchRangeFound bool
	for _, diag := range doc.analysis.SemanticDiagnostics {
		if strings.Contains(strings.ToLower(diag.Message), "type mismatch: expected string") {
			mismatchRangeFound = true
			wrapRange, wrapped, ok := nonsensitiveWrapForSecretReference(doc, lspRange(doc.text, diag.Range))
			if !ok {
				t.Fatalf("expected nonsensitive wrap for secret reference, got none (diag=%+v)", diag)
			}
			if wrapped != "convert.nonsensitive(local.file.secret_mode.content)" {
				t.Fatalf("unexpected wrapped text: %q", wrapped)
			}
			token := strings.TrimSpace(textInLSPRange(doc.text, wrapRange))
			if token != "local.file.secret_mode.content" {
				t.Fatalf("expected full token range for secret reference, got token=%q range=%+v", token, wrapRange)
			}
			return
		}
	}

	if !mismatchRangeFound {
		t.Fatalf("expected a type mismatch diagnostic in analysis: %+v", doc.analysis.SemanticDiagnostics)
	}
}
