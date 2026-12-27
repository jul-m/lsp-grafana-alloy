package parser_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
)

func TestInvalidMapPathTargetsKeepsBareIdentifierInRHS(t *testing.T) {
	path := filepath.Join("../../../../examples/invalid", "invalid-map.alloy")
	contentBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read invalid-map fixture: %v", err)
	}
	content := string(contentBytes)
	file := parser.Parse(path, content)
	if file == nil {
		t.Fatalf("expected parse result for invalid-map fixture")
	}

	var foundAttr *parser.Attribute
	for _, block := range file.Blocks {
		if block.Name != "local.file_match" {
			continue
		}
		for _, attr := range block.Attributes {
			if attr.Name == "path_targets" {
				copyAttr := attr
				foundAttr = &copyAttr
				break
			}
		}
	}
	if foundAttr == nil {
		t.Fatalf("expected path_targets attribute in invalid-map fixture")
	}

	rhs, rhsRange, ok := parser.AttributeValueAndRange(content, *foundAttr)
	if !ok {
		t.Fatalf(
			"expected RHS extraction for path_targets, got none (value range %d:%d -> %d:%d, attr range %d:%d -> %d:%d)",
			foundAttr.ValueRange.Start.Line+1,
			foundAttr.ValueRange.Start.Character+1,
			foundAttr.ValueRange.End.Line+1,
			foundAttr.ValueRange.End.Character+1,
			foundAttr.Range.Start.Line+1,
			foundAttr.Range.Start.Character+1,
			foundAttr.Range.End.Line+1,
			foundAttr.Range.End.Character+1,
		)
	}

	if !strings.Contains(rhs, "collector_a") {
		t.Fatalf("expected RHS to contain bare identifier collector_a, got: %q", rhs)
	}

	diags := parser.BareIdentifierReferenceDiagnostics(rhs, rhsRange, file.Blocks)
	if len(diags) == 0 {
		clean := parser.StripInlineComment(rhs)
		t.Logf("clean rhs after stripping inline comments: %q", clean)
		for i, line := range strings.Split(clean, "\n") {
			t.Logf("line %d: %q", i+1, line)
		}
		t.Fatalf("expected bare identifier diagnostics for collector_a, got none (rhs=%q, range=%+v)", rhs, rhsRange)
	}
}
