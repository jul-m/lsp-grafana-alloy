package parser

import (
	"fmt"
	"regexp"
	"strings"

	types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"
)

func typeResolutionDiagnostics(file *File, text string, schema SemanticSchema) []Diagnostic {
	if file == nil || schema == nil {
		return nil
	}

	contexts := attributeContexts(file, schema)
	out := make([]Diagnostic, 0, len(contexts))
	for _, ctx := range contexts {
		schema := SchemaAt(schema, ctx.attr.NameRange.Start)
		rhs, rhsRange, ok := AttributeValueAndRange(text, ctx.attr)
		if !ok || strings.TrimSpace(rhs) == "" {
			continue
		}
		rawRHS := rawTextForRange(text, rhsRange)
		if strings.TrimSpace(rawRHS) == "" {
			rawRHS = rhs
		}
		rhs = blankStringsAndComments(rhs, false)

		if mapKeyDiags := requiredMapKeyDiagnostics(ctx.componentName, ctx.attr.Name, ctx.info.TypeName, rawRHS, rhsRange); len(mapKeyDiags) > 0 {
			out = append(out, mapKeyDiags...)
		}

		if duplicateMapKeyDiags := duplicateMapKeyDiagnostics(ctx.componentName, ctx.attr.Name, ctx.info.TypeName, rawRHS, rhsRange); len(duplicateMapKeyDiags) > 0 {
			out = append(out, duplicateMapKeyDiags...)
		}

		if mapRefDiags := mapReferenceValueTypeDiagnostics(rawRHS, rhsRange, ctx.info.TypeName, file.Blocks, text, schema); len(mapRefDiags) > 0 {
			out = append(out, mapRefDiags...)
			// map reference diagnostics provide a precise range on the offending
			// value token; skip the generic RHS-level mismatch for this attribute
			// to avoid duplicate/coarse diagnostics.
			continue
		}

		if listDiags := validateListLiteralType(rhs, rhsRange, ctx.info.TypeName, file.Blocks, text, schema); len(listDiags) > 0 {
			out = append(out, listDiags...)
			continue
		}

		if msg := validateAssignedValueType(rhs, ctx.info.TypeName, file.Blocks, text, schema); msg != "" {
			rangeForDiag := rhsRange
			rhsToken := strings.TrimSpace(rhs)
			if IsResolvableReference(rhsToken) {
				if preciseRange, ok := exactValueRangeInRange(text, rhsRange, rhsToken); ok {
					rangeForDiag = preciseRange
				}
			}
			out = append(out, Diagnostic{Severity: 1, Message: msg, Range: rangeForDiag})
		}
		if msg := validateEnumValue(rhs, ctx.info.EnumValues, ctx.info.TypeName); msg != "" {
			out = append(out, Diagnostic{Severity: 1, Message: msg, Range: rhsRange})
		}
	}

	return out
}

func mapReferenceValueTypeDiagnostics(rhs string, rhsRange Range, typeName string, blocks []Block, text string, schema SemanticSchema) []Diagnostic {
	innerType, ok := mapValueInnerType(typeName)
	if !ok {
		return nil
	}

	mapRanges := mapLiteralRangesForType(typeName, rhs, rhsRange)
	if len(mapRanges) == 0 {
		return nil
	}

	out := make([]Diagnostic, 0, len(mapRanges))
	for _, mapRange := range mapRanges {
		body := strings.TrimSpace(mapRange.text)
		if len(body) < 2 || !strings.HasPrefix(body, "{") || !strings.HasSuffix(body, "}") {
			continue
		}

		content := body[1 : len(body)-1]
		items := splitListElements("[" + content + "]")
		for _, item := range items {
			rawEntry := item.text
			if strings.TrimSpace(rawEntry) == "" {
				continue
			}

			sep := mapEntrySeparator(rawEntry)
			if sep <= 0 || sep >= len(rawEntry)-1 {
				continue
			}

			valueRaw := rawEntry[sep+1:]
			value := strings.TrimSpace(valueRaw)
			if !IsResolvableReference(value) {
				continue
			}

			resolved := resolveReferenceType(blocks, text, value, schema)
			if !resolved.isRef || !resolved.exists {
				continue
			}
			if resolved.typeName == "" || TypesCompatible(innerType, resolved.typeName) {
				continue
			}

			rangeForDiag := Range{}
			if preciseRange, ok := exactValueRangeInRange(text, mapRange.r, value); ok {
				rangeForDiag = preciseRange
			} else {
				valueStartInEntry := strings.Index(rawEntry, value)
				if valueStartInEntry < 0 {
					valueStartInEntry = sep + 1
				}
				valueStartOffset := item.start + valueStartInEntry
				start := advancePosition(mapRange.r.Start, mapRange.text, valueStartOffset)
				end := advancePosition(start, value, len(value))
				rangeForDiag = Range{Start: start, End: end}
			}

			out = append(out, Diagnostic{
				Severity: 1,
				Message:  TypeMismatchMessage(innerType),
				Range:    rangeForDiag,
			})
		}
	}

	if len(out) == 0 {
		return nil
	}
	return out
}

