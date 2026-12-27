package lsp

import "github.com/jul-m/lsp-grafana-alloy/src/internal/parser"

// rangeContainsPosition delegates parser range checks to the parser package source of truth.
func rangeContainsPosition(r parser.Range, line, character int) bool {
	return parser.RangeContainsPosition(r, line, character)
}
