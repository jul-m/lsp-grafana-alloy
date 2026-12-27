package lsp

import "github.com/jul-m/lsp-grafana-alloy/src/internal/parser"

// shouldOfferTopLevelDeclaration suppresses singleton configuration block suggestions
// once the block already exists in the current parser tree.
func shouldOfferTopLevelDeclaration(doc *document, blockType string, blockKind topLevelBlockKind, singleton bool) bool {
	if doc == nil {
		return true
	}
	if blockKind != topLevelBlockConfigBlock || !singleton {
		return true
	}

	// Use the current parser tree first. It reflects the live buffer while editing.
	if doc.file != nil {
		for _, block := range doc.file.Blocks {
			if block.Name == blockType {
				return false
			}
		}
		return true
	}
	return true
}

// shouldOfferAttributeDeclaration returns false when the target attribute is already declared in scope.
func shouldOfferAttributeDeclaration(doc *document, contextPath []string, cursorLine, cursorChar int, attrName string) bool {
	existingAttrs, _ := existingDeclarationsInContext(doc, contextPath, cursorLine, cursorChar)
	if existingAttrs == nil {
		return true
	}
	return !existingAttrs[attrName]
}

// shouldOfferNestedBlockDeclaration filters non-repeatable nested block suggestions
// when the same block already exists in the resolved context.
func shouldOfferNestedBlockDeclaration(doc *document, contextPath []string, cursorLine, cursorChar int, blockType string) bool {
	existingAttrs, existingBlocks := existingDeclarationsInContext(doc, contextPath, cursorLine, cursorChar)
	_ = existingAttrs
	if existingBlocks == nil {
		return true
	}
	if !existingBlocks[blockType] {
		return true
	}

	componentName, scopeKey := scopeForContext(contextPath)
	return parser.IsRepeatableNestedBlock(componentName, scopeKey, blockType)
}

// existingDeclarationsInContext returns attributes and nested block names already declared
// in the current block context so completion can suppress duplicates.
func existingDeclarationsInContext(doc *document, contextPath []string, cursorLine, cursorChar int) (map[string]bool, map[string]bool) {
	if doc == nil || doc.file == nil || len(contextPath) == 0 {
		return nil, nil
	}

	if block, ok := findBlockByContextPathAtPosition(doc.file.Blocks, contextPath, cursorLine, cursorChar); ok {
		attrs := make(map[string]bool, len(block.Attributes))
		for _, attr := range block.Attributes {
			attrs[attr.Name] = true
		}

		children := make(map[string]bool, len(block.Children))
		for _, child := range block.Children {
			children[child.Name] = true
		}

		return attrs, children
	}

	return nil, nil
}

// findBlockByContextPathAtPosition resolves the most specific block matching a context path
// and containing the cursor position.
func findBlockByContextPathAtPosition(blocks []parser.Block, contextPath []string, cursorLine, cursorChar int) (parser.Block, bool) {
	if len(contextPath) == 0 {
		return parser.Block{}, false
	}

	bestFound := false
	bestBlock := parser.Block{}
	bestLine := -1
	bestChar := -1
	childBestFound := false
	childBestBlock := parser.Block{}

	for _, block := range blocks {
		if block.Name != contextPath[0] {
			continue
		}
		if !rangeContainsPosition(block.Range, cursorLine, cursorChar) {
			continue
		}
		if len(contextPath) == 1 {
			line := block.NameRange.Start.Line
			char := block.NameRange.Start.Character
			if !bestFound || line > bestLine || (line == bestLine && char > bestChar) {
				bestFound = true
				bestBlock = block
				bestLine = line
				bestChar = char
			}
			continue
		}
		if child, ok := findBlockByContextPathAtPosition(block.Children, contextPath[1:], cursorLine, cursorChar); ok {
			if !childBestFound {
				childBestFound = true
				childBestBlock = child
			} else {
				blockLine := block.NameRange.Start.Line
				blockChar := block.NameRange.Start.Character
				prevBlockLine := childBestBlock.NameRange.Start.Line
				prevBlockChar := childBestBlock.NameRange.Start.Character
				if blockLine > prevBlockLine || (blockLine == prevBlockLine && blockChar > prevBlockChar) {
					childBestBlock = child
				}
			}
		}
	}

	if len(contextPath) == 1 && bestFound {
		return bestBlock, true
	}
	if childBestFound {
		return childBestBlock, true
	}

	return parser.Block{}, false
}

// findBlockByContextPath resolves the first block matching the full context path.
func findBlockByContextPath(blocks []parser.Block, contextPath []string) (parser.Block, bool) {
	if len(contextPath) == 0 {
		return parser.Block{}, false
	}

	for _, block := range blocks {
		if block.Name != contextPath[0] {
			continue
		}
		if len(contextPath) == 1 {
			return block, true
		}
		if child, ok := findBlockByContextPath(block.Children, contextPath[1:]); ok {
			return child, true
		}
	}

	return parser.Block{}, false
}
