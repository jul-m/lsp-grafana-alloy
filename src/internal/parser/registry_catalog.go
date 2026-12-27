package parser

import (
	"sort"
	"strings"

	types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"
	registry "github.com/jul-m/lsp-grafana-alloy/src/registry"
)

// TopLevelBlockCatalogInfo bundles top-level metadata and kind.
type TopLevelBlockCatalogInfo struct {
	Meta      types.ComponentInfo
	Kind      TopLevelBlockKind
	Singleton bool
}

var generatedAlloyComponents = registry.Components
var generatedConfigurationBlocks = registry.ConfigurationBlocks
var generatedComponentAttrs = registry.ComponentAttrs
var generatedComponentExports = registry.ComponentExports
var generatedConfigurationBlockAttrs = registry.ConfigurationBlockAttrs
var generatedConfigurationBlockSingletons = copyBoolMap(registry.ConfigurationBlockSingletons)
var builtinFunctions = registry.BuiltinFunctions
var builtinFunctionByName = buildBuiltinFunctionMap(builtinFunctions)
var generatedBuiltinConstants = append(append([]types.BuiltinConstant{}, registry.BuiltinConstants...), registry.CustomBuiltinConstants...)
var builtinConstantByName = buildBuiltinConstantMap(generatedBuiltinConstants)
var manualComponentAttrs = registry.CustomComponentAttrs
var manualMapArgumentKeys = registry.CustomMapArgumentKeys