func mapValueInnerType(typeName string) (string, bool) {
	normalized := NormalizeTypeName(typeName)
	if isMapTypeName(normalized) {
		if strings.HasPrefix(normalized, "map(") && strings.HasSuffix(normalized, ")") {
			return strings.TrimSuffix(strings.TrimPrefix(normalized, "map("), ")"), true
		}
		if strings.HasPrefix(normalized, "map[") {
			if idx := strings.Index(normalized, "]"); idx >= 0 && idx+1 < len(normalized) {
				return normalized[idx+1:], true
			}
		}
	}

	if inner, ok := listInnerType(normalized); ok && isMapTypeName(inner) {
		if strings.HasPrefix(inner, "map(") && strings.HasSuffix(inner, ")") {
			return strings.TrimSuffix(strings.TrimPrefix(inner, "map("), ")"), true
		}
		if strings.HasPrefix(inner, "map[") {
			if idx := strings.Index(inner, "]"); idx >= 0 && idx+1 < len(inner) {
				return inner[idx+1:], true
			}
		}
	}

	return "", false
}

func validateLiteralType(rhs, typeName string, blocks []Block, text string, schema SemanticSchema) string {
	typeName = NormalizeTypeName(typeName)
	if typeName == "" || isComputedValue(rhs) {
		return ""
	}
	if constType, ok := builtinConstantType(rhs); ok {
		if typeName == "" || typeName == "any" {
			return ""
		}
		if constType == "" || TypesCompatible(typeName, constType) {
			return ""
		}
		return TypeMismatchMessage(typeName)
	}
	if isFunctionCall(rhs) {
		return validateFunctionCall(rhs, typeName, blocks, text, schema)
	}
	if strings.HasPrefix(typeName, "list(") {
		if !strings.HasPrefix(strings.TrimSpace(rhs), "[") {
			return "type mismatch: expected list"
		}
		innerType := strings.TrimSuffix(strings.TrimPrefix(typeName, "list("), ")")
		if innerType != "" && innerType != "any" {
			items := splitListElements(rhs)
			for _, item := range items {
				elem := strings.TrimSpace(item.text)
				if elem == "" {
					continue
				}
				if msg := validateLiteralType(elem, innerType, blocks, text, schema); msg != "" {
					return "type mismatch: list element — " + msg
				}
			}
		}
		return ""
	}
	if strings.HasPrefix(typeName, "map(") {
		if !strings.HasPrefix(strings.TrimSpace(rhs), "{") {
			return "type mismatch: expected map"
		}
		innerType := strings.TrimSuffix(strings.TrimPrefix(typeName, "map("), ")")
		if innerType != "" && innerType != "any" {
			if msg := validateMapLiteral(rhs, innerType, blocks, text, schema); msg != "" {
				return msg
			}
		}
		return ""
	}
	if strings.HasPrefix(typeName, "[]") || strings.HasPrefix(typeName, "array(") {
		if !strings.HasPrefix(strings.TrimSpace(rhs), "[") {
			return "type mismatch: expected list"
		}
		return ""
	}
	if strings.HasPrefix(typeName, "map[") {
		if !strings.HasPrefix(strings.TrimSpace(rhs), "{") {
			return "type mismatch: expected map"
		}
		idx := strings.Index(typeName, "]")
		if idx > 0 && idx < len(typeName)-1 {
			innerType := typeName[idx+1:]
			if innerType != "" && innerType != "any" {
				if msg := validateMapLiteral(rhs, innerType, blocks, text, schema); msg != "" {
					return msg
				}
			}
		}
		return ""
	}
	if strings.Contains(typeName, "duration") {
		if isDurationLiteral(rhs) || isFunctionCall(rhs) {
			return ""
		}
		return "type mismatch: expected duration"
	}
	if typeName == "string" || typeName == "secret" || typeName == "string|secret" {
		if !isStringExpression(rhs) {
			return "type mismatch: expected string"
		}
	}
	if typeName == "int" || typeName == "integer" || typeName == "number" || typeName == "float" ||
		typeName == "float32" || typeName == "float64" || typeName == "uint" || typeName == "uint32" {
		if !IsNumberLiteral(rhs) {
			return "type mismatch: expected number"
		}
	}
	if typeName == "bool" || typeName == "boolean" {
		if !isBoolLiteral(rhs) {
			return "type mismatch: expected bool"
		}
	}
	return ""
}

