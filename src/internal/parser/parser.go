// Package parser wraps the official Grafana Alloy syntax parser.
package parser

import (
	"strings"

	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/diag"
	"github.com/grafana/alloy/syntax/parser"
	"github.com/grafana/alloy/syntax/token"
)

// Position is a 0-based LSP-style position.
type Position struct {
	Line      int
	Character int
}

// Range is a pair of 0-based LSP positions.
type Range struct {
	Start Position
	End   Position
}

// Diagnostic from the parser.
type Diagnostic struct {
	Severity int // 1=Error 2=Warning
	Message  string
	Range    Range
}

// Block represents an Alloy block (top-level or nested).
type Block struct {
	// Name is the dot-joined component name, e.g. "prometheus.scrape".
	Name string
	// Label is the optional string label, e.g. "default".
	Label string
	// NameRange is the LSP range covering the block name.
	NameRange Range
	// HeaderRange covers from start of block name to the opening brace.
	HeaderRange Range
	// Range covers the whole block body including braces.
	Range Range
	// Attributes are key-value assignments directly inside this block.
	Attributes []Attribute
	// Children are nested blocks inside this block.
	Children []Block
}

// Attribute represents a single key-value assignment.
type Attribute struct {
	Name       string
	NameRange  Range
	ValueRange Range
	Range      Range
}

// File is the result of parsing an Alloy source file.
type File struct {
	Blocks      []Block
	Diagnostics []Diagnostic
}

func tokenPos(p token.Position) Position {
	line := p.Line - 1
	col := p.Column - 1
	if line < 0 {
		line = 0
	}
	if col < 0 {
		col = 0
	}
	return Position{Line: line, Character: col}
}

func diagsFromAlloy(ds diag.Diagnostics) []Diagnostic {
	out := make([]Diagnostic, 0, len(ds))
	for _, d := range ds {
		sev := 1
		if d.Severity == diag.SeverityLevelWarn {
			sev = 2
		}
		start := tokenPos(d.StartPos)
		end := tokenPos(d.EndPos)
		if !d.EndPos.Valid() || (end.Line == start.Line && end.Character <= start.Character) {
			end = Position{Line: start.Line, Character: start.Character + 1}
		}
		out = append(out, Diagnostic{
			Severity: sev,
			Message:  d.Message,
			Range:    Range{Start: start, End: end},
		})
	}
	return out
}

func extractBody(body ast.Body) ([]Block, []Attribute) {
	var blocks []Block
	var attrs []Attribute
	for _, stmt := range body {
		switch typed := stmt.(type) {
		case *ast.BlockStmt:
			name := strings.Join(typed.Name, ".")
			nameStart := tokenPos(typed.NamePos.Position())
			nameEnd := Position{Line: nameStart.Line, Character: nameStart.Character + len(name)}
			// Header end = end of label (if any) or end of name
			headerEnd := nameEnd
			if typed.Label != "" {
				// label appears after name + space + quote
				headerEnd = Position{Line: nameStart.Line, Character: nameEnd.Character + 1 + 1 + len(typed.Label) + 1}
			}

			children, blockAttrs := extractBody(typed.Body)
			blocks = append(blocks, Block{
				Name:        name,
				Label:       typed.Label,
				NameRange:   Range{Start: nameStart, End: nameEnd},
				HeaderRange: Range{Start: nameStart, End: headerEnd},
				Range:       Range{Start: tokenPos(ast.StartPos(typed).Position()), End: tokenPos(ast.EndPos(typed).Position())},
				Attributes:  blockAttrs,
				Children:    children,
			})

		case *ast.AttributeStmt:
			nameStart := tokenPos(ast.StartPos(typed.Name).Position())
			nameEnd := Position{Line: nameStart.Line, Character: nameStart.Character + len(typed.Name.Name)}
			attrs = append(attrs, Attribute{
				Name:      typed.Name.Name,
				NameRange: Range{Start: nameStart, End: nameEnd},
				ValueRange: Range{
					Start: tokenPos(ast.StartPos(typed.Value).Position()),
					End:   tokenPos(ast.EndPos(typed.Value).Position()),
				},
				Range: Range{Start: tokenPos(ast.StartPos(typed).Position()), End: tokenPos(ast.EndPos(typed).Position())},
			})
		}
	}
	return blocks, attrs
}

// Parse parses an Alloy source file and returns its blocks and diagnostics.
// It always attempts to extract as many blocks as possible even when errors occur.
func Parse(filename, content string) *File {
	result := &File{}

	astFile, err := parser.ParseFile(filename, []byte(content))
	if err != nil {
		if ds, ok := err.(diag.Diagnostics); ok {
			result.Diagnostics = diagsFromAlloy(ds)
		} else {
			result.Diagnostics = []Diagnostic{{
				Severity: 1,
				Message:  err.Error(),
			}}
		}
	}

	if astFile != nil {
		result.Blocks, _ = extractBody(astFile.Body)
	}

	return result
}

// FlatBlocks returns all blocks from a File, recursively flattened.
func FlatBlocks(blocks []Block) []Block {
	var flat []Block
	for _, b := range blocks {
		flat = append(flat, b)
		flat = append(flat, FlatBlocks(b.Children)...)
	}
	return flat
}
