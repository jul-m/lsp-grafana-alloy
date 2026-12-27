package lsp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVirtualTopLevelClosingRebuildsComplexConfigTree(t *testing.T) {
	ep := newEndpoint(t)

	content, err := os.ReadFile(filepath.Join("../../../../examples", "complex-config.alloy"))
	if err != nil {
		t.Fatalf("failed to read complex-config example: %v", err)
	}

	originalText := string(content)
	uri := "file:///examples/complex-config-fallback-tree.alloy"
	didOpenDoc(t, ep, uri, originalText, 1)

	originalSymbols := documentSymbolsStateAt(t, ep, uri)

	lines := strings.Split(originalText, "\n")
	closingBraceIdx := -1
	for idx, line := range lines {
		if strings.Contains(line, `loki.source.api "loki_push_api"`) {
			depth := 1
			for j := idx + 1; j < len(lines); j++ {
				trimmed := strings.TrimSpace(lines[j])
				if strings.Contains(trimmed, "{") {
					depth++
				}
				if strings.Contains(trimmed, "}") {
					depth--
					if depth == 0 {
						closingBraceIdx = j
						break
					}
				}
			}
			break
		}
	}
	if closingBraceIdx < 0 {
		t.Fatalf("could not find closing brace of loki.source.api in complex-config")
	}

	lines[closingBraceIdx] = strings.Replace(lines[closingBraceIdx], "}", "", 1)
	editedText := strings.Join(lines, "\n")
	didChangeDoc(t, ep, uri, editedText, 2)

	rebuiltSymbols := documentSymbolsStateAt(t, ep, uri)
	if rebuiltSymbols == "[]" {
		t.Fatalf("expected recovered document symbols after missing top-level brace, got %s", rebuiltSymbols)
	}
	if rebuiltSymbols != originalSymbols {
		t.Fatalf("expected recovered symbol tree to match original tree after missing top-level brace; original=%s rebuilt=%s", originalSymbols, rebuiltSymbols)
	}
}
