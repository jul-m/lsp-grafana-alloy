package parser

import types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"

type attributeContext struct {
	componentName string
	scopeKey      string
	attr          Attribute
	info          types.AttrInfo
}

// ScopeForPath resolves a block path into its component name and nested scope key.
// Example: ["loki.process", "stage.match", "stage.regex"] => ("loki.process", "stage.match/stage.regex").
func ScopeForPath(path []string) (componentName, scopeKey string) {
	if len(path) == 0 {
		return "", ""
	}
	return path[0], PathKey(path[1:])
}

// PathKey joins nested block names using '/' to form a registry scope key.
func PathKey(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	key := parts[0]
	for _, part := range parts[1:] {
		key += "/" + part
	}
	return key
}

// scopeForPath keeps package-local call sites stable while delegating to the exported helper.
func scopeForPath(path []string) (componentName, scopeKey string) {
	return ScopeForPath(path)
}

// pathKey keeps package-local call sites stable while delegating to the exported helper.
func pathKey(parts []string) string {
	return PathKey(parts)
}

// ScopeDisplay formats a component/scope pair for diagnostics and editor hints.
func ScopeDisplay(component, scopeKey string) string {
	if scopeKey == "" {
		return component
	}
	return component + "/" + scopeKey
}

// scopeDisplay mirrors ScopeDisplay for package-internal call sites.
func scopeDisplay(component, scopeKey string) string {
	return ScopeDisplay(component, scopeKey)
}

// isModuleBody reports whether the children of a block behave like top-level blocks.
func isModuleBody(path []string) bool {
	return path[len(path)-1] == "declare" || PathKey(path) == "foreach/template"
}

// walkBlocks performs a depth-first traversal and provides the current block path for each node.
func walkBlocks(blocks []Block, path []string, fn func(block Block, path []string)) {
	for _, block := range blocks {
		nextPath := make([]string, len(path), len(path)+1)
		copy(nextPath, path)
		nextPath = append(nextPath, block.Name)
		fn(block, nextPath)
		if isModuleBody(nextPath) {
			walkBlocks(block.Children, nil, fn)
			continue
		}
		walkBlocks(block.Children, nextPath, fn)
	}
}

// attributeContexts collects declared attributes with their resolved metadata for semantic stages.
func attributeContexts(file *File, schema SemanticSchema) []attributeContext {
	if file == nil || schema == nil {
		return nil
	}
	out := make([]attributeContext, 0, 64)
	walkBlocks(file.Blocks, nil, func(block Block, path []string) {
		componentName, scopeKey := scopeForPath(path)
		attrs := SchemaAt(schema, block.NameRange.Start).ResolvedAttrsForScope(componentName, scopeKey)
		if attrs == nil {
			return
		}
		for _, attr := range block.Attributes {
			info, ok := attrs[attr.Name]
			if !ok {
				continue
			}
			out = append(out, attributeContext{
				componentName: componentName,
				scopeKey:      scopeKey,
				attr:          attr,
				info:          info,
			})
		}
	})
	return out
}
