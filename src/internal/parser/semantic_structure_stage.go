package parser

import (
	"strconv"
	"strings"
)

func structureDiagnostics(file *File, schema SemanticSchema) []Diagnostic {
	if file == nil || schema == nil {
		return nil
	}
	out := make([]Diagnostic, 0, 64)
	out = append(out, topLevelDuplicateDiagnostics(file.Blocks, schema)...)
	walkBlocks(file.Blocks, nil, func(block Block, path []string) {
		if block.Name == "declare" {
			out = append(out, topLevelDuplicateDiagnostics(block.Children, SchemaAt(schema, block.NameRange.Start))...)
		}
	})

	walkBlocks(file.Blocks, nil, func(block Block, path []string) {
		schema := SchemaAt(schema, block.NameRange.Start)
		componentName, scopeKey := scopeForPath(path)

		if len(path) == 1 {
			meta, hasMeta := schema.TopLevelBlockMeta(block.Name)
			if hasMeta {
				if meta.Singleton && block.Label != "" {
					out = append(out, Diagnostic{Severity: 1, Message: "block '" + block.Name + "' does not accept a label", Range: block.NameRange})
				} else if !meta.Singleton && block.Label == "" {
					msg := "block '" + block.Name + "' must have a label"
					if hint := strings.TrimSpace(meta.LabelHint); hint != "" {
						msg += " (" + block.Name + " \"" + hint + "\")"
					}
					out = append(out, Diagnostic{Severity: 1, Message: msg, Range: block.NameRange})
				}
			} else if ns, member, ok := ModuleContextOf(schema).UnknownInNamespace(block.Name); ok {
				out = append(out, Diagnostic{Severity: 1, Message: "unknown component '" + member + "' in module '" + ns + "'", Range: block.NameRange})
			} else {
				out = append(out, Diagnostic{Severity: 1, Message: "invalid block type: " + block.Name, Range: block.NameRange})
			}
		} else {
			parentScope := ""
			if len(path) > 2 {
				parentScope = pathKey(path[1 : len(path)-1])
			}
			if !schema.IsAllowedNestedBlock(path[0], parentScope, block.Name) {
				out = append(out, Diagnostic{
					Severity: 1,
					Message:  "invalid nested block '" + block.Name + "' for scope '" + scopeDisplay(path[0], parentScope) + "'",
					Range:    block.NameRange,
				})
			}
		}

		attrs := schema.ResolvedAttrsForScope(componentName, scopeKey)
		if attrs == nil {
			return
		}

		presentAttrs := make(map[string]bool, len(block.Attributes))
		for _, attr := range block.Attributes {
			presentAttrs[attr.Name] = true
			if _, ok := attrs[attr.Name]; !ok {
				out = append(out, Diagnostic{
					Severity: 1,
					Message:  "invalid attribute name '" + attr.Name + "' for scope '" + scopeDisplay(componentName, scopeKey) + "'",
					Range:    attr.NameRange,
				})
			}
		}

		presentBlocks := make(map[string]bool, len(block.Children))
		for _, child := range block.Children {
			presentBlocks[child.Name] = true
		}

		for name, info := range attrs {
			if !info.Required {
				continue
			}
			if info.IsBlock {
				if !presentBlocks[name] {
					out = append(out, Diagnostic{
						Severity: 1,
						Message:  "missing required block '" + name + "' for scope '" + scopeDisplay(componentName, scopeKey) + "'",
						Range:    block.NameRange,
					})
				}
				continue
			}
			if !presentAttrs[name] {
				out = append(out, Diagnostic{
					Severity: 1,
					Message:  "missing required attribute '" + name + "' for scope '" + scopeDisplay(componentName, scopeKey) + "'",
					Range:    block.NameRange,
				})
			}
		}

		out = append(out, nestedDuplicateDiagnostics(path[0], scopeKey, block)...)
	})

	return out
}

func topLevelDuplicateDiagnostics(blocks []Block, schema SemanticSchema) []Diagnostic {
	type seenInfo struct {
		nameRange Range
	}
	seen := map[string]seenInfo{}
	out := make([]Diagnostic, 0, 8)
	for _, block := range blocks {
		meta, ok := schema.TopLevelBlockMeta(block.Name)
		if !ok {
			continue
		}
		key := block.Name + "|" + block.Label
		if meta.Kind == TopLevelBlockConfigBlock && meta.Singleton && block.Label == "" {
			key = block.Name + "|<singleton>"
		}
		if first, exists := seen[key]; exists {
			kind := "component"
			if meta.Kind == TopLevelBlockConfigBlock {
				kind = "configuration block"
			}
			msg := "duplicate " + kind + ": " + block.Name + " already declared at " + duplicatePosition(first.nameRange)
			out = append(out, Diagnostic{Severity: 1, Message: msg, Range: block.NameRange})
			continue
		}
		seen[key] = seenInfo{nameRange: block.NameRange}
	}
	return out
}

func nestedDuplicateDiagnostics(componentName, scopeKey string, block Block) []Diagnostic {
	out := make([]Diagnostic, 0, 8)
	seenAttrs := map[string]Range{}
	for _, attr := range block.Attributes {
		if first, ok := seenAttrs[attr.Name]; ok {
			out = append(out, Diagnostic{
				Severity: 1,
				Message:  "duplicate attribute '" + attr.Name + "' under scope '" + scopeDisplay(componentName, scopeKey) + "' already declared at " + duplicatePosition(first),
				Range:    attr.NameRange,
			})
			continue
		}
		seenAttrs[attr.Name] = attr.NameRange
	}

	seenBlocks := map[string]Range{}
	for _, child := range block.Children {
		if IsRepeatableNestedBlock(componentName, scopeKey, child.Name) {
			continue
		}
		key := child.Name + "|" + child.Label
		if child.Label == "" {
			key = child.Name
		}
		if first, ok := seenBlocks[key]; ok {
			display := child.Name
			if child.Label != "" {
				display += " \"" + child.Label + "\""
			}
			out = append(out, Diagnostic{
				Severity: 1,
				Message:  "duplicate nested block '" + display + "' under scope '" + scopeDisplay(componentName, scopeKey) + "' already declared at " + duplicatePosition(first),
				Range:    child.NameRange,
			})
			continue
		}
		seenBlocks[key] = child.NameRange
	}
	return out
}

func duplicatePosition(r Range) string {
	return "line " + strconv.Itoa(r.Start.Line+1) + ", column " + strconv.Itoa(r.Start.Character+1)
}
