# lsp-grafana-alloy

[![CI](https://github.com/jul-m/lsp-grafana-alloy/actions/workflows/ci.yml/badge.svg)](https://github.com/jul-m/lsp-grafana-alloy/actions/workflows/ci.yml)

A Language Server Protocol (LSP) server for the [Grafana Alloy](https://github.com/grafana/alloy)
configuration language (`.alloy` files).

The backend is written in Go and is IDE-agnostic. It ships as:

- a native stdio server (`lsp-server`), usable by any LSP client;
- a WebAssembly build (`lsp-parser.wasm`), used by the VS Code extension and usable in browsers.

The semantic rules (parsing, validation, completion, navigation, formatting) live in the backend. Editor
clients only translate protocol messages.

## Features

- Diagnostics: syntax, structure, duplicate declarations, required attributes and blocks, types, enums,
  function arguments, and references.
- Completion, hover, go-to and find references, document symbols, code lenses, and code actions.
- Custom components: `declare` blocks and `import.file` modules are resolved across files. Modules imported with
  `import.git`, `import.http` or `import.string` are not loaded, and their components are accepted without
  checks.
- Formatting through the Alloy syntax parser and printer.
- Component metadata generated from the Alloy v1.22.0 sources and documentation, and checked against the
  configurations shipped with Alloy.

## Using the server

Prebuilt servers and the VS Code extension are attached to each
[release](https://github.com/jul-m/lsp-grafana-alloy/releases). The server speaks LSP over stdio and needs no
arguments. For example, with Neovim 0.11 or later:

```lua
vim.filetype.add({ extension = { alloy = "alloy" } })
vim.lsp.config("alloy", { cmd = { "/path/to/lsp-server" }, filetypes = { "alloy" } })
vim.lsp.enable("alloy")
```

For VS Code, see the [extension README](ide-plugins/vscode-grafana-alloy-lsp/README.md).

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
- Node.js 24.5 or later, for the VS Code extension only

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
make test    # Go tests
make check   # formatting, vet and go.mod checks
```

## Updating Alloy

The `submodules/alloy` submodule is pinned to an Alloy release tag. To move to another release:

```bash
git -C submodules/alloy fetch --tags origin
git -C submodules/alloy checkout <tag>
make generate-full   # regenerate the registry; compiles Alloy, which takes several minutes
make test
```

`make generate` is enough when only the generator changes: it reuses the versioned
`src/cmd/generate-alloy-registry/alloy_schema.json`, extracted from Alloy's Go types.

Then review the generated diff, since components can be added or removed upstream, and update the Alloy version
given in this file.

## VS Code extension

The extension lives in [`ide-plugins/vscode-grafana-alloy-lsp/`](ide-plugins/vscode-grafana-alloy-lsp/). It
consumes the WebAssembly build from this repository.

```bash
cd ide-plugins/vscode-grafana-alloy-lsp
npm ci
npm run package   # builds the server and the extension, then writes the .vsix file
```

See the [extension README](ide-plugins/vscode-grafana-alloy-lsp/README.md) for testing and debugging.

## Contributing

Issues and pull requests are welcome: see [CONTRIBUTING.md](docs/CONTRIBUTING.md). Changes are listed in
[CHANGELOG.md](CHANGELOG.md). Report vulnerabilities as described in [SECURITY.md](docs/SECURITY.md).

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE).

This project is not affiliated with or endorsed by Grafana Labs. Grafana and Alloy are trademarks of
Grafana Labs.
