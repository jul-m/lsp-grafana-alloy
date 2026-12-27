# Copilot Operating Notes

## Role
This repo is the VS Code reference client for `jul-m/lsp-grafana-alloy`. It is an integration layer over the `lsp-grafana-alloy` backend, which is the parent repository (this plugin lives in `ide-plugins/vscode-grafana-alloy-lsp/`).

This repository owns:
- VS Code activation and lifecycle.
- Node stdio transport to the WASM-backed backend.
- Browser entrypoint scaffolding.
- Extension manifest, grammar, language configuration, and VS Code commands.
- Extension/integration tests.

It does not own Alloy semantic rules.

## Agent Behavior
- Use memories for saving and recalling information about the codebase, extension architecture, and build/test processes.
- You must use VSCode tools if available rather than command line. Explore and use available for improving responses and edits.
- Edit files via command line is strictly forbidden: use VSCode `createFile` and `editFiles` tools instead.
- Dont delete any file without ask confirmation.


## Workspace Relationship
- `lsp-grafana-alloy` is the canonical IDE-agnostic backend.
- This repo consumes the backend through `lsp-parser.wasm` and `wasm_exec.js`.
- If a bug looks semantic (completion, hover, diagnostics, references, formatting, symbols, scope/type behavior), inspect or fix the backend first.
- Only fix this repo when the issue is packaging, transport, activation, manifest/grammar integration, or test harness behavior.

## Runtime Entrypoints
- `src/node/extension.ts`: desktop/node entrypoint; starts a language client over stdio.
- `src/node/wasm-lsp-server.ts`: Node bridge process that loads `dist/web/wasm/lsp-parser.wasm`, wires `wasm_exec.js`, and forwards JSON-RPC between VS Code and the Go WASM exports.
- `src/web/extension.ts`: web entrypoint; runs the WASM server in a Web Worker (`src/web/wasm-lsp-worker.ts`). Experimental, no automated tests.
- `src/common/client.ts`: shared client options, document selector, markdown trust settings, and the internal `alloy.showReferences` command used by code lenses.

## Product And Build Map
- `package.json`: authoritative extension manifest, scripts, contributions, `main`, and `browser` entries.
- `src/`: only directory compiled by TypeScript. `tsconfig.json` includes `src` and excludes `node_modules`.
- `syntaxes/grafana-alloy.tmLanguage.json`: TextMate grammar.
- `language-configuration.json`: editor behavior rules.
- `scripts/update-wasm-source.js`: rebuilds/syncs WASM assets from the backend repo into local `wasm/`.
- `scripts/copy-wasm-assets.js`: copies canonical local `wasm/` artifacts into generated `dist/web/wasm/`.
- `webpack.config.js`: bundles the web extension for `webworker` target.
- `verify-build.js`: smoke-check for compiled outputs and embedded WASM assets.
- `docs/IMPLEMENTATION.md` and `README.md`: architecture and user documentation; source files and scripts are authoritative when docs drift.

## Canonical Artifact Flow
- `wasm/` is the canonical local artifact source in this repo.
- `dist/` is generated output.
- `scripts/copy-wasm-assets.js` prefers local `wasm/` first and only falls back to the backend repo root (`../..`) if local copies are missing.

Standard backend-to-extension workflow:
1. In `lsp-grafana-alloy`, run `make wasm`.
2. In this repo, run `npm run update:wasm -- ../..`.
3. Run `npm run compile` or `npm run build`.
4. Run `npm test`.

`update-wasm-source.js` behavior:
- Resolves backend source from CLI arg, `ALLOY_LSP_REPO`, or the backend repo root `../..`.
- Runs `make wasm` unless `ALLOY_LSP_SKIP_WASM_BUILD` disables it.
- Copies `lsp-parser.wasm` and `wasm_exec.js` into local `wasm/`.

## Build And Validation Commands
- `npm run compile`: TypeScript compile, WASM update, then copy local WASM into `dist/web/wasm`.
- `npm run watch`: TypeScript watch mode only.
- `npm run build`: clean, compile, then webpack bundle for web.
- `npm test`: compile first, then run VS Code extension tests.
- `npm run verify`: smoke-check compiled outputs and artifact placement.
- `npm run update:wasm -- ../..`: refresh local canonical WASM assets from the backend repo.
- `npm run copy:wasm`: copy local canonical WASM assets into generated `dist/web/wasm`.

Recommended validation routes:
- Transport/activation change: `npm run compile && npm test`.
- Packaging/bundle change: `npm run build && npm run verify`.
- Backend-driven change: `npm run update:wasm -- ../.. && npm run compile && npm test`.

