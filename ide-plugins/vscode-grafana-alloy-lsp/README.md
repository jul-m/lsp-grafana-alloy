# Grafana Alloy Language Server Extension

VS Code extension providing rich LSP (Language Server Protocol) support for Grafana Alloy configuration files.

## Features

- **Syntax Highlighting**: Full syntax support for `.alloy` files
- **Diagnostics**: Real-time error/warning reporting
- **Completion**: Intelligent suggestions for Alloy components, builtin functions, and attributes
- **Hover Documentation**: Inline documentation for components and attributes
- **Navigation**: Go to definition, find references, document symbols
- **Code Actions**: Quick fixes for common typos (Levenshtein-based suggestions)
- **Formatting**: Automatic code formatting via `alloy fmt` CLI or library fallback
- **Semantic Tokens**: Advanced syntax highlighting with semantic analysis

## WASM Runtime Support

This extension is WASM-only in all environments:

- **Desktop (Node host)**: runs the LSP bridge over stdio, backed by `lsp-parser.wasm`
- **Web**: uses the same `lsp-parser.wasm` artifact

## Installation

1. Build the extension:
   ```bash
   npm install
   npm run build
   ```

2. Package the extension:
   ```bash
   vsce package
   ```

3. Install from `.vsix` file or publish to VS Code Marketplace

## Development

### Prerequisites
- Node.js 16+
- TypeScript 5.0+
- VS Code 1.80.0+

### Setup

```bash
npm install
npm run update:wasm -- ../..
```

This copies the compiled artifacts from the backend repository (`lsp-grafana-alloy`, the parent of `ide-plugins/`) into the local [wasm](wasm) folder, which is the canonical source for this repository. Run `make wasm` in the backend first if the artifacts are stale.

### Compilation

```bash
# Compile TypeScript
npm run compile

# Watch mode (auto-recompile)
npm run watch

# Full build (compile + webpack for web)
npm run build
```

### Testing

```bash
npm test
```

### Debugging

- Desktop: Press `F5` to launch Extension Host
- Web: Use "Extension (Web)" debug configuration

## Architecture

```
vscode-grafana-alloy-lsp/
├── src/
│   ├── node/extension.ts       # Node runtime entry point
│   └── web/extension.ts        # Web runtime entry point
├── wasm/                       # Canonical checked-in or locally synced WASM source artifacts
├── dist/
│   ├── node/
│   │   ├── extension.js        # Compiled Node extension
│   │   └── wasm-lsp-server.js  # Node stdio bridge backed by WASM
│   └── web/
│       ├── extension.js        # Bundled web extension
│       └── wasm/               # WASM artifacts
├── syntaxes/
│   └── grafana-alloy.tmLanguage.json   # TextMate grammar
└── language-configuration.json # Language rules
```

## Updating WASM Artifacts

Place the compiled files here:

- [wasm/lsp-parser.wasm](wasm/lsp-parser.wasm)
- [wasm/wasm_exec.js](wasm/wasm_exec.js)

Recommended update command:

```bash
npm run update:wasm -- ../..
```

Then rebuild:

```bash
npm run build
```

The build copies from local [wasm](wasm) into `dist/web/wasm`. The backend repo lookup is kept only as a fallback for developer convenience.

## Formatting

Formatting is provided through the WASM-backed LSP server in every environment.

## License

Apache License 2.0 — See LICENSE file

## Related

- [Grafana Alloy](https://github.com/grafana/alloy)
- [LSP Server Source](../../)
