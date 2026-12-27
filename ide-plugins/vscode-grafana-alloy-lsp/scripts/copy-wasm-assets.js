#!/usr/bin/env node

const fs = require('fs');
const path = require('path');

const repoRoot = path.resolve(__dirname, '..');
const sourceDir = path.join(repoRoot, 'wasm');
const outDir = path.join(repoRoot, 'dist', 'web', 'wasm');

const candidates = [
  {
    wasm: path.join(sourceDir, 'lsp-parser.wasm'),
    exec: path.join(sourceDir, 'wasm_exec.js'),
    label: 'local wasm/ folder (canonical source)',
  },
  {
    wasm: path.resolve(repoRoot, '..', '..', 'lsp-parser.wasm'),
    exec: path.resolve(repoRoot, '..', '..', 'wasm_exec.js'),
    label: 'backend repo root, ../.. (fallback only)',
  },
];

function exists(p) {
  try {
    fs.accessSync(p, fs.constants.R_OK);
    return true;
  } catch {
    return false;
  }
}

function ensureDir(dir) {
  fs.mkdirSync(dir, { recursive: true });
}

function copyFile(src, dst) {
  fs.copyFileSync(src, dst);
}

function main() {
  const source = candidates.find((c) => exists(c.wasm) && exists(c.exec));

  if (!source) {
    console.error('[copy:wasm] Missing WASM artifacts. Expected one of:');
    for (const c of candidates) {
      console.error(`  - ${c.label}`);
      console.error(`    ${c.wasm}`);
      console.error(`    ${c.exec}`);
    }
    process.exit(1);
  }

  ensureDir(outDir);

  const wasmOut = path.join(outDir, 'lsp-parser.wasm');
  const execOut = path.join(outDir, 'wasm_exec.js');

  copyFile(source.wasm, wasmOut);
  copyFile(source.exec, execOut);

  console.log(`[copy:wasm] Copied from ${source.label}`);
  console.log(`[copy:wasm] Canonical source directory: ${sourceDir}`);
  console.log(`[copy:wasm] ${wasmOut}`);
  console.log(`[copy:wasm] ${execOut}`);
}

main();
