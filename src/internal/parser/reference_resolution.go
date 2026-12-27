package parser

import "strings"

type referenceResolution struct {
	ref      string
	typeName string
	exists   bool
	isRef    bool
}

func resolveReferenceType(blocks []Block, text, expr string, schema SemanticSchema) referenceResolution {
	ref := strings.TrimSpace(expr)
	if !IsResolvableReference(ref) {
		return referenceResolution{}
	}
	parts := strings.Split(ref, ".")
	if len(parts) < 2 {
		return referenceResolution{ref: ref, isRef: true}
	}
	exportName := parts[len(parts)-1]
	label := parts[len(parts)-2]
	componentName := strings.Join(parts[:len(parts)-2], ".")

	if !componentAndLabelExists(blocks, componentName, label) {
		return referenceResolution{ref: ref, isRef: true}
	}
	if info, ok := ReferenceAttrInfoForInstance(blocks, text, componentName, label, exportName); ok {
		return referenceResolution{ref: ref, typeName: info.TypeName, exists: true, isRef: true}
	}
	if schema != nil {
		if info, ok := schema.ReferenceAttrInfo(componentName, exportName); ok {
			return referenceResolution{ref: ref, typeName: info.TypeName, exists: true, isRef: true}
		}
	}
	return referenceResolution{ref: ref, isRef: true}
}

func componentAndLabelExists(blocks []Block, componentName, label string) bool {
	for _, block := range blocks {
		if block.Name == componentName && block.Label == label {
			return true
		}
		if componentAndLabelExists(block.Children, componentName, label) {
			return true
		}
	}
	return false
}

// RefExists reports whether a dotted component reference resolves against the current file and schema.
func RefExists(blocks []Block, ref string, schema SemanticSchema) bool {
	resolved := resolveReferenceType(blocks, "", ref, schema)
	return resolved.isRef && resolved.exists
}
