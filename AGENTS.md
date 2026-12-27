# Copilot Operating Notes

## Role
This repo is the canonical Grafana Alloy LSP/backend. It must stay IDE-agnostic and usable by any LSP client.

The reference VS Code client lives in `ide-plugins/vscode-grafana-alloy-lsp/` (same repository). It consumes this repo through `lsp-parser.wasm`, but it must not become the place where semantic rules live.

If a bug affects completion, hover, diagnostics, references, formatting, symbols, or scope/type logic, assume the fix belongs here first.

## Agent Behavior
- Use memories for saving and recalling information about the codebase, extension architecture, and build/test processes.
- You must use VSCode tools if available rather than command line. Explore and use available for improving responses and edits.
- Edit files via command line is strictly forbidden: use VSCode `createFile` and `editFiles` tools instead.
- Dont delete any file without ask confirmation.
- If user ask resolve a bug, you must create a tests in LSP and VSCode extension to reproduce the bug before fix it, and test MUST DETECT the bug before fix it, and after fix it, test MUST PASS.

## Workspace Relationship
- `lsp-grafana-alloy` owns parsing, semantic analysis, registry metadata, and LSP feature behavior.
- `ide-plugins/vscode-grafana-alloy-lsp/` owns VS Code activation, stdio/WASM transport, manifest/grammar integration, and editor-facing tests.
- `ide-plugins/` groups IDE clients that consume this backend. Each plugin has its own `AGENTS.md`; read it before changing a plugin.
- After backend changes that affect runtime behavior, rebuild this repo's WASM artifact and sync it into the extension repo.
- The Alloy upstream source of truth for generated metadata is the git submodule at `submodules/alloy/`.

## Runtime Entrypoints
- `src/cmd/lsp-server/main.go`: native stdio LSP server binary.
- `src/cmd/lsp-wasm/main.go`: Go WASM entrypoint that exports `alloyParseFile`, `alloyLspHandleMessage`, and `alloyLspDrainNotifications` to JS.
- `src/cmd/generate-alloy-registry/main.go`: generator that scans the Alloy submodule docs/stdlib and emits registry metadata.

Build outputs at repo root:
- `lsp-server`: native binary output.
- `lsp-parser.wasm`: WASM output consumed by the extension repo.
- `wasm_exec.js`: Go WASM runtime shim copied from `GOROOT`.

These root artifacts are build products, not source files.

## Source Map
- `src/internal/parser/`: canonical semantic engine.
	- `parser.go`: Alloy AST extraction into local `File`, `Block`, `Attribute` structures.
	- `analysis.go`: staged analysis pipeline.
	- `schema.go` and `schema_generated.go`: semantic schema abstraction over generated registry data.
	- `registry_catalog.go`: generated/manual catalog adaptation and lookup helpers.
	- `modules.go`: `declare` and `import.*` scopes (`ModuleContext`). The file is the root scope, each `declare` body a child scope inheriting from its parent; use `SchemaAt` / `ModuleContext.At` to resolve names at a position. Only `import.file` and `import.string` raw strings are loaded; other or unresolved imports are accepted without checks.
	- `semantic_common.go`: canonical scope/path helpers (`ScopeForPath`, `PathKey`) and semantic tree traversal.
	- `semantic_structure_stage.go`: structure validation, duplicates, required attrs/blocks.
	- `semantic_type_stage.go`: type checking, enum validation, function argument checking.
	- `semantic_reference_stage.go`: reference existence and bare identifier validation.
	- `references.go` and `reference_resolution.go`: reference parsing and resolution.
	- `reference_graph.go`: reference graph helpers and canonical range containment (`RangeContainsPosition`).
	- `attribute_values.go`, `label_ranges.go`, `type_resolution_helpers.go`: parser-side support helpers.
