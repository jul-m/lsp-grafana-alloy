// Package lsp provides the Language Server Protocol handler for Grafana Alloy.
// This file contains helpers for building reference completion items:
// discovering exported reference targets, resolving their types, and filtering
// by compatibility and cycle prevention.
package lsp

import (
	"sort"
	"strconv"
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	types "github.com/jul-m/lsp-grafana-alloy/src/internal/types"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// referenceTarget describes a single exported attribute reachable from the
// current document (e.g. "prometheus.scrape.metrics.receiver").
type referenceTarget struct {
	ref           string
	componentType string
	attributeName string
	attributeType string
	position      string
	doc           string
	docURL        string
	block         parser.Block
}

// fallbackEnclosingTopLevelReferenceNode walks the raw document text to find
// the top-level block that contains the cursor position.  It is used when the
// Alloy parser cannot provide a parsed AST (e.g. while the user is still
// typing an incomplete block header).
func fallbackEnclosingTopLevelReferenceNode(text string, cursorLine, cursorChar int) (parser.BlockReferenceNode, bool) {
	if strings.TrimSpace(text) == "" {
		return parser.BlockReferenceNode{}, false
	}

	lines := strings.Split(text, "\n")
	if cursorLine < 0 || cursorLine >= len(lines) {
		return parser.BlockReferenceNode{}, false
	}

	depth := 0
	owner := parser.BlockReferenceNode{}
	ownerDepth := -1
	previousRawLine := ""

	for lineIndex, line := range lines {
		if lineIndex > cursorLine {
			break
		}

		if lineIndex == cursorLine {
			if cursorChar < 0 {
				cursorChar = 0
			}
			if cursorChar > len(line) {
				cursorChar = len(line)
			}
			line = line[:cursorChar]
		}

		raw := parser.StripInlineComment(line)
		header, hasHeader := parseFallbackBlockHeaderWithOptions(raw, fallbackBlockHeaderOptions{})
		if hasHeader && shouldInsertVirtualTopLevelClosingBrace(depth, previousRawLine, line, header) {
			if depth > 0 {
				depth--
			}
			if ownerDepth >= 0 && depth <= ownerDepth {
				owner = parser.BlockReferenceNode{}
				ownerDepth = -1
			}
		}

		forEachBrace(raw, func(charIndex int, brace byte) bool {
			switch brace {
			case '{':
				if depth == 0 {
					if node, ok := referenceNodeFromHeader(raw[:charIndex+1]); ok {
						owner = node
						ownerDepth = depth
					} else {
						owner = parser.BlockReferenceNode{}
						ownerDepth = -1
					}
				}
				depth++
			case '}':
				if depth > 0 {
					depth--
				}
				if ownerDepth >= 0 && depth <= ownerDepth {
					owner = parser.BlockReferenceNode{}
					ownerDepth = -1
				}
			}
			return true
		})

		previousRawLine = raw
	}

	if owner.IsZero() {
		return parser.BlockReferenceNode{}, false
	}

	return owner, true
}

// referenceNodeFromHeader parses a raw block header line and returns a
// BlockReferenceNode if the header has both a component type and a label.
func referenceNodeFromHeader(line string) (parser.BlockReferenceNode, bool) {
	header, ok := parseFallbackBlockHeaderWithOptions(line, fallbackBlockHeaderOptions{requireLabel: true})
	if !ok {
		return parser.BlockReferenceNode{}, false
	}

	componentType := strings.TrimSpace(header.componentType)
	label := strings.TrimSpace(header.label)
	if componentType == "" || label == "" {
		return parser.BlockReferenceNode{}, false
	}

	return parser.BlockReferenceNode{ComponentName: componentType, Label: label}, true
}

// mergeReferenceEdgeMaps merges extra edges into base (modifying base in place)
// and returns the merged map.
func mergeReferenceEdgeMaps(base, extra map[parser.BlockReferenceNode]map[parser.BlockReferenceNode]bool) map[parser.BlockReferenceNode]map[parser.BlockReferenceNode]bool {
	if base == nil {
		base = map[parser.BlockReferenceNode]map[parser.BlockReferenceNode]bool{}
	}

	for from, targets := range extra {
		if _, ok := base[from]; !ok {
			base[from] = map[parser.BlockReferenceNode]bool{}
		}
		for to := range targets {
			base[from][to] = true
		}
	}

	return base
}

// fallbackReferenceEdgeMap builds a reference edge map from raw document text
// without requiring a parsed AST.  It is used as a supplement when the parser
// has not yet produced a complete file.
func fallbackReferenceEdgeMap(text string) map[parser.BlockReferenceNode]map[parser.BlockReferenceNode]bool {
	edges := map[parser.BlockReferenceNode]map[parser.BlockReferenceNode]bool{}
	if strings.TrimSpace(text) == "" {
		return edges
	}

	lines := strings.Split(text, "\n")
	lineOffsets := make([]int, len(lines))
	currentOffset := 0
	for i := range lines {
		lineOffsets[i] = currentOffset
		currentOffset += len(lines[i])
		if i+1 < len(lines) {
			currentOffset++ // '\n'
		}
	}

	type blockStart struct {
		line int
		node parser.BlockReferenceNode
	}

	starts := make([]blockStart, 0, 16)
	depth := 0
	previousRawLine := ""
	for lineIndex, line := range lines {
		raw := parser.StripInlineComment(line)
		header, hasHeader := parseFallbackBlockHeaderWithOptions(raw, fallbackBlockHeaderOptions{})
		if hasHeader && shouldInsertVirtualTopLevelClosingBrace(depth, previousRawLine, line, header) {
			if depth > 0 {
				depth--
			}
		}

		if depth == 0 {
			if node, ok := referenceNodeFromHeader(raw); ok {
				starts = append(starts, blockStart{line: lineIndex, node: node})
			}
		}

		forEachBrace(raw, func(_ int, brace byte) bool {
			switch brace {
			case '{':
				depth++
			case '}':
				if depth > 0 {
					depth--
				}
			}
			return true
		})

		previousRawLine = raw
	}

	if len(starts) == 0 {
		return edges
	}

	known := map[parser.BlockReferenceNode]bool{}
	for _, start := range starts {
		known[start.node] = true
	}

	for index, start := range starts {
		endLine := len(lines) - 1
		if index+1 < len(starts) {
			endLine = starts[index+1].line - 1
			if endLine < start.line {
				endLine = start.line
			}
		}
		if start.line < 0 || start.line >= len(lines) || endLine < 0 || endLine >= len(lines) {
			continue
		}

		segmentStart := lineOffsets[start.line]
		segmentEnd := lineOffsets[endLine] + len(lines[endLine])
		if segmentStart < 0 || segmentEnd < segmentStart || segmentEnd > len(text) {
			continue
		}

		segment := text[segmentStart:segmentEnd]
		for _, ref := range parser.ExtractRefs(segment) {
			target, ok := parser.BlockReferenceNodeFromReference(ref)
			if !ok {
				continue
			}
			if !known[target] {
				continue
			}
			if _, ok := edges[start.node]; !ok {
				edges[start.node] = map[parser.BlockReferenceNode]bool{}
			}
			edges[start.node][target] = true
		}
	}

	return edges
}

// fallbackReferenceBlocksFromText derives a list of parser.Block stubs from
// raw document text by scanning labeled top-level block headers.
func fallbackReferenceBlocksFromText(text string) []parser.Block {
	blocks := make([]parser.Block, 0, lastLineIndex(text)/4+1)
	forEachFallbackTopLevelBlockHeader(text, fallbackBlockHeaderOptions{requireLabel: true}, func(lineIndex int, raw string, header fallbackBlockHeader) bool {
		componentType := header.componentType
		label := header.label
		nameStart := header.componentStartByte
		nameEnd := header.componentEndByte
		if nameEnd > len(raw) {
			nameEnd = len(raw)
		}

		blocks = append(blocks, parser.Block{
			Name:  componentType,
			Label: label,
			NameRange: parser.Range{
				Start: parser.Position{Line: lineIndex, Character: nameStart},
				End:   parser.Position{Line: lineIndex, Character: nameEnd},
			},
			HeaderRange: parser.Range{
				Start: parser.Position{Line: lineIndex, Character: nameStart},
				End:   parser.Position{Line: lineIndex, Character: header.rawEndByte},
			},
			Range: parser.Range{
				Start: parser.Position{Line: lineIndex, Character: 0},
				End:   parser.Position{Line: lineIndex, Character: header.rawEndByte},
			},
		})
		return true
	})

	return blocks
}

// referenceTargets collects all exported reference targets visible in doc,
// merging parser-derived blocks with fallback text-derived blocks.
func referenceTargets(doc *document) []referenceTarget {
	if doc == nil {
		return nil
	}

	seen := map[string]bool{}
	targets := []referenceTarget{}
	blocks := make([]parser.Block, 0, 32)
	if doc.file != nil {
		blocks = append(blocks, parser.FlatBlocks(doc.file.Blocks)...)
	}
	if doc.analysis != nil && doc.analysis.Recovered != nil && doc.analysis.Recovered != doc.file {
		blocks = append(blocks, parser.FlatBlocks(doc.analysis.Recovered.Blocks)...)
	}
	blocks = append(blocks, fallbackReferenceBlocksFromText(doc.text)...)

	for _, block := range blocks {
		label := strings.TrimSpace(block.Label)
		if label == "" {
			continue
		}

		attrs := map[string]types.AttrInfo{}
		for name := range parser.ExportedAttrsForComponent(block.Name) {
			if info, ok := referenceAttrInfo(doc, block, name); ok {
				attrs[name] = info
			}
		}
		for _, name := range moduleExportNames(doc, block) {
			if info, ok := referenceAttrInfo(doc, block, name); ok {
				attrs[name] = info
			}
		}
		for _, fallbackName := range []string{"receiver", "exports"} {
			if _, exists := attrs[fallbackName]; exists {
				continue
			}
			if info, ok := referenceAttrInfo(doc, block, fallbackName); ok {
				attrs[fallbackName] = info
			}
		}

		attrNames := make([]string, 0, len(attrs))
		for name := range attrs {
			attrNames = append(attrNames, name)
		}
		sort.Strings(attrNames)

		for _, attrName := range attrNames {
			info := attrs[attrName]
			ref := block.Name + "." + label + "." + attrName
			if seen[ref] {
				continue
			}
			seen[ref] = true

			docURL := info.DocURL
			if docURL == "" {
				if meta, ok := parser.ComponentMetaByName(block.Name); ok {
					docURL = meta.DocURL
				}
			}

			targets = append(targets, referenceTarget{
				ref:           ref,
				componentType: block.Name,
				attributeName: attrName,
				attributeType: referenceAttributeType(attrName, info.TypeName),
				position:      referencePosition(block),
				doc:           info.Doc,
				docURL:        docURL,
				block:         block,
			})
		}
	}

	sort.Slice(targets, func(i, j int) bool {
		return targets[i].ref < targets[j].ref
	})
	return targets
}

// resolveReferenceTarget returns the referenceTarget whose ref string matches
// the given ref, or false if not found.
func resolveReferenceTarget(doc *document, ref string) (referenceTarget, bool) {
	for _, target := range referenceTargets(doc) {
		if target.ref == ref {
			return target, true
		}
	}
	return referenceTarget{}, false
}

// referenceAttrInfo looks up exported attribute info for a given component type
// and attribute name.
func referenceAttrInfo(doc *document, block parser.Block, attrName string) (types.AttrInfo, bool) {
	if doc != nil && doc.file != nil {
		if info, ok := parser.ReferenceAttrInfoForInstance(doc.file.Blocks, doc.text, block.Name, block.Label, attrName); ok {
			return info, true
		}
	}
	if info, ok := doc.schemaAt(block.NameRange.Start.Line, block.NameRange.Start.Character).ReferenceAttrInfo(block.Name, attrName); ok {
		return info, true
	}
	return parser.ReferenceAttrInfoForComponent(block.Name, attrName)
}

// referenceAttributeType returns a human-readable type string for a reference
// attribute, falling back to well-known names for "receiver" and "exports".
func referenceAttributeType(attrName, typeName string) string {
	if cleaned := strings.TrimSpace(strings.Trim(typeName, "`")); cleaned != "" {
		return cleaned
	}
	switch attrName {
	case "receiver":
		return "receiver"
	case "exports":
		return "exports"
	default:
		return "unknown"
	}
}

// referencePosition returns a human-readable source position string for the
// given block (e.g. "line 5").
func referencePosition(block parser.Block) string {
	return "line " + strconv.Itoa(block.NameRange.Start.Line+1)
}

// referenceCompletionDetail returns the Detail string shown in the completion
// pop-up for a reference target.
func referenceCompletionDetail(target referenceTarget) string {
	return "Reference | " + target.attributeType + " | " + target.componentType + ", " + target.position
}

// referenceCompletionDocumentation builds the hover-style markdown
// documentation shown alongside a reference completion item.
func referenceCompletionDocumentation(target referenceTarget) any {
	var b strings.Builder

	b.WriteString("**Reference**\n")
	b.WriteString("- Parent component: `")
	b.WriteString(target.componentType)
	b.WriteString("`\n")
	b.WriteString("- Attribute type: `")
	b.WriteString(target.attributeType)
	b.WriteString("`\n")
	b.WriteString("- Declared at: `line ")
	b.WriteString(strconv.Itoa(target.block.NameRange.Start.Line + 1))
	b.WriteString(", column ")
	b.WriteString(strconv.Itoa(target.block.NameRange.Start.Character + 1))
	b.WriteString("`\n")
	b.WriteString("- Object: `")
	b.WriteString(referenceTargetDisplayName(target.block))
	b.WriteString("`\n")

	docText := cleanHoverDoc(target.doc)
	if docText == "" {
		docText = "Reference to an exported Alloy field."
	}
	b.WriteString("\n")
	b.WriteString(docText)

	if target.docURL != "" {
		b.WriteString("\n\n[Grafana Alloy Documentation](")
		b.WriteString(target.docURL)
		b.WriteString(")")
	}

	kind := protocol.MarkupKindMarkdown
	return protocol.MarkupContent{Kind: kind, Value: b.String()}
}

// referenceTypeCompatible reports whether actualType is compatible with
// expectedType for use as a reference completion value.  When allowListElement
// is true, an actualType that matches the element type of a list expectedType
// is also accepted.
func referenceTypeCompatible(expectedType string, allowListElement bool, actualType string) bool {
	expectedType = strings.TrimSpace(expectedType)
	actualType = strings.TrimSpace(actualType)
	if expectedType == "" {
		return true
	}
	if actualType == "" {
		return false
	}
	if parser.CanonicalTypeName(expectedType) == "string" && parser.CanonicalTypeName(actualType) == "string|secret" {
		// Completion is intentionally permissive here: schema-level exports may
		// be string|secret before instance-level refinement is available.
		return true
	}
	if parser.TypesCompatible(expectedType, actualType) {
		return true
	}
	if allowListElement {
		shape := parseTypeShape(expectedType)
		if shape.kind == "list" && shape.innerType != "" {
			return parser.TypesCompatible(shape.innerType, actualType)
		}
	}
	return false
}

// refCompletions returns completion items for all reference targets in doc that
// match the given word prefix, expected type, and cycle-prevention constraints.
func refCompletions(doc *document, word, expectedType string, allowListElement bool, owner parser.BlockReferenceNode, hasOwner bool, edgeMap map[parser.BlockReferenceNode]map[parser.BlockReferenceNode]bool) []protocol.CompletionItem {
	items := []protocol.CompletionItem{}
	if doc == nil {
		return items
	}
	for _, target := range referenceTargets(doc) {
		if word != "" && !strings.HasPrefix(target.ref, word) {
			continue
		}
		if !referenceTypeCompatible(expectedType, allowListElement, target.attributeType) {
			continue
		}
		if hasOwner {
			targetNode, ok := parser.BlockReferenceNodeFromReference(target.ref)
			if ok {
				if targetNode == owner {
					continue
				}
				reverse := edgeMap[targetNode]
				if reverse != nil && reverse[owner] {
					continue
				}
			}
		}
		label := target.ref
		kind := completionKindForReference()
		detail := referenceCompletionDetail(target)
		sortText := "02_" + target.ref
		item := protocol.CompletionItem{
			Label:    label,
			Kind:     &kind,
			Detail:   &detail,
			SortText: &sortText,
		}
		item.Documentation = referenceCompletionDocumentation(target)
		items = append(items, item)
	}
	return items
}
