# Changelog

All notable changes to this project are documented in this file. The language server and the VS Code extension share
one version number.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.6.2] - 2026-12-27

### Changed

- Modules written in an `import.string` raw string are checked, completed and navigable like `import.file` modules.

### Security

- Update `golang.org/x/crypto` and `golang.org/x/net`, used by the native server.

### Fixed

- Errors, symbols and quick fixes point to the right place on lines that contain accented characters or emoji.
- Reference counts no longer include references quoted in strings or comments, and are computed at once instead of
  taking seconds on large files.
- With Windows line endings, errors at the end of a line and their quick fixes no longer land after the line break.

## [0.6.1] - 2026-12-27

### Changed

- The VS Code extension is bundled: the package holds about 15 files instead of more than 300.

### Fixed

- Quick fixes are offered for mistyped argument names, including those of custom components, and only for names close
  to the mistake.
- Errors underline the whole argument name.
- Exports and module arguments are suggested while a value is still missing.

## [0.6.0] - 2026-12-27

### Changed

- Components, arguments and documentation updated to Alloy v1.23.0.

## [0.5.0] - 2026-12-27

### Changed

- Documents are analyzed about eight times faster while typing.

## [0.4.1] - 2026-12-27

### Changed

- Arguments, blocks, types and requirements now come from Alloy's Go types instead of its documentation. This adds
  more than 1,800 arguments and blocks that were missing, and removes those that Alloy does not accept.
- Connecting a receiver of the wrong kind, such as logs sent to a metrics input, is reported.

### Fixed

- Valid configurations are no longer rejected: 77 of the 199 configurations shipped with Alloy showed false errors.
  They were caused by missing components, arguments and blocks, functions such as `array.concat`, indexed or computed
  values, comments inside lists, dotted text inside strings, and components inside `foreach`.
- The extension declares the VS Code version it really needs: 1.82 or later.

## [0.4.0] - 2026-12-27

First public release, based on Alloy v1.22.0.

### Added

- Language server for Grafana Alloy: diagnostics, completion, hover, navigation, document symbols, code lenses, quick
  fixes and formatting. Available as native builds for Linux, macOS and Windows, and as WebAssembly.
- Custom components: `declare` blocks and modules imported with `import.file` are resolved across files, following
  Alloy's scoping rules, and refreshed when a module changes.
- VS Code extension, packaged as a VSIX. It replaces the unpublished builds with the
  `grafana.vscode-grafana-alloy-lsp` identifier, which must be uninstalled first.

[Unreleased]: https://github.com/jul-m/lsp-grafana-alloy/compare/v0.6.2...HEAD
[0.6.2]: https://github.com/jul-m/lsp-grafana-alloy/releases/tag/v0.6.2
[0.6.1]: https://github.com/jul-m/lsp-grafana-alloy/releases/tag/v0.6.1
[0.6.0]: https://github.com/jul-m/lsp-grafana-alloy/releases/tag/v0.6.0
[0.5.0]: https://github.com/jul-m/lsp-grafana-alloy/releases/tag/v0.5.0
[0.4.1]: https://github.com/jul-m/lsp-grafana-alloy/releases/tag/v0.4.1
[0.4.0]: https://github.com/jul-m/lsp-grafana-alloy/releases/tag/v0.4.0