- `src/internal/lsp/`: thin protocol adapter.
	- `handler.go`: protocol registration and server capabilities.
	- `store.go`: open document cache containing text, parser file, and staged analysis.
	- `sync.go`: open/change/close/watched-file handling, refresh of documents importing a changed module, and defensive range-change application.
	- `custom_components.go`: hover, definition and completion content for custom components.
	- `completion.go`, `navigation.go`, `codeaction.go`, `diagnostics.go`, `symbols.go`, `codelens.go`, `formatting.go`: feature adapters.
	- `duplicate_resolution.go`: completion-only declaration-presence filtering; no semantic duplicate diagnosis logic should live here.
	- `wasm_endpoint.go`: JSON-RPC adapter used by the WASM bridge.
	- `ide_config.go`: client-specific command wiring; only lightweight IDE presentation logic belongs here.
- `src/registry/alloy_generated.go`: generated registry metadata consumed by parser-side schema adapters.
- `src/registry/alloy_custom.go` and `alloy_custom_attr.go`: manual registry overrides for gaps in upstream docs.
- `src/registry/types.go`: shared registry value types used by generated + parser code.
- `examples/`: Alloy fixtures and repro configs.
- `submodules/alloy/`: upstream Alloy repo used for registry generation; consult its own `AGENTS.md` when changing generator behavior.

## Architecture Rules
- Parser code owns data, rules, validation, scope resolution, type compatibility, and registry-driven semantics.
- LSP code only translates parser results into protocol requests/responses, notifications, and edits.
- Do not reintroduce VS Code-specific assumptions into parser code.
- Do not duplicate registry lookups or semantic rules in LSP files.
- Parser is the only owner of shared semantic helpers for scope/path/range resolution; LSP must reuse parser helpers (`ScopeForPath`, `PathKey`, `RangeContainsPosition`) instead of reimplementing them.
- Duplicate declaration diagnosis (component/config block/nested block/attribute) must remain parser-owned (`semantic_structure_stage.go`); LSP may only consume parser outcomes or perform lightweight completion filtering.
- Do not restore HashiCorp HCL as the primary semantic path. Alloy parser + parser-side recovery helpers are the source of truth.
- Any dependency compiled into the backend and exercised by `src/internal/lsp` must remain WASM-compatible. If a package is not usable from `lsp-parser.wasm` or browser-style execution, do not pull it into the LSP path. That is why some validation logic lives here instead of depending on `github.com/grafana/alloy/internal/validator`, which brings incompatible dependencies for this runtime.

## Document Sync And Protocol Notes
- `handler.go` currently advertises `TextDocumentSyncKindFull`.
- `sync.go` still applies ranged changes defensively because some harnesses or bridges can send incremental edits.
- The WASM path uses `src/internal/lsp/wasm_endpoint.go`, which manually dispatches JSON-RPC methods and buffers outbound notifications such as diagnostics.
- IDE-specific commands are opt-in through `ide_config.go`; for example, VS Code can surface `alloy.showReferences` and trigger-suggest commands, but that logic must remain presentation-only.

## Formatting Behavior
- `src/internal/lsp/formatting.go` formats through `github.com/grafana/alloy/syntax/parser` and `printer` only.
- Do not reintroduce a dependency on the `alloy` CLI for formatting.
- Keep formatting code WASM-safe so the same backend behavior works for the WASM bridge and VS Code web mode.

## Generated And Derived Artifacts
- `src/registry/alloy_generated.go` is generated from two sources in `submodules/alloy/`. `src/cmd/generate-alloy-registry/alloy_schema.json`, extracted from Alloy's Go types, decides which arguments and blocks exist, their types and whether they are required or repeatable. The documentation only adds descriptions, defaults and more precise type names.
- When a valid configuration is rejected, look at the schema first. `TestAlloyConfigurationsHaveNoFalseErrors` checks every configuration shipped with Alloy.
- `schema_generated.go` is the parser-side adapter that exposes generated metadata through the `SemanticSchema` interface.
- `lsp-parser.wasm` and `wasm_exec.js` are regenerated by `make wasm`.
- `lsp-server` is regenerated by `make build`.

