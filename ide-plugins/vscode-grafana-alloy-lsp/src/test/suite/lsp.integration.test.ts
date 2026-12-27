import * as assert from 'assert';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { pathToFileURL } from 'url';
import { ChildProcessWithoutNullStreams, spawn } from 'child_process';
import {
	createMessageConnection,
	MessageConnection,
	StreamMessageReader,
	StreamMessageWriter,
} from 'vscode-jsonrpc/node';

suite('WASM LSP Bridge Integration', () => {
	let child: ChildProcessWithoutNullStreams;
	let connection: MessageConnection;
	let docUri: string;
	let alloyDocument: string;
	let validBasicFilePath: string;
	let complexDocUri: string;
	let complexDocument: string;
	let complexFilePath: string;
	let backendComplexDocUri: string;
	let backendComplexDocument: string;
	let backendComplexFilePath: string;
	let workspaceRoot: string;
	let initializeResponse: any;
	let diagnosticsNotifications: any[];
	let supportsSemanticTokens: boolean;

	function hoverMarkdownValue(response: any): string {
		if (!response || !response.contents) {
			return '';
		}

		const contents = response.contents;
		if (typeof contents === 'string') {
			return contents;
		}

		if (Array.isArray(contents)) {
			const values = contents
				.map((item) => {
					if (typeof item === 'string') {
						return item;
					}
					if (item && typeof item.value === 'string') {
						return item.value;
					}
					return '';
				})
				.filter(Boolean);
			return values.join('\n');
		}

		if (typeof contents.value === 'string') {
			return contents.value;
		}

		return '';
	}

	function completionDocumentationValue(item: any): string {
		if (!item) {
			return '';
		}

		const documentation = item.documentation;
		if (!documentation) {
			return '';
		}

		if (typeof documentation === 'string') {
			return documentation;
		}

		if (typeof documentation.value === 'string') {
			return documentation.value;
		}

		return '';
	}

	function findPositionBySubstring(
		docText: string,
		needle: string,
		charOffset = 0,
		occurrence = 1
	): { line: number; character: number } {
		const lines = docText.split(/\r?\n/);
		let seen = 0;
		for (let line = 0; line < lines.length; line++) {
			const col = lines[line].indexOf(needle);
			if (col < 0) {
				continue;
			}
			seen += 1;
			if (seen === occurrence) {
				return { line, character: Math.max(0, col + charOffset) };
			}
		}
		throw new Error(`Unable to find substring in document: ${needle}`);
	}

	async function sendInitialize(): Promise<void> {
		initializeResponse = await connection.sendRequest('initialize', {
			processId: process.pid,
			rootUri: null,
			capabilities: {},
			clientInfo: {
				name: 'Visual Studio Code',
				version: '1.0.0',
			},
		});
		supportsSemanticTokens = Boolean(initializeResponse?.capabilities?.semanticTokensProvider);
		assert.ok(initializeResponse, 'initialize should return a response');
		await connection.sendNotification('initialized', {});
	}

	async function waitForDiagnostics(uri: string, timeoutMs = 3000): Promise<any> {
		const existing = diagnosticsNotifications.find((d) => d?.uri === uri);
		if (existing) {
			return existing;
		}

		const started = Date.now();
		while (Date.now() - started < timeoutMs) {
			const found = diagnosticsNotifications.find((d) => d?.uri === uri);
			if (found) {
				return found;
			}
			await new Promise((resolve) => setTimeout(resolve, 50));
		}

		throw new Error(`Timed out waiting diagnostics for ${uri}`);
	}

	async function openDocument(): Promise<void> {
		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: docUri,
				languageId: 'alloy',
				version: 1,
				text: alloyDocument,
			},
		});
	}

	async function openComplexDocument(): Promise<void> {
		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: complexDocUri,
				languageId: 'alloy',
				version: 1,
				text: complexDocument,
			},
		});
	}

	async function openBackendComplexDocument(): Promise<void> {
		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: backendComplexDocUri,
				languageId: 'alloy',
				version: 1,
				text: backendComplexDocument,
			},
		});
	}

	setup(async () => {
		workspaceRoot = path.resolve(__dirname, '../../../');
		const serverPath = path.join(workspaceRoot, 'dist', 'node', 'wasm-lsp-server.js');
		const wasmDir = path.join(workspaceRoot, 'dist', 'web', 'wasm');
		validBasicFilePath = path.join(workspaceRoot, 'examples', 'valid-basic.alloy');
		complexFilePath = path.join(workspaceRoot, 'examples', 'complex-config.alloy');
		backendComplexFilePath = path.resolve(__dirname, '../../..', '../../examples/complex-config.alloy');
		assert.ok(fs.existsSync(validBasicFilePath), 'valid-basic.alloy fixture must exist on disk');
		assert.ok(fs.existsSync(complexFilePath), 'complex-config.alloy fixture must exist on disk');
		assert.ok(fs.existsSync(backendComplexFilePath), 'backend complex-config.alloy fixture must exist on disk');
		alloyDocument = fs.readFileSync(validBasicFilePath, 'utf8');
		complexDocument = fs.readFileSync(complexFilePath, 'utf8');
		backendComplexDocument = fs.readFileSync(backendComplexFilePath, 'utf8');
		docUri = pathToFileURL(validBasicFilePath).toString();
		complexDocUri = pathToFileURL(complexFilePath).toString();
		backendComplexDocUri = pathToFileURL(backendComplexFilePath).toString();

		child = spawn(process.execPath, [serverPath], {
			cwd: workspaceRoot,
			env: {
				...process.env,
				ALLOY_WASM_DIR: wasmDir,
			},
			stdio: 'pipe',
		});

		connection = createMessageConnection(
			new StreamMessageReader(child.stdout),
			new StreamMessageWriter(child.stdin)
		);
		diagnosticsNotifications = [];
		connection.onNotification('textDocument/publishDiagnostics', (params) => {
			diagnosticsNotifications.push(params);
		});
		connection.listen();

		await sendInitialize();
		await openDocument();
		await openComplexDocument();
		await openBackendComplexDocument();
	});

	teardown(async () => {
		try {
			await connection.sendRequest('shutdown');
		} catch {
			// ignore on teardown
		}
		try {
			await connection.sendNotification('exit');
		} catch {
			// ignore on teardown
		}
		connection.dispose();
		child.kill();
	});

	test('imported custom components should be validated, hovered and navigable across files', async () => {
		const modulesDir = path.resolve(workspaceRoot, '../..', 'examples', 'modules');
		const mainPath = path.join(modulesDir, 'main.alloy');
		const modulePath = path.join(modulesDir, 'monitoring-tools.alloy');
		assert.ok(fs.existsSync(mainPath) && fs.existsSync(modulePath), 'modules fixtures must exist on disk');
		const mainText = fs.readFileSync(mainPath, 'utf8');
		const moduleText = fs.readFileSync(modulePath, 'utf8');
		const mainUri = pathToFileURL(mainPath).toString();
		const moduleUri = pathToFileURL(modulePath).toString();

		for (const [uri, text] of [[moduleUri, moduleText], [mainUri, mainText]]) {
			await connection.sendNotification('textDocument/didOpen', {
				textDocument: { uri, languageId: 'alloy', version: 1, text },
			});
		}
		const lastDiagnostics = (uri: string) => [...diagnosticsNotifications].reverse().find((n) => n.uri === uri);
		const deadline = Date.now() + 10000;
		while (!(lastDiagnostics(mainUri) && lastDiagnostics(moduleUri)) && Date.now() < deadline) {
			await new Promise((resolve) => setTimeout(resolve, 50));
		}

		for (const uri of [mainUri, moduleUri]) {
			const last = lastDiagnostics(uri);
			assert.ok(last, `diagnostics should be published for ${uri}`);
			assert.deepStrictEqual(
				last.diagnostics.map((d: any) => d.message),
				[],
				`no diagnostics expected for ${uri}`
			);
		}

		const position = findPositionBySubstring(mainText, 'acme.monitoring_tools "default"', 8);
		const hover = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: mainUri },
			position,
		});
		const value = hoverMarkdownValue(hover);
		assert.ok(value.includes('Custom component'), 'hover should describe the custom component');
		assert.ok(value.includes('forward_to'), 'hover should list the module arguments');

		const definition: any = await connection.sendRequest('textDocument/definition', {
			textDocument: { uri: mainUri },
			position,
		});
		const target = Array.isArray(definition) ? definition[0] : definition;
		assert.ok(target && String(target.uri).endsWith('monitoring-tools.alloy'), 'definition should point into the imported module');
	});

	test('modules imported inside a declare should resolve and follow changes on disk', async () => {
		const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'alloy-modules-'));
		try {
			const modulePath = path.join(dir, 'math.alloy');
			const mainUri = pathToFileURL(path.join(dir, 'main.alloy')).toString();
			const text = 'declare "outer" {\n\timport.file "math" {\n\t\tfilename = "math.alloy"\n\t}\n\n\tmath.add "x" {}\n}\n';
			const waitForMessages = async (expected: string[]) => {
				const deadline = Date.now() + 10000;
				let messages: string[] | undefined;
				while (Date.now() < deadline) {
					messages = [...diagnosticsNotifications].reverse().find((n) => n.uri === mainUri)
						?.diagnostics.map((d: any) => d.message);
					if (JSON.stringify(messages) === JSON.stringify(expected)) {
						return;
					}
					await new Promise((resolve) => setTimeout(resolve, 50));
				}
				assert.deepStrictEqual(messages, expected);
			};

			fs.writeFileSync(modulePath, 'declare "add" {}\n');
			await connection.sendNotification('textDocument/didOpen', {
				textDocument: { uri: mainUri, languageId: 'alloy', version: 1, text },
			});
			await waitForMessages([]);

			fs.writeFileSync(modulePath, 'declare "sub" {}\n');
			await connection.sendNotification('workspace/didChangeWatchedFiles', {
				changes: [{ uri: pathToFileURL(modulePath).toString(), type: 2 }],
			});
			await waitForMessages(["unknown component 'add' in module 'math'"]);
		} finally {
			fs.rmSync(dir, { recursive: true, force: true });
		}
	});

	test('imported module should be read from disk when it is not open in the editor', async () => {
		const modulesDir = path.resolve(workspaceRoot, '../..', 'examples', 'modules');
		const mainPath = path.join(modulesDir, 'main.alloy');
		const mainText = fs.readFileSync(mainPath, 'utf8');
		const mainUri = pathToFileURL(mainPath).toString();
		await connection.sendNotification('textDocument/didOpen', {
			textDocument: { uri: mainUri, languageId: 'alloy', version: 1, text: mainText },
		});

		const position = findPositionBySubstring(mainText, 'acme.monitoring_tools "default"', 8);
		const hover = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: mainUri },
			position,
		});
		assert.ok(
			hoverMarkdownValue(hover).includes('Custom component'),
			'the WASM backend must read the imported module from disk (real fs exposed to Go)'
		);
	});

	test('initialize should advertise core LSP capabilities', async () => {
		const capabilities = initializeResponse?.capabilities;
		assert.ok(capabilities, 'initialize response should contain capabilities');
		assert.strictEqual(capabilities?.hoverProvider, true, 'hoverProvider should be enabled');
		assert.strictEqual(
			capabilities?.definitionProvider,
			true,
			'definitionProvider should be enabled'
		);
		assert.strictEqual(
			capabilities?.referencesProvider,
			true,
			'referencesProvider should be enabled'
		);
		assert.strictEqual(
			capabilities?.documentFormattingProvider,
			true,
			'documentFormattingProvider should be enabled'
		);
		assert.ok(
			capabilities?.completionProvider,
			'completionProvider should be present in initialize capabilities'
		);
	});

	test('hover should resolve on nested block content', async () => {
		const nestedPos = findPositionBySubstring(alloyDocument, 'endpoint {', 2);
		const response = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: docUri },
			position: nestedPos,
		});

		assert.notStrictEqual(
			response,
			null,
			'hover returned null on nested block content (expected contextual hover)'
		);
	});

	test('hover should expose structured attribute metadata and Grafana doc link', async () => {
		const position = findPositionBySubstring(
			alloyDocument,
			'url = "http://localhost:9009/api/v1/write"',
			2
		);
		const response = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: docUri },
			position,
		});

		assert.notStrictEqual(response, null, 'hover returned null on url attribute');
		const value = hoverMarkdownValue(response);
		assert.ok(value.length > 0, 'hover markdown content should not be empty');
		assert.ok(value.includes('**Properties**'), 'hover should contain a Properties section');
		assert.ok(value.includes('- Type:'), 'hover should contain Type metadata');
		assert.ok(value.includes('Grafana Alloy Documentation'), 'hover should contain Grafana doc link');
		assert.ok(
			value.includes('/reference/components/prometheus/prometheus.remote_write/'),
			'hover should include prometheus.remote_write documentation URL'
		);
	});

	test('hover on component should include Grafana Alloy documentation link', async () => {
		const position = findPositionBySubstring(alloyDocument, 'prometheus.remote_write "default" {', 3);
		const response = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: docUri },
			position,
		});

		assert.notStrictEqual(response, null, 'hover returned null on component name');
		const value = hoverMarkdownValue(response);
		assert.ok(value.includes('Grafana Alloy Documentation'), 'component hover should include doc link');
		assert.ok(
			value.includes('/reference/components/prometheus/prometheus.remote_write/'),
			'component hover should include prometheus.remote_write documentation URL'
		);
	});

	test('completion should prioritize [] literal for list-typed values after equals', async () => {
		const listUri = 'file:///list-completion-priority.alloy';
		const validText = [
			'prometheus.remote_write "default" {',
			'  endpoint {',
			'    url = "http://localhost:9009/api/v1/write"',
			'  }',
			'}',
			'',
			'prometheus.scrape "main" {',
			'  targets = [{"__address__" = "localhost:9090"}]',
			'  forward_to = [prometheus.remote_write.default.receiver]',
			'}',
			'',
		].join('\n');

		const partialText = validText.replace(
			'  forward_to = [prometheus.remote_write.default.receiver]',
			'  forward_to = '
		);

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: listUri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: listUri, version: 2 },
			contentChanges: [{ text: partialText }],
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: listUri },
			position: { line: 8, character: 15 },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(Array.isArray(items), 'completion items should be an array');
		assert.ok(items.length > 0, 'completion should return at least one item');
		assert.strictEqual(String(items[0]?.label ?? ''), '[]', 'first completion item should be []');
	});

	test('hover should resolve nested stage sub-block docs in complex config', async () => {
		const position = findPositionBySubstring(complexDocument, 'stage.regex {', 7, 1);
		const response = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: complexDocUri },
			position,
		});

		assert.notStrictEqual(response, null, 'hover returned null on nested stage.regex block');
		const value = hoverMarkdownValue(response);
		assert.ok(value.length > 0, 'nested stage block hover should not be empty');
		assert.ok(value.includes('**Properties**'), 'nested stage block hover should contain Properties');
		assert.ok(value.includes('[Block] loki.process / stage.regex'), 'nested stage block hover should show component/block prefix with spaces');
		assert.ok(
			value.toLowerCase().includes('regex') || value.toLowerCase().includes('processing stage'),
			'nested stage block hover should include stage documentation'
		);
	});

	test('hover should show Configuration top-level header for logging', async () => {
		const response = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: complexDocUri },
			position: { line: 0, character: 1 },
		});

		assert.notStrictEqual(response, null, 'hover returned null on top-level logging block');
		const value = hoverMarkdownValue(response);
		assert.ok(
			value.includes('[Configuration] logging') ||
				value.includes('[ConfigBlock] logging') ||
				value.includes('[Configuration Block] logging'),
			'top-level configuration hover should use Configuration/ConfigBlock/Configuration Block kind'
		);
	});

	test('completion should keep top-level context after incomplete trailing block edit', async () => {
		const uri = 'file:///partial-top-level-context.alloy';
		const validText = [
			'prometheus.scrape "default" {',
			'  targets = [{"__address__" = "localhost:9090"}]',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		const incompleteText = validText + 'logging {';
		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri, version: 2 },
			contentChanges: [{ text: incompleteText }],
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri },
			position: { line: 4, character: 0 },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(Array.isArray(items) && items.length > 0, 'completion should return items on incomplete trailing block');
		const labels = items.map((item: any) => String(item?.label ?? ''));
		assert.ok(
			labels.some((label: string) => label.includes('prometheus') || label.includes('logging')),
			`completion should preserve top-level context after incomplete edit, got: ${labels.slice(0, 12).join(', ')}`
		);
	});

	test('completion should not stay stuck in value context after deleting rhs content', async () => {
		const uri = 'file:///stale-value-context.alloy';
		const validText = [
			'loki.source.file "local" {',
			'  targets = ["/var/log/app.log"]',
			'  tail_from_end = false',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		const deletedText = validText.replace('  tail_from_end = false', '  tail_from_end = ');
		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri, version: 2 },
			contentChanges: [{ text: deletedText }],
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri },
			position: { line: 2, character: 2 },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(Array.isArray(items) && items.length > 0, 'completion should return block-level items after rhs deletion');
		const labels = items.map((item: any) => String(item?.label ?? ''));
		assert.ok(
			labels.includes('tail_from_end') || labels.includes('legacy_positions_file') || labels.includes('decompression'),
			`expected block argument suggestions after rhs deletion, got: ${labels.slice(0, 12).join(', ')}`
		);
	});

	test('hover should resolve deep nested attributes in complex config', async () => {
		const position = findPositionBySubstring(
			complexDocument,
			'expression = "^/var/log/apps/',
			4,
			1
		);
		const response = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: complexDocUri },
			position,
		});

		assert.notStrictEqual(response, null, 'hover returned null on deep nested expression attribute');
		const value = hoverMarkdownValue(response);
		assert.ok(value.length > 0, 'deep nested attribute hover should not be empty');
		assert.ok(value.includes('- Type:'), 'deep nested attribute hover should include type metadata');
		assert.ok(
			value.toLowerCase().includes('regular expression') || value.toLowerCase().includes('re2'),
			'deep nested attribute hover should include expression documentation'
		);
	});

	test('completion should suggest enum values without needing explicit quotes', async () => {
		const partialUri = 'file:///partial-enum.alloy';
		const validText = 'logging {\n  level = "info"\n}\n';
		const partialText = 'logging {\n  level = i\n}\n';

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: partialUri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: partialUri, version: 2 },
			contentChanges: [{ text: partialText }],
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: partialUri },
			position: { line: 1, character: 10 },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(Array.isArray(items), 'completion items should be an array');
		assert.ok(
			items.some((item: any) => String(item?.label) === '"info"'),
			'completion should include enum value "info" when typing without quotes'
		);
	});

	test('completion should suggest references after equals even with partial broken line elsewhere', async () => {
		const partialUri = 'file:///partial-refs.alloy';
		const validText = [
			'prometheus.remote_write "default" {',
			'  endpoint {',
			'    url = "http://localhost:9009/api/v1/write"',
			'  }',
			'}',
			'',
			'prometheus.scrape "main" {',
			'  targets = [{"__address__" = "localhost:9090"}]',
			'  forward_to = [prometheus.remote_write.default.receiver]',
			'}',
			'',
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
		].join('\n');

		const partialText = validText.replace('    url = "http://localhost:3100/loki/api/v1/push"', '    url =');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: partialUri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: partialUri, version: 2 },
			contentChanges: [{ text: partialText }],
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: partialUri },
			position: { line: 8, character: 15 },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(Array.isArray(items), 'completion items should be an array');
		assert.ok(
			items.some((item: any) => String(item?.label) === 'prometheus.remote_write.default.receiver'),
			'completion should include known references after "="'
		);
	});

	test('completion and hover should expose exported reference metadata', async () => {
		const referenceUri = 'file:///reference-metadata.alloy';
		const validText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'local.file_match "application_logs" {',
			'  path_targets = [{"__path__" = "/var/log/*.log", "job" = "app"}]',
			'}',
			'',
			'loki.source.file "application_logs" {',
			'  targets    = local.file_match.application_logs.targets',
			'  forward_to = [loki.write.logs.receiver]',
			'}',
			'',
		].join('\n');

		const partialText = validText.replace(
			'loki.write.logs.receiver',
			'loki.write.logs.'
		);

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: referenceUri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: referenceUri, version: 2 },
			contentChanges: [{ text: partialText }],
		});

		const completionResponse = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: referenceUri },
			position: { line: 12, character: 32 },
		});

		const typedCompletion = completionResponse as any;
		const items = Array.isArray(typedCompletion)
			? typedCompletion
			: (typedCompletion.items ?? []);
		const exportedTarget = items.find(
			(item: any) => String(item?.label) === 'loki.write.logs.receiver'
		);

		assert.ok(exportedTarget, 'completion should include receiver references');
		assert.strictEqual(
			String(exportedTarget?.detail ?? ''),
			'Reference | LogsReceiver | loki.write, line 1',
			'completion detail should use the new reference format'
		);

		const completionDoc = completionDocumentationValue(exportedTarget);
		assert.ok(completionDoc.length > 0, 'reference completion should include documentation');
		assert.ok(
			completionDoc.trimStart().startsWith('**Reference**'),
			`reference completion documentation should start with the Reference list, got: ${completionDoc}`
		);
		assert.ok(
			completionDoc.includes('- Parent component: `loki.write`'),
			'reference completion documentation should include the parent component'
		);
		assert.ok(
			completionDoc.includes('- Attribute type: `LogsReceiver`'),
			'reference completion documentation should include the attribute type'
		);

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: referenceUri, version: 3 },
			contentChanges: [{ text: validText }],
		});

		const hoverResponse = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: referenceUri },
			position: { line: 11, character: 40 },
		});

		const hoverValue = hoverMarkdownValue(hoverResponse);
		assert.ok(hoverValue.includes('Parent component: `local.file_match`'));
		assert.ok(hoverValue.includes('Attribute type: `list(map(string))`'));
		assert.ok(hoverValue.includes('Declared at: `line 7, column 1`'));
		assert.ok(hoverValue.includes('Object: `local.file_match "application_logs"`'));
	});

	test('constant completion should use Constant | description detail and hover documentation', async () => {
		const constUri = 'file:///constant-completion.alloy';
		const text = [
			'prometheus.scrape "main" {',
			'  targets = [{"__address__" = "localhost:9090"}]',
			'  forward_to = [constants.]',
			'}',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: constUri,
				languageId: 'alloy',
				version: 1,
				text,
			},
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: constUri },
			position: findPositionBySubstring(text, 'constants.', 'constants.'.length),
			context: { triggerKind: 2, triggerCharacter: '.' },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		const constantItem = items.find((item: any) => String(item?.label) === 'constants.hostname');

		assert.ok(constantItem, 'expected constants.hostname completion');
		assert.strictEqual(
			String(constantItem?.detail ?? ''),
			'Constant | The hostname of the machine Alloy is running on.',
			'constant completion detail should use the Constant | description format'
		);

		const completionDoc = completionDocumentationValue(constantItem);
		assert.ok(completionDoc.length > 0, 'constant completion should include documentation');
		assert.ok(
			completionDoc.includes('[Constant] constants.hostname'),
			`constant completion documentation should include constant hover title, got: ${completionDoc}`
		);
		assert.ok(
			completionDoc.includes('The hostname of the machine Alloy is running on.'),
			`constant completion documentation should include description, got: ${completionDoc}`
		);
	});

	test('completion should keep reference suggestions when triggered by dot character and no block exists below cursor', async () => {
		const dotUri = 'file:///dot-trigger-reference-no-block-below.alloy';
		const text = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'local.file_match "application_logs" {',
			'  path_targets = [{"__path__" = "/var/log/*.log", "job" = "app"}]',
			'}',
			'',
			'loki.source.file "application_logs" {',
			'  targets    = local.file_match.application_logs.targets',
			'  forward_to = [loki.write.logs.',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: dotUri,
				languageId: 'alloy',
				version: 1,
				text,
			},
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: dotUri },
			position: findPositionBySubstring(text, 'loki.write.logs.', 'loki.write.logs.'.length),
			context: { triggerKind: 2, triggerCharacter: '.' },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(Array.isArray(items), 'completion items should be an array');
		assert.ok(items.length > 0, 'dot-trigger completion should not be empty');

		const labels = items.map((item: any) => String(item?.label ?? ''));
		assert.ok(
			labels.includes('loki.write.logs.receiver'),
			`dot-trigger completion should include receiver reference, got: ${labels.slice(0, 20).join(', ')}`
		);
	});

	test('completion should keep reference suggestions when triggered by dot character and blocks exist below cursor', async () => {
		const dotUri = 'file:///dot-trigger-reference-with-blocks-below.alloy';
		const text = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'local.file_match "application_logs" {',
			'  path_targets = [{"__path__" = "/var/log/*.log", "job" = "app"}]',
			'}',
			'',
			'loki.source.file "application_logs" {',
			'  targets    = local.file_match.application_logs.targets',
			'  forward_to = [loki.write.logs.',
			'}',
			'',
			'logging {',
			'  level = "info"',
			'  format = "logfmt"',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: dotUri,
				languageId: 'alloy',
				version: 1,
				text,
			},
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: dotUri },
			position: findPositionBySubstring(text, 'loki.write.logs.', 'loki.write.logs.'.length),
			context: { triggerKind: 2, triggerCharacter: '.' },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(Array.isArray(items), 'completion items should be an array');
		assert.ok(items.length > 0, 'dot-trigger completion should not be empty when trailing blocks exist');

		const labels = items.map((item: any) => String(item?.label ?? ''));
		assert.ok(
			labels.includes('loki.write.logs.receiver'),
			`dot-trigger completion with trailing blocks should include receiver reference, got: ${labels.slice(0, 20).join(', ')}`
		);
	});

	test('diagnostics and completion should reject incompatible local.file_match references', async () => {
		const referenceUri = 'file:///file-match-compatibility.alloy';
		const validText = [
			'loki.write "default" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'local.file_match "pandora_logs" {',
			'  path_targets = [{"__path__" = "/var/log/*.log", "job" = "pandora"}]',
			'}',
			'',
			'loki.source.file "valid" {',
			'  targets    = local.file_match.pandora_logs.targets',
			'  forward_to = [loki.write.default.receiver]',
			'}',
			'',
			'loki.source.file "bad_exports" {',
			'  targets    = local.file_match.pandora_logs.exports',
			'  forward_to = [loki.write.default.receiver]',
			'}',
			'',
			'loki.source.file "bad_receiver" {',
			'  targets    = local.file_match.pandora_logs.receiver',
			'  forward_to = [loki.write.default.receiver]',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: referenceUri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		const diagnostics = await waitForDiagnostics(referenceUri);
		const messages = (diagnostics?.diagnostics ?? [])
			.map((diag: any) => String(diag?.message ?? ''))
			.join('\n');

		assert.ok(
			!messages.includes('reference does not exist: local.file_match.pandora_logs.targets'),
			'local.file_match.pandora_logs.targets should remain valid'
		);
		assert.ok(
			messages.includes('reference does not exist: local.file_match.pandora_logs.exports'),
			'local.file_match.pandora_logs.exports should be rejected'
		);
		assert.ok(
			messages.includes('reference does not exist: local.file_match.pandora_logs.receiver'),
			'local.file_match.pandora_logs.receiver should be rejected'
		);

		const partialText = validText.replace(
			'local.file_match.pandora_logs.targets',
			'local.file_match.pandora_logs.'
		);

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: referenceUri, version: 2 },
			contentChanges: [{ text: partialText }],
		});

		const completionResponse = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: referenceUri },
			position: { line: 11, character: 42 },
		});

		const typedCompletion = completionResponse as any;
		const items = Array.isArray(typedCompletion)
			? typedCompletion
			: (typedCompletion.items ?? []);
		const labels = items.map((item: any) => String(item?.label ?? ''));

		assert.ok(labels.includes('local.file_match.pandora_logs.targets'));
		assert.ok(!labels.includes('local.file_match.pandora_logs.exports'));
		assert.ok(!labels.includes('local.file_match.pandora_logs.receiver'));
	});

	test('hover should still resolve on valid blocks with partial broken line present', async () => {
		const partialUri = 'file:///partial-hover.alloy';
		const validText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'prometheus.scrape "main" {',
			'  targets = [{"__address__" = "localhost:9090"}]',
			'  forward_to = [loki.write.logs.receiver]',
			'}',
			'',
		].join('\n');

		const partialText = validText.replace('  forward_to = [loki.write.logs.receiver]', '  forward_to =');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: partialUri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: partialUri, version: 2 },
			contentChanges: [{ text: partialText }],
		});

		const response = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: partialUri },
			position: { line: 2, character: 5 },
		});

		assert.notStrictEqual(response, null, 'hover should still resolve on valid block despite partial line');
		const value = hoverMarkdownValue(response);
		assert.ok(value.length > 0, 'hover markdown content should not be empty');
	});

	test('completion should return context-aware items', async () => {
		const position = findPositionBySubstring(
			alloyDocument,
			'prometheus.remote_write.default.receiver',
			8
		);
		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: docUri },
			position,
		});

		assert.ok(response, 'completion response should not be null');
		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(Array.isArray(items), 'completion items should be an array');
		assert.ok(items.length > 0, 'completion should return at least one item');
	});

	test('document symbols should include nested structure', async () => {
		const response = await connection.sendRequest('textDocument/documentSymbol', {
			textDocument: { uri: docUri },
		});

		assert.ok(Array.isArray(response), 'documentSymbol should return an array');
		assert.ok(response.length >= 2, 'documentSymbol should include top-level and nested entries');
		const symbolNames = (response as any[])
			.map((s) => String((s as any).name ?? ''))
			.filter(Boolean)
			.join(' ');
		assert.ok(
			symbolNames.includes('prometheus.scrape') || symbolNames.includes('prometheus.remote_write'),
			'documentSymbol should expose expected Alloy blocks from real file'
		);
	});

	test('definition should return valid JSON-RPC result without protocol error', async () => {
		const definitionPos = findPositionBySubstring(
			alloyDocument,
			'prometheus.remote_write.default.receiver',
			12
		);
		const response = await connection.sendRequest('textDocument/definition', {
			textDocument: { uri: docUri },
			position: definitionPos,
		});

		assert.notStrictEqual(
			typeof response,
			'undefined',
			'definition response should exist (result or null), not a malformed protocol message'
		);
	});

	test('references should resolve symbol usages', async () => {
		const referencePos = findPositionBySubstring(
			alloyDocument,
			'prometheus.remote_write.default.receiver',
			12
		);
		const response = await connection.sendRequest('textDocument/references', {
			textDocument: { uri: docUri },
			position: referencePos,
			context: { includeDeclaration: true },
		});

		assert.ok(
			response === null || Array.isArray(response),
			'references should return an array or null when nothing is found'
		);
	});

	test('formatting should return text edits', async () => {
		const response = await connection.sendRequest('textDocument/formatting', {
			textDocument: { uri: docUri },
			options: {
				tabSize: 2,
				insertSpaces: true,
			},
		});

		assert.ok(Array.isArray(response) || response === null, 'formatting should return edits array or null');
	});

	test('codeAction should return practical semantic quick fixes', async () => {
		const brokenUri = 'file:///broken-integration.alloy';
		const brokenText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'prometheus.scrape "broken" {',
			'  targets = [{"__address__" = "localhost:9090"}]',
			'  forward_to = loki.write.logs.receiver',
			'}',
			'',
			'logging {',
			'  level = info',
			'}',
			'',
			'prometheus.scrape "ghost" {',
			'  targets = [{"__address__" = "localhost:9091"}]',
			'  forward_to = [prometheus.remote_write.ghost.receiver]',
			'}',
			'',
			'loging {}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: brokenUri,
				languageId: 'alloy',
				version: 1,
				text: brokenText,
			},
		});

		const diags = await waitForDiagnostics(brokenUri);
		const response = await connection.sendRequest('textDocument/codeAction', {
			textDocument: { uri: brokenUri },
			range: {
				start: { line: 0, character: 0 },
				end: { line: 40, character: 0 },
			},
			context: {
				diagnostics: diags?.diagnostics ?? [],
			},
		});

		assert.ok(Array.isArray(response), 'codeAction should return an array when quick-fixes are available');
		const titles = (response as any[]).map((a) => String((a as any)?.title ?? '')).join('\n').toLowerCase();
		assert.ok(titles.includes('wrap value in []'), 'codeAction should suggest wrapping list values with []');
		assert.ok(titles.includes('replace with'), 'codeAction should suggest replacement candidates for invalid refs/symbols');

		const quoteUri = 'file:///quote-fix-integration.alloy';
		const quoteText = [
			'discovery.dns "q" {',
			'  names = ["localhost"]',
			'  type = 42',
			'}',
			'',
		].join('\n');
		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: quoteUri,
				languageId: 'alloy',
				version: 1,
				text: quoteText,
			},
		});
		const quoteDiagsNotif = await waitForDiagnostics(quoteUri);
		const quoteDiags = (quoteDiagsNotif?.diagnostics ?? []) as any[];
		const quoteDiag = quoteDiags.find((d) => {
			const msg = String(d?.message ?? '').toLowerCase();
			return msg.includes('type mismatch: expected string') || msg.includes('invalid allowed value');
		});
		assert.ok(quoteDiag, 'diagnostics should include string issue for quote quick-fix');

		const quoteResponse = await connection.sendRequest('textDocument/codeAction', {
			textDocument: { uri: quoteUri },
			range: quoteDiag.range,
			context: { diagnostics: [quoteDiag] },
		});
		assert.ok(Array.isArray(quoteResponse), 'quote-specific codeAction should return an array');
		const quoteTitles = (quoteResponse as any[])
			.map((a) => String((a as any)?.title ?? ''))
			.join('\n')
			.toLowerCase();
		assert.ok(
			quoteTitles.includes('wrap value in quotes'),
			'codeAction should suggest wrapping bare strings in quotes'
		);
	});

	test('codeAction should only wrap numeric values in quotes for string fields', async () => {
		const stringUri = 'file:///numeric-string-quote-fix-integration.alloy';
		const stringText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'loki.process "main" {',
			'  forward_to = [loki.write.logs.receiver]',
			'',
			'  stage.template {',
			'    source = "out"',
			'    template = 42',
			'  }',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: stringUri,
				languageId: 'alloy',
				version: 1,
				text: stringText,
			},
		});

		const diagNotif = await waitForDiagnostics(stringUri);
		const diag = ((diagNotif?.diagnostics ?? []) as any[]).find((d) =>
			String(d?.message ?? '').toLowerCase().includes('type mismatch: expected string')
		);
		assert.ok(diag, 'diagnostics should include string mismatch for numeric value');

		const response = await connection.sendRequest('textDocument/codeAction', {
			textDocument: { uri: stringUri },
			range: diag.range,
			context: { diagnostics: [diag] },
		});
		assert.ok(Array.isArray(response), 'string-specific codeAction should return an array');
		const titles = (response as any[]).map((a) => String((a as any)?.title ?? '').toLowerCase());
		assert.deepStrictEqual(titles, ['quick fix: wrap value in quotes'], 'numeric string field should only offer the quote fix');
	});

	test('publishDiagnostics should include semantic enum/type/reference errors', async () => {
		const semanticUri = 'file:///semantic-errors-integration.alloy';
		const semanticText = [
			'logging {',
			'  level = "invalid"',
			'}',
			'',
			'prometheus.scrape "main" {',
			'  targets = "localhost:9090"',
			'  forward_to = [prometheus.remote_write.ghost.receiver]',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: semanticUri,
				languageId: 'alloy',
				version: 1,
				text: semanticText,
			},
		});

		const diags = await waitForDiagnostics(semanticUri);
		const messages = (diags?.diagnostics ?? []).map((d: any) => String(d?.message ?? '')).join('\n');

		assert.ok(messages.includes('invalid allowed value'), 'should report enum semantic diagnostic');
		assert.ok(messages.includes('type mismatch: expected list'), 'should report list type semantic diagnostic');
		assert.ok(messages.includes('reference does not exist'), 'should report missing reference semantic diagnostic');
	});

	test('publishDiagnostics should accept matching exported target references', async () => {
		const diags = await waitForDiagnostics(complexDocUri);
		const targetLineDiags = (diags?.diagnostics ?? []).filter((d: any) => d?.range?.start?.line === 26);

		assert.deepStrictEqual(
			targetLineDiags,
			[],
			'local.file_match.*.targets should satisfy loki.source.file.targets when the exported type matches'
		);
	});

	test('publishDiagnostics should not report false list-element type mismatches for valid forward_to references', async () => {
		const diags = await waitForDiagnostics(backendComplexDocUri);
		const messages = (diags?.diagnostics ?? [])
			.map((d: any) => String(d?.message ?? ''))
			.join('\n');

		assert.ok(
			!messages.includes('type mismatch: list element'),
			'complex-config should not report false list-element type mismatches for valid forward_to references'
		);
	});

	test('publishDiagnostics should accept prometheus exporter target references and secret concatenation in complex config', async () => {
		const diags = await waitForDiagnostics(backendComplexDocUri);
		const messages = (diags?.diagnostics ?? [])
			.map((d: any) => String(d?.message ?? ''))
			.join('\n');

		assert.ok(
			!messages.includes('reference does not exist: prometheus.exporter.unix.textfiles.targets'),
			'complex-config should accept prometheus.exporter.unix.textfiles.targets references'
		);
		assert.ok(
			!messages.includes('reference does not exist: prometheus.exporter.mysql.mysql.targets'),
			'complex-config should accept prometheus.exporter.mysql.mysql.targets references'
		);
		assert.ok(
			!messages.includes('type mismatch: expected string'),
			'complex-config should accept secret string concatenation in prometheus.exporter.mysql data_source_name'
		);
	});

	test('publishDiagnostics should not flag stage.match nested stage.* nor list(string) as expected string', async () => {
		const validUri = 'file:///valid-stage-match-integration.alloy';
		const validText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'discovery.dns "dns" {',
			'  names = ["localhost"]',
			'  type  = "A"',
			'}',
			'',
			'loki.process "main" {',
			'  forward_to = [loki.write.logs.receiver]',
			'',
			'  stage.match {',
			'    selector = "{app=\\"example\\"}"',
			'',
			'    stage.json {',
			'      expressions = { msg = "message" }',
			'    }',
			'',
			'    stage.labels {',
			'      values = { app = "app" }',
			'    }',
			'  }',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: validUri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		const diags = await waitForDiagnostics(validUri);
		const messages = (diags?.diagnostics ?? []).map((d: any) => String(d?.message ?? '')).join('\n');

		assert.ok(
			!messages.includes('type mismatch: expected string'),
			'should not report false expected-string mismatch for list(string)/compound types'
		);
		assert.ok(
			!messages.includes("invalid nested block 'stage."),
			'should allow stage.* nested blocks under stage.match'
		);
	});

	test('publishDiagnostics should not flag valid multiline raw strings as expected string', async () => {
		const validUri = 'file:///valid-multiline-string-integration.alloy';
		const validText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'loki.process "p" {',
			'  forward_to = [loki.write.logs.receiver]',
			'',
			'  stage.template {',
			'    source = "out"',
			'    template = `{{ if eq .Value "200" }}',
			'{{ Replace .Value "200" "HttpStatusOk" -1 }}',
			'{{ else }}',
			'{{ .Value | ToUpper }}',
			'{{ end }}`',
			'  }',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: validUri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		const diags = await waitForDiagnostics(validUri);
		const messages = (diags?.diagnostics ?? []).map((d: any) => String(d?.message ?? '')).join('\n');

		assert.ok(
			!messages.includes('type mismatch: expected string'),
			'should not report expected-string mismatch for valid multiline raw string values'
		);
	});

	test('publishDiagnostics should reject bare unquoted strings that are not variables or functions', async () => {
		const bareUri = 'file:///bare-unquoted-string-integration.alloy';
		const bareText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'loki.process "main" {',
			'  forward_to = [loki.write.logs.receiver]',
			'',
			'  stage.template {',
			'    source = "out"',
			'    template = hello',
			'  }',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: bareUri,
				languageId: 'alloy',
				version: 1,
				text: bareText,
			},
		});

		const diags = await waitForDiagnostics(bareUri);
		const messages = (diags?.diagnostics ?? []).map((d: any) => String(d?.message ?? '').toLowerCase()).join('\n');

		assert.ok(
			messages.includes('type mismatch: expected string'),
			'should report bare unquoted strings as string mismatches'
		);
	});

	test('completion should suggest {} for maps and nested list(map(...)) items', async () => {
		const mapUri = 'file:///map-list-completion-integration.alloy';
		const mapText = [
			'loki.process "main" {',
			'  forward_to = [loki.write.logs.receiver]',
			'',
			'  stage.labels {',
			'    values = { env = "" }',
			'  }',
			'}',
			'',
			'database_observability.mysql "targets" {',
			'  targets = [{"__address__" = "localhost:9090"}]',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: mapUri,
				languageId: 'alloy',
				version: 1,
				text: mapText,
			},
		});

		const partialMapText = mapText.replace('    values = { env = "" }', '    values = ');
		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: mapUri, version: 2 },
			contentChanges: [{ text: partialMapText }],
		});

		const mapResp = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: mapUri },
			position: { line: 4, character: 12 },
		});
		assert.ok(JSON.stringify(mapResp).includes('{}'), 'map completion should suggest {}');

		const partialListText = mapText.replace('  targets = [{"__address__" = "localhost:9090"}]', '  targets =');
		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: mapUri, version: 3 },
			contentChanges: [{ text: partialListText }],
		});

		const listResp = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: mapUri },
			position: { line: 9, character: 11 },
		});
		const listItems = Array.isArray(listResp) ? listResp : (listResp as any).items ?? [];
		const listLabels = listItems.map((item: any) => String(item?.label ?? ''));
		assert.ok(listLabels.includes('[]'), 'list(map(...)) completion should suggest [] first');
		assert.ok(!listLabels.includes('{}'), 'list(map(...)) completion should not suggest {} before opening the list');

		const listInsideText = mapText.replace('  targets = [{"__address__" = "localhost:9090"}]', '  targets = []');
		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: mapUri, version: 4 },
			contentChanges: [{ text: listInsideText }],
		});

		const nestedResp = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: mapUri },
			position: { line: 9, character: 13 },
		});
		const nestedItems = Array.isArray(nestedResp) ? nestedResp : (nestedResp as any).items ?? [];
		const nestedLabels = nestedItems.map((item: any) => String(item?.label ?? ''));
		assert.ok(nestedLabels.includes('{}'), 'list(map(...)) inner completion should suggest {}');
		assert.ok(!nestedLabels.includes('[]'), 'list(map(...)) inner completion should not suggest [] inside the list');
	});

	test('completion should keep multiline [] and {} contexts', async () => {
		const multilineUri = 'file:///multiline-literal-contexts-integration.alloy';
		const multilineText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'loki.process "main" {',
			'  forward_to = [loki.write.logs.receiver]',
			'',
			'  stage.labels {',
			'    values = {',
			'',
			'    }',
			'  }',
			'}',
			'',
			'database_observability.mysql "targets" {',
			'  targets = [',
			'',
			'  ]',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: multilineUri,
				languageId: 'alloy',
				version: 1,
				text: multilineText,
			},
		});

		const mapResp = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: multilineUri },
			position: { line: 11, character: 4 },
		});
		const mapItems = Array.isArray(mapResp) ? mapResp : (mapResp as any).items ?? [];
		const mapLabels = mapItems.map((item: any) => String(item?.label ?? ''));
		assert.ok(!mapLabels.includes('values'), 'multiline map context should not fall back to parent attribute completions');

		const listResp = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: multilineUri },
			position: { line: 18, character: 2 },
		});
		const listItems = Array.isArray(listResp) ? listResp : (listResp as any).items ?? [];
		const listLabels = listItems.map((item: any) => String(item?.label ?? ''));
		assert.ok(listLabels.includes('{}'), 'multiline list(map(...)) context should still suggest {} inside []');
		const mapSnippetItem = listItems.find((item: any) => String(item?.label ?? '') === '{}');
		assert.ok(mapSnippetItem, 'multiline list(map(...)) context should include {} snippet item');
		assert.ok(
			String(mapSnippetItem?.insertText ?? '').trimEnd().endsWith(','),
			`{} snippet should include trailing comma inside multiline list context, got insertText=${String(mapSnippetItem?.insertText ?? '')}`
		);
		assert.ok(!listLabels.includes('[]'), 'multiline list(map(...)) context should not suggest [] inside the list');
		assert.ok(!listLabels.includes('targets'), 'multiline list(map(...)) context should not fall back to parent attribute completions');
	});

	test('completion should avoid bare suggestions for numeric string values', async () => {
		const numericUri = 'file:///numeric-string-completion.alloy';
		const numericText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'loki.process "main" {',
			'  forward_to = [loki.write.logs.receiver]',
			'  stage.template {',
			'    source = "out"',
			'    template = 42',
			'  }',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: numericUri,
				languageId: 'alloy',
				version: 1,
				text: numericText,
			},
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: numericUri },
			position: { line: 10, character: 17 },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(Array.isArray(items), 'completion items should be an array');
		assert.strictEqual(items.length, 0, 'numeric string values should not suggest bare completions');
	});

	test('codeAction should offer one fix per invalid list element', async () => {
		const listUri = 'file:///list-element-quickfix-integration.alloy';
		const listText = [
			'loki.write "logs" {',
			'  endpoint {',
			'    url = "http://localhost:3100/loki/api/v1/push"',
			'  }',
			'}',
			'',
			'loki.process "main" {',
			'  forward_to = [loki.write.logs.receiver]',
			'',
			'  stage.label_keep {',
			'    values = [1, 2, "env"]',
			'  }',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: listUri,
				languageId: 'alloy',
				version: 1,
				text: listText,
			},
		});

		const diagNotif = await waitForDiagnostics(listUri);
		const diags = (diagNotif?.diagnostics ?? []) as any[];
		const elementDiags = diags.filter((d) => {
			const msg = String(d?.message ?? '').toLowerCase();
			return msg.includes('list element') && msg.includes('expected string');
		});
		assert.ok(elementDiags.length >= 2, 'should diagnose each invalid list element separately');

		const response = await connection.sendRequest('textDocument/codeAction', {
			textDocument: { uri: listUri },
			range: {
				start: { line: 9, character: 0 },
				end: { line: 9, character: 40 },
			},
			context: {
				diagnostics: elementDiags,
			},
		});

		assert.ok(Array.isArray(response), 'codeAction should return an array for list element fixes');
		const titles = (response as any[]).map((a) => String((a as any)?.title ?? '')).join('\n').toLowerCase();
		assert.ok(
			(titles.match(/wrap value in quotes/g) ?? []).length >= 2,
			'should offer one quote quick fix per invalid list element'
		);
	});

	test('codeAction should offer a quick fix for duplicate map keys', async () => {
		const duplicateMapKeyUri = 'file:///duplicate-map-key-quickfix-integration.alloy';
		const duplicateMapKeyText = [
			'local.file_match "application_logs" {',
			'  path_targets = [',
			'    {',
			'      "__path__" = "/var/log/service-a/*.log",',
			'      "job" = "service_a",',
			'      "__path__" = "/var/log/service-b/*.log",',
			'    },',
			'  ]',
			'}',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: duplicateMapKeyUri,
				languageId: 'alloy',
				version: 1,
				text: duplicateMapKeyText,
			},
		});

		const diagNotif = await waitForDiagnostics(duplicateMapKeyUri);
		const diags = (diagNotif?.diagnostics ?? []) as any[];
		const duplicateDiag = diags.find((d) => String(d?.message ?? '').toLowerCase().includes('duplicate map key'));
		assert.ok(
			duplicateDiag,
			`should diagnose duplicate map key, got: ${diags
				.map((diag) => `${String(diag?.range?.start?.line ?? -1) + 1}:${String(diag?.range?.start?.character ?? -1) + 1}: ${String(diag?.message ?? '')}`)
				.join(' | ')}`
		);
		assert.ok(
			String(duplicateDiag?.message ?? '').endsWith('.'),
			`duplicate map key diagnostic should end with punctuation, got: ${String(duplicateDiag?.message ?? '')}`
		);

		const response = await connection.sendRequest('textDocument/codeAction', {
			textDocument: { uri: duplicateMapKeyUri },
			range: duplicateDiag.range,
			context: {
				diagnostics: [duplicateDiag],
			},
		});

		assert.ok(Array.isArray(response), 'codeAction should return an array for duplicate map key fixes');
		const actions = response as any[];
		const titles = actions.map((a) => String((a as any)?.title ?? '')).join('\n').toLowerCase();
		assert.ok(
			titles.includes('remove duplicate declaration'),
			`expected duplicate removal quick fix for map keys, got: ${titles}`
		);
		const duplicateAction = actions.find((a) => String((a as any)?.title ?? '').toLowerCase().includes('remove duplicate declaration'));
		assert.ok(duplicateAction?.edit?.changes?.[duplicateMapKeyUri], 'duplicate map key quick fix should include a text edit');
		const edits = duplicateAction.edit.changes[duplicateMapKeyUri] as any[];
		assert.strictEqual(edits.length, 1, 'duplicate map key quick fix should produce a single text edit');
		assert.strictEqual(Number(edits[0].range.start.line), 5, 'duplicate map key quick fix should start on the duplicate line');
		assert.strictEqual(Number(edits[0].range.end.line), 6, 'duplicate map key quick fix should stop after the duplicate line only');
	});

	test('top-level Configuration Block completion should include trigger suggest command', async () => {
		const configUri = 'file:///config-block-trigger-suggest-integration.alloy';
		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: configUri,
				languageId: 'alloy',
				version: 1,
				text: 'imp\n',
			},
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: configUri },
			position: { line: 0, character: 3 },
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		const importFile = items.find((item: any) => String(item?.label ?? '') === 'import.file');

		assert.ok(importFile, 'completion should include import.file');
		assert.strictEqual(
			String(importFile?.command?.command ?? ''),
			'editor.action.triggerSuggest',
			'import.file completion should trigger a second suggest popup after insertion'
		);
	});

	test('documentSymbol should stay non-empty after adding an unterminated line', async () => {
		const symbolUri = 'file:///document-symbol-unterminated-line-integration.alloy';
		const validText = [
			'loki.source.file "application_logs" {',
			'  targets = local.file_match.application_logs.targets',
			'}',
			'',
			'loki.process "main_pipeline" {',
			'  forward_to = [loki.write.logs.receiver]',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: symbolUri,
				languageId: 'alloy',
				version: 1,
				text: validText,
			},
		});

		const invalidText = validText.replace(
			'  forward_to = [loki.write.logs.receiver]',
			'  forward_to = [loki.write.logs.receiver\n  stage.regex {'
		);

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: symbolUri, version: 2 },
			contentChanges: [{ text: invalidText }],
		});

		const symbols = await connection.sendRequest('textDocument/documentSymbol', {
			textDocument: { uri: symbolUri },
		});

		assert.ok(Array.isArray(symbols), 'documentSymbol should return an array');
		assert.ok(symbols.length > 0, 'documentSymbol should not collapse to an empty array on temporary invalid edit');

		const names = (symbols as any[]).map((s) => String((s as any)?.name ?? ''));
		assert.ok(
			names.some((name) => name.includes('loki.source.file "application_logs"')),
			`documentSymbol should keep existing structure while a line is temporarily unterminated, got: ${names.join(', ')}`
		);
	});

	test('completion at the end of loki.process.main_pipeline.receiver in complex config should not be empty', async () => {
		const receiverNeedle = 'loki.process.main_pipeline.receiver';
		const position = findPositionBySubstring(
			complexDocument,
			receiverNeedle,
			receiverNeedle.length,
			1
		);

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: complexDocUri },
			position,
		});

		const typedResponse = response as any;
		const items = Array.isArray(typedResponse) ? typedResponse : (typedResponse.items ?? []);
		assert.ok(items.length > 0, 'completion should return items at the end of receiver reference');

		const labels = items.map((item: any) => String(item?.label ?? ''));
		assert.ok(
			labels.some((label: string) => label.includes('.receiver')),
			`completion at receiver suffix should include receiver references, got: ${labels.slice(0, 15).join(', ')}`
		);
	});

	test('local.file_match path_targets completion should prefer {} or map-entry, never [] in inner contexts', async () => {
		const literalUri = 'file:///local-file-match-inner-literals-integration.alloy';
		const listContextText = [
			'local.file_match "application_logs" {',
			'  path_targets = [',
			'    {',
			'      "__path__" = "/var/log/service-a/*.log",',
			'      "job"      = "service_a",',
			'      "app"      = "collector_a",',
			'    },',
			'    ',
			'  ]',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: literalUri,
				languageId: 'alloy',
				version: 1,
				text: listContextText,
			},
		});

		const listResponse = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: literalUri },
			position: { line: 7, character: 4 },
		});
		const listItems = Array.isArray(listResponse)
			? listResponse
			: (listResponse as any).items ?? [];
		const listLabels = listItems.map((item: any) => String(item?.label ?? ''));
		assert.ok(listLabels.includes('{}'), 'path_targets list inner context should suggest {}');
		assert.ok(!listLabels.includes('[]'), 'path_targets list inner context should not suggest []');

		const mapContextText = [
			'local.file_match "application_logs" {',
			'  path_targets = [',
			'    {',
			'      "__path__" = "/var/log/service-a/*.log",',
			'      "job"      = "service_a",',
			'      "app"      = "collector_a",',
			'      ',
			'    }',
			'  ]',
			'}',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: literalUri, version: 2 },
			contentChanges: [{ text: mapContextText }],
		});

		const mapResponse = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: literalUri },
			position: { line: 6, character: 6 },
		});
		const mapItems = Array.isArray(mapResponse)
			? mapResponse
			: (mapResponse as any).items ?? [];
		const mapLabels = mapItems.map((item: any) => String(item?.label ?? ''));
		assert.ok(mapLabels.includes('"key" = value'), 'path_targets map inner context should suggest map-entry snippet');
		assert.ok(!mapLabels.includes('[]'), 'path_targets map inner context should not suggest []');
	});

	test('invalid-map diagnostics should match expected location and message', async () => {
		const invalidMapUri = 'file:///invalid-map-expected-diagnostic-integration.alloy';
		const invalidMapText = [
			'/* Must return 1 error:',
			'- 9:20: component "collector_a" does not exist or is out of scope',
			'*/',
			'',
			'local.file_match "application_logs" {',
			'  path_targets = [',
			'    {',
			'      "__path__" = "/var/log/service-a/*.log",',
			'      "app"      = collector_a,',
			'    },',
			'  ]',
			'}',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: invalidMapUri,
				languageId: 'alloy',
				version: 1,
				text: invalidMapText,
			},
		});

		const invalidMapDiagnostics = await waitForDiagnostics(invalidMapUri);
		const invalidMapDiags = (invalidMapDiagnostics?.diagnostics ?? []) as any[];
		const invalidMapExpected = invalidMapDiags.find((diag: any) => {
			const message = String(diag?.message ?? '');
			const start = diag?.range?.start;
			return (
				message.includes('component "collector_a" does not exist or is out of scope') &&
				start?.line === 8 &&
				start?.character === 19
			);
		});
		assert.ok(
			invalidMapExpected,
			`invalid-map should report component not found at 9:20, got: ${invalidMapDiags
				.map((diag) => `${diag?.range?.start?.line + 1}:${diag?.range?.start?.character + 1}: ${diag?.message}`)
				.join(' | ')}`
		);
	});

	test('fixture invalid-map should report exactly expected diagnostics with precise positions', async () => {
		const invalidMapPath = path.join(workspaceRoot, 'examples', 'invalid', 'invalid-map.alloy');
		const invalidMapUri = pathToFileURL(invalidMapPath).toString();
		const invalidMapText = fs.readFileSync(invalidMapPath, 'utf8');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: invalidMapUri,
				languageId: 'alloy',
				version: 1,
				text: invalidMapText,
			},
		});

		const notif = await waitForDiagnostics(invalidMapUri);
		const diags = (notif?.diagnostics ?? []) as any[];
		const actual = diags.map((d) => ({
			line: Number(d?.range?.start?.line ?? -1) + 1,
			column: Number(d?.range?.start?.character ?? -1) + 1,
			message: String(d?.message ?? ''),
		}));

		const expected = [
			{ line: 22, column: 17, contains: 'component "collector_a" does not exist or is out of scope' },
			{ line: 26, column: 19, contains: 'type mismatch: expected string' },
			{
				line: 28,
				column: 4,
				contains: "missing required map key '__path__' for argument 'path_targets' in component 'local.file_match'",
			},
		];

		assert.strictEqual(
			diags.length,
			expected.length,
			`invalid-map should return exactly ${expected.length} diagnostics, got: ${actual
				.map((d) => `${d.line}:${d.column}: ${d.message}`)
				.join(' | ')}`
		);

		for (const exp of expected) {
			assert.ok(
				actual.some((d) => d.line === exp.line && d.column === exp.column && d.message.includes(exp.contains)),
				`missing expected invalid-map diagnostic ${exp.line}:${exp.column} containing ${JSON.stringify(exp.contains)}; got: ${actual
					.map((d) => `${d.line}:${d.column}: ${d.message}`)
					.join(' | ')}`
			);
		}
	});

	test('fixture invalid-types should report only one diagnostic with exact start/end range', async () => {
		const invalidTypesPath = path.join(workspaceRoot, 'examples', 'invalid', 'invalid-types.alloy');
		const invalidTypesUri = pathToFileURL(invalidTypesPath).toString();
		const invalidTypesText = fs.readFileSync(invalidTypesPath, 'utf8');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: invalidTypesUri,
				languageId: 'alloy',
				version: 1,
				text: invalidTypesText,
			},
		});

		const notif = await waitForDiagnostics(invalidTypesUri);
		const diags = (notif?.diagnostics ?? []) as any[];
		assert.strictEqual(
			diags.length,
			1,
			`invalid-types should return exactly one diagnostic, got: ${diags
				.map(
					(d) =>
						`${Number(d?.range?.start?.line ?? -1) + 1}:${Number(d?.range?.start?.character ?? -1) + 1}->${Number(d?.range?.end?.line ?? -1) + 1}:${Number(d?.range?.end?.character ?? -1) + 1}: ${String(d?.message ?? '')}`
				)
				.join(' | ')}`
		);

		const d = diags[0];
		assert.ok(String(d?.message ?? '').includes('type mismatch: expected string'));
		assert.strictEqual(Number(d?.range?.start?.line ?? -1) + 1, 14, 'invalid-types start line mismatch');
		assert.strictEqual(Number(d?.range?.start?.character ?? -1) + 1, 12, 'invalid-types start column mismatch');
		assert.strictEqual(Number(d?.range?.end?.line ?? -1) + 1, 14, 'invalid-types end line mismatch');
		assert.strictEqual(Number(d?.range?.end?.character ?? -1) + 1, 42, 'invalid-types end column mismatch');
	});

	test('complex-config typed prefix after the 314-331 block should suggest stage completions', async () => {
		const lines = complexDocument.split(/\r?\n/);
		const markerLine = lines.findIndex((line) => line.includes('// 7. Normalize log level'));
		assert.ok(markerLine > 0, 'expected to find the stage.template block marker');
		const blankLine = markerLine - 1;
		assert.strictEqual(
			lines[blankLine].trim(),
			'',
			`expected blank line after the 314-331 block, got line ${blankLine + 1}: ${JSON.stringify(lines[blankLine])}`
		);

		const typedLines = complexDocument.split(/\r?\n/);
		typedLines[blankLine] = '\t\ts';
		const typedText = typedLines.join('\n');

		await connection.sendNotification('textDocument/didChange', {
			textDocument: { uri: complexDocUri, version: 99 },
			contentChanges: [{ text: typedText }],
		});

		const response = await connection.sendRequest('textDocument/completion', {
			textDocument: { uri: complexDocUri },
			position: { line: blankLine, character: 3 },
		});

		const typed = response as any;
		const items = Array.isArray(typed) ? typed : (typed.items ?? []);
		assert.ok(Array.isArray(items) && items.length > 0, `expected completion items on line ${blankLine + 1}`);

		const labels = items.map((item: any) => String(item?.label ?? ''));
		assert.ok(
			labels.some((label: string) => label.startsWith('stage.')),
			`expected stage block suggestions after typing a prefix on line ${blankLine + 1}, got: ${labels.slice(0, 20).join(', ')}`
		);
	});

	test('invalid-syntax diagnostics should match expected location and message', async () => {
		const invalidSyntaxUri = 'file:///invalid-syntax-expected-diagnostics-integration.alloy';
		const invalidSyntaxText = [
			'/* Must return 2 errors:',
			"- 12:6: missing ',' in expression list",
			'- 26:1: expected }, got EOF',
			'*/',
			'',
			'local.file_match "application_logs" {',
			'  path_targets = [',
			'    {',
			'      "__path__" = "/var/log/service-a/*.log",',
			'      "job"      = "service_a",',
			'      "app"      = abc,',
			'    }',
			'  ]',
			'}',
			'',
			'prometheus.scrape "broken" {',
			'  targets = ["localhost:9090"]',
			'  forward_to = [prometheus.remote_write.default.receiver]',
			'',
			'  prometheus.remote_write "default" {',
			'    endpoint {',
			'      url = "http://localhost:9009/api/v1/write"',
			'    }',
			'  }',
			'',
			'',
		].join('\n');

		await connection.sendNotification('textDocument/didOpen', {
			textDocument: {
				uri: invalidSyntaxUri,
				languageId: 'alloy',
				version: 1,
				text: invalidSyntaxText,
			},
		});

		const invalidSyntaxDiagnostics = await waitForDiagnostics(invalidSyntaxUri);
		const invalidSyntaxDiags = (invalidSyntaxDiagnostics?.diagnostics ?? []) as any[];

		const missingComma = invalidSyntaxDiags.find((diag: any) => {
			const message = String(diag?.message ?? '');
			const start = diag?.range?.start;
			return message.includes("missing ',' in expression list") && start?.line === 11 && start?.character === 5;
		});
		const missingBrace = invalidSyntaxDiags.find((diag: any) => {
			const message = String(diag?.message ?? '');
			const start = diag?.range?.start;
			return message.includes('expected }, got EOF') && start?.line === 25 && start?.character === 0;
		});

		assert.ok(
			missingComma,
			`invalid-syntax should report missing comma at 12:6, got: ${invalidSyntaxDiags
				.map((diag) => `${diag?.range?.start?.line + 1}:${diag?.range?.start?.character + 1}: ${diag?.message}`)
				.join(' | ')}`
		);
		assert.ok(
			missingBrace,
			`invalid-syntax should report missing closing brace at 26:1, got: ${invalidSyntaxDiags
				.map((diag) => `${diag?.range?.start?.line + 1}:${diag?.range?.start?.character + 1}: ${diag?.message}`)
				.join(' | ')}`
		);
	});

	test('semanticTokens/full should return token payload', async () => {
		if (!supportsSemanticTokens) {
			assert.ok(true, 'semantic tokens are not advertised by this server build');
			return;
		}
		const response = await connection.sendRequest('textDocument/semanticTokens/full', {
			textDocument: { uri: docUri },
		});

		assert.ok(
			response === null || Array.isArray((response as any)?.data),
			'semanticTokens/full should return null or a payload with data array'
		);
	});

	test('didChange should update document state for subsequent requests', async () => {
		const changedText = alloyDocument.replace('level = "info"', 'level = "debug"');
		await connection.sendNotification('textDocument/didChange', {
			textDocument: {
				uri: docUri,
				version: 2,
			},
			contentChanges: [
				{
					text: changedText,
				},
			],
		});

		const response = await connection.sendRequest('textDocument/hover', {
			textDocument: { uri: docUri },
			position: { line: 3, character: 4 },
		});

		assert.notStrictEqual(typeof response, 'undefined', 'hover after didChange should return a valid result');
	});

	test('didClose should be accepted without protocol failure', async () => {
		await connection.sendNotification('textDocument/didClose', {
			textDocument: {
				uri: docUri,
			},
		});

		// Re-open to keep subsequent requests in this test valid.
		await openDocument();
		const response = await connection.sendRequest('textDocument/documentSymbol', {
			textDocument: { uri: docUri },
		});
		assert.ok(Array.isArray(response), 'server should continue handling requests after didClose + didOpen');
	});

	test('shutdown should return a valid JSON-RPC response', async () => {
		const response = await connection.sendRequest('shutdown');
		assert.strictEqual(response, null, 'shutdown response should be null');
		await connection.sendNotification('exit');
	});

	test('all example files provide symbols and semantic tokens through the LSP bridge', async () => {
		const exampleDir = path.join(workspaceRoot, 'examples');
		const files = fs.readdirSync(exampleDir).filter((name) => name.endsWith('.alloy')).sort();

		for (const fileName of files) {
			const filePath = path.join(exampleDir, fileName);
			const uri = pathToFileURL(filePath).toString();
			const text = fs.readFileSync(filePath, 'utf8');

			await connection.sendNotification('textDocument/didOpen', {
				textDocument: {
					uri,
					languageId: 'alloy',
					version: 1,
					text,
				},
			});

			const diagNotif = await waitForDiagnostics(uri);
			const diagMessages = (diagNotif?.diagnostics ?? [])
				.map((d: any) => String(d?.message ?? '').toLowerCase())
				.join('\n');
			assert.ok(
				!diagMessages.includes('type mismatch: expected string') &&
					!diagMessages.includes('type mismatch: expected strin'),
				`${fileName} should not report false-positive expected-string diagnostic, got: ${diagMessages}`
			);

			const symbols = await connection.sendRequest('textDocument/documentSymbol', {
				textDocument: { uri },
			});
			assert.ok(Array.isArray(symbols), `${fileName} should return document symbols array`);
			assert.ok(symbols.length > 0, `${fileName} should expose at least one document symbol`);

			if (supportsSemanticTokens) {
				const semanticTokens = await connection.sendRequest('textDocument/semanticTokens/full', {
					textDocument: { uri },
				});
				assert.ok(
					semanticTokens === null || Array.isArray((semanticTokens as any)?.data),
					`${fileName} should return semantic token payload or null`
				);
			}
		}
	});
});
