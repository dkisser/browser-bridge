// Copyright (c) 2026 叫我Paul就好
// SPDX-License-Identifier: MIT
/**
 * Fail when a shipped source file has lost its copyright header.
 *
 * The MIT license is conditional: it only grants permission to copy the code
 * if the copyright notice travels with it. That condition lives in exactly one
 * place today — the root LICENSE file — so a fork can satisfy the letter of
 * the license with a single LICENSE file and strip every per-file header, and
 * a single copied source file can travel with no attribution at all. This
 * check closes that hole: the notice is repeated in every file that ships, and
 * this script fails the build if one of them loses it.
 *
 * The expected holder and year are read from LICENSE so there is one source of
 * truth; the SPDX identifier is pinned here and must be kept in sync with it.
 */
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';

const ROOT = join(import.meta.dir, '..');
const SPDX_ID = 'MIT'; // keep in sync with the LICENSE file
const HEADER_WINDOW = 20; // lines from the top of a code file

/** Directories whose files ship, with the extensions that carry the notice. */
const SCOPE: { dir: string; exts: string[] }[] = [
  { dir: 'apps/extension/src', exts: ['.ts', '.tsx', '.css', '.html'] },
  { dir: 'packages/shared/src', exts: ['.ts'] },
  { dir: 'apps/bridge-core', exts: ['.go'] },
  { dir: 'scripts', exts: ['.ts'] },
  { dir: 'install', exts: ['.sh', '.bats', '.bash'] },
  { dir: 'skills', exts: ['.md'] },
];

function walk(dir: string, out: string[] = []): string[] {
  for (const entry of readdirSync(join(ROOT, dir))) {
    if (entry === 'node_modules' || entry === 'dist' || entry === '.git')
      continue;
    const rel = `${dir}/${entry}`;
    if (statSync(join(ROOT, rel)).isDirectory()) walk(rel, out);
    else out.push(rel);
  }
  return out;
}

const license = readFileSync(join(ROOT, 'LICENSE'), 'utf8');
const notice = license.match(/Copyright \(c\) (\d{4}) (.+)/);
if (!notice) {
  console.error(
    'LICENSE has no "Copyright (c) <year> <holder>" line to read the notice from.',
  );
  process.exit(1);
}
const expected = `Copyright (c) ${notice[1]} ${notice[2].trim()}`;

const missing: string[] = [];
const wrong: string[] = [];
let checked = 0;

for (const { dir, exts } of SCOPE) {
  for (const file of walk(dir)) {
    if (!exts.some((e) => file.endsWith(e))) continue;
    if (file.includes('/node_modules/')) continue;
    checked++;

    const text = readFileSync(join(ROOT, file), 'utf8');
    // Markdown carries the notice as a footer, code files carry it at the top.
    const region = file.endsWith('.md')
      ? text
      : text.split('\n').slice(0, HEADER_WINDOW).join('\n');

    if (!region.includes(`SPDX-License-Identifier: ${SPDX_ID}`)) {
      missing.push(file);
      continue;
    }
    if (!region.includes(expected)) {
      wrong.push(file);
    }
  }
}

if (wrong.length > 0) {
  console.error(`Wrong copyright line (expected "${expected}"):`);
  for (const f of wrong) console.error(`  ${f}`);
}

if (missing.length > 0) {
  console.error(
    `Missing "SPDX-License-Identifier: ${SPDX_ID}" + copyright header:`,
  );
  for (const f of missing) console.error(`  ${f}`);
}

if (missing.length > 0 || wrong.length > 0) {
  console.error(
    `\n${missing.length + wrong.length} of ${checked} files lost their header. ` +
      'Every shipped file must carry the notice for the MIT grant to hold.',
  );
  process.exit(1);
}

console.log(`license headers: ${checked}/${checked} files carry the notice.`);
