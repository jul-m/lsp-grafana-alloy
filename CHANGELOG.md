# Changelog

The language server and the VS Code extension share one version number. This project follows
[Semantic Versioning](https://semver.org/).

## 0.4.0 (unreleased)

### Added

- Custom components: `declare` blocks and modules imported with `import.file` (file or directory) are
  validated, completed, hovered and navigable across files.
- Module scopes: a `declare` body can hold its own imports and nested `declare` blocks, and inherits those of
  its parent.
- Files importing a module are re-checked when it is edited, closed or changed on disk.
- `module_path` constant.
- Continuous integration, and a release workflow that builds native servers, WebAssembly artifacts and the
  VSIX.

### Changed

- The VS Code extension is published under `jul-m` instead of `grafana`. VS Code treats it as a new
  extension: uninstall `grafana.vscode-grafana-alloy-lsp` before installing this version.
- The extension no longer logs every LSP message by default. Set `ALLOY_LSP_DEBUG=1` to restore it.
- Hover text is no longer trusted Markdown, so a module cannot inject `command:` links.
- The server reports its real version.

### Fixed

- The native server builds on Windows again.
- Repeatable blocks added in recent Alloy versions, such as `filter` in `discovery.aws`, are no longer reported
  as duplicates.
- The registry generator builds from a fresh clone.
- `stage.truncate` accepts its `rule` blocks.
- Variadic functions such as `file.path_join` accept several arguments.
- File URIs with escaped characters or a Windows drive letter resolve to the right path.

### Removed

- The `Alloy: Show Formatting Capability Info` command, which had no implementation.
