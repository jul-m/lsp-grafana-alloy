# Grafana Alloy LSP for VS Code (Community)

Language support for [Grafana Alloy](https://github.com/grafana/alloy) configuration files (`.alloy`), backed by
the [lsp-grafana-alloy](https://github.com/jul-m/lsp-grafana-alloy) language server. This is an unofficial
project, not affiliated with or endorsed by Grafana Labs.

## Features

- **Diagnostics:** syntax, structure, duplicates, required arguments, types, enums and references.
- **Completion and hover:** components, blocks, arguments, exports, standard library functions and constants, with
  links to the Alloy documentation.
- **Modules:** custom components from `declare`, `import.file` and `import.string` raw strings, checked and navigable.
- **Navigation:** go to definition, find references, code lenses and document symbols.
- **Quick fixes** for common errors, such as missing arguments, unquoted strings and duplicates.
- **Formatting** with the official Alloy syntax printer. The `alloy` binary is not needed.
- **Syntax highlighting.**

Modules imported with `import.git` or `import.http`, or from a computed string, are not loaded: their components are
accepted without checks.

## Installation

Download the `.vsix` file from the [releases page](https://github.com/jul-m/lsp-grafana-alloy/releases), or
[build it](#building). Then run **Extensions: Install from VSIX...** in VS Code, or:

```bash
code --install-extension vscode-grafana-alloy-lsp-<version>.vsix
```

Versions before 0.4.0 used another publisher ID. Remove them first:

```bash
code --uninstall-extension grafana.vscode-grafana-alloy-lsp
```

VS Code for the Web is experimental. Imported modules cannot be read from disk there, so only modules open in the
editor are resolved.

## Building

You need Go (see the root `go.mod`) and Node.js 24.5 or later. From this directory:

```bash
npm ci
npm run package    # builds the language server and the extension, then writes the .vsix file
```

| Command | Purpose |
|---|---|
| `npm run compile` | Compile TypeScript and refresh the WebAssembly server from the repository root |
| `npm run build` | Clean build with the bundles that are packaged |
| `npm run verify` | Check that the build output is complete |
| `npm test` | Compile, then run the tests in a downloaded VS Code |

`ALLOY_TEST_GREP=<pattern>` limits `npm test` to matching tests.

## Troubleshooting

Logs are in the **Grafana Alloy LSP** output channel. Start VS Code with these environment variables for more
detail:

- `ALLOY_LSP_DEBUG=1` logs every message exchanged with the server, including file contents.
- `ALLOY_LSP_LOG_FILE=<path>` also writes the server log to a file.

## License

[Apache License 2.0](https://github.com/jul-m/lsp-grafana-alloy/blob/main/LICENSE). Grafana and Alloy are
trademarks of Grafana Labs.
