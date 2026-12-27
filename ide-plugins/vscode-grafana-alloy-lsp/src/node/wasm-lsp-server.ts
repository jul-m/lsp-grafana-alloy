import * as fs from 'fs';
import * as path from 'path';
import * as vm from 'vm';
import { StreamMessageReader, StreamMessageWriter } from 'vscode-jsonrpc/node';
import type { Message } from 'vscode-jsonrpc';

declare const WebAssembly: any;

type WasmGlobals = {
	Go: new () => {
		importObject: any;
		run(instance: any): Promise<void>;
	};
	alloyLspHandleMessage: (payload: string) => string;
	alloyLspDrainNotifications: () => string;
};

type JsonRpcMessage = Record<string, unknown>;

const bridgeLogFile = process.env.ALLOY_LSP_LOG_FILE;

function stderrLog(message: string): void {
	const line = `[lsp-grafana-alloy-wasm-server] ${message}`;
	process.stderr.write(`${line}\n`);
	if (bridgeLogFile) {
		try {
			fs.appendFileSync(bridgeLogFile, `${line}\n`, 'utf8');
		} catch {
			// Keep bridge operational even if file logging fails.
		}
	}
}

function isTruthyEnv(value: string | undefined): boolean {
	if (!value) {
		return false;
	}
	switch (value.trim().toLowerCase()) {
	case '1':
	case 'true':
	case 'yes':
	case 'on':
		return true;
	default:
		return false;
	}
}

const debugEnabled = isTruthyEnv(process.env.ALLOY_LSP_DEBUG);

function safeStringify(value: unknown): string {
	try {
		return JSON.stringify(value);
	} catch (err) {
		return `"<unserializable:${String(err)}>"`;
	}
}

function classifyJsonRpcMessage(message: JsonRpcMessage): string {
	const hasId = Object.prototype.hasOwnProperty.call(message, 'id');
	const hasMethod = typeof message.method === 'string';
	const hasResult = Object.prototype.hasOwnProperty.call(message, 'result');
	const hasError = Object.prototype.hasOwnProperty.call(message, 'error');

	if (hasMethod && hasId) {
		return 'request';
	}
	if (hasMethod) {
		return 'notification';
	}
	if (hasResult || hasError) {
		return 'response';
	}
	return 'message';
}

function debugLog(direction: 'IDE->LSP' | 'LSP->IDE', message: unknown): void {
	if (!debugEnabled) {
		return;
	}
	const payload = message && typeof message === 'object' && !Array.isArray(message)
		? message as JsonRpcMessage
		: { raw: message };
	const kind = classifyJsonRpcMessage(payload);
	const stamp = new Date().toISOString();
	stderrLog(`[DEBUG] ${stamp} ${direction} ${kind} ${safeStringify(payload)}`);
}

function getWasmDir(): string {
	const fromEnv = process.env.ALLOY_WASM_DIR;
	if (fromEnv) {
		return fromEnv;
	}
	return path.resolve(process.cwd(), 'dist', 'web', 'wasm');
}

// wasm_exec.js only installs a stub `fs` (every call fails with ENOSYS) when none is defined, which
// prevents the backend from reading imported modules from disk. Expose the real filesystem, with
// callbacks invoked synchronously: LSP requests enter Go through a synchronous JS call, so an
// asynchronous fs callback could never be delivered while Go waits for it. Go's stdout/stderr writes
// stay off fd 1, which carries the JSON-RPC stream.
function installGoFileSystem(): void {
	const syncFs = fs as unknown as Record<string, (...args: unknown[]) => unknown>;
	const goFs: Record<string, unknown> = { constants: fs.constants };
	const callbackMethods = [
		'open', 'close', 'read', 'fstat', 'stat', 'lstat', 'readdir', 'readlink',
		'mkdir', 'rmdir', 'unlink', 'rename', 'ftruncate', 'truncate', 'fsync',
		'chmod', 'fchmod', 'chown', 'fchown', 'lchown', 'link', 'symlink', 'utimes',
	];
	for (const name of callbackMethods) {
		const impl = syncFs[`${name}Sync`];
		if (typeof impl !== 'function') {
			continue;
		}
		goFs[name] = (...args: unknown[]) => {
			const callback = args.pop() as (err: unknown, result?: unknown) => void;
			let result: unknown;
			try {
				result = impl(...args);
			} catch (err) {
				callback(err);
				return;
			}
			callback(null, result);
		};
	}
	goFs.writeSync = (fd: number, ...rest: unknown[]) =>
		syncFs.writeSync(fd === 1 ? 2 : fd, ...rest);
	goFs.write = (fd: number, buf: Uint8Array, offset: number, length: number, position: number | null, callback: (err: unknown, written?: unknown) => void) => {
		try {
			callback(null, syncFs.writeSync(fd === 1 ? 2 : fd, buf, offset, length, position));
		} catch (err) {
			callback(err);
		}
	};
	(globalThis as Record<string, unknown>).fs = goFs;
}

