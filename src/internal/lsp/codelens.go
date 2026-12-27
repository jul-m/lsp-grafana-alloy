package lsp

import (
	"fmt"
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (h *Handler) codeLens(_ *glsp.Context, params *protocol.CodeLensParams) ([]protocol.CodeLens, error) {
	doc, ok := h.store.get(string(params.TextDocument.URI))
	if !ok || doc.file == nil {
		return nil, nil
	}

	var lenses []protocol.CodeLens
	flatBlocks := parser.FlatBlocks(doc.file.Blocks)

	for _, block := range flatBlocks {
		label := strings.TrimSpace(block.Label)
		if label == "" {
			continue
		}

		// Qualifed name: type.label
		// Note: scanReferenceOccurrences uses a regex that matches occurrences in the text.
		prefix := block.Name + "." + label + "."

		// Counting occurrences
		count := 0
		occurrences := scanReferenceOccurrences(doc.text)
		for _, occ := range occurrences {
			if strings.HasPrefix(occ.ref, prefix) {
				count++
			}
		}

		if count > 0 {
			title := fmt.Sprintf("%d reference", count)
			if count > 1 {
				title = fmt.Sprintf("%d references", count)
			}

			// Define show references command based on client info
			ideConfig := h.getIDEConfig()
			if ideConfig.ShowReferencesCommand == nil {
				continue
			}
			command := *ideConfig.ShowReferencesCommand

			// Note: For VS Code "editor.action.showReferences", the arguments must be:
			// 1. Uri (string)
			// 2. Position (protocol.Position)
			// 3. Locations (protocol.Location[])
			// However, some versions of the VS Code LSP client or the command itself
			// are very picky about the JSON structure of the Position.
			lenses = append(lenses, protocol.CodeLens{
				Range: lspRange(block.NameRange),
				Command: &protocol.Command{
					Title:   title,
					Command: command,
					Arguments: []any{
						doc.uri,
						protocol.Position{
							Line:      uint32(block.NameRange.Start.Line),
							Character: uint32(block.NameRange.Start.Character),
						},
					},
				},
			})
		}
	}

	return lenses, nil
}
