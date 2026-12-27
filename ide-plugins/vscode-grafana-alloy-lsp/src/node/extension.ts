import * as path from 'path';
import * as fs from 'fs';
import * as vscode from 'vscode';
import {
	LanguageClient,
	LanguageClientOptions,
	ServerOptions,
	TransportKind,
} from 'vscode-languageclient/node';
import { getBaseClientOptions, registerCommonCommands } from '../common/client';

let client: LanguageClient | undefined;
let outputChannel: vscode.OutputChannel | undefined;
const extensionLogFile = process.env.ALLOY_EXTENSION_LOG_FILE;

function log(message: string): void {
	const line = `[lsp-grafana-alloy] ${message}`;
	if (outputChannel) {
		outputChannel.appendLine(line);
	}
	if (extensionLogFile) {
		try {
			fs.appendFileSync(extensionLogFile, `${line}\n`, 'utf8');
		} catch {
			// Best-effort file logging; keep extension behavior unchanged on I/O errors.
		}
	}
}

export async function activate(context: vscode.ExtensionContext): Promise<void> {
	outputChannel = vscode.window.createOutputChannel('Grafana Alloy LSP');
	context.subscriptions.push(outputChannel);
	log('Activation started (desktop/node runtime, WASM backend).');

	const serverModule = path.join(context.extensionPath, 'dist', 'node', 'wasm-lsp-server.js');
	const wasmDir = path.join(context.extensionPath, 'dist', 'web', 'wasm');
	const lspDebug = process.env.ALLOY_LSP_DEBUG ?? '1';
	log(`Server module: ${serverModule}`);
	log(`WASM dir: ${wasmDir}`);
	log(`LSP bridge debug logging: ${lspDebug}`);

	const serverOptions: ServerOptions = {
		run: {
			command: process.execPath,
			args: [serverModule],
			transport: TransportKind.stdio,
			options: {
				env: {
					...process.env,
					ALLOY_WASM_DIR: wasmDir,
					ALLOY_LSP_DEBUG: lspDebug,
				},
			},
		},
		debug: {
			command: process.execPath,
			args: [serverModule],
			transport: TransportKind.stdio,
			options: {
				env: {
					...process.env,
					ALLOY_WASM_DIR: wasmDir,
					ALLOY_LSP_DEBUG: lspDebug,
				},
			},
		},
	};

	const clientOptions: LanguageClientOptions = getBaseClientOptions(outputChannel);

	client = new LanguageClient('alloyLsp', 'Alloy Language Server', serverOptions, clientOptions);

	registerCommonCommands(context, outputChannel);

	try {
		await client.start();
		log('Language client started successfully.');
		log('LSP server initialized.');
	} catch (err) {
		log(`Language client failed to start: ${String(err)}`);
		outputChannel.show(true);
		throw err;
	}
}

export async function deactivate(): Promise<void> {
	if (client) {
		await client.stop();
		client = undefined;
	}
}
