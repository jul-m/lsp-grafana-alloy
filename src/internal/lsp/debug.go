package lsp

import (
	"log"
	"os"
	"strings"
)

var lspDebugEnabled = isLSPDebugEnabled()

func isLSPDebugEnabled() bool {
	level := strings.ToLower(strings.TrimSpace(os.Getenv("ALLOY_LSP_LOG_LEVEL")))
	if level == "debug" {
		return true
	}
	enabled := strings.ToLower(strings.TrimSpace(os.Getenv("ALLOY_LSP_DEBUG")))
	return enabled == "1" || enabled == "true" || enabled == "yes" || enabled == "on"
}

func lspDebugf(format string, args ...any) {
	if !lspDebugEnabled {
		return
	}
	log.Printf("[lsp-grafana-alloy][debug] "+format, args...)
}
