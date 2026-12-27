package types

// AttrInfo describes a block attribute or nested block.
type AttrInfo struct {
	Doc         string
	DocURL      string
	TypeName    string
	DefaultVal  string
	Required    bool
	RequiresRef bool
	EnumValues  []string
	IsBlock     bool
	AllowsLabel bool
	Repeatable  bool
}

// MapArgumentKeyInfo describes one predefined map key completion/validation rule
// attached to a specific component argument.
type MapArgumentKeyInfo struct {
	Key          string
	DefaultValue string
	Description  string
	Required     bool
}

// ComponentInfo carries editor-facing metadata for a top-level block.
type ComponentInfo struct {
	Detail    string
	Doc       string
	DocURL    string
	LabelHint string
	Snippet   string
}

// BuiltinFunctionParam describes one builtin function parameter.
type BuiltinFunctionParam struct {
	Name     string
	TypeName string
	Optional bool
	Variadic bool
}

// BuiltinFunction describes one builtin function signature for semantic validation.
type BuiltinFunction struct {
	Name       string
	Detail     string
	Doc        string
	DocURL     string
	Signature  string
	ReturnType string
	Params     []BuiltinFunctionParam
	Snippet    string
}

// BuiltinConstant describes one builtin constant exposed by Alloy stdlib.
type BuiltinConstant struct {
	Name     string
	Detail   string
	Doc      string
	DocURL   string
	TypeName string
}