func builtinConstantType(rhs string) (string, bool) {
	rhs = strings.TrimSpace(rhs)
	if c, ok := BuiltinConstantByName(rhs); ok {
		return c.TypeName, true
	}
	return "", false
}

func validateMapLiteral(rhs, innerType string, blocks []Block, text string, schema SemanticSchema) string {
	content := strings.TrimSpace(rhs)
	content = strings.TrimPrefix(content, "{")
	content = strings.TrimSuffix(content, "}")

	items := splitListElements("[" + content + "]")
	for _, item := range items {
		elem := strings.TrimSpace(item.text)
		if elem == "" {
			continue
		}

		sepIdx := -1
		inDouble := false
		inBacktick := false
		depth := 0

		for i, ch := range elem {
			if inDouble {
				if ch == '\\' {
				} else if ch == '"' {
					inDouble = false
				}
				continue
			}
			if inBacktick {
				if ch == '`' {
					inBacktick = false
				}
				continue
			}
			switch ch {
			case '"':
				inDouble = true
			case '`':
				inBacktick = true
			case '[', '{', '(':
				depth++
			case ']', '}', ')':
				if depth > 0 {
					depth--
				}
			case '=', ':':
				if depth == 0 {
					sepIdx = i
				}
			}
			if sepIdx != -1 {
				break
			}
		}

		if sepIdx == -1 {
			continue
		}

		val := strings.TrimSpace(elem[sepIdx+1:])
		if val == "" {
			continue
		}

		// For map(string) values, keep bare identifier resolution in the reference
		// stage so users get a precise "component ... out of scope" diagnostic.
		normalizedInnerType := NormalizeTypeName(innerType)
		if (normalizedInnerType == "string" || normalizedInnerType == "secret" || normalizedInnerType == "string|secret") &&
			IsIdentifierOrReference(val) &&
			!isNumberLiteral(val) &&
			!isInlineFunctionCall(val) {
			continue
		}

		if msg := validateLiteralType(val, innerType, blocks, text, schema); msg != "" {
			return "map element — " + msg
		}
	}
	return ""
}

func requiredMapKeyDiagnostics(componentName, attrName, typeName, rhs string, rhsRange Range) []Diagnostic {
	requiredInfos := requiredMapKeyInfos(componentName, attrName)
	if len(requiredInfos) == 0 {
		return nil
	}

	mapRanges := mapLiteralRangesForType(typeName, rhs, rhsRange)
	if len(mapRanges) == 0 {
		return nil
	}

	out := make([]Diagnostic, 0, len(mapRanges)*len(requiredInfos))
	for _, mapRange := range mapRanges {
		keys := mapLiteralKeys(mapRange.text)
		for _, info := range requiredInfos {
			if keys[info.Key] {
				continue
			}
			rangeForDiag := mapRange.r
			if rangeForDiag.Start.Line == rangeForDiag.End.Line {
				if rangeForDiag.Start.Character < rangeForDiag.End.Character {
					rangeForDiag.Start.Character++
				}
			} else {
				rangeForDiag.Start.Character++
			}
			out = append(out, Diagnostic{
				Severity: 1,
				Message:  "missing required map key '" + info.Key + "' for argument '" + attrName + "' in component '" + componentName + "'",
				Range:    rangeForDiag,
			})
		}
	}

	if len(out) == 0 {
		return nil
	}
	return out
}

