const path = require('path');
module.exports = {
  mode: 'production',
  target: 'webworker',
  entry: path.resolve(__dirname, 'dist', 'web', 'extension.js'),
  output: {
    filename: 'extension.js',
    path: path.resolve(__dirname, 'dist', 'web'),
    libraryTarget: 'commonjs',
  },
  resolve: {
    extensions: ['.js', '.ts'],
  },
  externals: {
    vscode: 'commonjs vscode',
  },
  performance: {
    maxEntrypointSize: 5242880,
    maxAssetSize: 5242880,
  },
};