Regenerate when:
- New Alloy release: `scripts/update-alloy.sh <tag>`, normally run by `new-alloy-version.yml`. It refreshes `alloy_schema.json` (`make generate-full`), the registry, the README and the changelog.
- Parser/LSP runtime behavior changed: `make wasm` and usually `make build`.
- Anything semantic changed and the extension repo must see it: `make wasm`, then in `ide-plugins/vscode-grafana-alloy-lsp/` run `npm run update:wasm -- ../..`.

## Validation Commands
- `make test`: runs all Go tests.
- `make check`: gofmt, `go vet` (native and WASM), staticcheck and `go mod tidy` checks.
- `scripts/build-tests.sh`: everything CI and the release run, extension included.

Version, changelog date, tag and release are handled by the workflows from the branch prefix (`docs/CONTRIBUTING.md`): never do them by hand.
- `make generate`: regenerates registry metadata from `submodules/alloy`.
- `make build`: builds the native stdio server.
- `make wasm`: builds `lsp-parser.wasm` and refreshes `wasm_exec.js`.
- `make all`: builds native + WASM outputs.
- `make submodule-init`: initializes Alloy submodule.
- `make submodule-update`: refreshes Alloy submodule.

Recommended validation routes:
- Semantic/parser change: `make test`.
- Generator change: `make generate && make test`.
- WASM bridge or runtime-facing change: `make wasm` and then sync into the extension repo.
- Release-style verification of backend artifacts: `make all`.

## Test Surfaces
- `src/internal/parser/tests/*.go`: parser black-box tests.
- `src/internal/lsp/tests/*.go`: black-box and moved LSP tests that exercise public handler/WASM APIs from a sibling package.
- `examples/`: reusable fixture inputs.

Test heuristics:
- Prefer black-box tests when behavior crosses package boundaries.
- For cursor-driven completion/hover tests, derive positions from fixture text instead of hard-coding offsets.
- Update fixtures and tests together when line layout changes.
- Prefer asserting visible completion labels or user-facing diagnostics, not unstable serialization details.

## Common Edit Routes
- Completion bug: start in `src/internal/lsp/completion.go`, then step immediately into parser-owned scope/type/reference helpers if logic is semantic.
- Hover/navigation/references bug: `src/internal/lsp/navigation.go` plus parser reference helpers.
- Diagnostic/type error bug: `src/internal/parser/semantic_*` files.
- Missing/wrong component or attribute metadata: `src/cmd/generate-alloy-registry/main.go` and generated registry output.
- Transport or JSON-RPC issue in WASM mode: `src/internal/lsp/wasm_endpoint.go`.
- Client-specific command presentation issue: `src/internal/lsp/ide_config.go`.
- Formatting behavior: `src/internal/lsp/formatting.go` and the Alloy syntax printer fallback only.

## Agent Pitfalls
- Stale generated registry output after Alloy schema/doc changes.
- Fixing only the LSP adapter when the root cause is parser-side semantics.
- Forgetting that singleton completion filtering must rely on the current parser tree, not stale fallback state.
- Forgetting to sync new `lsp-parser.wasm` into the extension repo before validating there.
- Assuming root build artifacts are source-controlled logic.

## Debugging Notes
- `src/internal/lsp/debug.go` enables debug logging through `ALLOY_LSP_LOG_LEVEL=debug` or `ALLOY_LSP_DEBUG=1`.
- The client name captured during `initialize` affects only lightweight IDE command wiring.
- If the extension repo behaves differently from direct Go tests, suspect stale WASM artifacts or transport glue before changing semantics.

## Non-Canonical Areas
- `test/` and `tmp/` at repo root are not primary product code paths.
- Root binaries/artifacts (`lsp-server`, `lsp-parser.wasm`, `wasm_exec.js`) are outputs.
- If you need upstream product context for docs/generation semantics, inspect `submodules/alloy/README.md`, `submodules/alloy/docs/`, and `submodules/alloy/AGENTS.md` rather than inferring from generated output.