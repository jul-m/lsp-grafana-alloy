package parser

import "strings"

func clampInt(value, minValue, maxValue int) int {
	if value < minValue {
		return minValue
	}
	if value > maxValue {
		return maxValue
	}
	return value
}

// NormalizeTypeName normalizes a schema type string for comparisons.
func NormalizeTypeName(typeName string) string {
	typeName = strings.ToLower(strings.TrimSpace(typeName))
	typeName = strings.Trim(typeName, "`")
	typeName = strings.ReplaceAll(typeName, " ", "")
	return typeName
}

// CanonicalTypeName converts aliases into a canonical form.
func CanonicalTypeName(typeName string) string {
	typeName = NormalizeTypeName(typeName)
	switch {
	case strings.HasPrefix(typeName, "[]"):
		return "list(" + CanonicalTypeName(strings.TrimPrefix(typeName, "[]")) + ")"
	case strings.HasPrefix(typeName, "array(") && strings.HasSuffix(typeName, ")"):
		inner := strings.TrimSuffix(strings.TrimPrefix(typeName, "array("), ")")
		return "list(" + CanonicalTypeName(inner) + ")"
	case strings.HasPrefix(typeName, "list(") && strings.HasSuffix(typeName, ")"):
		inner := strings.TrimSuffix(strings.TrimPrefix(typeName, "list("), ")")
		return "list(" + CanonicalTypeName(inner) + ")"
	case strings.HasPrefix(typeName, "map["):
		if idx := strings.Index(typeName, "]"); idx >= 0 && idx+1 < len(typeName) {
			return "map(" + CanonicalTypeName(typeName[idx+1:]) + ")"
		}
	case strings.HasPrefix(typeName, "map(") && strings.HasSuffix(typeName, ")"):
		inner := strings.TrimSuffix(strings.TrimPrefix(typeName, "map("), ")")
		return "map(" + CanonicalTypeName(inner) + ")"
	}
	switch typeName {
	case "discovery.target", "target":
		return "target"
	case "loki.logsreceiver":
		return "logsreceiver"
	case "storage.appendable":
		return "metricsreceiver"
	case "pyroscope.appendable":
		return "profilesreceiver"
	case "otelcol.consumer":
		return "consumer"
	default:
		return typeName
	}
}

func isReceiverType(typeName string) bool {
	switch typeName {
	case "receiver", "logsreceiver", "metricsreceiver", "profilesreceiver", "consumer":
		return true
	}
	return false
}

func isTargetListType(typeName string) bool {
	typeName = CanonicalTypeName(typeName)
	return typeName == "list(target)" || typeName == "list(map(string))"
}

// TypesCompatible reports schema-level compatibility between expected and actual types.
func TypesCompatible(expectedType, actualType string) bool {
	expected := CanonicalTypeName(expectedType)
	actual := CanonicalTypeName(actualType)
	if expectedInner, ok := listInnerType(expected); ok {
		if actualInner, ok := listInnerType(actual); ok && isReceiverType(expectedInner) && isReceiverType(actualInner) {
			return TypesCompatible(expectedInner, actualInner)
		}
	}
	// The documentation does not always say which kind of receiver it means.
	if isReceiverType(expected) && isReceiverType(actual) {
		return expected == actual || expected == "receiver" || actual == "receiver"
	}
	if expected == "" || actual == "" {
		return true
	}
	if expected == "any" || actual == "any" {
		return true
	}
	// Secret typing is directional:
	// - string -> secret is allowed
	// - secret -> string is not allowed
	// - string|secret accepts both
	if expected == "string" {
		return actual == "string"
	}
	if expected == "secret" {
		return actual == "string" || actual == "secret" || actual == "string|secret"
	}
	if expected == "string|secret" {
		return actual == "string" || actual == "secret" || actual == "string|secret"
	}
	if expected == "list(any)" && strings.HasPrefix(actual, "list(") {
		return true
	}
	if actual == "list(any)" && strings.HasPrefix(expected, "list(") {
		return true
	}
	if expected == "map(any)" && strings.HasPrefix(actual, "map(") {
		return true
	}
	if actual == "map(any)" && strings.HasPrefix(expected, "map(") {
		return true
	}
	if expected == actual {
		return true
	}
	return isTargetListType(expected) && isTargetListType(actual)
}

// TypeMismatchMessage returns a user-facing mismatch message for an expected type.
func TypeMismatchMessage(typeName string) string {
	typeName = NormalizeTypeName(typeName)
	switch {
	case strings.HasPrefix(typeName, "list("), strings.HasPrefix(typeName, "[]"), strings.HasPrefix(typeName, "array("):
		return "type mismatch: expected list"
	case strings.HasPrefix(typeName, "map("), strings.HasPrefix(typeName, "map["):
		return "type mismatch: expected map"
	case strings.Contains(typeName, "duration"):
		return "type mismatch: expected duration"
	case typeName == "string" || typeName == "secret":
		return "type mismatch: expected string"
	case typeName == "string|secret":
		return "type mismatch: expected string or secret"
	case typeName == "int" || typeName == "integer" || typeName == "number" || typeName == "float" ||
		typeName == "float32" || typeName == "float64" || typeName == "uint" || typeName == "uint32":
		return "type mismatch: expected number"
	case typeName == "bool" || typeName == "boolean":
		return "type mismatch: expected bool"
	default:
		return "type mismatch"
	}
}