func copyBoolMap(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func buildBuiltinFunctionMap(items []types.BuiltinFunction) map[string]types.BuiltinFunction {
	out := make(map[string]types.BuiltinFunction, len(items))
	for _, item := range items {
		out[item.Name] = item
	}
	return out
}

func buildBuiltinConstantMap(items []types.BuiltinConstant) map[string]types.BuiltinConstant {
	out := make(map[string]types.BuiltinConstant, len(items))
	for _, item := range items {
		out[item.Name] = item
	}
	return out
}

// BuiltinFunctionList returns a copy of the known built-in function catalog.
func BuiltinFunctionList() []types.BuiltinFunction {
	out := make([]types.BuiltinFunction, len(builtinFunctions))
	copy(out, builtinFunctions)
	return out
}

// BuiltinFunctionByName resolves one built-in function by name.
func BuiltinFunctionByName(name string) (types.BuiltinFunction, bool) {
	fn, ok := builtinFunctionByName[name]
	if !ok {
		return types.BuiltinFunction{}, false
	}
	return fn, true
}

// BuiltinConstantList returns a copy of the known built-in constant catalog.
func BuiltinConstantList() []types.BuiltinConstant {
	out := make([]types.BuiltinConstant, len(generatedBuiltinConstants))
	copy(out, generatedBuiltinConstants)
	return out
}

// BuiltinConstantByName resolves one built-in constant by name.
func BuiltinConstantByName(name string) (types.BuiltinConstant, bool) {
	cn, ok := builtinConstantByName[name]
	if !ok {
		return types.BuiltinConstant{}, false
	}
	return cn, true
}

// TopLevelBlockMetaByName resolves metadata for a top-level block (component or config block).
func TopLevelBlockMetaByName(name string) (TopLevelBlockCatalogInfo, bool) {
	if info, ok := generatedAlloyComponents[name]; ok {
		return TopLevelBlockCatalogInfo{Meta: info, Kind: TopLevelBlockComponent, Singleton: false}, true
	}
	if info, ok := generatedConfigurationBlocks[name]; ok {
		return TopLevelBlockCatalogInfo{Meta: info, Kind: TopLevelBlockConfigBlock, Singleton: generatedConfigurationBlockSingletons[name]}, true
	}
	return TopLevelBlockCatalogInfo{}, false
}

// TopLevelBlockDisplay formats a top-level block label with placeholder when needed.
func TopLevelBlockDisplay(name string, meta TopLevelBlockCatalogInfo) string {
	if meta.Kind != TopLevelBlockConfigBlock {
		return name
	}
	if meta.Singleton {
		return name
	}
	labelHint := strings.TrimSpace(meta.Meta.LabelHint)
	if labelHint == "" {
		labelHint = "<LABEL>"
	}
	return name + " \"" + labelHint + "\""
}

// ComponentMetaByName resolves metadata for any top-level block.
func ComponentMetaByName(name string) (types.ComponentInfo, bool) {
	info, ok := TopLevelBlockMetaByName(name)
	if !ok {
		return types.ComponentInfo{}, false
	}
	return info.Meta, true
}

// ComponentDoc returns the documentation body for a top-level block.
func ComponentDoc(name string) (string, bool) {
	info, ok := TopLevelBlockMetaByName(name)
	if !ok {
		return "", false
	}
	return info.Meta.Doc, true
}

// IsTopLevelConfigurationBlock reports whether a top-level block is a configuration block.
func IsTopLevelConfigurationBlock(name string) bool {
	info, ok := TopLevelBlockMetaByName(name)
	return ok && info.Kind == TopLevelBlockConfigBlock
}

// SortedTopLevelBlockTypes returns all known top-level block names sorted lexicographically.
func SortedTopLevelBlockTypes() []string {
	set := map[string]bool{}
	for name := range generatedAlloyComponents {
		set[name] = true
	}
	for name := range generatedConfigurationBlocks {
		set[name] = true
	}
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ExportedAttrsForComponent returns exported attributes from the root scope of a component.
func ExportedAttrsForComponent(componentName string) map[string]types.AttrInfo {
	meta, ok := TopLevelBlockMetaByName(componentName)
	if !ok || meta.Kind != TopLevelBlockComponent {
		return nil
	}
	attrs := cloneAttrMap(generatedComponentExports[componentName])
	if len(attrs) == 0 {
		return nil
	}
	return attrs
}

// RawAttrsForScope resolves attributes from generated + manual catalogs without scope wildcards.
func RawAttrsForScope(componentName, scopeKey string) map[string]types.AttrInfo {
	var generated map[string]types.AttrInfo
	if meta, ok := TopLevelBlockMetaByName(componentName); ok {
		switch meta.Kind {
		case TopLevelBlockConfigBlock:
			// Configuration blocks resolve only when they are the top-level root.
			generated = firstScopeAttrs(componentName, scopeKey, []map[string]map[string]map[string]types.AttrInfo{
				generatedConfigurationBlockAttrs,
			})
		default:
			generated = firstScopeAttrs(componentName, scopeKey, []map[string]map[string]map[string]types.AttrInfo{
				generatedComponentAttrs,
			})
		}
	} else {
		generated = firstScopeAttrs(componentName, scopeKey, []map[string]map[string]map[string]types.AttrInfo{
			generatedComponentAttrs,
		})
	}

	manual := firstScopeAttrs(componentName, scopeKey, []map[string]map[string]map[string]types.AttrInfo{
		manualComponentAttrs,
	})
	merged := mergeAttrMaps(generated, manual)
	for _, name := range registry.CustomRemovedAttrs[componentName][leafScope(scopeKey)] {
		delete(merged, name)
	}
	return merged
}

func leafScope(scopeKey string) string {
	if idx := strings.LastIndex(scopeKey, "/"); idx >= 0 {
		return scopeKey[idx+1:]
	}
	return scopeKey
}

// ResolvedAttrsForScope is the canonical scope-resolution entrypoint used by parser and LSP layers.
// It also applies registry-declared nested-block inheritance rules on top of the
// base scope tree.
func ResolvedAttrsForScope(componentName, scopeKey string) map[string]types.AttrInfo {
	base := RawAttrsForScope(componentName, scopeKey)
	return applyCustomNestedBlockScopePrefixes(componentName, scopeKey, base)
}

// IsAllowedNestedBlock reports whether blockType is valid under parentScope.
func IsAllowedNestedBlock(componentName, parentScope, blockType string) bool {
	attrs := ResolvedAttrsForScope(componentName, parentScope)
	if attrs == nil {
		return false
	}
	info, ok := attrs[blockType]
	return ok && info.IsBlock
}

// IsRepeatableNestedBlock reports whether blockType can be declared multiple
// times under parentScope for the given top-level component/config block.
func IsRepeatableNestedBlock(componentName, parentScope, blockType string) bool {
	attrs := ResolvedAttrsForScope(componentName, parentScope)
	if attrs == nil {
		return false
	}
	info, ok := attrs[blockType]
	if !ok || !info.IsBlock {
		return false
	}
	return info.Repeatable
}

// ReferenceAttrInfoForComponent resolves exported attribute info used by dotted references.
func ReferenceAttrInfoForComponent(componentName, exportName string) (types.AttrInfo, bool) {
	attrs := ExportedAttrsForComponent(componentName)
	if attrs == nil {
		return types.AttrInfo{}, false
	}
	info, ok := attrs[exportName]
	if !ok {
		return types.AttrInfo{}, false
	}
	return info, true
}

// ReferenceAttrInfoForInstance resolves exported attribute info and applies
// component-instance refinement rules based on boolean argument values.
func ReferenceAttrInfoForInstance(blocks []Block, text, componentName, label, exportName string) (types.AttrInfo, bool) {
	base, ok := ReferenceAttrInfoForComponent(componentName, exportName)
	if !ok {
		return types.AttrInfo{}, false
	}
	block, found := findBlockByComponentAndLabel(blocks, componentName, label)
	if !found {
		return base, true
	}
	return refineExportedAttrInfo(componentName, exportName, base, blockBoolArgs(block, text)), true
}

func refineExportedAttrInfo(componentName, exportName string, base types.AttrInfo, boolArgs map[string]bool) types.AttrInfo {
	refined := base
	rule, ok := exportedFieldTypeRule(componentName, exportName)
	if !ok {
		return refined
	}
	argName := strings.TrimSpace(rule.BoolArgument)
	if argName != "" && boolArgs != nil && boolArgs[argName] {
		if t := strings.TrimSpace(rule.TrueType); t != "" {
			refined.TypeName = t
		}
	} else if t := strings.TrimSpace(rule.FalseType); t != "" {
		refined.TypeName = t
	}
	return refined
}

func exportedFieldTypeRule(componentName, exportName string) (struct {
	BoolArgument string
	TrueType     string
	FalseType    string
}, bool) {
	if byExport, ok := registry.GeneratedExportedFieldTypeRules[componentName]; ok {
		if rule, ok := byExport[exportName]; ok {
			return rule, true
		}
	}
	return struct {
		BoolArgument string
		TrueType     string
		FalseType    string
	}{}, false
}

// FindAttrInfosByName returns all known matching attribute definitions across catalogs.
func FindAttrInfosByName(attrName string) []types.AttrInfo {
	if strings.TrimSpace(attrName) == "" {
		return nil
	}
	out := make([]types.AttrInfo, 0, 16)
	for _, source := range []map[string]map[string]map[string]types.AttrInfo{
		generatedComponentAttrs,
		generatedConfigurationBlockAttrs,
		manualComponentAttrs,
	} {
		for _, scopes := range source {
			for _, attrs := range scopes {
				if info, ok := attrs[attrName]; ok {
					out = append(out, info)
				}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// MapArgumentKeyInfos returns custom map key metadata for one component
// argument pair.
func MapArgumentKeyInfos(componentName, argName string) []types.MapArgumentKeyInfo {
	componentName = strings.TrimSpace(componentName)
	argName = strings.TrimSpace(argName)
	if componentName == "" || argName == "" {
		return nil
	}
	args, ok := manualMapArgumentKeys[componentName]
	if !ok {
		return nil
	}
	infos, ok := args[argName]
	if !ok || len(infos) == 0 {
		return nil
	}
	out := make([]types.MapArgumentKeyInfo, len(infos))
	copy(out, infos)
	return out
}

// MapArgumentKeyInfoForKey returns one custom map key entry by key name.
func MapArgumentKeyInfoForKey(componentName, argName, key string) (types.MapArgumentKeyInfo, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return types.MapArgumentKeyInfo{}, false
	}
	for _, info := range MapArgumentKeyInfos(componentName, argName) {
		if info.Key == key {
			return info, true
		}
	}
	return types.MapArgumentKeyInfo{}, false
}

func firstScopeAttrs(componentName, scopeKey string, sources []map[string]map[string]map[string]types.AttrInfo) map[string]types.AttrInfo {
	for _, src := range sources {
		if attrs := scopeAttrs(src, componentName, scopeKey); attrs != nil {
			return attrs
		}
	}
	return nil
}

func scopeAttrs(source map[string]map[string]map[string]types.AttrInfo, componentName, scopeKey string) map[string]types.AttrInfo {
	if scopes, ok := source[componentName]; ok {
		if attrs, ok := scopes[scopeKey]; ok {
			return cloneAttrMap(attrs)
		}
	}

	// Fallback for deep nested scopes where docs are defined on the leaf block
	// (for example "stage.match/stage.regex" -> "stage.regex").
	if idx := strings.LastIndex(scopeKey, "/"); idx >= 0 && idx+1 < len(scopeKey) {
		leafScope := scopeKey[idx+1:]
		if scopes, ok := source[componentName]; ok {
			if attrs, ok := scopes[leafScope]; ok {
				return cloneAttrMap(attrs)
			}
		}
	}

	return nil
}

func cloneAttrMap(in map[string]types.AttrInfo) map[string]types.AttrInfo {
	if in == nil {
		return nil
	}
	out := make(map[string]types.AttrInfo, len(in))
	for name, info := range in {
		out[name] = info
	}
	return out
}

func applyCustomNestedBlockScopePrefixes(componentName, scopeKey string, base map[string]types.AttrInfo) map[string]types.AttrInfo {
	componentRules, ok := registry.CustomNestedBlockScopePrefixes[componentName]
	if !ok {
		return base
	}
	prefixes, ok := componentRules[scopeKey]
	if !ok || len(prefixes) == 0 {
		return base
	}

	root := RawAttrsForScope(componentName, "")
	if root == nil {
		return base
	}

	merged := cloneAttrMap(base)
	if merged == nil {
		merged = make(map[string]types.AttrInfo)
	}
	for _, prefix := range prefixes {
		for name, info := range root {
			if !info.IsBlock || !strings.HasPrefix(name, prefix) {
				continue
			}
			if _, exists := merged[name]; exists {
				continue
			}
			merged[name] = info
		}
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

func mergeAttrMaps(base, override map[string]types.AttrInfo) map[string]types.AttrInfo {
	if base == nil && override == nil {
		return nil
	}
	if base == nil {
		return cloneAttrMap(override)
	}
	if override == nil {
		return cloneAttrMap(base)
	}

	out := make(map[string]types.AttrInfo, len(base)+len(override))
	for name, info := range base {
		out[name] = info
	}
	for name, info := range override {
		existing, ok := out[name]
		if !ok {
			out[name] = info
			continue
		}
		if info.Doc != "" {
			existing.Doc = info.Doc
		}
		if info.DocURL != "" {
			existing.DocURL = info.DocURL
		}
		if info.TypeName != "" {
			existing.TypeName = info.TypeName
		}
		if info.DefaultVal != "" {
			existing.DefaultVal = info.DefaultVal
		}
		existing.Required = existing.Required || info.Required
		existing.RequiresRef = existing.RequiresRef || info.RequiresRef
		if len(info.EnumValues) > 0 {
			existing.EnumValues = append([]string(nil), info.EnumValues...)
		}
		existing.IsBlock = existing.IsBlock || info.IsBlock
		existing.AllowsLabel = existing.AllowsLabel || info.AllowsLabel
		existing.Repeatable = existing.Repeatable || info.Repeatable
		out[name] = existing
	}
	return out
}

func findBlockByComponentAndLabel(blocks []Block, componentName, label string) (Block, bool) {
	for _, block := range blocks {
		if block.Name == componentName && block.Label == label {
			return block, true
		}
		if child, ok := findBlockByComponentAndLabel(block.Children, componentName, label); ok {
			return child, true
		}
	}
	return Block{}, false
}

func blockBoolArgs(block Block, text string) map[string]bool {
	if strings.TrimSpace(text) == "" || len(block.Attributes) == 0 {
		return nil
	}
	out := map[string]bool{}
	for _, attr := range block.Attributes {
		value, _, ok := AttributeValueAndRange(text, attr)
		if !ok {
			continue
		}
		switch strings.TrimSpace(strings.ToLower(value)) {
		case "true":
			out[attr.Name] = true
		case "false":
			out[attr.Name] = false
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
