package lsp

import (
	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (h *Handler) documentSymbols(_ *glsp.Context, params *protocol.DocumentSymbolParams) (any, error) {
	doc, ok := h.store.get(string(params.TextDocument.URI))
	if !ok {
		return []protocol.DocumentSymbol{}, nil
	}

	symbols := symbolsFromParserFile(doc.text, doc.file)
	if recovered, ok := symbolsFromVirtualTopLevelRecovery(doc); ok {
		symbols = recovered
	}
	if len(symbols) == 0 {
		symbols = symbolsFromTextFallback(doc.text)
	}
	return symbols, nil
}

func symbolsFromVirtualTopLevelRecovery(doc *document) ([]protocol.DocumentSymbol, bool) {
	if doc == nil {
		return nil, false
	}

	candidates := []func(string) (string, bool){
		textWithFallbackVirtualTopLevelClosings,
		textWithFallbackVirtualTopLevelClosingsEarliestBlank,
	}

	bestSymbols := []protocol.DocumentSymbol{}
	bestCount := 0

	for _, buildText := range candidates {
		virtualText, ok := buildText(doc.text)
		if !ok {
			continue
		}

		analysis := parser.Analyze(uriToFilename(doc.uri), virtualText, parser.NewGeneratedSemanticSchema())
		if analysis == nil || analysis.File == nil {
			continue
		}

		symbols := symbolsFromParserFile(virtualText, analysis.File)
		count := totalSymbolCount(symbols)
		if count > bestCount {
			bestCount = count
			bestSymbols = symbols
		}
	}

	if bestCount == 0 {
		return nil, false
	}

	return bestSymbols, true
}

func totalSymbolCount(symbols []protocol.DocumentSymbol) int {
	count := 0
	for _, symbol := range symbols {
		count++
		count += totalSymbolCount(symbol.Children)
	}
	return count
}

func symbolsFromParserFile(text string, file *parser.File) []protocol.DocumentSymbol {
	if file == nil {
		return []protocol.DocumentSymbol{}
	}

	symbols := make([]protocol.DocumentSymbol, 0, len(file.Blocks))
	for _, block := range file.Blocks {
		symbols = append(symbols, symbolForParserBlock(text, block))
	}
	return symbols
}

func symbolForParserBlock(text string, block parser.Block) protocol.DocumentSymbol {
	children := make([]protocol.DocumentSymbol, 0, len(block.Attributes)+len(block.Children))
	for _, attr := range block.Attributes {
		children = append(children, protocol.DocumentSymbol{
			Name:           attr.Name,
			Kind:           symbolKindForAttribute(isExportedAttrForComponent(block.Name, attr.Name)),
			Range:          lspRange(text, attr.Range),
			SelectionRange: lspRange(text, attr.NameRange),
		})
	}
	for _, child := range block.Children {
		children = append(children, symbolForParserBlock(text, child))
	}

	return protocol.DocumentSymbol{
		Name:           parserBlockDisplayName(block),
		Kind:           symbolKindForParserBlock(block),
		Range:          lspRange(text, block.Range),
		SelectionRange: lspRange(text, block.NameRange),
		Children:       children,
	}
}

func parserBlockDisplayName(block parser.Block) string {
	if block.Label == "" {
		return block.Name
	}
	return block.Name + " \"" + block.Label + "\""
}

func symbolsFromTextFallback(text string) []protocol.DocumentSymbol {
	symbols := make([]protocol.DocumentSymbol, 0, lastLineIndex(text)/4+1)
	forEachFallbackTopLevelBlockHeader(text, fallbackBlockHeaderOptions{}, func(lineIndex int, raw string, header fallbackBlockHeader) bool {
		display := header.componentType
		if header.hasLabel && header.label != "" {
			display = header.componentType + " \"" + header.label + "\""
		}

		nameStart := header.componentStartByte
		nameEnd := header.componentEndByte
		if nameEnd < nameStart {
			nameEnd = nameStart
		}

		rawEndCharacter := uint32(header.rawEndByte)
		if c, ok := lspCharacterForLineByteOffset(text, lineIndex, header.rawEndByte); ok {
			rawEndCharacter = c
		}
		nameStartCharacter := uint32(nameStart)
		if c, ok := lspCharacterForLineByteOffset(text, lineIndex, nameStart); ok {
			nameStartCharacter = c
		}
		nameEndCharacter := uint32(nameEnd)
		if c, ok := lspCharacterForLineByteOffset(text, lineIndex, nameEnd); ok {
			nameEndCharacter = c
		}

		symbols = append(symbols, protocol.DocumentSymbol{
			Name: display,
			Kind: protocol.SymbolKindObject,
			Range: protocol.Range{
				Start: protocol.Position{Line: uint32(lineIndex), Character: 0},
				End:   protocol.Position{Line: uint32(lineIndex), Character: rawEndCharacter},
			},
			SelectionRange: protocol.Range{
				Start: protocol.Position{Line: uint32(lineIndex), Character: nameStartCharacter},
				End:   protocol.Position{Line: uint32(lineIndex), Character: nameEndCharacter},
			},
		})
		return true
	})

	return symbols
}
