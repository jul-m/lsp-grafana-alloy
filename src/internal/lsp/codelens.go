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

	ideConfig := h.getIDEConfig()
	if ideConfig.ShowReferencesCommand == nil {
		return nil, nil
	}

	counts := map[parser.BlockReferenceNode]int{}
	for _, occurrence := range scanReferenceOccurrences(doc.text) {
		for ref := occurrence.ref; ; { // x.y.export.field also refers to x.y
			if node, ok := parser.BlockReferenceNodeFromReference(ref); ok {
				counts[node]++
			}
			i := strings.LastIndex(ref, ".")
			if i < 0 {
				break
			}
			ref = ref[:i]
		}
	}

	var lenses []protocol.CodeLens
	flatBlocks := parser.FlatBlocks(doc.file.Blocks)

	for _, block := range flatBlocks {
		label := strings.TrimSpace(block.Label)
		if label == "" {
			continue
		}

		count := counts[parser.BlockReferenceNode{ComponentName: block.Name, Label: label}]
		if count > 0 {
			title := fmt.Sprintf("%d reference", count)
			if count > 1 {
				title = fmt.Sprintf("%d references", count)
			}

			command := *ideConfig.ShowReferencesCommand

			// Note: For VS Code "editor.action.showReferences", the arguments must be:
			// 1. Uri (string)
			// 2. Position (protocol.Position)
			// 3. Locations (protocol.Location[])
			// However, some versions of the VS Code LSP client or the command itself
			// are very picky about the JSON structure of the Position.
			lenses = append(lenses, protocol.CodeLens{
				Range: lspRange(doc.text, block.NameRange),
				Command: &protocol.Command{
					Title:   title,
					Command: command,
					Arguments: []any{
						doc.uri,
						lspRange(doc.text, block.NameRange).Start,
					},
				},
			})
		}
	}

	return lenses, nil
}