async function bootstrapWasm(globals: WasmGlobals): Promise<void> {
	const wasmDir = getWasmDir();
	const wasmExecPath = path.join(wasmDir, 'wasm_exec.js');
	const wasmPath = path.join(wasmDir, 'lsp-parser.wasm');

	if (!fs.existsSync(wasmExecPath) || !fs.existsSync(wasmPath)) {
		throw new Error(`Missing WASM assets in ${wasmDir}`);
	}

	installGoFileSystem();

	const wasmExecCode = fs.readFileSync(wasmExecPath, 'utf8');
	vm.runInThisContext(wasmExecCode, { filename: wasmExecPath });

	if (typeof globals.Go !== 'function') {
		throw new Error('Go runtime is unavailable after loading wasm_exec.js');
	}

	const go = new globals.Go();
	const wasmBin = fs.readFileSync(wasmPath);
	const result = await WebAssembly.instantiate(wasmBin, go.importObject);
	void go.run(result.instance).catch((err) => {
		stderrLog(`go.run failed: ${String(err)}`);
	});

	const start = Date.now();
	while (typeof globals.alloyLspHandleMessage !== 'function') {
		if (Date.now() - start > 5000) {
			throw new Error('Timed out waiting for alloyLspHandleMessage export');
		}
		await new Promise((resolve) => setTimeout(resolve, 20));
	}

	if (typeof globals.alloyLspDrainNotifications !== 'function') {
		throw new Error('alloyLspDrainNotifications export is unavailable');
	}

	stderrLog('WASM bridge ready');
	if (debugEnabled) {
		stderrLog('DEBUG logging enabled (ALLOY_LSP_DEBUG=1): full IDE<->LSP JSON-RPC payloads will be logged');
	}
}

async function main(): Promise<void> {
	const globals = globalThis as unknown as WasmGlobals;
	await bootstrapWasm(globals);

	const reader = new StreamMessageReader(process.stdin);
	const writer = new StreamMessageWriter(process.stdout);

	const writeIfJsonRpc = (message: unknown): void => {
		if (!message || typeof message !== 'object' || Array.isArray(message)) {
			return;
		}

		const obj = message as JsonRpcMessage;
		const hasMethod = typeof obj.method === 'string';
		const hasId = Object.prototype.hasOwnProperty.call(obj, 'id');
		const hasResult = Object.prototype.hasOwnProperty.call(obj, 'result');
		const hasError = Object.prototype.hasOwnProperty.call(obj, 'error');

		if (hasId && !hasResult && !hasError) {
			// WASM endpoint may omit null result because of JSON omitempty; fix to strict JSON-RPC.
			obj.result = null;
		}

		if (!hasMethod && !hasId) {
			return;
		}

		if (typeof obj.jsonrpc !== 'string') {
			obj.jsonrpc = '2.0';
		}

		debugLog('LSP->IDE', obj);

		writer.write(obj as unknown as Message);
	};

	const writePayload = (payloadText: string): void => {
		if (!payloadText) {
			return;
		}

		const parsed = JSON.parse(payloadText) as unknown;
		if (Array.isArray(parsed)) {
			for (const item of parsed) {
				writeIfJsonRpc(item);
			}
			return;
		}

		writeIfJsonRpc(parsed);
	};

	reader.listen((message) => {
		try {
			debugLog('IDE->LSP', message);
			const responseText = globals.alloyLspHandleMessage(JSON.stringify(message));
			if (responseText && responseText !== 'null') {
				writePayload(responseText);
			}

			const notificationsText = globals.alloyLspDrainNotifications();
			if (notificationsText && notificationsText !== '[]') {
				writePayload(notificationsText);
			}
		} catch (err) {
			stderrLog(`Bridge error: ${String(err)}`);
		}
	});

	stderrLog('Listening on stdio');
}

main().catch((err) => {
	stderrLog(`Fatal error: ${String(err)}`);
	process.exit(1);
});
