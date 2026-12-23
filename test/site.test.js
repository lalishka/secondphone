import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync, readFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {buildSite} from '../scripts/build-site.mjs';
import {ROOT, readmeVersion} from '../scripts/docs-version.mjs';
import {INSTALL_PAGE} from '../lib/guide.js';

const BASE = 'https://sweetheart-dev.github.io/secondphone/';
const PAGES = {en: 'index.html', ko: 'ko/index.html'};
const out = mkdtempSync(join(tmpdir(), 'secondphone-site-'));
buildSite(out);
const read = f => readFileSync(join(out, f), 'utf8');

test('the site names the version README installs, and leaves no placeholder', () => {
  for (const page of Object.values(PAGES)) {
    const html = read(page);
    assert.doesNotMatch(html, /\{\{/);
    assert.ok(html.replace(/<\/?span>/g, '').includes(`npx -y github:sweetheart-dev/secondphone#v${readmeVersion()} setup --usb --agent claude`), page);
    assert.doesNotMatch(html, /[\u00AB\u00BB]/);
  }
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
