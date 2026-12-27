import * as assert from 'assert';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';
import { ALLOY_MODE } from '../../common/client';

suite('Alloy Extension Test Suite', () => {
	const examplesDir = path.resolve(__dirname, '../../../examples');
	const tempDir = path.join(os.tmpdir(), 'alloy-vscode-tests');

	function hoverText(hovers: vscode.Hover[]): string {
		return hovers
			.flatMap((h) => h.contents)
			.map((c) => {
				if (typeof c === 'string') {
					return c;
				}
				if ('value' in c) {
					return c.value;
				}
				return '';
			})
			.join('\n');
	}

	function firstNonEmptyLine(text: string): string {
		for (const line of text.split(/\r?\n/)) {
			const trimmed = line.trim();
			if (trimmed !== '') {
				return trimmed;
			}
		}
		return '';
	}

	function firstSemanticHoverLine(text: string): string {
		const lines = text
			.split(/\r?\n/)
			.map((line) => line.trim())
			.filter((line) => line.length > 0);
		if (lines.length === 0) {
			return '';
		}
		if (lines[0].startsWith('```') && lines.length >= 2) {
			return lines[1];
		}
		return lines[0];
	}

	function proofLog(label: string, value: unknown): void {
		if (process.env.ALLOY_TEST_PROOF === '1') {
			console.log(`[proof] ${label}: ${JSON.stringify(value)}`);
		}
	}

	function findPositionBySubstring(
		doc: vscode.TextDocument,
		needle: string,
		charOffset = 0,
		occurrence = 1
	): vscode.Position {
		const lines = doc.getText().split(/\r?\n/);
		let seen = 0;
		for (let line = 0; line < lines.length; line++) {
			const col = lines[line].indexOf(needle);
			if (col < 0) {
				continue;
			}
			seen += 1;
			if (seen === occurrence) {
				return new vscode.Position(line, Math.max(0, col + charOffset));
			}
		}
		throw new Error(`Unable to find substring in document: ${needle}`);
	}

	function completionLabels(items: any[]): string[] {
		return items.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
	}

	suiteSetup(async function () {
		// Starting VS Code and loading the WebAssembly server takes much longer than any single test.
		this.timeout(90000);
		const doc = await openExampleFile('valid-basic.alloy');
		await withRetries(() => waitForProviderReady(doc), 15);
	});

	test('Every contributed command is registered', async () => {
		const doc = await openExampleFile('valid-basic.alloy');
		await waitForProviderReady(doc);
		const extension = vscode.extensions.all.find((ext) => ext.packageJSON.name === 'vscode-grafana-alloy-lsp');
		assert.ok(extension, 'the extension under test must be installed');
		const contributed: { command: string }[] = extension.packageJSON.contributes.commands ?? [];
		const registered = await vscode.commands.getCommands(true);
		for (const command of ['alloy.showReferences', ...contributed.map((entry) => entry.command)]) {
			assert.ok(registered.includes(command), `${command} is not registered`);
		}
	});

	test('Typing a prefix after the 314-331 block in complex-config keeps stage completions available', async () => {
		const doc = await openExampleFile('complex-config.alloy');
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');
		const originalText = doc.getText();

		try {
			const lines = doc.getText().split(/\r?\n/);
			const marker = '// 7. Normalize log level';
			const markerLine = lines.findIndex((line) => line.includes(marker));
			assert.ok(markerLine > 0, 'expected to find the stage.template block marker');
			const targetLine = markerLine - 1;
			assert.strictEqual(
				lines[targetLine].trim(),
				'',
				`expected blank line after the 314-331 block, got line ${targetLine + 1}: ${JSON.stringify(lines[targetLine])}`
			);

			const blankCompletion = await withRetries(async () => {
				const result = await vscode.commands.executeCommand<any>(
					'vscode.executeCompletionItemProvider',
					editor!.document.uri,
					new vscode.Position(targetLine, 0)
				);
				const items = result?.items ?? [];
				proofLog(`blank-stage-completion-count-line-${targetLine + 1}`, items.length);
				assert.ok(Array.isArray(items) && items.length > 0, `NO completion items returned on blank line ${targetLine + 1}`);
				return result;
			});

			const blankLabels = (blankCompletion.items ?? []).map((item: any) => {
				return typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '');
			});
			assert.ok(
				blankLabels.some((label: string) => label.startsWith('stage.')),
				`expected stage block suggestions on the blank line before typing, got: ${blankLabels.slice(0, 20).join(', ')}`
			);

			editor!.selection = new vscode.Selection(new vscode.Position(targetLine, 0), new vscode.Position(targetLine, 0));
			await insertAtCursor(editor!, '\t\ts');
			await vscode.commands.executeCommand('editor.action.triggerSuggest');

			const completionList = await withRetries(async () => {
				const result = await vscode.commands.executeCommand<any>(
					'vscode.executeCompletionItemProvider',
					editor!.document.uri,
					new vscode.Position(targetLine, 3)
				);
				const items = result?.items ?? [];
				proofLog(`typed-stage-completion-count-line-${targetLine + 1}`, items.length);
				assert.ok(Array.isArray(items) && items.length > 0, `NO completion items returned on line ${targetLine + 1}`);
				return result;
			});

			const items = completionList.items ?? [];
			const labels = items.map((item: any) => {
				return typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '');
			});

			assert.ok(
				labels.some((label: string) => label.startsWith('stage.')),
				`expected stage block suggestions after typing a prefix on line ${targetLine + 1}, got: ${labels.slice(0, 20).join(', ')}`
			);
		} finally {
			await restoreDocumentText(editor!, originalText);
		}
	});
	function listExampleFiles(): string[] {
		return fs
			.readdirSync(examplesDir)
			.filter((name) => name.endsWith('.alloy'))
			.sort();
	}

	async function openRealValidBasicFile(): Promise<vscode.TextDocument> {
		const validBasicPath = path.resolve(__dirname, '../../../examples/valid-basic.alloy');
		const uri = vscode.Uri.file(validBasicPath);
		const doc = await vscode.workspace.openTextDocument(uri);
		await vscode.window.showTextDocument(doc, { preview: false });
		return doc;
	}

	async function ensureLineExists(editor: vscode.TextEditor, lineZeroBased: number): Promise<void> {
		if (editor.document.lineCount > lineZeroBased) {
			return;
		}

		const missingLines = lineZeroBased - editor.document.lineCount + 1;
		const lastLineIndex = Math.max(0, editor.document.lineCount - 1);
		const lastLine = editor.document.lineAt(lastLineIndex);
		const insertPos = new vscode.Position(lastLineIndex, lastLine.text.length);
		await editor.edit((editBuilder) => {
			editBuilder.insert(insertPos, '\n'.repeat(missingLines));
		});
	}

	// The `type` command only reaches the focused editor, so it does nothing when the test window is in the background.
	async function insertAtCursor(editor: vscode.TextEditor, text: string): Promise<void> {
		const start = editor.selection.active;
		await editor.edit((editBuilder) => editBuilder.insert(start, text));
		const end = editor.document.positionAt(editor.document.offsetAt(start) + text.length);
		editor.selection = new vscode.Selection(end, end);
	}

	async function restoreDocumentText(editor: vscode.TextEditor, originalText: string): Promise<void> {
		const doc = editor.document;
		const lastLine = doc.lineAt(Math.max(0, doc.lineCount - 1));
		const fullRange = new vscode.Range(
			new vscode.Position(0, 0),
			new vscode.Position(Math.max(0, doc.lineCount - 1), lastLine.text.length)
		);
		await editor.edit((editBuilder) => {
			editBuilder.replace(fullRange, originalText);
		});
	}

	async function openExampleFile(fileName: string): Promise<vscode.TextDocument> {
		const filePath = path.join(examplesDir, fileName);
		const uri = vscode.Uri.file(filePath);
		const doc = await vscode.workspace.openTextDocument(uri);
		await vscode.window.showTextDocument(doc, { preview: false });
		return doc;
	}

	async function openTempFile(fileName: string, content: string): Promise<vscode.TextDocument> {
		fs.mkdirSync(tempDir, { recursive: true });
		const filePath = path.join(tempDir, fileName);
		fs.writeFileSync(filePath, content, 'utf8');
		const uri = vscode.Uri.file(filePath);
		const doc = await vscode.workspace.openTextDocument(uri);
		await vscode.window.showTextDocument(doc, { preview: false });
		return doc;
	}

	async function withRetries<T>(fn: () => Promise<T>, maxAttempts = 20): Promise<T> {
		let lastError: unknown;
		for (let i = 0; i < maxAttempts; i++) {
			try {
				return await fn();
			} catch (err) {
				lastError = err;
				await new Promise((resolve) => setTimeout(resolve, 250));
			}
		}
		throw lastError;
	}

	function symbolNames(symbols: vscode.DocumentSymbol[]): string[] {
		const out: string[] = [];
		const walk = (items: vscode.DocumentSymbol[]) => {
			for (const s of items) {
				out.push(s.name);
				if (s.children.length > 0) {
					walk(s.children);
				}
			}
		};
		walk(symbols);
		return out;
	}

	async function waitForProviderReady(doc: vscode.TextDocument): Promise<void> {
		await withRetries(async () => {
			const symbols = await vscode.commands.executeCommand<vscode.DocumentSymbol[]>(
				'vscode.executeDocumentSymbolProvider',
				doc.uri
			);
			if (!symbols) {
				throw new Error('symbols provider not ready yet');
			}
		});
	}

	test('Extension should be initialized', async () => {
		const ext = vscode.extensions.getExtension('jul-m.vscode-grafana-alloy-lsp');
		assert.ok(ext, 'Extension should be installed');

		await ext!.activate();
		assert.ok(ext!.isActive, 'Extension should be active');
	});

	test('Language mode should be registered', () => {
		const alloyMode = vscode.extensions.all.find(
			e => e.id === 'jul-m.vscode-grafana-alloy-lsp'
		);
		assert.ok(alloyMode, 'Grafana Alloy extension should exist');
	});

	test('Document selector should match Alloy files across URI schemes', () => {
		assert.deepStrictEqual(ALLOY_MODE, { language: 'grafana-alloy' });
	});

	
	test('Opens a real Alloy file in VS Code test window', async () => {
		const doc = await openRealValidBasicFile();
		assert.strictEqual(doc.languageId, 'grafana-alloy', 'valid-basic file should be recognized as grafana-alloy');
		assert.ok(vscode.window.activeTextEditor, 'an editor should be active');
		assert.strictEqual(
			vscode.window.activeTextEditor?.document.uri.fsPath,
			doc.uri.fsPath,
			'the active editor should display the real valid-basic file'
		);
	});

	test('Completion is contextual in forward_to expression', async () => {
		const doc = await openRealValidBasicFile();
		const completionPos = findPositionBySubstring(
			doc,
			'prometheus.remote_write.default.receiver',
			8
		);

		const completions = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				completionPos
			);
			const items = result?.items ?? [];
			if (!Array.isArray(items) || items.length === 0) {
				throw new Error('completion not ready yet');
			}
			return items;
		});
		const labels = completions.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(completions.length > 0, 'completion should return items on real file');
		assert.ok(
			labels.some((l) => l.includes('prometheus') || l.includes('receiver')),
			`completion should include contextual Alloy references, got: ${labels.slice(0, 10).join(', ')}`
		);
	});

	test('Hover resolves inside nested block (not only top-level)', async () => {
		const doc = await openRealValidBasicFile();
		const hoverPos = findPositionBySubstring(doc, 'endpoint {', 2);

		const hovers = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<vscode.Hover[]>(
				'vscode.executeHoverProvider',
				doc.uri,
				hoverPos
			);
			if (!result || result.length === 0) {
				throw new Error('hover not ready yet');
			}
			return result;
		});

		const text = hoverText(hovers);

		assert.ok(hovers.length > 0, 'hover should return at least one result in nested block');
		assert.ok(text.trim().length > 0, 'hover should contain useful content in nested block');
	});

	test('Typing loki then dot on valid-basic line 5 keeps autocomplete open with blocks below', async () => {
		const doc = await openExampleFile('valid-basic.alloy');
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');
		const originalText = doc.getText();

		try {
			editor!.selection = new vscode.Selection(new vscode.Position(4, 0), new vscode.Position(4, 0));
			await vscode.commands.executeCommand('editor.action.triggerSuggest');
			await insertAtCursor(editor!, 'loki');

			const labelsAfterLoki = await withRetries(async () => {
				const result = await vscode.commands.executeCommand<any>(
					'vscode.executeCompletionItemProvider',
					doc.uri,
					new vscode.Position(4, 4)
				);
				const items = result?.items ?? [];
				if (!Array.isArray(items) || items.length === 0) {
					throw new Error('completion not ready yet after typing loki');
				}
				return completionLabels(items);
			});

			const lokiComponents = labelsAfterLoki.filter((label) => label.startsWith('loki.'));
			assert.ok(
				lokiComponents.length >= 2,
				`expected several loki.* component suggestions after typing loki, got: ${labelsAfterLoki.slice(0, 20).join(', ')}`
			);

			await insertAtCursor(editor!, '.');
			const afterDotText = editor!.document.lineAt(4).text;
			assert.ok(
				afterDotText.startsWith('loki.'),
				`expected typed dot to be inserted in buffer, got line content: ${JSON.stringify(afterDotText)}`
			);

			const labelsAfterDot = await withRetries(async () => {
				const result = await vscode.commands.executeCommand<any>(
					'vscode.executeCompletionItemProvider',
					doc.uri,
					new vscode.Position(4, 5),
					'.'
				);
				const items = result?.items ?? [];
				if (!Array.isArray(items) || items.length === 0) {
					throw new Error('completion not ready yet after typing dot');
				}
				return completionLabels(items);
			});

			assert.ok(
				labelsAfterDot.some((label) => label.startsWith('loki.')),
				`expected autocomplete suggestions to stay available after dot on line 5, got: ${labelsAfterDot.slice(0, 20).join(', ')}`
			);
		} finally {
			await restoreDocumentText(editor!, originalText);
		}
	});

	test('Typing loki then dot on valid-basic line 20 keeps autocomplete open when no block is below', async () => {
		const doc = await openExampleFile('valid-basic.alloy');
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');
		const originalText = doc.getText();

		try {
			await ensureLineExists(editor!, 19);
			await editor!.edit((editBuilder) => {
				const targetLine = editor!.document.lineAt(19);
				editBuilder.replace(targetLine.range, '');
			});
			editor!.selection = new vscode.Selection(new vscode.Position(19, 0), new vscode.Position(19, 0));
			await vscode.commands.executeCommand('editor.action.triggerSuggest');
			await insertAtCursor(editor!, 'loki');

			const labelsAfterLoki = await withRetries(async () => {
				const result = await vscode.commands.executeCommand<any>(
					'vscode.executeCompletionItemProvider',
					doc.uri,
					new vscode.Position(19, 4)
				);
				const items = result?.items ?? [];
				if (!Array.isArray(items) || items.length === 0) {
					throw new Error('completion not ready yet after typing loki on line 20');
				}
				return completionLabels(items);
			});

			const lokiComponents = labelsAfterLoki.filter((label) => label.startsWith('loki.'));
			assert.ok(
				lokiComponents.length >= 2,
				`expected several loki.* component suggestions on line 20, got: ${labelsAfterLoki.slice(0, 20).join(', ')}`
			);

			await insertAtCursor(editor!, '.');
			const afterDotText = editor!.document.lineAt(19).text;
			assert.ok(
				afterDotText.startsWith('loki.'),
				`expected typed dot to be inserted on line 20, got line content: ${JSON.stringify(afterDotText)}`
			);

			const labelsAfterDot = await withRetries(async () => {
				const result = await vscode.commands.executeCommand<any>(
					'vscode.executeCompletionItemProvider',
					doc.uri,
					new vscode.Position(19, 5),
					'.'
				);
				const items = result?.items ?? [];
				if (!Array.isArray(items) || items.length === 0) {
					throw new Error('completion not ready yet after typing dot on line 20');
				}
				return completionLabels(items);
			});

			assert.ok(
				labelsAfterDot.some((label) => label.startsWith('loki.')),
				`expected autocomplete suggestions to stay available after dot on line 20, got: ${labelsAfterDot.slice(0, 20).join(', ')}`
			);
		} finally {
			await restoreDocumentText(editor!, originalText);
		}
	});

	test('Hover component first line uses a visible markdown kind tag', async () => {
		const doc = await openExampleFile('complex-config.alloy');
		await waitForProviderReady(doc);
		const hoverPos = findPositionBySubstring(doc, 'loki.process "main_pipeline" {', 3);

		const hovers = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<vscode.Hover[]>(
				'vscode.executeHoverProvider',
				doc.uri,
				hoverPos
			);
			if (!result || result.length === 0) {
				throw new Error('hover not ready yet');
			}
			return result;
		});

		const text = hoverText(hovers);
		const firstLine = firstSemanticHoverLine(text);
		proofLog('component-hover-first-line', firstLine);
		assert.ok(
			firstLine === '[Component] loki.process' || firstLine === '`[Component]` loki.process',
			`hover first line should expose component kind tag, got: ${text}`
		);
		assert.ok(
			!text.includes('<h3>') && !text.includes('<span'),
			`hover should not rely on raw HTML tags, got: ${text}`
		);
	});

	test('Hover function first line uses a visible markdown kind tag', async () => {
		const doc = await openTempFile(
			'function-hover.alloy',
			[
				'loki.write "logs" {',
				'  endpoint {',
				'    url = string.trim("abc", "a")',
				'  }',
				'}',
			].join('\n')
		);
		await waitForProviderReady(doc);

		const hovers = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<vscode.Hover[]>(
				'vscode.executeHoverProvider',
				doc.uri,
				new vscode.Position(2, 18)
			);
			if (!result || result.length === 0) {
				throw new Error('hover not ready yet');
			}
			return result;
		});

		const text = hoverText(hovers);
		const firstLine = firstSemanticHoverLine(text);
		proofLog('function-hover-first-line', firstLine);
		assert.ok(
			(firstLine.startsWith('[Function] string.trim(') || firstLine.startsWith('`[Function]` string.trim(')) &&
				firstLine.endsWith(') -> string'),
			`function hover first line should be a visible markdown kind tag, got: ${text}`
		);
		assert.ok(
			!text.includes('<h3>') && !text.includes('<span'),
			`function hover should not rely on raw HTML tags, got: ${text}`
		);
	});

	test('VS Code completion orders loki.process arguments before blocks', async () => {
		const doc = await openTempFile(
			'loki-process-order.alloy',
			[
				'loki.write "default" {',
				'  endpoint {',
				'    url = "http://localhost:3100/loki/api/v1/push"',
				'  }',
				'}',
				'',
				'loki.process "main_pipeline" {',
				'  ',
				'}',
			].join('\n')
		);
		await waitForProviderReady(doc);
		const completionPos = new vscode.Position(7, 2);

		const completions = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				completionPos
			);
			const items = result?.items ?? [];
			if (!Array.isArray(items) || items.length === 0) {
				throw new Error('completion not ready yet');
			}
			return items;
		});

		const normalized = completions.map((item: any) => ({
			label: typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? ''),
			detail: String(item?.detail ?? ''),
		}));
		const firstBlockIndex = normalized.findIndex((item) => item.detail.startsWith('Block | '));
		assert.ok(firstBlockIndex >= 0, `expected at least one block completion, got: ${JSON.stringify(normalized.slice(0, 20))}`);

		const argumentAfterBlock = normalized.slice(firstBlockIndex + 1).find((item) => item.detail.startsWith('Argument | '));
		assert.strictEqual(
			argumentAfterBlock,
			undefined,
			`expected all arguments before blocks, got: ${JSON.stringify(normalized.slice(0, 20))}`
		);

		const relevant = normalized.filter(
			(item) => item.detail.startsWith('Argument | ') || item.detail.startsWith('Block | ')
		);
		proofLog('loki-process-visible-order', relevant.slice(0, 12));
		const firstStageIndex = relevant.findIndex((item) => item.label.startsWith('stage.'));
		assert.ok(firstStageIndex >= 0, `expected stage.* block completions, got: ${JSON.stringify(relevant.slice(0, 12))}`);
		const hasCoreArgumentBeforeStage = relevant
			.slice(0, firstStageIndex)
			.some((item) => item.label === 'receiver' || item.label === 'forward_to');
		assert.ok(
			hasCoreArgumentBeforeStage,
			`expected receiver/forward_to argument before stage.* blocks, got: ${JSON.stringify(relevant.slice(0, 12))}`
		);
		const forwardToIndex = relevant.findIndex((item) => item.label === 'forward_to');
		if (forwardToIndex >= 0) {
			assert.ok(
				forwardToIndex < firstStageIndex,
				`expected forward_to before stage.* blocks when suggested, got: ${JSON.stringify(relevant.slice(0, 12))}`
			);
		}
	});

	test('Incomplete in-progress line keeps non-empty top-level document completion', async () => {
		const doc = await openTempFile(
			'incomplete-line-context.alloy',
			[
				'prometheus.scrape "default" {',
				'  targets = [{"__address__" = "localhost:9090"}]',
				'}',
				'',
			].join('\n')
		);
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');
		await editor!.edit((editBuilder) => {
			editBuilder.insert(new vscode.Position(3, 0), 'logging {');
		});

		const completions = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(4, 0)
			);
			const items = result?.items ?? [];
			if (!Array.isArray(items) || items.length === 0) {
				throw new Error('completion not ready yet');
			}
			return items;
		});

		const labels = completions.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(
			labels.some((l) => l.includes('prometheus') || l.includes('logging')),
			`expected top-level completion after incomplete line edit, got: ${labels.slice(0, 15).join(', ')}`
		);
	});

	test('Document symbols stay non-empty while editing an incomplete line', async () => {
		const doc = await openTempFile(
			'incomplete-line-symbols.alloy',
			[
				'loki.source.file "condor" {',
				'\ttargets = local.file_match.condor.targets',
				'\ttail_from_end = true',
				'}',
				'',
				'loki.source.file "bitvize" {',
				'\tforward_to = [loki.process.condor.receiver]',
				'}',
			].join('\n')
		);
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');
		await editor!.edit((editBuilder) => {
			// Keep the line intentionally incomplete, as in real typing.
			editBuilder.replace(new vscode.Range(new vscode.Position(6, 2), new vscode.Position(6, 12)), 'forw');
		});

		const symbols = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<vscode.DocumentSymbol[]>(
				'vscode.executeDocumentSymbolProvider',
				doc.uri
			);
			if (!result || result.length === 0) {
				throw new Error('document symbols collapsed to empty while line is incomplete');
			}
			return result;
		});

		const names = symbolNames(symbols);
		assert.ok(
			names.some((name) => name.includes('loki.source.file "condor"')),
			`expected symbols to keep previous structure, got: ${names.join(', ')}`
		);
		assert.ok(
			names.some((name) => name.includes('loki.source.file "bitvize"')),
			`expected sibling structure to stay visible during incomplete edit, got: ${names.join(', ')}`
		);
	});

	test('Completion in sibling empty loki.source.file block proposes expected arguments', async () => {
		const doc = await openTempFile(
			'sibling-empty-block.alloy',
			[
				'loki.source.file "condor" {',
				'\ttargets = local.file_match.condor.targets',
				'\ttail_from_end = true',
				'\tforward_to    = [loki.process.condor.receiver]',
				'}',
				'',
				'loki.source.file "bitvize" {',
				'\t',
				'}',
			].join('\n')
		);
		await waitForProviderReady(doc);

		const result = await vscode.commands.executeCommand<any>(
			'vscode.executeCompletionItemProvider',
			doc.uri,
			new vscode.Position(7, 1)
		);
		const completions = result?.items ?? [];
		assert.ok(Array.isArray(completions) && completions.length > 0, 'expected immediate completion items in sibling block');

		const labels = completions.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(labels.includes('targets'), `expected targets in completion, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(labels.includes('tail_from_end'), `expected tail_from_end in completion, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(labels.includes('forward_to'), `expected forward_to in completion, got: ${labels.slice(0, 20).join(', ')}`);
	});

	test('After deleting enum line, ctrl+space falls back to arguments not enum values', async () => {
		const doc = await openTempFile(
			'stale-enum-context.alloy',
			[
				'logging {',
				'\tformat = "logfmt"',
				'\tlevel  = "info"',
				'}',
			].join('\n')
		);
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');
		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(new vscode.Position(1, 0), new vscode.Position(2, 0)));
		});

		const completions = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(1, 1)
			);
			const items = result?.items ?? [];
			if (!Array.isArray(items) || items.length === 0) {
				throw new Error('completion not ready yet');
			}
			return items;
		});

		const labels = completions.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(labels.includes('format'), `expected logging arguments after line deletion, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"logfmt"'), `unexpected stale enum value "logfmt" after line deletion: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"json"'), `unexpected stale enum value "json" after line deletion: ${labels.slice(0, 20).join(', ')}`);
	});

	test('After typing format = then clearing line content, ctrl+space returns arguments (no stale enum)', async () => {
		const doc = await openTempFile(
			'stale-enum-clear-line.alloy',
			[
				'logging {',
				'\t',
				'\tlevel  = "info"',
				'}',
			].join('\n')
		);
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');

		// Simulate accepting "format =" completion and opening value suggestions.
		await editor!.edit((editBuilder) => {
			editBuilder.insert(new vscode.Position(1, 1), 'format = ');
		});

		const enumCompletions = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(1, 10)
			);
			const items = result?.items ?? [];
			if (!Array.isArray(items) || items.length === 0) {
				throw new Error('value completion not ready yet');
			}
			return items;
		});
		const enumLabels = enumCompletions.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(
			enumLabels.includes('"logfmt"') || enumLabels.includes('"json"'),
			`expected enum values after typing format =, got: ${enumLabels.slice(0, 20).join(', ')}`
		);

		// User deletes the line content but keeps indentation.
		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(new vscode.Position(1, 1), new vscode.Position(1, 10)));
		});

		const argCompletions = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(1, 1)
			);
			const items = result?.items ?? [];
			if (!Array.isArray(items) || items.length === 0) {
				throw new Error('argument completion not ready yet');
			}
			return items;
		});

		const labels = argCompletions.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(labels.includes('format'), `expected logging arguments after clearing line, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"logfmt"'), `unexpected stale enum value "logfmt" after clearing line: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"json"'), `unexpected stale enum value "json" after clearing line: ${labels.slice(0, 20).join(', ')}`);
	});

	test('After accepting format snippet then deleting whole line, ctrl+space returns arguments (no stale enum)', async () => {
		const doc = await openTempFile(
			'stale-enum-accept-delete-line.alloy',
			[
				'logging {',
				'\t',
				'\tlevel  = "info"',
				'}',
			].join('\n')
		);
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');

		// Simulates accepting the "format =" completion.
		await editor!.edit((editBuilder) => {
			editBuilder.insert(new vscode.Position(1, 1), 'format = ');
		});

		const lineAfterAccept = doc.lineAt(1).text;
		assert.ok(lineAfterAccept.includes('format'), `expected format assignment after completion accept, got: ${lineAfterAccept}`);

		const enumResult = await vscode.commands.executeCommand<any>(
			'vscode.executeCompletionItemProvider',
			doc.uri,
			new vscode.Position(1, lineAfterAccept.length)
		);
		const enumCompletions = enumResult?.items ?? [];
		assert.ok(Array.isArray(enumCompletions) && enumCompletions.length > 0, 'expected immediate enum/value completion after format assignment');
		const enumLabels = enumCompletions.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		proofLog('post-accept-format-completion-labels', enumLabels.slice(0, 20));

		// Deletes the whole line, then types a tab again.
		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(new vscode.Position(1, 0), new vscode.Position(2, 0)));
		});
		await editor!.edit((editBuilder) => {
			editBuilder.insert(new vscode.Position(1, 0), '\t\n');
		});

		const argResult = await vscode.commands.executeCommand<any>(
			'vscode.executeCompletionItemProvider',
			doc.uri,
			new vscode.Position(1, 1)
		);
		const argCompletions = argResult?.items ?? [];
		assert.ok(Array.isArray(argCompletions) && argCompletions.length > 0, 'expected immediate argument completion after delete+retab');

		const labels = argCompletions.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(labels.includes('format'), `expected logging arguments after delete+retab, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"logfmt"'), `unexpected stale enum value "logfmt" after delete+retab: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"json"'), `unexpected stale enum value "json" after delete+retab: ${labels.slice(0, 20).join(', ')}`);
	});

	test('Regression: delete "=" then delete "format" should recover argument completions', async () => {
		const doc = await openTempFile(
			'regression-delete-equals-then-attr.alloy',
			[
				'logging {',
				'\tformat = ',
				'\tlevel  = "info"',
				'}',
			].join('\n')
		);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');

		await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(1, 11)
			);
			const items = result?.items ?? [];
			if (!Array.isArray(items) || items.length === 0) {
				throw new Error('initial completion not ready yet');
			}
			return items;
		});

		// Step 1: remove '=' only: "format = ..." -> "format ..."
		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(new vscode.Position(1, 8), new vscode.Position(1, 10)));
		});

		// Step 2: remove the attribute token: "format"
		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(new vscode.Position(1, 1), new vscode.Position(1, 7)));
		});

		const argCompletions = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(1, 1)
			);
			const items = result?.items ?? [];
			if (!Array.isArray(items) || items.length === 0) {
				throw new Error('argument completion not ready yet');
			}
			return items;
		});

		const labels = argCompletions.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(labels.includes('format'), `expected format argument after deletion sequence, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(labels.includes('write_to'), `expected write_to argument after deletion sequence, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"logfmt"'), `unexpected stale enum value "logfmt" after deletion sequence: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"json"'), `unexpected stale enum value "json" after deletion sequence: ${labels.slice(0, 20).join(', ')}`);
	});

	test('Incremental edit: adding sibling block then immediate completion proposes full loki.source.file args', async () => {
		const doc = await openTempFile(
			'incremental-sibling-block.alloy',
			[
				'loki.source.file "condor" {',
				'\ttargets = local.file_match.condor.targets',
				'\ttail_from_end = true',
				'\tforward_to    = [loki.process.condor.receiver]',
				'}',
			].join('\n')
		);
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');

		await editor!.edit((editBuilder) => {
			editBuilder.insert(
				new vscode.Position(5, 0),
				'\n\nloki.source.file "bitvize" {\n\t\n}\n'
			);
		});

		const result = await vscode.commands.executeCommand<any>(
			'vscode.executeCompletionItemProvider',
			doc.uri,
			new vscode.Position(7, 1)
		);
		const items = result?.items ?? [];
		assert.ok(Array.isArray(items) && items.length > 0, 'expected immediate completion items after incremental sibling add');

		const labels = items.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(labels.includes('targets'), `expected targets in completion, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(labels.includes('tail_from_end'), `expected tail_from_end in completion, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(labels.includes('forward_to'), `expected forward_to in completion, got: ${labels.slice(0, 20).join(', ')}`);
	});

	test('Incremental edit: logging format then delete line keeps argument completion immediately', async () => {
		const doc = await openTempFile('incremental-logging-stale-enum.alloy', '');

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');

		await editor!.edit((editBuilder) => {
			editBuilder.insert(new vscode.Position(0, 0), 'logging {\n\t\n\tlevel  = "info"\n}\n');
		});

		await editor!.edit((editBuilder) => {
			editBuilder.insert(new vscode.Position(1, 1), 'format = ');
		});

		const enumResult = await vscode.commands.executeCommand<any>(
			'vscode.executeCompletionItemProvider',
			doc.uri,
			new vscode.Position(1, 10)
		);
		const enumItems = enumResult?.items ?? [];
		assert.ok(Array.isArray(enumItems) && enumItems.length > 0, 'expected immediate enum/value completion');

		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(new vscode.Position(1, 0), new vscode.Position(2, 0)));
		});
		await editor!.edit((editBuilder) => {
			editBuilder.insert(new vscode.Position(1, 0), '\t\n');
		});

		const argResult = await vscode.commands.executeCommand<any>(
			'vscode.executeCompletionItemProvider',
			doc.uri,
			new vscode.Position(1, 1)
		);
		const argItems = argResult?.items ?? [];
		assert.ok(Array.isArray(argItems) && argItems.length > 0, 'expected immediate argument completion after delete+retab');

		const labels = argItems.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(labels.includes('format'), `expected logging arguments after delete+retab, got: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"logfmt"'), `unexpected stale enum value "logfmt" after delete+retab: ${labels.slice(0, 20).join(', ')}`);
		assert.ok(!labels.includes('"json"'), `unexpected stale enum value "json" after delete+retab: ${labels.slice(0, 20).join(', ')}`);
	});

	test('sibling block with attrs cleared incrementally re-proposes all 3 arguments', async () => {
		// bitvize starts with all 3 attrs populated.
		// The user deletes the content of each attr one by one (keeping the indented blank line).
		// After every cleared attr, it must reappear in completions.
		// When all three are gone, all three must be suggested simultaneously.
		const doc = await openTempFile(
			'bug1-sibling-full-then-empty.alloy',
			[
				'loki.source.file "condor" {',
				'\ttargets = local.file_match.condor.targets',
				'\ttail_from_end = true',
				'\tforward_to    = [loki.process.condor.receiver]',
				'}',
				'loki.source.file "bitvize" {',
				'\ttargets = local.file_match.bitvize.targets',
				'\ttail_from_end = false',
				'\tforward_to    = [loki.process.bitvize.receiver]',
				'}',
			].join('\n')
		);
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');

		// Step 0: all attrs present in bitvize → none of the 3 should be offered.
		const step0 = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(6, 1)
			);
			const items = result?.items ?? [];
			// We expect items (other attrs or blocks may appear), but NOT the 3 already-declared ones.
			return items;
		});
		const labels0 = step0.map((item: any) =>
			typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
		);
		assert.ok(!labels0.includes('targets'), `step0: targets must not be offered when already declared, got: ${labels0.slice(0, 20).join(', ')}`);
		assert.ok(!labels0.includes('tail_from_end'), `step0: tail_from_end must not be offered when already declared, got: ${labels0.slice(0, 20).join(', ')}`);
		assert.ok(!labels0.includes('forward_to'), `step0: forward_to must not be offered when already declared, got: ${labels0.slice(0, 20).join(', ')}`);

		// Step 1: delete content of forward_to on line 8 (keep leading \t).
		// Line 8: "\tforward_to    = [loki.process.bitvize.receiver]" — len 48
		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(new vscode.Position(8, 1), new vscode.Position(8, 48)));
		});
		const step1 = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(6, 1)
			);
			const items = result?.items ?? [];
			const found = items.map((item: any) =>
				typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
			);
			if (!found.includes('forward_to')) {
				throw new Error(`forward_to not yet offered, got: ${found.slice(0, 10).join(', ')}`);
			}
			return found;
		});
		assert.ok(step1.includes('forward_to'), `step1: expected forward_to after clearing it, got: ${step1.slice(0, 20).join(', ')}`);
		assert.ok(!step1.includes('targets'), `step1: targets still present, must not appear, got: ${step1.slice(0, 20).join(', ')}`);
		assert.ok(!step1.includes('tail_from_end'), `step1: tail_from_end still present, must not appear, got: ${step1.slice(0, 20).join(', ')}`);

		// Step 2: delete content of tail_from_end on line 7. "\ttail_from_end = false" — len 22
		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(new vscode.Position(7, 1), new vscode.Position(7, 22)));
		});
		const step2 = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(6, 1)
			);
			const items = result?.items ?? [];
			const found = items.map((item: any) =>
				typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
			);
			if (!found.includes('forward_to') || !found.includes('tail_from_end')) {
				throw new Error(`missing cleared attrs: ${found.slice(0, 10).join(', ')}`);
			}
			return found;
		});
		assert.ok(step2.includes('forward_to'), `step2: expected forward_to, got: ${step2.slice(0, 20).join(', ')}`);
		assert.ok(step2.includes('tail_from_end'), `step2: expected tail_from_end, got: ${step2.slice(0, 20).join(', ')}`);
		assert.ok(!step2.includes('targets'), `step2: targets still present, must not appear, got: ${step2.slice(0, 20).join(', ')}`);

		// Step 3: delete content of targets on line 6. "\ttargets = local.file_match.bitvize.targets" — len 43
		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(new vscode.Position(6, 1), new vscode.Position(6, 43)));
		});
		const step3 = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(6, 1)
			);
			const items = result?.items ?? [];
			const found = items.map((item: any) =>
				typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
			);
			if (!found.includes('targets') || !found.includes('forward_to') || !found.includes('tail_from_end')) {
				throw new Error(`missing attrs after clearing all bitvize content: ${found.slice(0, 10).join(', ')}`);
			}
			return found;
		});
		assert.ok(step3.includes('targets'), `expected 'targets' after clearing all bitvize attrs, got: ${step3.slice(0, 20).join(', ')}`);
		assert.ok(step3.includes('tail_from_end'), `expected 'tail_from_end' after clearing all bitvize attrs, got: ${step3.slice(0, 20).join(', ')}`);
		assert.ok(step3.includes('forward_to'), `expected 'forward_to' after clearing all bitvize attrs, got: ${step3.slice(0, 20).join(', ')}`);
	});

	test('char-by-char deletion from accepted "logfmt" value returns arg completions not enum', async () => {
		// Start with valid logging block — format = "logfmt" accepted as a complete value.
		// No other attributes are pre-declared, so after erasing "format = \"logfmt\"" both
		// format and level must be offered.  The server must NOT return stale enum values
		// ("logfmt"/"json"): those belong to the now-absent value context.
		const doc = await openTempFile(
			'bug2-char-delete-enum.alloy',
			['logging {', '\tformat = "logfmt"', '}'].join('\n')
		);
		await waitForProviderReady(doc);

		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');

		// Baseline: cursor at end of "logfmt" → enum completions must be active.
		const baseline = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(1, 17)
			);
			const items = result?.items ?? [];
			if (items.length === 0) {
				throw new Error('baseline completion not ready');
			}
			return items.map((item: any) =>
				typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
			);
		});
		assert.ok(
			baseline.includes('"logfmt"') || baseline.includes('"json"'),
			`baseline: expected enum values at end of "logfmt", got: ${baseline.slice(0, 20).join(', ')}`
		);

		// Delete everything after the leading tab on line 1 in a single range delete.
		// Before: '\tformat = "logfmt"' (18 chars, positions 0-17)
		// After:  '\t'  (1 char — only the tab remains)
		const line1Len = editor!.document.lineAt(1).text.length;
		await editor!.edit((editBuilder) => {
			editBuilder.delete(new vscode.Range(
				new vscode.Position(1, 1),
				new vscode.Position(1, line1Len)
			));
		});

		// After deletion, line 1 is "\t".
		// Ctrl+Space must return attribute completions, NOT stale enum values.
		const result = await withRetries(async () => {
			const res = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				new vscode.Position(1, 1)
			);
			const items = res?.items ?? [];
			const found = items.map((item: any) =>
				typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '')
			);
			if (!found.includes('format')) {
				throw new Error(`'format' not yet offered after deletion: ${found.slice(0, 10).join(', ')}`);
			}
			return found;
		});

		assert.ok(!result.includes('"logfmt"'), `stale "logfmt" still shown after deletion to \\t: ${result.slice(0, 20).join(', ')}`);
		assert.ok(!result.includes('"json"'), `stale "json" still shown after deletion to \\t: ${result.slice(0, 20).join(', ')}`);
		assert.ok(result.includes('format'), `expected 'format' arg after deletion, got: ${result.slice(0, 20).join(', ')}`);
		assert.ok(result.includes('level'), `expected 'level' arg after deletion, got: ${result.slice(0, 20).join(', ')}`);
	});

	test('Pre-typed quote completion does not provide quoted enum insert text', async () => {
		const doc = await openTempFile(
			'pretyped-quote-enum.alloy',
			[
				'logging {',
				'\tlevel = ""',
				'}',
			].join('\n')
		);
		const quoteLine = doc.lineAt(1).text;
		const firstQuote = quoteLine.indexOf('"');
		assert.ok(firstQuote >= 0, `expected quote in enum test line, got: ${quoteLine}`);
		const cursor = new vscode.Position(1, firstQuote + 1);

		const completionList = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<any>(
				'vscode.executeCompletionItemProvider',
				doc.uri,
				cursor
			);
			const items = result?.items ?? [];
			if (!Array.isArray(items) || items.length === 0) {
				throw new Error('completion not ready yet');
			}
			return result;
		});

		const items = completionList.items ?? [];
		const infoItem = items.find((item: any) => {
			const label = typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '');
			return label === '"info"' || label === 'info';
		});
		assert.ok(infoItem, 'expected enum value info in completion list');

		const insertText = String(infoItem.insertText ?? '');
		assert.ok(
			insertText === '' || insertText === 'info',
			`expected unquoted insertText when quote is pre-typed, got: ${JSON.stringify(insertText)}`
		);
	});

	test('Complex-config line 20 and 63: completion between "" suggests refs/functions and replaces exact quotes', async function () {
		// VS Code only shows the suggest widget in a focused window, which a developer may be using for something else.
		if (!vscode.window.state.focused && !process.env.CI) {
			this.skip();
		}
		const doc = await openExampleFile('complex-config.alloy');
		await waitForProviderReady(doc);
		const editor = vscode.window.activeTextEditor;
		assert.ok(editor, 'an active editor is required');
		const originalText = doc.getText();

		const extractReplacingRange = (item: any): any => {
			if (item?.textEdit?.range) {
				return item.textEdit.range;
			}
			const range = item?.range;
			if (!range) {
				return undefined;
			}
			if (range.replacing) {
				return range.replacing;
			}
			if (range.start && range.end) {
				return range;
			}
			return undefined;
		};

		const extractInsertedText = (item: any): string => {
			const value = item?.textEdit?.newText ?? item?.insertText ?? '';
			if (typeof value === 'string') {
				return value;
			}
			if (value && typeof value.value === 'string') {
				return value.value;
			}
			return String(value ?? '');
		};

		const lines = doc.getText().split(/\r?\n/);
		const marker = '// Empty string autocomplete test';
		const marked = lines
			.map((line, index) => ({ line, index }))
			.filter((entry) => entry.line.includes(marker));

		assert.strictEqual(marked.length, 2, `expected 2 marker lines, got ${marked.length}`);
		assert.strictEqual(marked[0].index + 1, 25, 'first marker should be line 25');
		assert.strictEqual(marked[1].index + 1, 68, 'second marker should be line 68');

		try {
			for (const entry of marked) {
				await restoreDocumentText(editor!, originalText);
				const lineText: string = editor!.document.lineAt(entry.index).text;
				const quoteStart: number = lineText.indexOf('""');
				assert.ok(quoteStart >= 0, `expected empty string literal on line ${entry.index + 1}`);

				editor!.selection = new vscode.Selection(
					new vscode.Position(entry.index, quoteStart + 1),
					new vscode.Position(entry.index, quoteStart + 1)
				);
				await vscode.commands.executeCommand('editor.action.triggerSuggest');

				const completionList = await withRetries(async () => {
					const result = await vscode.commands.executeCommand<any>(
						'vscode.executeCompletionItemProvider',
						editor!.document.uri,
						new vscode.Position(entry.index, quoteStart + 1)
					);
					const items = result?.items ?? [];
					proofLog(`quoted-empty-completion-count-line-${entry.index + 1}`, items.length);
					assert.ok(Array.isArray(items) && items.length > 0, `NO completion items returned on line ${entry.index + 1}`);
					return result;
				});

				const items = completionList.items ?? [];
				const refItem = items.find((item: any) => {
					const label = typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '');
					return label.startsWith('local.file.') && label.endsWith('.content');
				});
				assert.ok(refItem, `expected local.file.*.content suggestion on line ${entry.index + 1}`);
				const refRange = extractReplacingRange(refItem);
				assert.ok(refRange, `expected reference replacing range on line ${entry.index + 1}`);
				assert.strictEqual(Number(refRange.start.character), quoteStart);
				assert.strictEqual(Number(refRange.end.character), quoteStart + 2);

				const fnItem = items.find((item: any) => {
					const label = typeof item?.label === 'string' ? item.label : String(item?.label?.label ?? '');
					return label === 'string.trim';
				});
				assert.ok(fnItem, `expected string.trim suggestion on line ${entry.index + 1}`);
				const fnRange = extractReplacingRange(fnItem);
				assert.ok(fnRange, `expected function replacing range on line ${entry.index + 1}`);
				assert.strictEqual(Number(fnRange.start.character), quoteStart);
				assert.strictEqual(Number(fnRange.end.character), quoteStart + 2);
				assert.ok(
					extractInsertedText(fnItem).includes('string.trim('),
					`expected function textEdit to insert string.trim snippet on line ${entry.index + 1}`
				);

				const beforeAccept = editor!.document.lineAt(entry.index).text;
				// The suggest widget opens asynchronously and ignores the accept command until it is visible.
				const afterAccept = await withRetries(async () => {
					await vscode.commands.executeCommand('acceptSelectedSuggestion');
					const text = editor!.document.lineAt(entry.index).text;
					assert.notStrictEqual(
						text,
						beforeAccept,
						`acceptSelectedSuggestion did not change line ${entry.index + 1}; suggest widget likely not usable in real UI path`
					);
					return text;
				});
				proofLog(`quoted-empty-accept-line-${entry.index + 1}`, { before: beforeAccept, after: afterAccept });

				assert.ok(
					!afterAccept.includes('""'),
					`line ${entry.index + 1} still contains empty quotes after accepting suggestion: ${afterAccept}`
				);
			}
		} finally {
			await restoreDocumentText(editor!, originalText);
		}
	});

	test('Document symbols resolve full structure including nested blocks', async () => {
		const doc = await openRealValidBasicFile();

		const symbols = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<vscode.DocumentSymbol[]>(
				'vscode.executeDocumentSymbolProvider',
				doc.uri
			);
			if (!result || result.length === 0) {
				throw new Error('symbols not ready yet');
			}
			return result;
		});

		const names = symbolNames(symbols);
		assert.ok(symbols.length > 0, 'document symbols should be resolved on real file');
		assert.ok(
			names.some((n) => n.includes('prometheus.scrape')),
			`symbols should include top-level scrape block, got: ${names.join(', ')}`
		);
		assert.ok(
			names.some((n) => n.includes('endpoint') || n.includes('basic_auth') || n.includes('wal')),
			`symbols should include nested blocks, got: ${names.join(', ')}`
		);
	});

	test('Definition resolves forward_to target location', async () => {
		const doc = await openRealValidBasicFile();
		const refPos = findPositionBySubstring(doc, 'prometheus.remote_write.default.receiver', 12);
		const targetDeclPos = findPositionBySubstring(doc, 'prometheus.remote_write "default" {', 0);

		const defs = await withRetries(async () => {
			const result = await vscode.commands.executeCommand<vscode.Location[] | vscode.LocationLink[]>(
				'vscode.executeDefinitionProvider',
				doc.uri,
				refPos
			);
			if (!result || result.length === 0) {
				throw new Error('definition not ready yet');
			}
			return result;
		});

		const first = defs[0] as vscode.Location | vscode.LocationLink;
		const targetLine = 'targetRange' in first
			? (first.targetSelectionRange?.start.line ?? first.targetRange.start.line)
			: first.range.start.line;
		assert.ok(defs.length > 0, 'definition should return at least one target');
		assert.ok(
			targetLine >= targetDeclPos.line && targetLine <= targetDeclPos.line + 3,
			`definition should point near prometheus.remote_write block, got line ${targetLine}, expected around ${targetDeclPos.line}`
		);
	});

	test('Every example file opens in the test editor', async () => {
		for (const fileName of listExampleFiles()) {
			const doc = await openExampleFile(fileName);
			assert.strictEqual(doc.languageId, 'grafana-alloy', `${fileName} should be recognized as grafana-alloy`);
			assert.strictEqual(
				vscode.window.activeTextEditor?.document.uri.fsPath,
				doc.uri.fsPath,
				`${fileName} should be the active editor`
			);
		}
	});

	test('Every example file resolves document symbols', async () => {
		for (const fileName of listExampleFiles()) {
			const doc = await openExampleFile(fileName);
			await waitForProviderReady(doc);

			const symbols = await vscode.commands.executeCommand<vscode.DocumentSymbol[]>(
				'vscode.executeDocumentSymbolProvider',
				doc.uri
			);
			assert.ok(symbols, `${fileName} should return a symbol payload`);
		}
	});

	test('Formatting runs on every example file and rewrites the formatting fixture', async () => {
		for (const fileName of listExampleFiles()) {
			const doc = await openExampleFile(fileName);
			await waitForProviderReady(doc);

			const edits = await vscode.commands.executeCommand<vscode.TextEdit[] | null>(
				'vscode.executeFormatDocumentProvider',
				doc.uri,
				{ tabSize: 2, insertSpaces: true }
			);

			assert.ok(
				edits === null || edits === undefined || Array.isArray(edits),
				`${fileName} should return format edits array or null`
			);

			if (fileName === 'needs-formatting.alloy') {
				assert.ok(edits && edits.length > 0, 'needs-formatting.alloy should produce formatting edits');
			}
		}
	});
});
