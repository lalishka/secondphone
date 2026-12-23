#!/usr/bin/env node
// Which version the install commands in the docs name.
//
// A release commit raises package.json first; the tag, the APK and the owner's approval come after it. Until then
// a command that names the new version would fail for a new user, so the docs may stay on the release just before.
// The tests (offline) accept those two versions and nothing else. Once the owner has approved the new version the
// docs must follow: CI runs this file to check that.
//   node scripts/docs-version.mjs
import {readFileSync, readdirSync} from 'node:fs';
import {dirname, join, resolve} from 'node:path';
import {fileURLToPath, pathToFileURL} from 'node:url';
import {APPROVAL_FILE, readApproval} from '../lib/approval.js';

export const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');

/** Every pinned version in a text. @param {string} text @returns {string[]} */
export const pins = text => [...text.matchAll(/secondphone[#@]v?(\d+\.\d+\.\d+)/g)].map(m => m[1]);

/** @param {string} a @param {string} b @returns {number} */
const compare = (a, b) => {
  const [x, y] = [a, b].map(v => v.split('.').map(Number));
  return x[0] - y[0] || x[1] - y[1] || x[2] - y[2];
};

/** The release just before `version`, from the names in docs/releases. @param {string} version @param {string[]} files @returns {string | undefined} */
export const previousRelease = (version, files) => files
  .map(f => /^v(\d+\.\d+\.\d+)\.md$/.exec(f)?.[1])
  .filter(v => v !== undefined && compare(v, version) < 0)
  .sort(compare).at(-1);

/**
 * What is wrong with the versions the docs name; empty when nothing is.
 * @param {{file: string, version: string}[]} found @param {string} version package.json @param {string | undefined} previous
 * @returns {string[]}
 */
export function versionProblems(found, version, previous) {
  const wrong = found.filter(p => p.version !== version && p.version !== previous)
    .map(p => `${p.file}: ${p.version} is neither ${version} nor the release before it (${previous})`);
  const used = [...new Set(found.map(p => p.version))];
  if (used.length > 1) wrong.push(`the docs name more than one version: ${used.join(', ')}`);
  if (!used.length) wrong.push('the docs name no version');
  return wrong;
}

/** @returns {string} */
export const packageVersion = () => JSON.parse(readFileSync(join(ROOT, 'package.json'), 'utf8')).version;

/** The version README.md tells people to install. @returns {string} */
export function readmeVersion() {
  const version = pins(readFileSync(join(ROOT, 'README.md'), 'utf8'))[0];
  if (!version) throw new Error('README.md has no pinned install command');
  return version;
}

/** @returns {string | undefined} */
export const previousPackageVersion = () => previousRelease(packageVersion(), readdirSync(join(ROOT, 'docs', 'releases')));

/**
 * Should docs that are one release behind have moved on by now?
 * @param {string} version @param {typeof fetch} get @returns {Promise<string>} empty when they may wait
 */
export async function overdue(version, get = fetch) {
  const url = `https://github.com/sweetheart-dev/secondphone/releases/download/v${version}/${APPROVAL_FILE}`;
  const r = await get(url, {signal: AbortSignal.timeout(30000)});
  if (r.status === 404) return '';
  if (!r.ok) throw new Error(`Could not read the approval of v${version} (HTTP ${r.status})`);
  if (readApproval(await r.text()).halt) return '';
  return `v${version} is approved: change the install commands in the docs to it`;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const version = packageVersion();
  const docs = readmeVersion();
  const problem = docs === version ? '' : await overdue(version);
  if (problem) { console.error(problem); process.exit(1); }
  console.log(docs === version ? `The docs install v${version}.` : `The docs install v${docs}; v${version} is not approved yet or is halted.`);
}
