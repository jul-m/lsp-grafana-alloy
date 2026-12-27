import * as fs from 'fs';
import * as path from 'path';
import Mocha = require('mocha');

export async function run(): Promise<void> {
	const mocha = new Mocha({
		ui: 'tdd',
		color: true,
		timeout: 20000,
		grep: process.env.ALLOY_TEST_GREP,
	});

	for (const file of fs.readdirSync(__dirname)) {
		if (file.endsWith('.test.js')) {
			mocha.addFile(path.resolve(__dirname, file));
		}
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
