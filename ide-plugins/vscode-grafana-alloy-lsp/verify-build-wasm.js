#!/usr/bin/env node

// Smoke test to verify WASM-only extension structure

const fs = require('fs');
const path = require('path');

const checks = [
  {
    name: 'package.json exists and is valid',
    check: () => {
      const pkg = JSON.parse(fs.readFileSync('package.json', 'utf8'));
      return pkg.name === 'vscode-grafana-alloy-lsp' && pkg.main && pkg.browser;
    }
  },
  {
    name: 'Node runtime compiled',
    check: () => fs.existsSync('dist/node/extension.js')
  },
  {
    name: 'Web runtime compiled',
    check: () => fs.existsSync('dist/web/extension.js')
  },
  {
    name: 'WASM module embedded',
    check: () => fs.existsSync('dist/web/wasm/lsp-parser.wasm')
  },
  {
    name: 'wasm_exec.js embedded',
    check: () => fs.existsSync('dist/web/wasm/wasm_exec.js')
  },
  {
    name: 'WASM service module compiled',
    check: () => fs.existsSync('dist/node/wasm-lsp-server.js')
  },
  {
    name: 'Language configuration file exists',
    check: () => fs.existsSync('language-configuration.json')
  },
  {
    name: 'TextMate grammar exists',
    check: () => fs.existsSync('syntaxes/grafana-alloy.tmLanguage.json')
  },
  {
    name: 'Test files compiled',
    check: () => fs.existsSync('dist/test/runTest.js')
  }
];

console.log('\n=== Alloy LSP Extension Build Verification (WASM-only) ===\n');

let passed = 0;
let failed = 0;

checks.forEach(test => {
  try {
    if (test.check()) {
      console.log(`✅ ${test.name}`);
      passed++;
    } else {
      console.log(`❌ ${test.name} (check returned false)`);
      failed++;
    }
  } catch (err) {
    console.log(`❌ ${test.name} (${err.message})`);
    failed++;
  }
});

console.log(`\n${passed} passed, ${failed} failed\n`);

if (failed > 0) {
  process.exit(1);
}

console.log('✅ All checks passed! Extension is ready for use (WASM-only, no native binaries required).\n');
console.log('Both Node and Web runtimes use the same WASM module for consistent LSP behavior.\n');
console.log('Next steps:');
console.log('  1. Press F5 in VS Code to launch Debug Extension (Desktop with WASM)');
console.log('  2. Or use "Extension (Web)" configuration for web debug (also WASM)\n');
