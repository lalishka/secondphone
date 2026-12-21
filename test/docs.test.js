import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync, readdirSync, existsSync} from 'node:fs';
import {join, dirname, resolve, relative} from 'node:path';
import {fileURLToPath} from 'node:url';

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const VERSION = JSON.parse(readFileSync(join(ROOT, 'package.json'), 'utf8')).version;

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

test('every pinned command in the docs uses the package version', () => {
  const stale = DOCS.flatMap(f => [...readFileSync(f, 'utf8').matchAll(/secondphone#v(\d+\.\d+\.\d+)|secondphone@(\d+\.\d+\.\d+)/g)]
    .filter(m => (m[1] ?? m[2]) !== VERSION).map(m => `${relative(ROOT, f)}: ${m[0]}`));
  assert.deepEqual(stale, [], `expected v${VERSION}`);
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
