// Package lsp implements the Grafana Alloy Language Server Protocol handlers.
package lsp

import (
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// document holds parsed state for an open text document.
type document struct {
	uri      string
	text     string
	version  int32
	file     *parser.File
	analysis *parser.Analysis
}

// schemaAt returns the semantic schema at a position, including the declares and imports in scope.
func (d *document) schemaAt(line, char int) parser.SemanticSchema {
	if d != nil && d.analysis != nil && d.analysis.Schema != nil {
		return parser.SchemaAt(d.analysis.Schema, parser.Position{Line: line, Character: char})
	}
	return parser.NewGeneratedSemanticSchema()
}

// modulesAt returns the declares and imports visible from a position.
func (d *document) modulesAt(line, char int) *parser.ModuleContext {
	if d == nil || d.analysis == nil {
		return nil
	}
	return d.analysis.Modules.At(line, char)
}

// store manages open documents.
type store struct {
	mu   sync.RWMutex
	docs map[string]*document
}

func newStore() *store {
	return &store{docs: make(map[string]*document)}
}

// moduleResolver loads an imported file or directory, preferring open documents over the disk.
// It must not take s.mu: it is called while set holds the write lock.
func (s *store) moduleResolver(importer, target string) parser.ImportedModule {
	name := target
	if !filepath.IsAbs(name) && !hasDriveLetter(name) {
		name = filepath.Join(filepath.Dir(importer), name)
	}
	name = filepath.Clean(name)
	module := parser.ImportedModule{Path: name}

	filenames := []string{name}
	// Like Alloy, a directory import takes its own *.alloy files without recursing.
	if entries, err := os.ReadDir(name); err == nil {
		filenames = filenames[:0]
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".alloy") {
				filenames = append(filenames, filepath.Join(name, entry.Name()))
			}
		}
	}
	for _, filename := range filenames {
		if content, ok := s.readModuleFile(filename); ok {
			module.Files = append(module.Files, parser.ModuleSource{Filename: filename, Content: content})
		}
	}
	return module
}

func (s *store) readModuleFile(filename string) (string, bool) {
	for uri, doc := range s.docs {
		if filepath.Clean(uriToFilename(uri)) == filename {
			return doc.text, true
		}
	}
	data, err := os.ReadFile(filename)
	return string(data), err == nil
}

func (s *store) set(uri, text string, version int32) *document {
	s.mu.Lock()
	defer s.mu.Unlock()
	filename := uriToFilename(uri)
	analysis := parser.AnalyzeWithResolver(filename, text, parser.NewGeneratedSemanticSchema(), s.moduleResolver)
	f := analysis.File

	doc := &document{uri: uri, text: text, version: version, file: f, analysis: analysis}
	s.docs[uri] = doc
	return doc
}

func (s *store) delete(uri string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.docs, uri)
}

func (s *store) get(uri string) (*document, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	doc, ok := s.docs[uri]
	return doc, ok
}

// uriToFilename extracts a filename hint from a URI.
func uriToFilename(uri string) string {
	if !strings.HasPrefix(uri, "file://") {
		return uri
	}
	name := strings.TrimPrefix(uri, "file://")
	if decoded, err := neturl.PathUnescape(name); err == nil {
		name = decoded
	}
	// "/c:/dir/file" (Windows drive URI) -> "c:/dir/file".
	if strings.HasPrefix(name, "/") && hasDriveLetter(name[1:]) {
		name = name[1:]
	}
	return name
}

// hasDriveLetter detects Windows paths explicitly: the WASM build runs with Unix path rules, where
// filepath does not know them.
func hasDriveLetter(name string) bool {
	return len(name) >= 2 && name[1] == ':' && (name[0]|0x20) >= 'a' && (name[0]|0x20) <= 'z'
}

// dependents returns the open documents, other than uri, that import the file at uri or its directory.
func (s *store) dependents(uri string) []*document {
	s.mu.RLock()
	defer s.mu.RUnlock()
	target := filepath.Clean(uriToFilename(uri))
	dir := filepath.Dir(target)
	var out []*document
	for otherURI, doc := range s.docs {
		if otherURI == uri || doc.analysis == nil {
			continue
		}
		for _, imported := range doc.analysis.Modules.ImportPaths() {
			if imported == target || imported == dir {
				out = append(out, doc)
				break
			}
		}
	}
	return out
}

// wordAt returns the word (identifier) at the given line/character in text.
func wordAt(text string, line, character int) string {
	if line < 0 {
		return ""
	}

	lineStart, lineEnd, ok := lineBounds(text, line)
	if !ok {
		return ""
	}

	cursor, ok := indexForPosition(text, line, character)
	if !ok {
		return ""
	}
	if cursor < lineStart || cursor > lineEnd {
		return ""
	}

	l := text[lineStart:lineEnd]
	localCursor := cursor - lineStart
	if localCursor < 0 {
		localCursor = 0
	}
	if localCursor > len(l) {
		localCursor = len(l)
	}

	// Expand left
	start := localCursor
	for start > 0 && isWordChar(l[start-1]) {
		start--
	}
	// Expand right
	end := localCursor
	for end < len(l) && isWordChar(l[end]) {
		end++
	}
	return l[start:end]
}

func isWordChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-'
}

// lineAt returns the text of the given line (0-based) or "".
func lineAt(text string, line int) string {
	start, end, ok := lineBounds(text, line)
	if !ok {
		return ""
	}
	return text[start:end]
}

// lspRange converts a parser.Range to an LSP Range.
func lspRange(text string, r parser.Range) protocol.Range {
	return protocol.Range{Start: lspPosition(text, r.Start), End: lspPosition(text, r.End)}
}

// lspPosition converts a parser position, which counts bytes, to the UTF-16 code units of the protocol.
func lspPosition(text string, p parser.Position) protocol.Position {
	character := p.Character
	if lines := parser.Lines(text); p.Line >= 0 && p.Line < len(lines) {
		line := lines[p.Line]
		if content, crlf := strings.CutSuffix(line, "\r"); crlf && p.Character > len(content) {
			character-- // the carriage return belongs to the line break
		}
		for i, r := range line {
			if i >= p.Character {
				break
			}
			// A rune takes 1 to 4 bytes, and 2 code units when it takes 4 bytes.
			character -= utf8.RuneLen(r) - utf16.RuneLen(r)
		}
	}
	return protocol.Position{Line: uint32(p.Line), Character: uint32(max(character, 0))}
}
