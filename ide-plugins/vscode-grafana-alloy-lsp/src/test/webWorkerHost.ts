// Runs the web worker in Node.js with the few browser APIs it uses, and prints the messages it posts as JSON.
// Usage: node webWorkerHost.js <dist/web directory>

import * as fs from 'fs';
import * as path from 'path';
import * as vm from 'vm';

const webDir = process.argv[2];
const baseUrl = 'https://extension.example/dist/web';

function localFile(url: string): string {
	if (!url.startsWith(`${baseUrl}/`)) {
		throw new Error(`The worker requested an unexpected URL: ${url}`);
	}
	return path.join(webDir, url.slice(baseUrl.length + 1));
}

const scope = globalThis as unknown as Record<string, any>;
const posted: any[] = [];
scope.self = scope;
scope.postMessage = (message: unknown) => posted.push(message);
scope.importScripts = (url: string) => vm.runInThisContext(fs.readFileSync(localFile(url), 'utf8'));
scope.fetch = async (url: string) => {
	const data = fs.readFileSync(localFile(url));
	return { ok: true, arrayBuffer: async () => new Uint8Array(data).buffer };
};

vm.runInThisContext(fs.readFileSync(path.join(webDir, 'wasm-lsp-worker.js'), 'utf8'));

const send = (data: unknown) => scope.onmessage({ data });
send({ __alloyWorkerConfig: { assetBaseUrl: baseUrl } });
send({ jsonrpc: '2.0', id: 1, method: 'initialize', params: { processId: null, rootUri: null, capabilities: {} } });
send({
	jsonrpc: '2.0',
	method: 'textDocument/didOpen',
	params: { textDocument: { uri: 'file:///web.alloy', languageId: 'grafana-alloy', version: 1, text: 'unknown "x" {}\n' } },
});

const deadline = Date.now() + 15000;
const timer = setInterval(() => {
	const published = posted.some((message) => message.method === 'textDocument/publishDiagnostics');
	if (published || posted.some((message) => message.error) || Date.now() > deadline) {
		clearInterval(timer);
		process.stdout.write(JSON.stringify(posted), () => process.exit(0));
	}
}, 20);
