package parser

import "strings"

// BlockReferenceNode identifies a top-level labeled block that can participate
// in dotted references (component.label.export).
type BlockReferenceNode struct {
	ComponentName string
	Label         string
}

// IsZero reports whether the node is missing either component name or label.
func (n BlockReferenceNode) IsZero() bool {
	return strings.TrimSpace(n.ComponentName) == "" || strings.TrimSpace(n.Label) == ""
}

// String returns the canonical dotted node form: component.label.
func (n BlockReferenceNode) String() string {
	if n.IsZero() {
		return ""
	}
	return n.ComponentName + "." + n.Label
}

// BlockReferenceNodeFromReference extracts the referenced top-level node from
// a dotted reference expression.
func BlockReferenceNodeFromReference(ref string) (BlockReferenceNode, bool) {
	ref = strings.TrimSpace(ref)
	if !IsResolvableReference(ref) {
		return BlockReferenceNode{}, false
	}
	parts := strings.Split(ref, ".")
	if len(parts) < 3 {
		return BlockReferenceNode{}, false
	}

	componentName := strings.Join(parts[:len(parts)-2], ".")
	label := strings.TrimSpace(parts[len(parts)-2])
	if strings.TrimSpace(componentName) == "" || label == "" {
		return BlockReferenceNode{}, false
	}

	return BlockReferenceNode{ComponentName: componentName, Label: label}, true
}

// EnclosingTopLevelReferenceNode finds the top-level labeled block containing
// the given position.
func EnclosingTopLevelReferenceNode(file *File, line, char int) (BlockReferenceNode, bool) {
	if file == nil {
		return BlockReferenceNode{}, false
	}
	for _, block := range file.Blocks {
		if !RangeContainsPosition(block.Range, line, char) {
			continue
		}
		node := blockReferenceNodeFromBlock(block)
		if node.IsZero() {
			return BlockReferenceNode{}, false
		}
		return node, true
	}
	return BlockReferenceNode{}, false
}

// BuildReferenceEdgeMap returns a directed graph of valid dotted references
// between top-level labeled blocks found in the file.
func BuildReferenceEdgeMap(file *File, text string, schema SemanticSchema) map[BlockReferenceNode]map[BlockReferenceNode]bool {
	edges := map[BlockReferenceNode]map[BlockReferenceNode]bool{}
	if file == nil {
		return edges
	}

	for _, topLevel := range file.Blocks {
		owner := blockReferenceNodeFromBlock(topLevel)
		if owner.IsZero() {
			continue
		}
		collectReferenceEdgesFromBlock(topLevel, owner, file.Blocks, text, schema, edges)
	}

	return edges
}

func collectReferenceEdgesFromBlock(block Block, owner BlockReferenceNode, roots []Block, text string, schema SemanticSchema, edges map[BlockReferenceNode]map[BlockReferenceNode]bool) {
	scoped := SchemaAt(schema, block.NameRange.Start)
	for _, attr := range block.Attributes {
		rhs, _, ok := AttributeValueAndRange(text, attr)
		if !ok {
			continue
		}
		for _, ref := range ExtractRefs(rhs) {
			target, ok := BlockReferenceNodeFromReference(ref)
			if !ok {
				continue
			}
			if !RefExists(roots, ref, scoped) {
				continue
			}
			addReferenceEdge(edges, owner, target)
		}
	}

	for _, child := range block.Children {
		collectReferenceEdgesFromBlock(child, owner, roots, text, schema, edges)
	}
}

func addReferenceEdge(edges map[BlockReferenceNode]map[BlockReferenceNode]bool, from, to BlockReferenceNode) {
	if from.IsZero() || to.IsZero() {
		return
	}
	if _, ok := edges[from]; !ok {
		edges[from] = map[BlockReferenceNode]bool{}
	}
	edges[from][to] = true
}

func blockReferenceNodeFromBlock(block Block) BlockReferenceNode {
	label := strings.TrimSpace(block.Label)
	if strings.TrimSpace(block.Name) == "" || label == "" {
		return BlockReferenceNode{}
	}
	return BlockReferenceNode{ComponentName: block.Name, Label: label}
}

// RangeContainsPosition reports whether a parser range contains the given line/character position.
func RangeContainsPosition(r Range, line, character int) bool {
	if line < r.Start.Line || line > r.End.Line {
		return false
	}
	if line == r.Start.Line && character < r.Start.Character {
		return false
	}
	if line == r.End.Line && character >= r.End.Character {
		return false
	}
	return true
}
