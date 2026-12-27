package lsp

import (
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (h *Handler) notifyClient(ctx *glsp.Context, method string, params any) {
	if ctx != nil {
		ctx.Notify(method, params)
		return
	}
	if h.notifyFn != nil {
		h.notifyFn(method, params)
	}
}

func (h *Handler) notifyShowMessage(ctx *glsp.Context, messageType protocol.MessageType, message string) {
	h.notifyClient(ctx, protocol.ServerWindowShowMessage, &protocol.ShowMessageParams{Type: messageType, Message: message})
}

func (h *Handler) notifyPublishDiagnostics(ctx *glsp.Context, uri string, diagnostics []protocol.Diagnostic) {
	h.notifyClient(ctx, protocol.ServerTextDocumentPublishDiagnostics, &protocol.PublishDiagnosticsParams{
		URI:         protocol.DocumentUri(uri),
		Diagnostics: diagnostics,
	})
}

func (h *Handler) notifySingleDiagnostic(ctx *glsp.Context, uri, message string, severity protocol.DiagnosticSeverity) {
	h.notifyPublishDiagnostics(ctx, uri, []protocol.Diagnostic{
		serverDiagnostic(message, severity, protocol.Range{
			Start: protocol.Position{Line: 0, Character: 0},
			End:   protocol.Position{Line: 0, Character: 0},
		}),
	})
}

func (h *Handler) notifyErrorWithDiagnostic(ctx *glsp.Context, uri, message string) {
	h.notifyShowMessage(ctx, protocol.MessageTypeError, message)
	h.notifySingleDiagnostic(ctx, uri, message, protocol.DiagnosticSeverityError)
}

func serverDiagnostic(message string, severity protocol.DiagnosticSeverity, r protocol.Range) protocol.Diagnostic {
	source := serverName
	return protocol.Diagnostic{
		Severity: &severity,
		Source:   &source,
		Message:  message,
		Range:    r,
	}
}
