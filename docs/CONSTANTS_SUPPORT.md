# Alloy Builtin Constants Support

This document explains the implementation of `constants.*` support for Grafana Alloy across the backend parser, LSP handling, and VS Code syntax highlighting.

## Goal

Treat `constants.<name>` as a first-class builtin constant object rather than a component reference or generic identifier.

## Supported constants

The current supported constants are:

- `constants.hostname`
- `constants.os`
- `constants.arch`
- `constants.version`

These constants are exposed by Alloy at runtime and are semantically string values.

## Implementation overview

### 1. Registry generator

File: `src/cmd/generate-alloy-registry/main.go`

- Parse `submodules/alloy/docs/sources/reference/stdlib/constants.md`
- Build `generatedConstant` metadata for each constant
- Generate `var BuiltinConstants = []types.BuiltinConstant{...}` in `src/registry/alloy_generated.go`

### 2. Registry metadata type

File: `src/internal/types/registry.go`

- Define `types.BuiltinConstant`
- Fields:
  - `Name`
  - `Detail`
  - `Doc`
  - `DocURL`
  - `TypeName`

### 3. Parser catalog exposure

File: `src/internal/parser/registry_catalog.go`

- Create `generatedBuiltinConstants` alias to `registry.BuiltinConstants`
- Build a name lookup map with `buildBuiltinConstantMap`
- Expose `BuiltinConstantList()` and `BuiltinConstantByName(name string)`

### 4. Semantic schema support

Files:
- `src/internal/parser/schema.go`
- `src/internal/parser/schema_generated.go`

- Extend `SemanticSchema` with `BuiltinConstantByName(name string) (types.BuiltinConstant, bool)`
- Wire the generated schema implementation to use the new parser lookup

### 5. Diagnostic handling

File: `src/internal/parser/references.go`

- Add `IsBuiltinConstantReference(candidate)`
- Skip builtin constants in `BareIdentifierReferenceDiagnostics`
- Prevent false diagnostics like `component "constants.hostname" does not exist or is out of scope`

### 6. Type validation

File: `src/internal/parser/semantic_type_stage.go`

- Recognize `constants.<name>` as a builtin constant value
- Validate it as a string when the expected type is `string` or `any`

### 7. LSP completion and hover

Files:
- `src/internal/lsp/completion_values.go`
- `src/internal/lsp/navigation.go`

- Provide completion items for `constants.<name>`
- Use `CompletionItemKindConstant`
- Render hover with the same Alloy-style title block as functions and components
- Include documentation links and type metadata

### 8. TextMate syntax highlighting

File: `ide-plugins/vscode-grafana-alloy-lsp/syntaxes/grafana-alloy.tmLanguage.json`

- Add a dedicated `#constants` grammar rule
- Match `constants.hostname`, `constants.os`, `constants.arch`, and `constants.version`
- Scope them as `variable.other.constant.grafana-alloy`
- Include the `#constants` rule before the generic `#reference` rule so constants get priority highlighting

## Types to keep consistent

### BuiltinFunction

- Source: Alloy stdlib docs
- Registry: `types.BuiltinFunction`
- Parser lookup: `BuiltinFunctionByName`
- LSP completion: `functionCompletionDetail`
- Hover: `buildFunctionHover`

### BuiltinConstant

- Source: `constants.md`
- Registry: `types.BuiltinConstant`
- Parser lookup: `BuiltinConstantByName`
- Diagnostics: skip in `BareIdentifierReferenceDiagnostics`
- Validation: `builtinConstantType` in semantic type stage
- Hover: `buildConstantHover`
- Syntax: `#constants` grammar pattern

### Reference

- Resolver: `resolveReferenceType`
- Identifier shape: `IsResolvableReference`
- Diagnostics: `referenceResolutionDiagnostics`

### Attribute/Value

- Type validation: `validateAssignedValueType`
- Value completion: `valueCompletions`

### TextMate

- Specific constant pattern before generic references
- Use the same constant scope as builtin values in other languages
- Make sure constant names are highlighted consistently with their LSP semantics

## Validation checklist

- [ ] `constants.<name>` appears in autocomplete suggestions
- [ ] Hover shows a constant title and documentation
- [ ] No component reference diagnostic for `constants.<name>`
- [ ] Syntax highlight marks `constants.<name>` as a constant
- [ ] Backend parser treats `constants.<name>` as valid string values
- [ ] Generated registry includes `BuiltinConstants` metadata
