package lsp

// custom_components.go adapts parser-owned module information (declare blocks and
// imported namespaces) to hover, definition and completion responses.

import (
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func customComponentSummary(c *parser.CustomComponent) string {
	if c.Namespace == "" {
		return "Custom component | declare " + c.Name
	}
	return "Custom component | declare " + c.Name + " (import " + c.Namespace + ")"
}

func customComponentDoc(c *parser.CustomComponent) string {
	var b strings.Builder
	b.WriteString("Custom component declared in `" + filepath.Base(c.Source) + "`.")
	if names := sortedKeys(c.Args); len(names) > 0 {
		b.WriteString("\n\n**Arguments:**\n")
		for _, name := range names {
			info := c.Args[name]
			b.WriteString("- `" + name + "`")
			switch {
			case info.Required:
				b.WriteString(" (required)")
			case strings.TrimSpace(info.DefaultVal) != "":
				b.WriteString(" (optional, default " + info.DefaultVal + ")")
			default:
				b.WriteString(" (optional)")
			}
			b.WriteString("\n")
		}
	}
	if names := sortedKeys(c.Exports); len(names) > 0 {
		b.WriteString("\n**Exports:** `" + strings.Join(names, "`, `") + "`\n")
	}
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func buildCustomComponentHover(c *parser.CustomComponent) string {
	return "**Custom component** `" + c.QualifiedName() + " \"<label>\"`\n\n" + customComponentDoc(c)
}

// customDeclareLocation points at the declare label in the module that defines c.
func customDeclareLocation(c *parser.CustomComponent) protocol.Location {
	r := c.Block.NameRange
	if lr, ok := parser.LabelRangeFromHeader(c.Block, c.Content); ok {
		r = lr
	}
	return protocol.Location{URI: protocol.DocumentUri(fileURI(c.Source)), Range: lspRange(c.Content, r)}
}

func fileURI(filename string) string {
	if strings.HasPrefix(filename, "file://") {
		return filename
	}
	path := filepath.ToSlash(filename)
	if hasDriveLetter(path) {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// moduleExportNames lists the reference attributes of blocks that are not registry components.
func moduleExportNames(doc *document, block parser.Block) []string {
	if block.Name == "argument" {
		return []string{"value"}
	}
	if c, ok := doc.modulesAt(block.NameRange.Start.Line, block.NameRange.Start.Character).Lookup(block.Name); ok {
		return sortedKeys(c.Exports)
	}
	return nil
}
