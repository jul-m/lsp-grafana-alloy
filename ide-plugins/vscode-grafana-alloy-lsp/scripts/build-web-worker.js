#!/usr/bin/env node

// Transpile the web worker with an ESM module target to avoid CommonJS prologue
// (Object.defineProperty(exports, ...)) which breaks in web worker script context.

const fs = require('fs');
const path = require('path');
const ts = require('typescript');

const repoRoot = path.resolve(__dirname, '..');
const inputPath = path.join(repoRoot, 'src', 'web', 'wasm-lsp-worker.ts');
const outDir = path.join(repoRoot, 'dist', 'web');
const outputPath = path.join(outDir, 'wasm-lsp-worker.js');
const sourceMapPath = `${outputPath}.map`;

if (!fs.existsSync(inputPath)) {
	console.error(`[build:web-worker] missing source file: ${inputPath}`);
	process.exit(1);
}

const source = fs.readFileSync(inputPath, 'utf8');
const transpiled = ts.transpileModule(source, {
	compilerOptions: {
		target: ts.ScriptTarget.ES2020,
		module: ts.ModuleKind.ES2020,
		sourceMap: true,
		inlineSources: true,
		removeComments: false,
	},
	fileName: 'wasm-lsp-worker.ts',
});

fs.mkdirSync(outDir, { recursive: true });

let workerJs = transpiled.outputText;
if (transpiled.sourceMapText) {
	const mapFileName = path.basename(sourceMapPath);
	workerJs = workerJs.replace(/\/\/\# sourceMappingURL=.*$/m, `//# sourceMappingURL=${mapFileName}`);
	fs.writeFileSync(sourceMapPath, transpiled.sourceMapText, 'utf8');
}

fs.writeFileSync(outputPath, workerJs, 'utf8');
console.log(`[build:web-worker] wrote ${outputPath}`);
