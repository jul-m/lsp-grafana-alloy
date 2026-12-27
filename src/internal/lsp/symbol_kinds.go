package lsp

import (
	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// symbol_kinds.go is the single source of truth for all LSP symbol kind and
// completion item kind mappings for Alloy elements.
//
// Mapping rationale:
//   Component           → Class      : named, labelled pipeline element
//   Configuration block → Namespace  : global singleton settings container
//   Nested block        → Struct     : anonymous sub-structure inside a component
//   Exported attribute  → Variable   : output accessible from outside the component
//   Regular attribute   → Property   : named input/setting of a block
//   Enum value          → EnumMember
//   Reference           → Reference  : cross-component data link
//   Builtin function    → Function
//   Bool/list/map literal → Value

// ---------------------------------------------------------------------------
// DocumentSymbol kinds (outline / structure view)
// ---------------------------------------------------------------------------

// symbolKindForTopLevelBlock returns the SymbolKind for a top-level block
// based on its registry kind (component vs configuration block).
func symbolKindForTopLevelBlock(kind topLevelBlockKind) protocol.SymbolKind {
	switch kind {
	case topLevelBlockConfigBlock:
		return protocol.SymbolKindNamespace
	default: // topLevelBlockComponent
		return protocol.SymbolKindModule
	}
}

// symbolKindForNestedBlock returns the SymbolKind for a nested block.
func symbolKindForNestedBlock() protocol.SymbolKind {
	return protocol.SymbolKindStruct
}

// symbolKindForAttribute returns the SymbolKind for an attribute.
// exported = true for outputs accessible from outside the component.
func symbolKindForAttribute(exported bool) protocol.SymbolKind {
	if exported {
		return protocol.SymbolKindVariable
	}
	return protocol.SymbolKindProperty
}

// symbolKindForBlockType resolves the SymbolKind for any block given its type
// name. If the type is a known top-level block, the appropriate kind is returned;
// otherwise SymbolKindStruct is used for nested blocks.
func symbolKindForBlockType(blockType string) protocol.SymbolKind {
	if meta, ok := parser.TopLevelBlockMetaByName(blockType); ok {
		return symbolKindForTopLevelBlock(meta.Kind)
	}
	return symbolKindForNestedBlock()
}

// symbolKindForParserBlock resolves the SymbolKind for a parser block.
func symbolKindForParserBlock(block parser.Block) protocol.SymbolKind {
	return symbolKindForBlockType(block.Name)
}

// isExportedAttrForComponent returns true if the named attribute is declared as
// an exported field in the registry for the given component type.
func isExportedAttrForComponent(componentType, attrName string) bool {
	attrs := parser.ExportedAttrsForComponent(componentType)
	_, ok := attrs[attrName]
	return ok
}

// ---------------------------------------------------------------------------
// CompletionItem kinds (autocomplete popup)
// ---------------------------------------------------------------------------

// completionKindForTopLevelBlock returns the CompletionItemKind for a
// top-level block suggestion.
func completionKindForTopLevelBlock(kind topLevelBlockKind) protocol.CompletionItemKind {
	switch kind {
	case topLevelBlockConfigBlock:
		return protocol.CompletionItemKindModule
	default: // topLevelBlockComponent
		return protocol.CompletionItemKindClass
	}
}

// completionKindForNestedBlock returns the CompletionItemKind for a nested
// block attribute suggestion.
func completionKindForNestedBlock() protocol.CompletionItemKind {
	return protocol.CompletionItemKindStruct
}

// completionKindForAttribute returns the CompletionItemKind for a regular attribute.
func completionKindForAttribute() protocol.CompletionItemKind {
	return protocol.CompletionItemKindField
}

// completionKindForEnumMember returns the CompletionItemKind for an enum value.
func completionKindForEnumMember() protocol.CompletionItemKind {
	return protocol.CompletionItemKindEnumMember
}

// completionKindForReference returns the CompletionItemKind for a cross-component reference.
func completionKindForReference() protocol.CompletionItemKind {
	return protocol.CompletionItemKindReference
}

// completionKindForFunction returns the CompletionItemKind for a builtin function.
func completionKindForFunction() protocol.CompletionItemKind {
	return protocol.CompletionItemKindFunction
}

// completionKindForConstant returns the CompletionItemKind for a builtin constant.
func completionKindForConstant() protocol.CompletionItemKind {
	return protocol.CompletionItemKindConstant
}

// completionKindForLiteral returns the CompletionItemKind for a literal value
// (bool, list, map).
func completionKindForLiteral() protocol.CompletionItemKind {
	return protocol.CompletionItemKindValue
}
