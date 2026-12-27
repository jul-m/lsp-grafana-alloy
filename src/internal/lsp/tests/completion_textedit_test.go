package lsp_test

import (
	"regexp"
	"testing"
)

func TestCompletionTextEdit(t *testing.T) {
	lineBefore := "  argument \"foo\" "
	// regex to extract leading indent, block name, and optional quotes.
	re := regexp.MustCompile(`^([\t ]*)([A-Za-z_][A-Za-z0-9_.-]*)(?:\s+"([^"]*)")?\s*$`)
	sub := re.FindStringSubmatch(lineBefore)
	if len(sub) != 4 {
		t.Fatalf("expected regex to match line before cursor, got: %v", sub)
	}
	if sub[1] != "  " || sub[2] != "argument" || sub[3] != "foo" {
		t.Fatalf("unexpected regex captures: %v", sub)
	}
}
