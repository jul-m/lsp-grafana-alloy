package lsp

import (
	"fmt"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (h *Handler) didOpen(ctx *glsp.Context, params *protocol.DidOpenTextDocumentParams) error {
	doc := h.store.set(string(params.TextDocument.URI), params.TextDocument.Text, params.TextDocument.Version)
	h.publishDiagnostics(ctx, doc)
	h.refreshDependents(ctx, doc.uri)
	return nil
}

func (h *Handler) didChange(ctx *glsp.Context, params *protocol.DidChangeTextDocumentParams) error {
	if len(params.ContentChanges) == 0 {
		return nil
	}
	uri := string(params.TextDocument.URI)
	text := ""
	if current, ok := h.store.get(uri); ok && current != nil {
		text = current.text
	}
	for _, change := range params.ContentChanges {
		switch decoded := change.(type) {
		case protocol.TextDocumentContentChangeEventWhole:
			text = decoded.Text
		case *protocol.TextDocumentContentChangeEventWhole:
			if decoded == nil {
				err := fmt.Errorf("textDocument/didChange failed for %s: nil whole-document change event", uri)
				h.notifyDidChangeFailure(ctx, uri, err.Error())
				return err
			}
			text = decoded.Text
		case protocol.TextDocumentContentChangeEvent:
			updated, err := applyContentChange(text, decoded)
			if err != nil {
				err = fmt.Errorf("textDocument/didChange failed for %s: %w", uri, err)
				h.notifyDidChangeFailure(ctx, uri, err.Error())
				return err
			}
			text = updated
		case *protocol.TextDocumentContentChangeEvent:
			if decoded == nil {
				err := fmt.Errorf("textDocument/didChange failed for %s: nil ranged change event", uri)
				h.notifyDidChangeFailure(ctx, uri, err.Error())
				return err
			}
			updated, err := applyContentChange(text, *decoded)
			if err != nil {
				err = fmt.Errorf("textDocument/didChange failed for %s: %w", uri, err)
				h.notifyDidChangeFailure(ctx, uri, err.Error())
				return err
			}
			text = updated
		default:
			err := fmt.Errorf("textDocument/didChange failed for %s: unsupported change payload %T", uri, change)
			h.notifyDidChangeFailure(ctx, uri, err.Error())
			return err
		}
	}
	doc := h.store.set(uri, text, params.TextDocument.Version)
	h.publishDiagnostics(ctx, doc)
	h.refreshDependents(ctx, uri)
	return nil
}

// refreshDependents re-analyzes open documents that import the module at uri.
func (h *Handler) refreshDependents(ctx *glsp.Context, uri string) {
	for _, dep := range h.store.dependents(uri) {
		h.publishDiagnostics(ctx, h.store.set(dep.uri, dep.text, dep.version))
	}
}

func applyContentChange(text string, change protocol.TextDocumentContentChangeEvent) (string, error) {
	if change.Range == nil {
		return change.Text, nil
	}

	updated, ok := applyRangeChange(text, *change.Range, change.Text)
	if !ok {
		return "", fmt.Errorf(
			"invalid range edit start=(%d,%d) end=(%d,%d)",
			change.Range.Start.Line,
			change.Range.Start.Character,
			change.Range.End.Line,
			change.Range.End.Character,
		)
	}

	return updated, nil
}

func applyRangeChange(text string, r protocol.Range, replacement string) (string, bool) {
	start, end, ok := rangeIndexesInText(text, r)
	if !ok {
		return "", false
	}
	return text[:start] + replacement + text[end:], true
}

func (h *Handler) notifyDidChangeFailure(ctx *glsp.Context, uri, message string) {
	h.notifyErrorWithDiagnostic(ctx, uri, message)
}

func (h *Handler) didClose(ctx *glsp.Context, params *protocol.DidCloseTextDocumentParams) error {
	uri := string(params.TextDocument.URI)
	h.store.delete(uri)
	h.refreshDependents(ctx, uri)
	return nil
}

// didChangeWatchedFiles refreshes importers of modules modified outside the editor.
func (h *Handler) didChangeWatchedFiles(ctx *glsp.Context, params *protocol.DidChangeWatchedFilesParams) error {
	for _, change := range params.Changes {
		h.refreshDependents(ctx, string(change.URI))
	}
	return nil
}

func (h *Handler) didChangeConfiguration(_ *glsp.Context, _ *protocol.DidChangeConfigurationParams) error {
	return nil
}
