package lsp

import (
	"github.com/jul-m/lsp-grafana-alloy/src/internal/parser"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (h *Handler) publishDiagnostics(ctx *glsp.Context, doc *document) {
	if doc.file == nil {
		return
	}

	diags := parserDiagnosticsWithFallbackVirtualClosings(doc)

	diags = append(diags, semanticDiagnostics(doc)...)
	h.notifyPublishDiagnostics(ctx, doc.uri, diags)
}

func parserDiagnosticsWithFallbackVirtualClosings(doc *document) []protocol.Diagnostic {
	if doc == nil || doc.file == nil {
		return nil
	}

	events := fallbackVirtualTopLevelClosures(doc.text)
	if len(events) == 0 {
		diags := make([]protocol.Diagnostic, 0, len(doc.file.Diagnostics))
		for _, d := range doc.file.Diagnostics {
			diags = append(diags, parserDiagToLSP(doc.text, d))
		}
		return diags
	}

	diags := make([]protocol.Diagnostic, 0, len(doc.file.Diagnostics)+len(events))
	replacedEOFDiagnostics := false

	for _, d := range doc.file.Diagnostics {
		if isMissingClosingBraceEOFMessage(d.Message) {
			replacedEOFDiagnostics = true
			continue
		}
		diags = append(diags, parserDiagToLSP(doc.text, d))
	}

	if replacedEOFDiagnostics {
		for _, event := range events {
			diags = append(diags, virtualTopLevelClosingBraceDiagnostic(event))
		}
	}

	return diags
}

func virtualTopLevelClosingBraceDiagnostic(event fallbackVirtualTopLevelClose) protocol.Diagnostic {
	line := event.insertionLine
	if line < 0 {
		line = event.declarationLine
	}
	if line < 0 {
		line = 0
	}

	message := "expected }, got EOF (missing closing '}' before top-level block declaration)"
	return serverDiagnostic(message, protocol.DiagnosticSeverityError, protocol.Range{
		Start: protocol.Position{Line: uint32(line), Character: 0},
		End:   protocol.Position{Line: uint32(line), Character: 0},
	})
}

func semanticDiagnostics(doc *document) []protocol.Diagnostic {
	if doc == nil || doc.analysis == nil {
		return nil
	}
	out := make([]protocol.Diagnostic, 0, len(doc.analysis.SemanticDiagnostics))
	for _, d := range doc.analysis.SemanticDiagnostics {
		out = append(out, parserDiagToLSP(doc.text, d))
	}
	return out
}

func parserDiagToLSP(text string, d parser.Diagnostic) protocol.Diagnostic {
	return serverDiagnostic(d.Message, diagnosticSeverityFromParser(d.Severity), lspRange(text, d.Range))
}

func diagnosticSeverityFromParser(severity int) protocol.DiagnosticSeverity {
	if severity == 2 {
		return protocol.DiagnosticSeverityWarning
	}
	return protocol.DiagnosticSeverityError
}

// Semantic diagnostics are produced by the staged parser pipeline in
// src/internal/parser and only translated here to LSP diagnostics.
