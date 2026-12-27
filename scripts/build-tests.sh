#!/bin/bash
#
# Builds and tests everything, and leaves the files to publish in release/. Run by ci.yml on every
# push and by release.yml, and usable locally.
#
# Requires Go, Node.js and the submodules/alloy submodule; on Linux without a display, xvfb-run.

set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

PLUGIN=ide-plugins/vscode-grafana-alloy-lsp
RELEASE_DIR="$PWD/release"
VERSION=$(node -p "require('./$PLUGIN/package.json').version")
export VERSION

echo "== Backend checks and tests"
make check test

echo "== Generated registry is up to date"
make generate
git diff --exit-code -- src/registry/alloy_generated.go

echo "== Server builds ($VERSION)"
make clean
rm -rf "$RELEASE_DIR"
make cross wasm
cp lsp-parser.wasm wasm_exec.js "$RELEASE_DIR/"

echo "== VS Code extension"
cd "$PLUGIN"
npm ci
npm exec -- vsce package --out "$RELEASE_DIR/vscode-grafana-alloy-lsp-$VERSION.vsix"
npm run verify

# Node gives up on each address after 250 ms by default, which fails the VS Code download on slow links.
run_tests=(node --network-family-autoselection-attempt-timeout=5000 ./dist/test/runTest.js)
if [[ "$(uname)" == Linux && -z "${DISPLAY:-}" ]]; then
	run_tests=(xvfb-run -a "${run_tests[@]}")
fi
"${run_tests[@]}"

cd "$RELEASE_DIR"
shasum -a 256 -- * > SHA256SUMS
echo "== Done: $(ls | wc -l | tr -d ' ') files in release/"
