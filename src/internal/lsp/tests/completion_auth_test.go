package lsp_test

import (
	"testing"
)

func TestCompletionAuthBug(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///auth-bug.alloy"
	text := "logging {\n  level = \"info\"\n}\n\nhttp {\n  auth {\n    \n  }\n}\n"
	didOpenDoc(t, ep, uri, text, 1)

	items, raw := completionItemsAt(t, ep, uri, 6, 4)
	t.Logf("Got %d completion items", len(items))
	for _, item := range items {
		t.Log(item.Label)
	}

	hasBasic := false
	for _, item := range items {
		if item.Label == "basic" {
			hasBasic = true
		}
	}
	if !hasBasic {
		t.Fatalf("expected basic completion in auth block, got: %s", raw)
	}
}
