#!/usr/bin/env node

const fs = require('fs');
const path = require('path');
const { spawnSync } = require('child_process');

const repoRoot = path.resolve(__dirname, '..');
const targetDir = path.join(repoRoot, 'wasm');

function exists(filePath) {
  try {
    fs.accessSync(filePath, fs.constants.R_OK);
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

function runCommand(command, args, cwd) {
  const result = spawnSync(command, args, {
    cwd,
    stdio: 'inherit',
    env: process.env,
  });
  if (result.error) {
    throw result.error;
  }
  if (result.status !== 0) {
    throw new Error(`${command} ${args.join(' ')} failed with code ${result.status}`);
  }
}

function runCommandCapture(command, args, cwd) {
  const result = spawnSync(command, args, {
    cwd,
    encoding: 'utf8',
    env: process.env,
  });
  if (result.error) {
    throw result.error;
  }
  if (result.status !== 0) {
    throw new Error(`${command} ${args.join(' ')} failed with code ${result.status}`);
  }
  return String(result.stdout || '').trim();
}

function ensureWasmBuilt(sourceRoot) {
  const skipBuild = String(process.env.ALLOY_LSP_SKIP_WASM_BUILD || '').toLowerCase();
  if (skipBuild === '1' || skipBuild === 'true' || skipBuild === 'yes') {
    console.log('[update:wasm] Skipping WASM rebuild (ALLOY_LSP_SKIP_WASM_BUILD set).');
    return;
  }

  const makefile = path.join(sourceRoot, 'Makefile');
  if (exists(makefile)) {
    console.log('[update:wasm] Building WASM via make wasm...');
    runCommand('make', ['wasm'], sourceRoot);
    return;
  }

  console.log('[update:wasm] No Makefile found, trying direct Go WASM build...');
  runCommand('go', ['build', '-o', 'lsp-parser.wasm', './src/cmd/lsp-wasm/'], sourceRoot);
  const goRoot = runCommandCapture('go', ['env', 'GOROOT'], sourceRoot);
  const wasmExecSource = path.join(goRoot, 'lib', 'wasm', 'wasm_exec.js');
  const wasmExecTarget = path.join(sourceRoot, 'wasm_exec.js');
  if (!exists(wasmExecSource)) {
    throw new Error(`[update:wasm] Missing wasm_exec.js at ${wasmExecSource}`);
  }
  copyFile(wasmExecSource, wasmExecTarget);
}

function resolveSourceRoot() {
  const arg = process.argv[2];
  if (arg) {
    return path.resolve(process.cwd(), arg);
  }

  if (process.env.ALLOY_LSP_REPO) {
    return path.resolve(process.env.ALLOY_LSP_REPO);
  }

  // Default: the backend repo that contains this plugin under ide-plugins/.
  return path.resolve(repoRoot, '..', '..');
}

function main() {
  const sourceRoot = resolveSourceRoot();

  ensureWasmBuilt(sourceRoot);

  const sourceWasm = path.join(sourceRoot, 'lsp-parser.wasm');
  const sourceExec = path.join(sourceRoot, 'wasm_exec.js');

  if (!exists(sourceWasm) || !exists(sourceExec)) {
    console.error('[update:wasm] Missing source artifacts. Expected:');
    console.error(`  ${sourceWasm}`);
    console.error(`  ${sourceExec}`);
    console.error('[update:wasm] Usage: npm run update:wasm -- ../..');
    process.exit(1);
  }

  ensureDir(targetDir);

  const targetWasm = path.join(targetDir, 'lsp-parser.wasm');
  const targetExec = path.join(targetDir, 'wasm_exec.js');

  copyFile(sourceWasm, targetWasm);
  copyFile(sourceExec, targetExec);

  console.log(`[update:wasm] Source repo: ${sourceRoot}`);
  console.log(`[update:wasm] Wrote ${targetWasm}`);
  console.log(`[update:wasm] Wrote ${targetExec}`);
  console.log('[update:wasm] Next step: npm run build');
}

main();
