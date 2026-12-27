type JsonRpcMessage = Record<string, unknown>;

type WorkerBootstrapConfigMessage = {
	__alloyWorkerConfig?: {
		assetBaseUrl?: string;
	};
};

type GoRuntime = {
	importObject: Record<string, unknown>;
	run(instance: unknown): Promise<void>;
};

type WasmGlobals = {
	Go?: new () => GoRuntime;
	alloyLspHandleMessage?: (payload: string) => string;
	alloyLspDrainNotifications?: () => string;
};

declare const self: {
	location: { href: string };
	name?: string;
	postMessage: (message: unknown) => void;
	onmessage: ((event: { data: unknown }) => void) | null;
};

declare function importScripts(...urls: string[]): void;
declare function fetch(input: string): Promise<{
	ok: boolean;
	status: number;
	statusText: string;
	arrayBuffer: () => Promise<ArrayBuffer>;
}>;

declare const WebAssembly: {
	instantiate: (
		bytes: ArrayBuffer,
		importObject: Record<string, unknown>
	) => Promise<{ instance: unknown }>;
};

const pendingMessages: unknown[] = [];
let initialized = false;
let initError: string | undefined;
let bootstrapStarted = false;
let workerAssetBaseOverride = '';
const workerAssetBaseNamePrefix = 'alloy-asset-base:';

function hasOwn(obj: object, key: string): boolean {
	return Object.prototype.hasOwnProperty.call(obj, key);
}

function ensureJsonRpcFields(message: JsonRpcMessage): JsonRpcMessage | undefined {
	const hasMethod = typeof message.method === 'string';
	const hasId = hasOwn(message, 'id');
	const hasResult = hasOwn(message, 'result');
	const hasError = hasOwn(message, 'error');

	if (hasId && !hasResult && !hasError) {
		message.result = null;
	}

	if (!hasMethod && !hasId) {
		return undefined;
	}

	if (typeof message.jsonrpc !== 'string') {
		message.jsonrpc = '2.0';
	}

	return message;
}

function postJsonRpc(message: unknown): void {
	if (!message || typeof message !== 'object' || Array.isArray(message)) {
		return;
	}

	const rpc = ensureJsonRpcFields(message as JsonRpcMessage);
	if (!rpc) {
		return;
	}

	self.postMessage(rpc);
}

function writePayload(payloadText: string): void {
	if (!payloadText) {
		return;
	}

	const parsed = JSON.parse(payloadText) as unknown;
	if (Array.isArray(parsed)) {
		for (const item of parsed) {
			postJsonRpc(item);
		}
		return;
	}

	postJsonRpc(parsed);
}

function respondInitError(rawMessage: unknown): void {
	if (!rawMessage || typeof rawMessage !== 'object' || Array.isArray(rawMessage)) {
		return;
	}

	const message = rawMessage as JsonRpcMessage;
	if (!hasOwn(message, 'id')) {
		return;
	}

	self.postMessage({
		jsonrpc: '2.0',
		id: message.id,
		error: {
			code: -32603,
			message: `Alloy WASM web worker initialization failed: ${initError ?? 'unknown error'}`,
		},
	});
}

function processSingleMessage(rawMessage: unknown): void {
	if (initError) {
		respondInitError(rawMessage);
		return;
	}

	const globals = globalThis as unknown as WasmGlobals;
	if (typeof globals.alloyLspHandleMessage !== 'function') {
		return;
	}

	const responseText = globals.alloyLspHandleMessage(JSON.stringify(rawMessage));
	if (responseText && responseText !== 'null') {
		writePayload(responseText);
	}

	if (typeof globals.alloyLspDrainNotifications === 'function') {
		const notificationsText = globals.alloyLspDrainNotifications();
		if (notificationsText && notificationsText !== '[]') {
			writePayload(notificationsText);
		}
	}
}

function processIncomingMessage(rawMessage: unknown): void {
	if (Array.isArray(rawMessage)) {
		for (const message of rawMessage) {
			processSingleMessage(message);
		}
		return;
	}

	processSingleMessage(rawMessage);
}

function flushPendingMessages(): void {
	while (pendingMessages.length > 0) {
		const message = pendingMessages.shift();
		processIncomingMessage(message);
	}
}

function sanitizeWorkerHref(href: string): string {
	const hashIndex = href.indexOf('#');
	if (hashIndex >= 0) {
		href = href.slice(0, hashIndex);
	}

	const queryIndex = href.indexOf('?');
	if (queryIndex >= 0) {
		href = href.slice(0, queryIndex);
	}

	return href;
}

function unwrapBlobUrl(url: string): string {
	let out = url;
	while (out.startsWith('blob:')) {
		out = out.slice('blob:'.length);
	}
	return out;
}