func duplicateMapKeyDiagnostics(componentName, attrName, typeName, rhs string, rhsRange Range) []Diagnostic {
	mapRanges := mapLiteralRangesForType(typeName, rhs, rhsRange)
	if len(mapRanges) == 0 {
		return nil
	}

	out := make([]Diagnostic, 0, len(mapRanges))
	for _, mapRange := range mapRanges {
		body := strings.TrimSpace(mapRange.text)
		if len(body) < 2 || !strings.HasPrefix(body, "{") || !strings.HasSuffix(body, "}") {
			continue
		}

		content := body[1 : len(body)-1]
		items := splitListElements("[" + content + "]")
		if len(items) == 0 {
			continue
		}

		seen := map[string]Range{}
		for _, item := range items {
			key := mapEntryKey(item.text)
			if key == "" {
				continue
			}

			entryRange := rangeFromRelativeOffsets(mapRange.r.Start, mapRange.text, item.start, item.end)
			if first, ok := seen[key]; ok {
				out = append(out, Diagnostic{
					Severity: 1,
					Message:  "duplicate map key '" + key + "' for argument '" + attrName + "' in component '" + componentName + "' already declared at " + duplicatePosition(first) + ".",
					Range:    entryRange,
				})
				continue
			}
			seen[key] = entryRange
		}
	}

	if len(out) == 0 {
		return nil
	}
	return out
}

type mapLiteralRange struct {
	r    Range
	text string
}

