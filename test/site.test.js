import test from 'node:test';
import assert from 'node:assert/strict';
import {existsSync, mkdtempSync, readFileSync, statSync, writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {dirname, join, resolve} from 'node:path';
import {buildSite} from '../scripts/build-site.mjs';
import {ROOT, readmeVersion} from '../scripts/docs-version.mjs';
import {INSTALL_PAGE} from '../lib/guide.js';

const BASE = 'https://sweetheart-dev.github.io/secondphone/';
const PAGES = {en: 'index.html', ko: 'ko/index.html'};
const out = mkdtempSync(join(tmpdir(), 'secondphone-site-'));
buildSite(out);
const read = f => readFileSync(join(out, f), 'utf8');
const attr = (html, re) => re.exec(html)?.[1];

test('the site names the version README installs, and leaves no placeholder', () => {
  for (const page of Object.values(PAGES)) {
    const html = read(page);
    assert.doesNotMatch(html, /\{\{/);
    assert.ok(html.replace(/<\/?span>/g, '').includes(`npx -y github:sweetheart-dev/secondphone#v${readmeVersion()} setup --usb --agent claude`), page);
    assert.doesNotMatch(html, /[\u00AB\u00BB]/);
  }
});

test('each language has its own address, and both name each other', () => {
  for (const [lang, page] of Object.entries(PAGES)) {
    const html = read(page);
    const url = BASE + (lang === 'ko' ? 'ko/' : '');
    assert.equal(attr(html, /<html lang="([^"]+)"/), lang);
    assert.equal(attr(html, /rel="canonical" href="([^"]+)"/), url);
    assert.equal(attr(html, /property="og:url" content="([^"]+)"/), url);
    for (const [code, href] of [['en', BASE], ['ko', BASE + 'ko/'], ['x-default', BASE]])
      assert.ok(html.includes(`<link rel="alternate" hreflang="${code}" href="${href}">`), `${page} ${code}`);
    assert.ok(attr(html, /<title>([^<]+)</).length <= 65, 'title fits a result');
    const description = attr(html, /name="description" content="([^"]+)"/);
    assert.ok(description.length >= 50 && description.length <= 165, `description is ${description.length} long`);
    assert.equal((html.match(/<h1/g) ?? []).length, 1);
    assert.ok(read('sitemap.xml').includes(`<loc>${url}</loc>`));
  }
});

test('the structured data parses and claims no rating', () => {
  for (const page of Object.values(PAGES)) {
    const data = JSON.parse(attr(read(page), /<script type="application\/ld\+json">([\s\S]*?)<\/script>/));
    assert.equal(data['@type'], 'SoftwareApplication');
    assert.equal(data.softwareVersion, readmeVersion());
    assert.equal(data.offers.price, '0');
    assert.equal(data.aggregateRating ?? data.review, undefined);
  }
});

test('every link and picture on the site resolves', () => {
  const broken = [];
  for (const page of [...Object.values(PAGES), 'get/index.html']) {
    for (const [, target] of read(page).matchAll(/(?:href|src)="([^"]+)"/g)) {
      let [path, hash] = target.split('#');
      if (path.startsWith(BASE)) path = '/' + path.slice(BASE.length);
      else if (/^[a-z]+:/.test(path)) continue;
      let file = !path ? join(out, page) : path[0] === '/' ? join(out, path) : resolve(dirname(join(out, page)), path);
      if (existsSync(file) && statSync(file).isDirectory()) file = join(file, 'index.html');
      if (!existsSync(file) || (hash && !readFileSync(file, 'utf8').includes(`id="${hash}"`))) broken.push(`${page}: ${target}`);
    }
  }
  assert.deepEqual(broken, []);
  assert.ok(existsSync(join(out, 'og.png')));
});

test('/get/ still sends phones to the latest APK, and llms.txt is the repository file', () => {
  assert.equal(INSTALL_PAGE, BASE + 'get/');
  assert.ok(read('get/index.html').includes('url=https://github.com/sweetheart-dev/secondphone/releases/latest/download/secondphone.apk'));
  assert.equal(read('llms.txt'), readFileSync(join(ROOT, 'llms.txt'), 'utf8'));
});

test('the page shows the certificate that setup pins', () => {
  const cert = /[0-9a-f]{64}/.exec(readFileSync(join(ROOT, 'lib', 'apk.js'), 'utf8'))[0];
  for (const page of Object.values(PAGES)) assert.ok(read(page).replaceAll(':', '').toLowerCase().includes(cert), page);
});

test('the build refuses a folder that already holds files', () => {
  const dir = mkdtempSync(join(tmpdir(), 'secondphone-site-full-'));
  writeFileSync(join(dir, 'x'), '');
  assert.throws(() => buildSite(dir), /not empty/);
});