function workerAssetBaseFromName(): string {
	if (typeof self.name !== 'string') {
		return '';
	}

	if (!self.name.startsWith(workerAssetBaseNamePrefix)) {
		return '';
	}

	const encoded = self.name.slice(workerAssetBaseNamePrefix.length);
	if (!encoded) {
		return '';
	}

	try {
		return decodeURIComponent(encoded);
	} catch {
		return encoded;
	}
}

function applyWorkerConfig(rawMessage: unknown): boolean {
	if (!rawMessage || typeof rawMessage !== 'object' || Array.isArray(rawMessage)) {
		return false;
	}

	const cfgMessage = rawMessage as WorkerBootstrapConfigMessage;
	const configuredBase = cfgMessage.__alloyWorkerConfig?.assetBaseUrl;
	if (typeof configuredBase !== 'string' || configuredBase.trim() === '') {
		return false;
	}

	workerAssetBaseOverride = configuredBase.trim();
	return true;
}

function completeBootstrapSuccess(): void {
	initialized = true;
	flushPendingMessages();
}

function completeBootstrapFailure(err: unknown): void {
	initError = String(err);
	initialized = true;
	flushPendingMessages();
	console.error('[lsp-grafana-alloy:web-worker] initialization failed', err);
}

function startBootstrapIfNeeded(): void {
	if (bootstrapStarted) {
		return;
	}

	bootstrapStarted = true;
	void bootstrapWasm()
		.then(() => {
			completeBootstrapSuccess();
		})
		.catch((err) => {
			completeBootstrapFailure(err);
		});
}

function asDirectoryBase(baseUrl: string): string {
	if (baseUrl.endsWith('/')) {
		return baseUrl;
	}
	return `${baseUrl}/`;
}

function resolveWorkerAssetUrl(relativePath: string): string {
	const normalizedRelativePath = relativePath.replace(/^\.?\//, '');
	const configuredBase = workerAssetBaseOverride || workerAssetBaseFromName();
	if (configuredBase) {
		const unwrappedNamedBase = unwrapBlobUrl(sanitizeWorkerHref(configuredBase));
		try {
			return unwrapBlobUrl(new URL(normalizedRelativePath, asDirectoryBase(unwrappedNamedBase)).toString());
		} catch {
			// Fall through to location-based resolution.
		}
	}

	const href = typeof self.location?.href === 'string' ? self.location.href : '';

	if (!href) {
		return `./${normalizedRelativePath}`;
	}

	const sanitizedHref = sanitizeWorkerHref(href);
	const unwrappedBaseHref = unwrapBlobUrl(sanitizedHref);

	try {
		return unwrapBlobUrl(new URL(normalizedRelativePath, unwrappedBaseHref).toString());
	} catch {
		const slashIndex = unwrappedBaseHref.lastIndexOf('/');
		if (slashIndex >= 0) {
			return unwrapBlobUrl(`${unwrappedBaseHref.slice(0, slashIndex + 1)}${normalizedRelativePath}`);
		}
		return `./${normalizedRelativePath}`;
	}
}

async function waitForExports(globals: WasmGlobals, timeoutMs: number): Promise<void> {
	const startedAt = Date.now();
	while (typeof globals.alloyLspHandleMessage !== 'function') {
		if (Date.now() - startedAt > timeoutMs) {
			throw new Error('Timed out waiting for alloyLspHandleMessage export');
		}
		await new Promise((resolve) => setTimeout(resolve, 20));
	}

	if (typeof globals.alloyLspDrainNotifications !== 'function') {
		throw new Error('alloyLspDrainNotifications export is unavailable');
	}
}

async function bootstrapWasm(): Promise<void> {
	const wasmExecUrl = resolveWorkerAssetUrl('wasm/wasm_exec.js');
	const wasmUrl = resolveWorkerAssetUrl('wasm/lsp-parser.wasm');

	importScripts(wasmExecUrl);

	const globals = globalThis as unknown as WasmGlobals;
	if (typeof globals.Go !== 'function') {
		throw new Error('Go runtime is unavailable after loading wasm_exec.js');
	}

	const go = new globals.Go();
	const wasmResponse = await fetch(wasmUrl);
	if (!wasmResponse.ok) {
		throw new Error(`Failed to load lsp-parser.wasm (${wasmResponse.status} ${wasmResponse.statusText})`);
	}

	const wasmBytes = await wasmResponse.arrayBuffer();
	const wasmResult = await WebAssembly.instantiate(wasmBytes, go.importObject);
	void go.run(wasmResult.instance).catch((err) => {
		console.error('[lsp-grafana-alloy:web-worker] go.run failed', err);
	});

	await waitForExports(globals, 5000);
}

self.onmessage = (event: { data: unknown }) => {
	if (applyWorkerConfig(event.data)) {
		return;
	}

	if (!initialized) {
		pendingMessages.push(event.data);
		startBootstrapIfNeeded();
		return;
	}

	processIncomingMessage(event.data);
};
