package lsp

import (
	"bytes"

	"github.com/grafana/alloy/syntax/parser"
	"github.com/grafana/alloy/syntax/printer"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (h *Handler) formatting(_ *glsp.Context, params *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
	doc, ok := h.store.get(string(params.TextDocument.URI))
	if !ok {
		return nil, nil
	}

	formatted, err := formatWithLibrary(doc.text)
	if err != nil || formatted == doc.text {
		return nil, nil
	}

	// Replace the entire document using exact UTF-16-aware end position.
	end, ok := positionForIndex(doc.text, len(doc.text))
	if !ok {
		end = protocol.Position{Line: uint32(lastLineIndex(doc.text)), Character: 0}
	}
	return []protocol.TextEdit{
		{
			Range: protocol.Range{
				Start: protocol.Position{Line: 0, Character: 0},
				End:   end,
			},
			NewText: formatted,
		},
	}, nil
}

// formatWithLibrary formats Alloy text using Grafana Alloy's syntax library.
// This code uses components from the Grafana Alloy project (https://github.com/grafana/alloy),
// which is licensed under the Apache License 2.0.
// Copyright (c) Grafana Labs - See LICENSE file in submodules/alloy/ for details.
func formatWithLibrary(text string) (string, error) {
	// Parse the Alloy config
	astFile, err := parser.ParseFile("", []byte(text))
	if err != nil {
		return text, err // Return unchanged if parse fails
	}

	// Format the AST back to text
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, astFile); err != nil {
		return text, err // Return unchanged if format fails
	}

	return buf.String(), nil
}