func mapLiteralRangesForType(typeName, rhs string, rhsRange Range) []mapLiteralRange {
	raw := rhs
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}

	leadingTrim := len(raw) - len(strings.TrimLeft(raw, " \t\r\n"))

	normalized := NormalizeTypeName(typeName)
	if isMapTypeName(normalized) {
		if !strings.HasPrefix(trimmed, "{") {
			return nil
		}
		return []mapLiteralRange{{
			r:    rangeFromRelativeOffsets(rhsRange.Start, raw, leadingTrim, leadingTrim+len(trimmed)),
			text: trimmed,
		}}
	}

	innerType, ok := listInnerType(normalized)
	if !ok || !isMapTypeName(innerType) {
		return nil
	}

	items := splitListElements(trimmed)
	if len(items) == 0 {
		return nil
	}

	out := make([]mapLiteralRange, 0, len(items))
	for _, item := range items {
		itemText := strings.TrimSpace(item.text)
		if !strings.HasPrefix(itemText, "{") {
			continue
		}
		startOffset := leadingTrim + item.start
		if item.start >= 0 && item.start < len(raw) {
			if local := strings.Index(raw[item.start:], itemText); local >= 0 {
				startOffset = leadingTrim + item.start + local
			}
		}
		endOffset := startOffset + len(itemText)
		out = append(out, mapLiteralRange{
			r:    rangeFromRelativeOffsets(rhsRange.Start, raw, startOffset, endOffset),
			text: itemText,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func requiredMapKeyInfos(componentName, attrName string) []types.MapArgumentKeyInfo {
	infos := MapArgumentKeyInfos(componentName, attrName)
	if len(infos) == 0 {
		return nil
	}
	out := make([]types.MapArgumentKeyInfo, 0, len(infos))
	for _, info := range infos {
		if !info.Required || strings.TrimSpace(info.Key) == "" {
			continue
		}
		out = append(out, info)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isMapTypeName(typeName string) bool {
	t := NormalizeTypeName(typeName)
	return strings.HasPrefix(t, "map(") || strings.HasPrefix(t, "map[")
}

func listInnerType(typeName string) (string, bool) {
	t := NormalizeTypeName(typeName)
	if strings.HasPrefix(t, "list(") && strings.HasSuffix(t, ")") {
		return strings.TrimSuffix(strings.TrimPrefix(t, "list("), ")"), true
	}
	if strings.HasPrefix(t, "array(") && strings.HasSuffix(t, ")") {
		return strings.TrimSuffix(strings.TrimPrefix(t, "array("), ")"), true
	}
	if strings.HasPrefix(t, "[]") {
		return strings.TrimPrefix(t, "[]"), true
	}
	return "", false
}

func rangeFromRelativeOffsets(base Position, text string, startOffset, endOffset int) Range {
	start := advancePosition(base, text, startOffset)
	end := advancePosition(base, text, endOffset)
	return Range{Start: start, End: end}
}

func advancePosition(base Position, text string, offset int) Position {
	if offset < 0 {
		offset = 0
	}
	if offset > len(text) {
		offset = len(text)
	}
	pos := base
	for i := 0; i < offset; i++ {
		if text[i] == '\n' {
			pos.Line++
			pos.Character = 0
			continue
		}
		pos.Character++
	}
	return pos
}

func exactValueRangeInRange(text string, container Range, value string) (Range, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return Range{}, false
	}

	lines := strings.Split(text, "\n")
	segment := ExtractTextForRange(lines, container)
	if segment == "" {
		return Range{}, false
	}

	idx := strings.Index(segment, value)
	if idx < 0 {
		return Range{}, false
	}

	start := advancePosition(container.Start, segment, idx)
	end := advancePosition(container.Start, segment, idx+len(value))
	return Range{Start: start, End: end}, true
}

func rawTextForRange(text string, r Range) string {
	lines := strings.Split(text, "\n")
	if r.Start.Line < 0 || r.End.Line < 0 || r.Start.Line >= len(lines) || r.End.Line >= len(lines) {
		return ""
	}
	return ExtractTextForRange(lines, r)
}

func mapLiteralKeys(mapLiteral string) map[string]bool {
	body := strings.TrimSpace(mapLiteral)
	if body == "" {
		return nil
	}
	body = strings.TrimPrefix(body, "{")
	body = strings.TrimSuffix(body, "}")

	items := splitListElements("[" + body + "]")
	if len(items) == 0 {
		return nil
	}

	keys := make(map[string]bool, len(items))
	for _, item := range items {
		key := mapEntryKey(item.text)
		if key == "" {
			continue
		}
		keys[key] = true
	}
	if len(keys) == 0 {
		return nil
	}
	return keys
}

func firstMeaningfulMapEntryLine(entry string) string {
	lines := strings.Split(entry, "\n")
	inBlockComment := false

	for _, raw := range lines {
		line := raw

		for {
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}

			if inBlockComment {
				end := strings.Index(line, "*/")
				if end < 0 {
					line = ""
					break
				}
				line = line[end+2:]
				inBlockComment = false
				continue
			}

			if strings.HasPrefix(line, "/*") {
				end := strings.Index(line[2:], "*/")
				if end < 0 {
					inBlockComment = true
					line = ""
					break
				}
				line = line[2+end+2:]
				continue
			}

			line = strings.TrimSpace(StripInlineComment(line))
			if line == "" {
				break
			}
			return line
		}
	}

	return ""
}

func mapEntryKey(entry string) string {
	entry = firstMeaningfulMapEntryLine(entry)
	if entry == "" {
		return ""
	}

	sep := mapEntrySeparator(entry)
	if sep <= 0 {
		return ""
	}
	key := strings.TrimSpace(entry[:sep])
	if len(key) >= 2 {
		if (strings.HasPrefix(key, "\"") && strings.HasSuffix(key, "\"")) ||
			(strings.HasPrefix(key, "`") && strings.HasSuffix(key, "`")) {
			key = key[1 : len(key)-1]
		}
	}
	return strings.TrimSpace(key)
}

func mapEntrySeparator(entry string) int {
	depth := 0
	inDouble := false
	inBacktick := false
	escaped := false

	for i := 0; i < len(entry); i++ {
		ch := entry[i]
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inBacktick {
			if ch == '`' {
				inBacktick = false
			}
			continue
		}

		switch ch {
		case '"':
			inDouble = true
		case '`':
			inBacktick = true
		case '[', '{', '(':
			depth++
		case ']', '}', ')':
			if depth > 0 {
				depth--
			}
		case '=', ':':
			if depth == 0 {
				return i
			}
		}
	}

	return -1
}

func validateAssignedValueType(rhs, expectedType string, blocks []Block, text string, schema SemanticSchema) string {
	if isComputedValue(rhs) {
		return ""
	}
	if isFunctionCall(rhs) {
		return validateFunctionCall(rhs, expectedType, blocks, text, schema)
	}

	resolved := resolveReferenceType(blocks, text, rhs, schema)
	if resolved.isRef {
		if !resolved.exists {
			return ""
		}
		if resolved.typeName == "" || TypesCompatible(expectedType, resolved.typeName) {
			return ""
		}
		return TypeMismatchMessage(expectedType)
	}
	return validateLiteralType(rhs, expectedType, blocks, text, schema)
}

func validateListLiteralType(rhs string, rhsRange Range, typeName string, blocks []Block, text string, schema SemanticSchema) []Diagnostic {
	typeName = NormalizeTypeName(typeName)
	// The generic check handles function calls, from their return type.
	if !strings.HasPrefix(typeName, "list(") || isFunctionCall(rhs) || isComputedValue(rhs) {
		return nil
	}
	if resolved := resolveReferenceType(blocks, text, rhs, schema); resolved.isRef {
		if !resolved.exists {
			return nil
		}
		if resolved.typeName == "" || TypesCompatible(typeName, resolved.typeName) {
			return nil
		}
		return nil
	}
	if !strings.HasPrefix(strings.TrimSpace(rhs), "[") {
		return []Diagnostic{{Severity: 1, Message: "type mismatch: expected list", Range: rhsRange}}
	}

	innerType := strings.TrimSuffix(strings.TrimPrefix(typeName, "list("), ")")
	if innerType == "" || innerType == "any" {
		return nil
	}

	items := splitListElements(rhs)
	if len(items) == 0 {
		return nil
	}

	var out []Diagnostic
	for _, item := range items {
		if item.text == "" {
			continue
		}
		itemRange := Range{
			Start: Position{Line: rhsRange.Start.Line, Character: rhsRange.Start.Character + item.start},
			End:   Position{Line: rhsRange.Start.Line, Character: rhsRange.Start.Character + item.end},
		}
		if resolved := resolveReferenceType(blocks, text, item.text, schema); resolved.isRef {
			if !resolved.exists {
				continue
			}
			if resolved.typeName != "" && !TypesCompatible(innerType, resolved.typeName) {
				out = append(out, Diagnostic{Severity: 1, Message: "type mismatch: list element — " + TypeMismatchMessage(innerType), Range: itemRange})
			}
			continue
		}
		if msg := validateAssignedValueType(item.text, innerType, blocks, text, schema); msg != "" {
			out = append(out, Diagnostic{Severity: 1, Message: "type mismatch: list element — " + msg, Range: itemRange})
		}
	}
	return out
}

type functionCall struct {
	name string
	args []string
}

func validateFunctionCall(rhs, expectedType string, blocks []Block, text string, schema SemanticSchema) string {
	call, ok := parseFunctionCallExpr(rhs)
	if !ok {
		return ""
	}
	if schema == nil {
		return ""
	}
	fn, ok := schema.BuiltinFunctionByName(call.name)
	if !ok {
		return ""
	}

	if msg := validateFunctionArguments(call, fn, blocks, text, schema); msg != "" {
		return msg
	}

	if strings.TrimSpace(expectedType) == "" {
		return ""
	}
	if fn.ReturnType == "" || NormalizeTypeName(fn.ReturnType) == "any" {
		return ""
	}
	if TypesCompatible(expectedType, fn.ReturnType) {
		return ""
	}
	return TypeMismatchMessage(expectedType)
}

func validateFunctionArguments(call functionCall, fn types.BuiltinFunction, blocks []Block, text string, schema SemanticSchema) string {
	params := fn.Params
	if len(params) == 0 {
		return ""
	}

	variadic := params[len(params)-1].Variadic
	required := 0
	for _, p := range params {
		if p.Optional {
			continue
		}
		required++
	}

	if variadic {
		if len(call.args) < required {
			return fmt.Sprintf("function '%s': expected at least %d argument(s)", call.name, required)
		}
	} else {
		maxArgs := len(params)
		if len(call.args) < required || len(call.args) > maxArgs {
			return fmt.Sprintf("function '%s': expected %d argument(s)", call.name, maxArgs)
		}
	}

	for i, arg := range call.args {
		param, ok := functionParamForIndex(params, i)
		if !ok {
			break
		}
		expected := NormalizeTypeName(param.TypeName)
		if param.Variadic && strings.HasPrefix(expected, "list(") && strings.HasSuffix(expected, ")") {
			// `name... list(T)` documents the element type of a variadic parameter.
			expected = NormalizeTypeName(expected[len("list(") : len(expected)-1])
		}
		if expected == "" || expected == "any" {
			continue
		}
		if msg := validateAssignedValueType(arg, expected, blocks, text, schema); msg != "" {
			paramName := param.Name
			if paramName == "" {
				paramName = fmt.Sprintf("arg%d", i+1)
			}
			return "function '" + call.name + "' argument '" + paramName + "': " + msg
		}
	}
	return ""
}

func functionParamForIndex(params []types.BuiltinFunctionParam, index int) (types.BuiltinFunctionParam, bool) {
	if index < len(params) {
		return params[index], true
	}
	if len(params) == 0 {
		return types.BuiltinFunctionParam{}, false
	}
	last := params[len(params)-1]
	if last.Variadic {
		return last, true
	}
	return types.BuiltinFunctionParam{}, false
}

func parseFunctionCallExpr(v string) (functionCall, bool) {
	v = strings.TrimSpace(v)
	if v == "" || !strings.HasSuffix(v, ")") {
		return functionCall{}, false
	}

	open := strings.Index(v, "(")
	if open <= 0 {
		return functionCall{}, false
	}

	name := strings.TrimSpace(v[:open])
	if !functionCallNamePattern.MatchString(name) {
		return functionCall{}, false
	}

	rawArgs := strings.TrimSpace(v[open+1 : len(v)-1])
	if rawArgs == "" {
		return functionCall{name: name, args: nil}, true
	}

	args := splitFunctionArguments(rawArgs)
	return functionCall{name: name, args: args}, true
}

func splitFunctionArguments(raw string) []string {
	parts := make([]string, 0, 8)
	start := 0
	depth := 0
	inDouble := false
	inBacktick := false
	escaped := false

	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inBacktick {
			if ch == '`' {
				inBacktick = false
			}
			continue
		}

		switch ch {
		case '"':
			inDouble = true
		case '`':
			inBacktick = true
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(raw[start:i]))
				start = i + 1
			}
		}
	}

	if start <= len(raw) {
		parts = append(parts, strings.TrimSpace(raw[start:]))
	}

	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

type listElement struct {
	start int
	end   int
	text  string
}

func splitListElements(rhs string) []listElement {
	rhs = strings.TrimSpace(rhs)
	if !strings.HasPrefix(rhs, "[") {
		return nil
	}

	startIdx := strings.Index(rhs, "[") + 1
	endIdx := strings.LastIndex(rhs, "]")
	if endIdx < 0 || endIdx <= startIdx {
		return nil
	}

	content := rhs[startIdx:endIdx]
	var items []listElement
	depth := 0
	inDouble := false
	inBacktick := false
	escaped := false
	itemStart := 0

	flush := func(from, to int) {
		if to < from {
			return
		}
		piece := strings.TrimSpace(content[from:to])
		if piece == "" {
			return
		}
		leading := 0
		for from+leading < to && (content[from+leading] == ' ' || content[from+leading] == '\t') {
			leading++
		}
		trailing := 0
		for to-trailing > from+leading && (content[to-trailing-1] == ' ' || content[to-trailing-1] == '\t') {
			trailing++
		}
		items = append(items, listElement{
			start: startIdx + from + leading,
			end:   startIdx + to - trailing,
			text:  piece,
		})
	}

	for i := 0; i < len(content); i++ {
		ch := content[i]
		if inDouble {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inBacktick {
			if ch == '`' {
				inBacktick = false
			}
			continue
		}
		switch ch {
		case '"':
			inDouble = true
		case '`':
			inBacktick = true
		case '[', '{', '(':
			depth++
		case ']', '}', ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				flush(itemStart, i)
				itemStart = i + 1
			}
		}
	}
	flush(itemStart, len(content))
	return items
}

var durationLiteralPattern = regexp.MustCompile(`^"(?:\d+(?:\.\d+)?(?:ns|us|µs|ms|s|m|h))+"$`)
var functionCallNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)

