// Package lsp implements the Grafana Alloy Language Server Protocol handlers.
package lsp

import (
	"strings"
	"sync"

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

// store manages open documents.
type store struct {
	mu   sync.RWMutex
	docs map[string]*document
}

func newStore() *store {
	return &store{docs: make(map[string]*document)}
}

func (s *store) set(uri, text string, version int32) *document {
	s.mu.Lock()
	defer s.mu.Unlock()
	filename := uriToFilename(uri)
	analysis := parser.Analyze(filename, text, parser.NewGeneratedSemanticSchema())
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
	if strings.HasPrefix(uri, "file://") {
		return strings.TrimPrefix(uri, "file://")
	}
	return uri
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
func lspRange(r parser.Range) protocol.Range {
	return protocol.Range{
		Start: protocol.Position{Line: uint32(r.Start.Line), Character: uint32(r.Start.Character)},
		End:   protocol.Position{Line: uint32(r.End.Line), Character: uint32(r.End.Character)},
	}
}
