package parser

import types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"

// TopLevelBlockKind identifies a top-level declaration category.
type TopLevelBlockKind string

const (
	TopLevelBlockComponent   TopLevelBlockKind = "component"
	TopLevelBlockConfigBlock TopLevelBlockKind = "configuration-block"
)

// TopLevelBlockMeta describes schema information for a top-level block.
type TopLevelBlockMeta struct {
	Kind      TopLevelBlockKind
	Singleton bool
	LabelHint string
}

// SemanticSchema provides all non-syntax metadata required by semantic stages.
// It intentionally keeps Alloy registry access out of the core parser package users.
type SemanticSchema interface {
	TopLevelBlockMeta(name string) (TopLevelBlockMeta, bool)
	ResolvedAttrsForScope(componentName, scopeKey string) map[string]types.AttrInfo
	IsAllowedNestedBlock(componentName, parentScope, blockType string) bool
	ReferenceAttrInfo(componentName, exportName string) (types.AttrInfo, bool)
	BuiltinFunctionByName(name string) (types.BuiltinFunction, bool)
	BuiltinConstantByName(name string) (types.BuiltinConstant, bool)
}
