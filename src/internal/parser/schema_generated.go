package parser

import types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"

type generatedSemanticSchema struct{}

// NewGeneratedSemanticSchema wires parser semantic stages to the generated Alloy registry.
func NewGeneratedSemanticSchema() SemanticSchema {
	return generatedSemanticSchema{}
}

func (generatedSemanticSchema) TopLevelBlockMeta(name string) (TopLevelBlockMeta, bool) {
	info, ok := TopLevelBlockMetaByName(name)
	if !ok {
		return TopLevelBlockMeta{}, false
	}
	return TopLevelBlockMeta{
		Kind:      info.Kind,
		Singleton: info.Singleton,
		LabelHint: info.Meta.LabelHint,
	}, true
}

func (generatedSemanticSchema) ResolvedAttrsForScope(componentName, scopeKey string) map[string]types.AttrInfo {
	return ResolvedAttrsForScope(componentName, scopeKey)
}

func (generatedSemanticSchema) IsAllowedNestedBlock(componentName, parentScope, blockType string) bool {
	return IsAllowedNestedBlock(componentName, parentScope, blockType)
}

func (generatedSemanticSchema) ReferenceAttrInfo(componentName, exportName string) (types.AttrInfo, bool) {
	return ReferenceAttrInfoForComponent(componentName, exportName)
}

func (generatedSemanticSchema) BuiltinFunctionByName(name string) (types.BuiltinFunction, bool) {
	return BuiltinFunctionByName(name)
}

func (generatedSemanticSchema) BuiltinConstantByName(name string) (types.BuiltinConstant, bool) {
	return BuiltinConstantByName(name)
}
