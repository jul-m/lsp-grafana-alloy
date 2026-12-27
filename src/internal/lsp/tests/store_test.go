package lsp_test

import (
	"strings"
	"testing"
)

func TestStoreSetKeepsLatestDocumentState(t *testing.T) {
	ep := newEndpoint(t)
	uri := "file:///store-latest-state.alloy"

	valid := "logging {\n  level = \"info\"\n}\n"
	didOpenDoc(t, ep, uri, valid, 1)
	_ = drainNotifications(ep)

	invalid := `"`
	didChangeDoc(t, ep, uri, invalid, 2)
	notifications := drainNotifications(ep)
	if !strings.Contains(notifications, "publishDiagnostics") {
		t.Fatalf("expected diagnostics notification after invalid content, got: %s", notifications)
	}
}