## Test Surfaces
- `src/test/runTest.ts`: launches `@vscode/test-electron`.
- `src/test/suite/index.ts`: Mocha loader for compiled `*.test.js` files.
- `src/test/suite/extension.test.ts`: editor-facing extension behavior tests.
- `src/test/suite/lsp.integration.test.ts`: black-box protocol/integration tests against the extension runtime.
- `src/test/visualProof.ts`: Playwright-based visual proof harness for hover/completion screenshots in an Extension Development Host.
- `examples/`: `.alloy` fixtures used by tests and manual validation.

Test heuristics:
- Prefer substring-based cursor lookup in integration tests.
- Avoid hard-coded line/column coordinates when fixtures may evolve.
- Keep tests black-box and user-facing.
- When asserting hover/completion, prefer visible labels/text over brittle serialized structures.

## Runtime-Specific Notes
- Desktop/node is the primary working runtime path today.
- Web mode has no automated tests and no file system access (imported modules resolve only when open); do not assume parity with desktop.
- `src/node/extension.ts` passes `ALLOY_WASM_DIR` and `ALLOY_LSP_DEBUG` to the bridge process.
- `src/node/wasm-lsp-server.ts` supports bridge logging via `ALLOY_LSP_LOG_FILE` and debug payload logging via `ALLOY_LSP_DEBUG`.
- Shared markdown options in `src/common/client.ts` enable HTML support but keep hovers untrusted: they include text from user modules, which must not carry `command:` links.
- `src/test/runTest.ts` uses a short temporary profile path: VS Code creates a Unix socket there, limited to 103 characters on macOS.

## Boundaries
- Do not duplicate parser or registry logic in TypeScript.
- Keep Node and Web entrypoints behaviorally aligned when a feature is truly supported in both.
- Treat `wasm/` as the canonical local artifact source and `dist/` as generated output.
- Update both runtime paths when changing activation, capabilities, or transport contracts.
- Keep VS Code-only behavior here: commands, activation events, manifest wiring, transport, grammar, test harness.

## Common Edit Routes
- Activation/language client startup bug: `src/node/extension.ts` and `src/common/client.ts`.
- WASM bridge/protocol forwarding bug: `src/node/wasm-lsp-server.ts`.
- Web-only activation/loading bug: `src/web/extension.ts` and `webpack.config.js`.
- Command wiring/UI integration bug: `src/common/client.ts` and `package.json` contributions.
- Syntax highlighting bug: `syntaxes/grafana-alloy.tmLanguage.json` and `language-configuration.json`.
- Test harness issue: `src/test/runTest.ts`, `src/test/suite/index.ts`, and suite files.
- Semantic bug visible only through the extension: step first into the backend repo and refresh WASM before changing TS code.

## Agent Pitfalls
- Stale `wasm/` artifacts after backend changes.
- Forgetting that `compile` already calls `update:wasm` and `copy:wasm`; local workflows can accidentally rebuild from an unexpected backend path if the backend repo is dirty.
- Node/Web drift because only one entrypoint was updated.
- Fragile tests pinned to fixture offsets.
- Editing or depending on `dist/` manually instead of rebuilding it.
- Treating root scratch files as product code.

## Scratch And Non-Canonical Areas
- `dist/`: generated output; safe to regenerate.
- `artifacts/`: debug/visual/manual repro outputs, not product code.
- Root files such as `patch.go`, `patch_end.py`, `patch_string.py`, and `print_auth.go` are ad-hoc scratch/debug helpers, not part of the extension build graph.
- `node_modules/` and `.vscode-test/` are environment/runtime support, not source.

## Debugging Notes
- Desktop activation logs to the `Grafana Alloy LSP` output channel.
- The Node bridge logs to stderr and can also mirror logs to a file with `ALLOY_LSP_LOG_FILE`.
- Full JSON-RPC payload logging in the bridge is controlled by `ALLOY_LSP_DEBUG=1`.
- If extension behavior differs from backend Go tests, suspect stale WASM sync or transport behavior before changing semantics.

## When To Consult The Sibling Repo
- Completion/hover/diagnostics/reference/symbol/formatting output is wrong.
- New components/attributes/functions are missing.
- Type compatibility or scope logic changed.
- Code actions are semantically wrong.

In those cases, inspect `../..` (the backend repo) first, rebuild WASM there, sync it here, and only then decide whether a TypeScript change is still needed.