func isDurationLiteral(v string) bool {
	v = strings.TrimSpace(v)
	return durationLiteralPattern.MatchString(v)
}

func isFunctionCall(v string) bool {
	_, ok := parseFunctionCallExpr(v)
	return ok
}

func validateEnumValue(rhs string, enumValues []string, typeName string) string {
	if len(enumValues) == 0 {
		return ""
	}
	allowed := map[string]bool{}
	for _, v := range enumValues {
		allowed[normalizeEnumValue(v)] = true
	}
	typeName = strings.Trim(strings.ToLower(strings.TrimSpace(typeName)), "`")
	if strings.HasPrefix(typeName, "list(") && strings.HasPrefix(strings.TrimSpace(rhs), "[") {
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(rhs), "["), "]"))
		if inner == "" {
			return ""
		}
		for _, p := range strings.Split(inner, ",") {
			v := normalizeEnumValue(strings.TrimSpace(p))
			if v == "" {
				continue
			}
			if !allowed[v] {
				return "invalid allowed value: " + v
			}
		}
		return ""
	}
	v := normalizeEnumValue(rhs)
	if v == "" {
		return ""
	}
	if !allowed[v] {
		return "invalid allowed value: " + v
	}
	return ""
}

func normalizeEnumValue(v string) string {
	v = strings.TrimSpace(v)
	v = strings.Trim(v, "\"")
	v = strings.Trim(v, "`")
	return strings.TrimSpace(v)
}

