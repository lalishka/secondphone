#!/usr/bin/env node
// Builds https://sweetheart-dev.github.io/secondphone/ from site/ (pages.yml runs it).
//   node scripts/build-site.mjs <output folder>
// {{VERSION}} becomes the version README.md installs, so the page never names a release that is not approved yet.
// Pictures and llms.txt are copied from their one place in the repository.
import {cpSync, existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync} from 'node:fs';
import {join, resolve} from 'node:path';
import {pathToFileURL} from 'node:url';
import {ROOT, readmeVersion} from './docs-version.mjs';

/** Copied files: from the repository root to the site. @type {[string, string][]} */
const COPIES = [
  ['llms.txt', 'llms.txt'],
  ['docs/brand/social-preview.png', 'og.png'],
  ['docs/brand/web/favicon.ico', 'favicon.ico'],
  ['docs/brand/web/apple-touch-icon.png', 'apple-touch-icon.png'],
  ...['hero', 'steps.en', 'steps.ko', 'how-it-works.en', 'how-it-works.ko', 'blocked-apps.en', 'blocked-apps.ko']
    .map(n => /** @type {[string, string]} */ ([`docs/images/${n}.webp`, `images/${n}.webp`])),
];

/** @param {string} out an empty or missing folder @returns {string} the version on the page */
export function buildSite(out) {
  if (existsSync(out) && readdirSync(out).length) throw new Error(`${out} is not empty`);
  const version = readmeVersion();
  mkdirSync(join(out, 'images'), {recursive: true});
  cpSync(join(ROOT, 'site'), out, {recursive: true});
  for (const [from, to] of COPIES) cpSync(join(ROOT, from), join(out, to));
  for (const page of ['index.html', 'ko/index.html']) {
    const file = join(out, page);
    writeFileSync(file, readFileSync(file, 'utf8').replaceAll('{{VERSION}}', version));
  }
  return version;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  if (!process.argv[2]) { console.error('usage: node scripts/build-site.mjs <output folder>'); process.exit(1); }
  console.log(`Built the site for v${buildSite(resolve(process.argv[2]))} in ${process.argv[2]}`);
}
