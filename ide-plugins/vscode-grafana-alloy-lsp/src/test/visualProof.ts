import * as fs from 'fs';
import * as http from 'http';
import * as net from 'net';
import * as os from 'os';
import * as path from 'path';
import { ChildProcessWithoutNullStreams, spawn } from 'child_process';

import { downloadAndUnzipVSCode } from '@vscode/test-electron';
import { Browser, Locator, Page, chromium } from 'playwright-core';

const workspaceRoot = path.resolve(__dirname, '../..');
const exampleFile = path.join(workspaceRoot, 'examples', 'complex-config.alloy');
const artifactDir = path.join(workspaceRoot, 'artifacts', 'visual-proof');

type Session = {
	browser: Browser;
	child: ChildProcessWithoutNullStreams;
	page: Page;
	debugPort: number;
	userDataDir: string;
	extensionsDir: string;
};

async function main(): Promise<void> {
	fs.mkdirSync(artifactDir, { recursive: true });

	const vscodeExecutablePath = await downloadAndUnzipVSCode({
		cachePath: path.join(workspaceRoot, '.vscode-test'),
		version: 'stable',
	});

	await captureHoverProof(vscodeExecutablePath);
	await captureCompletionProof(vscodeExecutablePath);

	console.log(`[proof] hover-full: ${path.join(artifactDir, 'hover-full.png')}`);
	console.log(`[proof] hover-widget: ${path.join(artifactDir, 'hover-widget.png')}`);
	console.log(`[proof] completion-full: ${path.join(artifactDir, 'completion-full.png')}`);
	console.log(`[proof] completion-widget: ${path.join(artifactDir, 'completion-widget.png')}`);
}

async function captureHoverProof(vscodeExecutablePath: string): Promise<void> {
	const session = await launchVsCodeSession(vscodeExecutablePath, 31, 4);
	try {
		await focusEditor(session.page);
		const hover = await retry(async () => {
			await focusEditor(session.page);
			await session.page.keyboard.press('Escape');
			await triggerHover(session.page);

			const widget = session.page.locator('.monaco-hover').filter({ hasText: 'loki.process' }).last();
			await widget.waitFor({ state: 'visible', timeout: 1500 });

			const text = (await widget.textContent()) ?? '';
			if (!text.includes('[Component]') || !text.includes('loki.process')) {
				throw new Error(`unexpected hover text: ${text}`);
			}

			return widget;
		}, 20, 500);

		await session.page.screenshot({ path: path.join(artifactDir, 'hover-full.png') });
		await hover.screenshot({ path: path.join(artifactDir, 'hover-widget.png') });
	} finally {
		await closeSession(session);
	}
}

async function captureCompletionProof(vscodeExecutablePath: string): Promise<void> {
	const session = await launchVsCodeSession(vscodeExecutablePath, 34, 3);
	try {
		await focusEditor(session.page);
		const widget = await retry(async () => {
			await focusEditor(session.page);
			await session.page.keyboard.press('Escape');
			await triggerCompletion(session.page);

			const suggest = session.page.locator('.suggest-widget').filter({ hasText: 'forward_to' }).last();
			await suggest.waitFor({ state: 'visible', timeout: 1500 });

			const text = (await suggest.textContent()) ?? '';
			if (!text.includes('forward_to') || !text.includes('receiver') || !text.includes('stage.cri')) {
				throw new Error(`unexpected completion text: ${text}`);
			}

			return suggest;
		}, 20, 500);

		await session.page.screenshot({ path: path.join(artifactDir, 'completion-full.png') });
		await widget.screenshot({ path: path.join(artifactDir, 'completion-widget.png') });
	} finally {
		await closeSession(session);
	}
}

async function launchVsCodeSession(
	vscodeExecutablePath: string,
	line: number,
	column: number
): Promise<Session> {
	const debugPort = await getFreePort();
	const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'alloy-proof-user-data-'));
	const extensionsDir = fs.mkdtempSync(path.join(os.tmpdir(), 'alloy-proof-extensions-'));

	const args = [
		'--no-sandbox',
		'--disable-gpu-sandbox',
		'--disable-updates',
		'--disable-workspace-trust',
		'--disable-telemetry',
		'--skip-welcome',
		'--skip-release-notes',
		`--user-data-dir=${userDataDir}`,
		`--extensions-dir=${extensionsDir}`,
		`--extensionDevelopmentPath=${workspaceRoot}`,
		`--remote-debugging-port=${debugPort}`,
		'--goto',
		`${exampleFile}:${line}:${column}`,
	];

	const child = spawn(vscodeExecutablePath, args, {
		cwd: workspaceRoot,
		env: {
			...process.env,
			ELECTRON_ENABLE_LOGGING: '0',
			VSCODE_LOG_LEVEL: 'error',
		},
		stdio: 'pipe',
	});

	child.stdout.on('data', () => undefined);
	child.stderr.on('data', () => undefined);

	await waitForDevTools(debugPort, child);
	const browser = await chromium.connectOverCDP(`http://127.0.0.1:${debugPort}`);
	const page = await waitForWorkbenchPage(browser);
	await waitForWorkbenchReady(page);

	return { browser, child, page, debugPort, userDataDir, extensionsDir };
}