func isStringLiteral(v string) bool {
	v = strings.TrimSpace(v)
	return (strings.HasPrefix(v, "\"") && strings.HasSuffix(v, "\"")) || (strings.HasPrefix(v, "`") && strings.HasSuffix(v, "`"))
}

func isStringExpression(v string) bool {
	v = strings.TrimSpace(v)
	if v == "" {
		return false
	}
	if isStringLiteral(v) || isFunctionCall(v) || IsResolvableReference(v) {
		return true
	}
	parts := splitTopLevelPlusOperands(v)
	if len(parts) <= 1 {
		return false
	}
	for _, part := range parts {
		if !isStringExpression(part) {
			return false
		}
	}
	return true
}

func splitTopLevelPlusOperands(v string) []string {
	var out []string
	current := strings.Builder{}
	depth := 0
	inDouble := false
	inBacktick := false
	escaped := false

	for _, ch := range v {
		if escaped {
			current.WriteRune(ch)
			escaped = false
			continue
		}
		if inDouble {
			current.WriteRune(ch)
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inBacktick {
			current.WriteRune(ch)
			if ch == '`' {
				inBacktick = false
			}
			continue
		}
		switch ch {
		case '"':
			inDouble = true
			current.WriteRune(ch)
		case '`':
			inBacktick = true
			current.WriteRune(ch)
		case '(':
			depth++
			current.WriteRune(ch)
		case ')':
			if depth > 0 {
				depth--
			}
			current.WriteRune(ch)
		case '+':
			if depth == 0 {
				if trimmed := strings.TrimSpace(current.String()); trimmed != "" {
					out = append(out, trimmed)
				}
				current.Reset()
				continue
			}
			current.WriteRune(ch)
		default:
			current.WriteRune(ch)
		}
	}
	if trimmed := strings.TrimSpace(current.String()); trimmed != "" {
		out = append(out, trimmed)
	}
	return out
}

func isBoolLiteral(v string) bool {
	v = strings.TrimSpace(v)
	return v == "true" || v == "false"
}
