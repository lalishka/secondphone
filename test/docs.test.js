import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync, readdirSync} from 'node:fs';
import {join, dirname, resolve, relative} from 'node:path';
import {fileURLToPath} from 'node:url';
import {packageVersion, pins, previousPackageVersion, versionProblems} from '../scripts/docs-version.mjs';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');

/** @param {string} dir @returns {string[]} */
const walk = dir => readdirSync(dir, {withFileTypes: true}).flatMap(e =>
  e.isDirectory() ? walk(join(dir, e.name)) : [join(dir, e.name)]);

/** User-facing documents outside app/ (app/ docs are inherited from DroidPod). */
const DOCS = [
  ...['README.md', 'README.ko.md', 'AGENTS.md', 'SKILL.md', 'CONTRIBUTING.md', 'SECURITY.md', 'llms.txt'].map(f => join(ROOT, f)),
  ...walk(join(ROOT, 'docs')).filter(f => f.endsWith('.md') && !f.includes(`${join('docs', 'releases')}`)),
  ...walk(join(ROOT, 'skills')).filter(f => f.endsWith('.md')),
];

test('every pinned command in the docs installs this version, or all of them the release before it', () => {
  const found = DOCS.flatMap(f => pins(readFileSync(f, 'utf8')).map(version => ({file: relative(ROOT, f), version})));
  assert.deepEqual(versionProblems(found, packageVersion(), previousPackageVersion()), []);
});
