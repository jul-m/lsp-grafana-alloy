import * as path from 'path';
import Mocha = require('mocha');
import glob = require('glob');

export async function run(): Promise<void> {
	const mocha = new Mocha({
		ui: 'tdd',
		color: true,
		timeout: 20000,
	});

	const files = glob.sync('**/*.test.js', { cwd: __dirname });
	for (const file of files) {
		mocha.addFile(path.resolve(__dirname, file));
	}

	await new Promise<void>((resolve, reject) => {
		mocha.run((failures: number) => {
			if (failures > 0) {
				reject(new Error(`${failures} test(s) failed.`));
				return;
			}
			resolve();
		});
	});
}
