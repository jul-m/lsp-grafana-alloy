const path = require('path');

const languageServerTypes = path.join(__dirname, 'node_modules/vscode-languageserver-types/lib/esm/main.js');

// Bundles the files compiled by tsc in place, so that the package does not ship node_modules.
function bundle(target, directory, entries) {
  const root = path.resolve(__dirname, 'dist', directory);
  return {
    mode: 'production',
    target,
    entry: Object.fromEntries(entries.map((name) => [name, path.join(root, `${name}.js`)])),
    output: {
      filename: '[name].js',
      path: root,
      libraryTarget: 'commonjs2',
    },
    externals: { vscode: 'commonjs vscode' },
    // The default UMD build uses a require() that webpack cannot follow.
    resolve: { alias: { 'vscode-languageserver-types$': languageServerTypes } },
    performance: { hints: false },
  };
}

module.exports = [
  bundle('webworker', 'web', ['extension']),
  bundle('node', 'node', ['extension', 'wasm-lsp-server']),
];
