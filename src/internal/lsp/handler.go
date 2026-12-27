package lsp

import (
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
	glspServer "github.com/tliron/glsp/server"
)

const serverName = "lsp-grafana-alloy"

// Version is the server version, set at link time with -ldflags "-X".
var Version = "dev"

// Handler holds all LSP state and implements protocol.Handler.
type Handler struct {
	store    *store
	protocol protocol.Handler
	server   *glspServer.Server
	notifyFn func(method string, params any)

	// clientName stores the name of the connected client (IDE).
	clientName string
}

// NewHandler creates a new LSP Handler ready to register with a glsp Server.
func NewHandler() *Handler {
	h := &Handler{store: newStore()}

	h.protocol = protocol.Handler{
		Initialize:                      h.initialize,
		Initialized:                     h.initialized,
		WorkspaceDidChangeConfiguration: h.didChangeConfiguration,
		WorkspaceDidChangeWatchedFiles:  h.didChangeWatchedFiles,
		Shutdown:                        h.shutdown,
		Exit:                            h.exit,
		TextDocumentDidOpen:             h.didOpen,
		TextDocumentDidChange:           h.didChange,
		TextDocumentDidClose:            h.didClose,
		TextDocumentCompletion:          h.completion,
		TextDocumentHover:               h.hover,
		TextDocumentDefinition:          h.definition,
		TextDocumentReferences:          h.references,
		TextDocumentFormatting:          h.formatting,
		TextDocumentCodeAction:          h.codeAction,
		TextDocumentDocumentSymbol:      h.documentSymbols,
		TextDocumentCodeLens:            h.codeLens,
	}

	return h
}

// GlspHandler returns the glsp.Handler interface used by the server.
func (h *Handler) GlspHandler() glsp.Handler {
	return &h.protocol
}

// AttachServer stores a reference to the running server for sending notifications.
func (h *Handler) AttachServer(s *glspServer.Server) {
	h.server = s
}

// SetNotificationSink registers a callback used when running without a glsp.Context,
// for example in the WASM JSON-RPC bridge.
func (h *Handler) SetNotificationSink(fn func(method string, params any)) {
	h.notifyFn = fn
}

func (h *Handler) initialize(ctx *glsp.Context, params *protocol.InitializeParams) (any, error) {
	if params.ClientInfo != nil {
		h.clientName = params.ClientInfo.Name
	}
	capabilities := h.buildCapabilities()
	return protocol.InitializeResult{
		Capabilities: capabilities,
		ServerInfo: &protocol.InitializeResultServerInfo{
			Name:    serverName,
			Version: ptr(Version),
		},
	}, nil
}

func (h *Handler) initialized(_ *glsp.Context, _ *protocol.InitializedParams) error {
	return nil
}

func (h *Handler) shutdown(_ *glsp.Context) error {
	return nil
}

func (h *Handler) exit(_ *glsp.Context) error {
	return nil
}

func (h *Handler) buildCapabilities() protocol.ServerCapabilities {
	caps := protocol.ServerCapabilities{
		TextDocumentSync: &protocol.TextDocumentSyncOptions{
			OpenClose: new(true),
			Change:    syncKindPtr(protocol.TextDocumentSyncKindFull),
		},
		CompletionProvider: &protocol.CompletionOptions{
			TriggerCharacters: []string{".", "\n", " ", ",", "=", "["},
		},
		HoverProvider:              true,
		DefinitionProvider:         true,
		ReferencesProvider:         true,
		DocumentSymbolProvider:     true,
		CodeActionProvider:         true,
		DocumentFormattingProvider: true,
		CodeLensProvider: &protocol.CodeLensOptions{
			ResolveProvider: new(false),
		},
	}
	return caps
}

func ptr(s string) *string                                                       { return &s }
func syncKindPtr(k protocol.TextDocumentSyncKind) *protocol.TextDocumentSyncKind { return &k }
