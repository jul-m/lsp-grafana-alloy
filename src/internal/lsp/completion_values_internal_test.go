package lsp

import "testing"

func TestQuotedValueReplacementRange(t *testing.T) {
	before := "local.file_match \"pandora\" {\n  path_targets = [\n    {\n      \"hostname\" = \""
	after := "\",\n    },\n  ]\n}"
	line := 3
	char := len("      \"hostname\" = \"")

	r, ok := quotedValueReplacementRange(before, after, line, char)
	if !ok {
		t.Fatal("expected quoted map value replacement range")
	}

	if r.Start.Line != uint32(line) || r.End.Line != uint32(line) {
		t.Fatalf("expected single-line range on line %d, got %+v", line, r)
	}
	if r.Start.Character != uint32(len("      \"hostname\" = ")) {
		t.Fatalf("unexpected start character: %+v", r)
	}
	if r.End.Character != uint32(len("      \"hostname\" = \"\"")) {
		t.Fatalf("unexpected end character: %+v", r)
	}
}
