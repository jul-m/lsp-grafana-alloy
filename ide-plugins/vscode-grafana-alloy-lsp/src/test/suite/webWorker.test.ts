import * as assert from 'assert';
import { execFile } from 'child_process';
import * as path from 'path';
import { promisify } from 'util';

suite('Web Worker', () => {
	test('loads the WASM server and answers', async () => {
		const host = path.resolve(__dirname, '../webWorkerHost.js');
		const webDir = path.resolve(__dirname, '../../web');
		const { stdout } = await promisify(execFile)(process.execPath, [host, webDir], {
			env: { ...process.env, ELECTRON_RUN_AS_NODE: '1' },
			maxBuffer: 16 * 1024 * 1024,
		});
		const messages: any[] = JSON.parse(stdout);
		assert.strictEqual(messages.find((message) => message.id === 1)?.result?.serverInfo?.name, 'lsp-grafana-alloy');
		const published = messages.find((message) => message.method === 'textDocument/publishDiagnostics');
		assert.deepStrictEqual(
			published?.params.diagnostics.map((diagnostic: any) => diagnostic.message),
			['invalid block type: unknown']
		);
	});
});
