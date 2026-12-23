import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync, readdirSync, existsSync} from 'node:fs';
import {join, dirname, resolve, relative} from 'node:path';
import {fileURLToPath} from 'node:url';
import {overdue, packageVersion, pins, previousPackageVersion, previousRelease, versionProblems} from '../scripts/docs-version.mjs';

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

/** GitHub's heading anchor. @param {string} heading */
const slug = heading => heading.trim().toLowerCase()
  .replace(/<[^>]+>/g, '').replace(/[^\p{L}\p{N}\s_-]/gu, '').replace(/ /g, '-');

/** @param {string} file @returns {Set<string>} */
function anchors(file) {
  const seen = new Map();
  const out = new Set();
  let fence = false;
  for (const line of readFileSync(file, 'utf8').split('\n')) {
    if (/^```/.test(line)) fence = !fence;
    const m = !fence && /^#{1,6}\s+(.*)$/.exec(line);
    if (!m) continue;
    const base = slug(m[1]);
    const n = seen.get(base) ?? 0;
    seen.set(base, n + 1);
    out.add(n ? `${base}-${n}` : base);
  }
  return out;
}

test('every pinned command in the docs installs this version, or all of them the release before it', () => {
  const found = DOCS.flatMap(f => pins(readFileSync(f, 'utf8')).map(version => ({file: relative(ROOT, f), version})));
  assert.deepEqual(versionProblems(found, packageVersion(), previousPackageVersion()), []);
});

test('the docs may lag by one release, together, and by nothing else', () => {
  const at = (...versions) => versions.map((version, i) => ({file: `f${i}`, version}));
  const previous = previousRelease('0.4.10', ['v0.4.8.md', 'v0.4.10.md', 'v0.4.9.md', 'v0.5.0.md', 'README.md']);
  assert.equal(previous, '0.4.9');
  assert.deepEqual(versionProblems(at('0.4.10', '0.4.10'), '0.4.10', previous), []);
  assert.deepEqual(versionProblems(at('0.4.9', '0.4.9'), '0.4.10', previous), []);
  assert.equal(versionProblems(at('0.4.9', '0.4.10'), '0.4.10', previous).length, 1, 'mixed');
  assert.equal(versionProblems(at('0.4.8'), '0.4.10', previous).length, 1, 'two behind');
  assert.equal(versionProblems(at('0.5.0'), '0.4.10', previous).length, 1, 'ahead');
  assert.equal(versionProblems([], '0.4.10', previous).length, 1, 'none');
  assert.equal(previousRelease('0.1.0', ['v0.1.0.md']), undefined);
});

test('docs that lag are overdue once the release is approved', async () => {
  const answer = (status, body = '') => async () => new Response(body, {status});
  assert.equal(await overdue('0.4.10', answer(404)), '');
  await assert.rejects(overdue('0.4.10', answer(503)), /HTTP 503/);
  await assert.rejects(overdue('0.4.10', answer(200, 'not an approval')));
});

test('relative links and anchors in the docs resolve', () => {
  const broken = [];
  for (const file of DOCS.filter(f => f.endsWith('.md'))) {
    const text = readFileSync(file, 'utf8').replace(/```[\s\S]*?```/g, '').replace(/`[^`\n]*`/g, '');
    const targets = [...text.matchAll(/\]\(([^)\s]+)\)|(?:src|href)="([^"]+)"/g)].map(m => m[1] ?? m[2]);
    for (const target of targets) {
      if (/^(https?:|mailto:)/.test(target)) continue;
      const [path, anchor] = target.split('#');
      const dest = path ? resolve(dirname(file), decodeURIComponent(path)) : file;
      if (!existsSync(dest)) { broken.push(`${relative(ROOT, file)}: ${target}`); continue; }
      if (anchor && dest.endsWith('.md') && !anchors(dest).has(decodeURIComponent(anchor))) broken.push(`${relative(ROOT, file)}: ${target}`);
    }
  }
  assert.deepEqual(broken, []);
});
