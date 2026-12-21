import test from 'node:test';
import assert from 'node:assert/strict';
import {bigQr,qrMatrix,qrPage} from '../lib/qr.js';
import {APK_URL} from '../lib/guide.js';

test('the install QR code is big, square, plain text, and points at the APK itself', () => {
  assert.equal(APK_URL,'https://github.com/sweetheart-dev/secondphone/releases/latest/download/secondphone.apk');
  const m=qrMatrix(APK_URL);
  assert.ok(m.length>=25 && m.every(r=>r.length===m.length));
  // Finder pattern in the top-left corner: a dark 7x7 ring.
  assert.ok(m[0].slice(0,7).every(Boolean) && m[6].slice(0,7).every(Boolean) && !m[1][1]);
  const rows=bigQr(APK_URL).split('\n');
  assert.equal(rows.length,m.length+4);
  assert.ok(rows.every(r=>r.length===(m.length+4)*2));
  assert.doesNotMatch(bigQr(APK_URL),/\x1b/);
  const page=qrPage(APK_URL,'Install <x>',['a & b']);
  assert.match(page,/Install &lt;x&gt;/);
  assert.match(page,/a &amp; b/);
});
