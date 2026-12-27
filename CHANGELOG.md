# Changelog

All notable changes to this project are documented in this file. The language server and the VS Code extension share
one version number.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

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

[Unreleased]: https://github.com/jul-m/lsp-grafana-alloy/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/jul-m/lsp-grafana-alloy/releases/tag/v0.4.0
