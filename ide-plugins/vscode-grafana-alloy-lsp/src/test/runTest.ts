import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { runTests } from '@vscode/test-electron';

async function main() {
	// VS Code creates a Unix socket in the profile directory; macOS limits its path to 103 characters,
	// which the default location under .vscode-test/ exceeds in deep checkouts.
	const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'alloy-vsc-'));
	let exitCode = 0;
	try {
		await runTests({
			extensionDevelopmentPath: path.resolve(__dirname, '../../'),
			extensionTestsPath: path.resolve(__dirname, './suite'),
			launchArgs: [
				'--disable-extensions',
				`--user-data-dir=${userDataDir}`,
				// Keep timers at full speed when the test window is hidden or in the background.
				'--disable-background-timer-throttling',
				'--disable-backgrounding-occluded-windows',
				'--disable-renderer-backgrounding',
			],
		});
	} catch (err) {
		console.error('Failed to run tests:', err);
		exitCode = 1;
	} finally {
		fs.rmSync(userDataDir, { recursive: true, force: true });
	}
	process.exit(exitCode);
}

void main();
