package lsp

import (
	"encoding/json"
	"fmt"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

type jsonRPCEnvelope struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type WasmEndpoint struct {
	handler  *Handler
	outgoing []json.RawMessage
}

func NewWasmEndpoint() *WasmEndpoint {
	h := NewHandler()
	e := &WasmEndpoint{handler: h}
	h.SetNotificationSink(func(method string, params any) {
		e.queueNotification(method, params)
	})
	return e
}

func (e *WasmEndpoint) queueNotification(method string, params any) {
	n := jsonRPCEnvelope{
		JSONRPC: "2.0",
		Method:  method,
		Params:  mustMarshalRaw(params),
	}
	e.outgoing = append(e.outgoing, mustMarshalRaw(n))
}

func (e *WasmEndpoint) HandleMessage(input string) (string, error) {
	trimmed := []byte(input)
	if len(trimmed) == 0 {
		return "", nil
	}

	if trimmed[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			return marshalSingleError(nil, -32700, "Parse error"), nil
		}
		responses := make([]json.RawMessage, 0, len(batch))
		for _, msg := range batch {
			if resp := e.handleOne(msg); len(resp) > 0 {
				responses = append(responses, resp)
			}
		}
		if len(responses) == 0 {
			return "", nil
		}
		b, err := json.Marshal(responses)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}

	resp := e.handleOne(trimmed)
	if len(resp) == 0 {
		return "", nil
	}
	return string(resp), nil
}

func (e *WasmEndpoint) handleOne(raw json.RawMessage) json.RawMessage {
	var env jsonRPCEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return mustMarshalRaw(jsonRPCResponse{JSONRPC: "2.0", ID: []byte("null"), Error: &jsonRPCError{Code: -32700, Message: "Parse error"}})
	}
	if env.Method == "" {
		return responseError(env.ID, -32600, "Invalid Request")
	}

	result, callErr, paramsErr := e.dispatch(env.Method, env.Params)
	if len(env.ID) == 0 {
		return nil
	}
	if paramsErr != nil {
		return responseError(env.ID, -32602, paramsErr.Error())
	}
	if callErr != nil {
		return responseError(env.ID, -32603, callErr.Error())
	}
	return mustMarshalRaw(jsonRPCResponse{JSONRPC: "2.0", ID: env.ID, Result: result})
}

func (e *WasmEndpoint) dispatch(method string, rawParams json.RawMessage) (any, error, error) {
	switch method {
	case "initialize":
		p, err := decodeParams[protocol.InitializeParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		res, callErr := e.handler.initialize(nil, &p)
		return res, callErr, nil
	case "initialized":
		p, err := decodeParams[protocol.InitializedParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		return nil, e.handler.initialized(nil, &p), nil
	case "workspace/didChangeConfiguration":
		p, err := decodeParams[protocol.DidChangeConfigurationParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		return nil, e.handler.didChangeConfiguration(nil, &p), nil
	case "workspace/didChangeWatchedFiles":
		p, err := decodeParams[protocol.DidChangeWatchedFilesParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		return nil, e.handler.didChangeWatchedFiles(nil, &p), nil
	case "shutdown":
		return nil, e.handler.shutdown(nil), nil
	case "exit":
		return nil, e.handler.exit(nil), nil
	case "textDocument/didOpen":
		p, err := decodeParams[protocol.DidOpenTextDocumentParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		return nil, e.handler.didOpen(nil, &p), nil
	case "textDocument/didChange":
		p, err := decodeParams[protocol.DidChangeTextDocumentParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		return nil, e.handler.didChange(nil, &p), nil
	case "textDocument/didClose":
		p, err := decodeParams[protocol.DidCloseTextDocumentParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		return nil, e.handler.didClose(nil, &p), nil
	case "textDocument/completion":
		p, err := decodeParams[protocol.CompletionParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		res, callErr := e.handler.completion(nil, &p)
		return res, callErr, nil
	case "textDocument/hover":
		p, err := decodeParams[protocol.HoverParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		res, callErr := e.handler.hover(nil, &p)
		return res, callErr, nil
	case "textDocument/definition":
		p, err := decodeParams[protocol.DefinitionParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		res, callErr := e.handler.definition(nil, &p)
		return res, callErr, nil
	case "textDocument/references":
		p, err := decodeParams[protocol.ReferenceParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		res, callErr := e.handler.references(nil, &p)
		return res, callErr, nil
	case "textDocument/formatting":
		p, err := decodeParams[protocol.DocumentFormattingParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		res, callErr := e.handler.formatting(nil, &p)
		return res, callErr, nil
	case "textDocument/codeAction":
		p, err := decodeParams[protocol.CodeActionParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		res, callErr := e.handler.codeAction(nil, &p)
		return res, callErr, nil
	case "textDocument/documentSymbol":
		p, err := decodeParams[protocol.DocumentSymbolParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		res, callErr := e.handler.documentSymbols(nil, &p)
		return res, callErr, nil
	case "textDocument/codeLens":
		p, err := decodeParams[protocol.CodeLensParams](rawParams)
		if err != nil {
			return nil, nil, err
		}
		res, callErr := e.handler.codeLens(nil, &p)
		return res, callErr, nil
	default:
		return nil, fmt.Errorf("method not found: %s", method), nil
	}
}

func (e *WasmEndpoint) DrainNotifications() string {
	if len(e.outgoing) == 0 {
		return "[]"
	}
	payload := append([]json.RawMessage(nil), e.outgoing...)
	e.outgoing = e.outgoing[:0]
	b, err := json.Marshal(payload)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeParams[T any](raw json.RawMessage) (T, error) {
	var out T
	if len(raw) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, err
	}
	return out, nil
}

func mustMarshalRaw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return b
}

func responseError(id json.RawMessage, code int, message string) json.RawMessage {
	if len(id) == 0 {
		id = []byte("null")
	}
	return mustMarshalRaw(jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &jsonRPCError{Code: code, Message: message},
	})
}

func marshalSingleError(id json.RawMessage, code int, message string) string {
	return string(responseError(id, code, message))
}
