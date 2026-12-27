package lsp

import (
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
)

type topLevelBlockKind = parser.TopLevelBlockKind

const (
	topLevelBlockComponent   = parser.TopLevelBlockComponent
	topLevelBlockConfigBlock = parser.TopLevelBlockConfigBlock
)

// defaultValueForType computes the completion fallback literal for a given Alloy type.
func defaultValueForType(typeName, declaredDefault string) string {
	if normalized := normalizeDeclaredDefaultLiteral(declaredDefault, typeName); normalized != "" {
		return normalized
	}

	shape := parseTypeShape(typeName)
	switch shape.kind {
	case "list":
		return "[]"
	case "map":
		return "{}"
	}

	tn := parser.CanonicalTypeName(typeName)
	switch tn {
	case "bool", "boolean":
		return "false"
	case "number", "int", "integer", "float", "float32", "float64", "uint", "uint32":
		return "0"
	}

	if strings.Contains(tn, "duration") {
		return "\"\""
	}

	return "\"\""
}

// normalizeDeclaredDefaultLiteral sanitizes registry defaults into valid completion literals.
func normalizeDeclaredDefaultLiteral(defaultValue, typeName string) string {
	defaultValue = strings.TrimSpace(defaultValue)
	if defaultValue == "" {
		return ""
	}

	lower := strings.ToLower(defaultValue)
	switch lower {
	case "none", "null", "n/a", "<none>":
		return ""
	}

	defaultValue = strings.Trim(defaultValue, "`")
	if defaultValue == "" {
		return ""
	}

	if defaultValue == "true" || defaultValue == "false" || parser.IsNumberLiteral(defaultValue) {
		return defaultValue
	}
	if defaultValue == "[]" || defaultValue == "{}" {
		return defaultValue
	}
	if strings.HasPrefix(defaultValue, "\"") && strings.HasSuffix(defaultValue, "\"") {
		return defaultValue
	}

	typeName = parser.CanonicalTypeName(typeName)
	if typeName == "string" || typeName == "secret" || typeName == "string|secret" || strings.Contains(typeName, "duration") {
		return "\"" + strings.Trim(defaultValue, "\"") + "\""
	}

	return defaultValue
}

// scopeForContext resolves a parser context path into component and nested scope key.
func scopeForContext(contextPath []string) (string, string) {
	return parser.ScopeForPath(contextPath)
}

// ---------------------------------------------------------------------------
// Type shape classification
// ---------------------------------------------------------------------------

// typeShape classifies the top-level structure of an Alloy type expression.
type typeShape struct {
	// kind is "list", "map", or "" for scalar types.
	kind string
	// innerType is the element type for list/map shapes.
	innerType string
}

// parseTypeShape extracts the outermost structural kind from a type name.
// Examples:
//
//	"list(string)"  → {kind:"list", innerType:"string"}
//	"map(string)"   → {kind:"map",  innerType:"string"}
//	"string"        → {kind:"",     innerType:""}
func parseTypeShape(typeName string) typeShape {
	t := strings.TrimSpace(strings.ToLower(typeName))
	t = strings.Trim(t, "`")
	t = strings.ReplaceAll(t, " ", "")

	if strings.HasPrefix(t, "list(") && strings.HasSuffix(t, ")") {
		return typeShape{kind: "list", innerType: strings.TrimSuffix(strings.TrimPrefix(t, "list("), ")")}
	}
	if strings.HasPrefix(t, "array(") && strings.HasSuffix(t, ")") {
		return typeShape{kind: "list", innerType: strings.TrimSuffix(strings.TrimPrefix(t, "array("), ")")}
	}
	if strings.HasPrefix(t, "[]") {
		return typeShape{kind: "list", innerType: strings.TrimPrefix(t, "[]")}
	}
	if strings.HasPrefix(t, "map(") && strings.HasSuffix(t, ")") {
		return typeShape{kind: "map", innerType: strings.TrimSuffix(strings.TrimPrefix(t, "map("), ")")}
	}
	if strings.HasPrefix(t, "map[") {
		return typeShape{kind: "map", innerType: t}
	}
	return typeShape{}
}

// isMapType reports whether the given type name represents a map type.
func isMapType(typeName string) bool {
	return parseTypeShape(typeName).kind == "map"
}

// isBooleanType reports whether the canonical form of typeName is a boolean.
func isBooleanType(typeName string) bool {
	t := parser.CanonicalTypeName(typeName)
	return t == "bool" || t == "boolean"
}
