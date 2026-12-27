#!/usr/bin/env node

// Writes the licenses of the npm packages bundled in the extension to dist/THIRD_PARTY_NOTICES.txt.

const fs = require('fs');
const path = require('path');

const root = path.resolve(__dirname, '..');
const { packages } = JSON.parse(fs.readFileSync(path.join(root, 'package-lock.json'), 'utf8'));

const notices = Object.entries(packages)
  .filter(([location, info]) => location && !info.dev && !info.optional)
  .map(([location, info]) => {
    const directory = path.join(root, location);
    const file = fs.readdirSync(directory).find((name) => /^licen[cs]e/i.test(name));
    if (!file) {
      throw new Error(`No license file in ${location}`);
    }
    const name = location.slice(location.lastIndexOf('node_modules/') + 'node_modules/'.length);
    return `${name} ${info.version} (${info.license})\n\n${fs.readFileSync(path.join(directory, file), 'utf8').trim()}\n`;
  });

const output = path.join(root, 'dist', 'THIRD_PARTY_NOTICES.txt');
fs.writeFileSync(output, notices.join(`\n${'-'.repeat(80)}\n\n`));
console.log(`[notices] ${notices.length} packages in ${output}`);
