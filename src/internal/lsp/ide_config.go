package lsp

import "strings"

type ClientIDE string

const (
	IDEVSCode  ClientIDE = "vscode"
	IDEGeneric ClientIDE = "generic"
)

type IDEConfig struct {
	ShowReferencesCommand *string
	TriggerSuggestCommand *string
}

var vscodeConfig = IDEConfig{
	ShowReferencesCommand: ptr("alloy.showReferences"),
	TriggerSuggestCommand: ptr("editor.action.triggerSuggest"),
}

var genericConfig = IDEConfig{
	ShowReferencesCommand: nil, // nil = no command available for this IDE
	TriggerSuggestCommand: nil,
}

func (h *Handler) detectIDE() ClientIDE {
	name := strings.ToLower(h.clientName)
	if strings.Contains(name, "vscode") || strings.Contains(name, "visual studio code") {
		return IDEVSCode
	}
	return IDEGeneric
}

func (h *Handler) getIDEConfig() IDEConfig {
	ide := h.detectIDE()
	switch ide {
	case IDEVSCode:
		return vscodeConfig
	default:
		return genericConfig
	}
}