async function closeSession(session: Session): Promise<void> {
	try {
		await session.browser.close();
	} catch {
		// Ignore close errors during teardown.
	}

	if (session.child.exitCode === null && !session.child.killed) {
		session.child.kill('SIGTERM');
		await waitForProcessExit(session.child, 5000);
		if (session.child.exitCode === null && !session.child.killed) {
			session.child.kill('SIGKILL');
			await waitForProcessExit(session.child, 5000);
		}
	}
}

async function waitForProcessExit(child: ChildProcessWithoutNullStreams, timeoutMs: number): Promise<void> {
	if (child.exitCode !== null) {
		return;
	}

	await Promise.race([
		new Promise<void>((resolve) => {
			child.once('exit', () => resolve());
			child.once('close', () => resolve());
		}),
		delay(timeoutMs),
	]);
}

async function waitForWorkbenchReady(page: Page): Promise<void> {
	await page.locator('.monaco-workbench').first().waitFor({ state: 'visible', timeout: 30000 });
	await page.locator('.monaco-editor').first().waitFor({ state: 'visible', timeout: 30000 });
	await retry(async () => {
		const text = (await page.locator('.monaco-editor').first().textContent()) ?? '';
		if (!text.includes('loki.process') || !text.includes('main_pipeline')) {
			throw new Error('editor content not ready');
		}
	}, 20, 250);
}

async function waitForWorkbenchPage(browser: Browser): Promise<Page> {
	const startedAt = Date.now();
	while (Date.now() - startedAt < 30000) {
		for (const context of browser.contexts()) {
			for (const page of context.pages()) {
				try {
					const workbench = page.locator('.monaco-workbench').first();
					if (await workbench.count()) {
						await workbench.waitFor({ state: 'visible', timeout: 1000 });
						return page;
					}
				} catch {
					// Keep polling until the workbench renderer is available.
				}
			}
		}
		await delay(250);
	}

	throw new Error('Timed out waiting for VS Code workbench page');
}

async function focusEditor(page: Page): Promise<void> {
	await page.locator('.monaco-editor').first().waitFor({ state: 'visible', timeout: 30000 });
	await delay(100);
}

async function triggerHover(page: Page): Promise<void> {
	const editor = page.locator('.monaco-editor').first();
	await pressKeyChord(editor, 'Meta+K', 'Meta+I');
	await delay(250);
}

async function triggerCompletion(page: Page): Promise<void> {
	await page.locator('.monaco-editor').first().press('Control+Space');
	await delay(250);
}

async function pressKeyChord(target: Locator, ...keys: string[]): Promise<void> {
	for (const key of keys) {
		await target.press(key);
		await delay(100);
	}
}

async function waitForDevTools(port: number, child: ChildProcessWithoutNullStreams): Promise<void> {
	const startedAt = Date.now();
	while (Date.now() - startedAt < 30000) {
		if (child.exitCode !== null) {
			throw new Error(`VS Code exited before DevTools was ready (exit code ${child.exitCode})`);
		}

		try {
			const version = await readJson<{ webSocketDebuggerUrl?: string }>(
				`http://127.0.0.1:${port}/json/version`
			);
			if (version.webSocketDebuggerUrl) {
				return;
			}
		} catch {
			// DevTools endpoint is not ready yet.
		}

		await delay(250);
	}

	throw new Error(`Timed out waiting for VS Code DevTools on port ${port}`);
}

function readJson<T>(url: string): Promise<T> {
	return new Promise<T>((resolve, reject) => {
		http
			.get(url, (response) => {
				if (response.statusCode !== 200) {
					reject(new Error(`Unexpected status ${response.statusCode} for ${url}`));
					response.resume();
					return;
				}

				let body = '';
				response.setEncoding('utf8');
				response.on('data', (chunk) => {
					body += chunk;
				});
				response.on('end', () => {
					try {
						resolve(JSON.parse(body) as T);
					} catch (error) {
						reject(error);
					}
				});
			})
			.on('error', reject);
	});
}

function getFreePort(): Promise<number> {
	return new Promise<number>((resolve, reject) => {
		const server = net.createServer();
		server.once('error', reject);
		server.listen(0, '127.0.0.1', () => {
			const address = server.address();
			if (!address || typeof address === 'string') {
				server.close();
				reject(new Error('Failed to resolve a free port'));
				return;
			}

			const { port } = address;
			server.close((error) => {
				if (error) {
					reject(error);
					return;
				}
				resolve(port);
			});
		});
	});
}

async function retry<T>(fn: () => Promise<T>, attempts: number, delayMs: number): Promise<T> {
	let lastError: unknown;
	for (let attempt = 0; attempt < attempts; attempt++) {
		try {
			return await fn();
		} catch (error) {
			lastError = error;
			await delay(delayMs);
		}
	}

	throw lastError;
}

function delay(ms: number): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, ms));
}

main().catch((error) => {
	console.error(error);
	process.exitCode = 1;
});