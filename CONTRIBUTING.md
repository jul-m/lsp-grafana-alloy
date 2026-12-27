# Contributing

Issues and pull requests are welcome.

## Reporting a bug

Include the smallest `.alloy` snippet that shows the problem, what you expected, what you got, and the version
of the server (`lsp-server --version`) or of the extension.

## Making a change

1. Put semantic rules (parsing, validation, scopes, types) in `src/internal/parser/`. The protocol adapter in
   `src/internal/lsp/` and the editor clients stay thin.
2. Add a test that fails without your change. Behavior visible to editors is tested in
   `src/internal/lsp/tests/`.
3. Run the checks below. CI runs the same ones.
4. Describe user-visible changes in `CHANGELOG.md`.

```bash
make check test                               # backend
cd ide-plugins/vscode-grafana-alloy-lsp
npm ci
npm test                                      # rebuilds the WASM and runs the tests in VS Code
```

Never edit `src/registry/alloy_generated.go` by hand: run `make generate`. Corrections to the upstream
documentation go in the `src/registry/alloy_custom*.go` files.

## Releasing

1. Set the version in `ide-plugins/vscode-grafana-alloy-lsp/package.json`, run `npm install` there to update the
   lock file, and date the section in `CHANGELOG.md`.
2. Merge, then push a matching tag, for example `v0.4.0`.
3. The release workflow builds everything and creates a draft GitHub release. Review it, then publish it.
