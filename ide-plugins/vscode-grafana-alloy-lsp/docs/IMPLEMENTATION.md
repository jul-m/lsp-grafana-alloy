# Implementation notes

The extension contains no Alloy logic. It starts the [lsp-grafana-alloy](../../../README.md) server, compiled to
WebAssembly, and connects it to VS Code. One WebAssembly file serves every platform, so there is no native binary
to ship.

## Desktop

`src/node/extension.ts` starts `src/node/wasm-lsp-server.ts` as a child process and talks to it over stdio. That
bridge loads `lsp-parser.wasm` and passes each JSON-RPC message to two functions exported by Go:

- `alloyLspHandleMessage` handles a message and returns the response;
- `alloyLspDrainNotifications` returns the pending notifications, such as diagnostics.

The bridge gives Go a synchronous `fs` implementation so that it can read modules imported with `import.file`. An
asynchronous one would deadlock: Go runs inside a synchronous JavaScript call. Go writes to stdout are sent to
stderr, because stdout carries the JSON-RPC stream.

## Web

`src/web/extension.ts` runs the same WebAssembly file in a Web Worker (`src/web/wasm-lsp-worker.ts`). A test runs
the worker in Node.js, not in a browser, so this path is still experimental. It has no file system access, so only modules open in the editor are
resolved.

## Build output

| Path | Content |
|---|---|
| `wasm/` | Local copy of the server artifacts, refreshed from the repository root (not versioned) |
| `dist/node/` | Desktop extension and bridge |
| `dist/web/` | Bundled web extension, worker, and the WebAssembly file used by both platforms |
| `dist/test/` | Compiled tests, excluded from the VSIX |
