# lsp-grafana-alloy

A Language Server Protocol (LSP) server for the [Grafana Alloy](https://github.com/grafana/alloy)
configuration language (`.alloy` files).

The backend is written in Go and is IDE-agnostic. It ships as:

- a native stdio server (`lsp-server`), usable by any LSP client;
- a WebAssembly build (`lsp-parser.wasm`), used by browser-based and VS Code web clients.

The semantic rules (parsing, validation, completion, navigation, formatting) live in the backend. Editor
clients only translate protocol messages.

## Features

- Diagnostics: syntax, structure, duplicate declarations, required attributes and blocks, types, enums,
  function arguments, and references.
- Completion, hover, go-to and find references, document symbols, code lenses, and code actions.
- Formatting through the Alloy syntax parser and printer.
- Component and configuration metadata generated from the upstream Alloy sources.

## Repository layout

| Path | Content |
|---|---|
| `src/cmd/lsp-server/` | Native stdio LSP server entry point |
| `src/cmd/lsp-wasm/` | WebAssembly entry point |
| `src/cmd/generate-alloy-registry/` | Generator for the registry metadata from `submodules/alloy` |
| `src/internal/parser/` | Semantic engine: parsing, analysis, validation, type checking |
| `src/internal/lsp/` | Protocol adapter: handlers, completion, navigation, formatting, WASM endpoint |
| `src/registry/` | Generated registry metadata and manual overrides |
| `submodules/alloy/` | Upstream Alloy repository (git submodule, pinned to a release tag) |
| `ide-plugins/` | IDE clients built on top of the backend |
| `ide-plugins/vscode-grafana-alloy-lsp/` | VS Code extension |

## Requirements

- Go, as declared in [`go.mod`](go.mod)
- Git, with submodule support
- Node.js LTS, for the VS Code extension only

## Getting started

Clone with the Alloy submodule:

```bash
git clone --recurse-submodules https://github.com/jul-m/lsp-grafana-alloy.git
cd lsp-grafana-alloy
```

If you already cloned without submodules:

```bash
make submodule-init
```

Build and test:

```bash
make build   # native server: ./lsp-server
make wasm    # WebAssembly build: ./lsp-parser.wasm and ./wasm_exec.js
make all     # both of the above
make test    # Go tests under ./src/internal/...
```

## Updating Alloy

The `submodules/alloy` submodule is pinned to an Alloy release tag. To move to another release:

```bash
git -C submodules/alloy fetch --tags origin
git -C submodules/alloy checkout <tag>
make generate   # regenerate src/registry/alloy_generated.go
make test
```

Then review the generated diff: components can be added or removed upstream.

## VS Code extension

The extension lives in [`ide-plugins/vscode-grafana-alloy-lsp/`](ide-plugins/vscode-grafana-alloy-lsp/). It
consumes the WebAssembly build from this repository.

```bash
make wasm                                            # from the repository root
cd ide-plugins/vscode-grafana-alloy-lsp
npm ci
npm run update:wasm                                  # copies the backend artifacts into wasm/
npm run compile
npm run verify
```

See the [extension README](ide-plugins/vscode-grafana-alloy-lsp/README.md) for packaging and debugging.

## Contributing

Issues and pull requests are welcome. Keep semantic rules in the backend (`src/internal/parser/`); the
protocol adapter and the editor clients should stay thin. Run `make test` before opening a pull request.

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).

This project is not affiliated with or endorsed by Grafana Labs. Grafana and Alloy are trademarks of
Grafana Labs.
