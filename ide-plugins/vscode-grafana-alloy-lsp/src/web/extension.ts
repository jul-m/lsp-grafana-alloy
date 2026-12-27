import * as vscode from 'vscode';
import {
	LanguageClient,
	LanguageClientOptions,
} from 'vscode-languageclient/browser';
import { getBaseClientOptions, registerCommonCommands } from '../common/client';

type WorkerConstructor = {
	new (scriptUrl: string, options?: { name?: string }): unknown;
};

type WorkerLike = {
	terminate: () => void;
	postMessage?: (message: unknown) => void;
};

let client: LanguageClient | undefined;
let outputChannel: vscode.OutputChannel | undefined;
let worker: WorkerLike | undefined;

function log(message: string): void {
	if (outputChannel) {
		outputChannel.appendLine(`[lsp-grafana-alloy:web] ${message}`);
	}
}

function createWorkerWithAssetBase(workerCtor: WorkerConstructor, scriptUrl: string, assetBaseUrl: string): unknown {
	const workerName = `alloy-asset-base:${encodeURIComponent(assetBaseUrl)}`;

	try {
		return new workerCtor(scriptUrl, { name: workerName });
	} catch {
		// Some hosts only support the single-argument Worker constructor.
		return new workerCtor(scriptUrl);
	}
}

function postWorkerBootstrapConfig(workerInstance: unknown, assetBaseUrl: string): void {
	const maybeWorker = workerInstance as WorkerLike;
	if (typeof maybeWorker.postMessage !== 'function') {
		return;
	}

	maybeWorker.postMessage({
		__alloyWorkerConfig: {
			assetBaseUrl,
		},
	});
}

export async function activate(context: vscode.ExtensionContext) {
	outputChannel = vscode.window.createOutputChannel('Grafana Alloy LSP (Web)');
	context.subscriptions.push(outputChannel);
	log('Activation started (web runtime, WASM backend).');

	try {
		const workerUri = vscode.Uri.joinPath(
			context.extensionUri,
			'dist',
			'web',
			'wasm-lsp-worker.js'
		);
		const wasmUri = vscode.Uri.joinPath(
			context.extensionUri,
			'dist',
			'web',
			'wasm',
			'lsp-parser.wasm'
		);

		// Validate artifacts first to surface actionable errors early.
		await vscode.workspace.fs.stat(workerUri);
		const wasmStat = await vscode.workspace.fs.stat(wasmUri);
		log(`WASM module discovered (${wasmStat.size} bytes).`);

		const workerCtor = (globalThis as { Worker?: { new (scriptUrl: string): unknown } }).Worker;
		if (!workerCtor) {
			throw new Error('Web Worker runtime is unavailable in this host.');
		}

		const workerAssetBaseUri = vscode.Uri.joinPath(
			context.extensionUri,
			'dist',
			'web'
		).toString(true);

		const startedWorker = createWorkerWithAssetBase(
			workerCtor as WorkerConstructor,
			workerUri.toString(true),
			workerAssetBaseUri
		);
		postWorkerBootstrapConfig(startedWorker, workerAssetBaseUri);
		worker = startedWorker as WorkerLike;
		log(`Web worker started from ${workerUri.toString(true)}.`);

		const clientOptions: LanguageClientOptions = getBaseClientOptions(outputChannel);
		client = new LanguageClient(
			'alloyLspWeb',
			'Alloy Language Server (Web)',
			clientOptions,
			startedWorker as any
		);

		registerCommonCommands(context, outputChannel);

		await client.start();
		log('Language client started successfully in web runtime.');
	} catch (err) {
		if (worker) {
			worker.terminate();
			worker = undefined;
		}
		if (client) {
			try {
				await client.stop();
			} catch {
				// Ignore stop errors while client is still transitioning after a startup failure.
			}
			client = undefined;
		}

		outputChannel?.show(true);
		vscode.window.showErrorMessage(`Error initializing Alloy LSP (Web): ${err}`);
		throw err;
	}
}

export async function deactivate() {
	if (client) {
		await client.stop();
		client = undefined;
	}
	if (worker) {
		worker.terminate();
		worker = undefined;
	}
}
