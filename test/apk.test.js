import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {RELEASE_CERT, verifyApkSigner} from '../lib/apk.js';
import {makeSigner, makeZip, signApk} from './helpers.js';

const release=makeSigner(), other=makeSigner();
const zip=makeZip([{name:'AndroidManifest.xml',data:'manifest'},{name:'classes.dex',data:Buffer.alloc(1500000,7)}]);
const good=signApk(zip,[{scheme:'v2',signers:[{key:release}]},{scheme:'v3',signers:[{key:release}]}]);

test('the pinned certificate is the one the app itself pins for updates', () => {
  const java=readFileSync(new URL('../app/android-app/src/dev/sweetheart/secondphone/UpdateRules.java',import.meta.url),'utf8');
  assert.equal(/RELEASE_CERT\s*=\s*"([0-9a-f]{64})"/.exec(java)?.[1],RELEASE_CERT);
});

test('an APK signed by the expected certificate passes, and reports which schemes were checked', () => {
  assert.deepEqual(verifyApkSigner(good,release.sha256),{schemes:['v2','v3'],certificate:release.sha256});
  const modern=signApk(zip,[{scheme:'v3',signers:[{key:release}]}]);
  for(const sdk of [26,27]){
    assert.throws(()=>verifyApkSigner(modern,release.sha256,sdk),/v2/);
    assert.deepEqual(verifyApkSigner(good,release.sha256,sdk).schemes,['v2','v3']);
  }
  assert.deepEqual(verifyApkSigner(modern,release.sha256,28).schemes,['v3']);
  const single=signApk(zip,[{scheme:'v2',signers:[{key:release}]}]);
  assert.deepEqual(verifyApkSigner(single,release.sha256).schemes,['v2']);
});

test('the default expectation is the release certificate, so a test-signed APK is refused', () => {
  assert.throws(()=>verifyApkSigner(good),/not signed by the SecondPhone release key/);
});

test('an APK signed by someone else is refused', () => {
  const wrong=signApk(zip,[{scheme:'v2',signers:[{key:other}]},{scheme:'v3',signers:[{key:other}]}]);
  assert.throws(()=>verifyApkSigner(wrong,release.sha256),/not signed by the SecondPhone release key/);
});

test('a block that only claims the expected certificate is refused', () => {
  const forged=signApk(zip,[{scheme:'v2',signers:[{key:other,claim:release}]}]);
  assert.throws(()=>verifyApkSigner(forged,release.sha256),/signature/i);
  const certOnly=signApk(zip,[{scheme:'v2',signers:[{key:other,claim:{...other,cert:release.cert}}]}]);
  assert.throws(()=>verifyApkSigner(certOnly,release.sha256),/public key/i);
});

test('every scheme a phone could choose must carry the expected signer', () => {
  for(const scheme of /** @type {const} */(['v3','v3.1'])){
    const mixed=signApk(zip,[{scheme:'v2',signers:[{key:release}]},{scheme,signers:[{key:other}]}]);
    assert.throws(()=>verifyApkSigner(mixed,release.sha256),/not signed by the SecondPhone release key/);
  }
  const two=signApk(zip,[{scheme:'v2',signers:[{key:release},{key:other}]}]);
  assert.throws(()=>verifyApkSigner(two,release.sha256),/exactly one signer/);
});

test('contents changed after signing are refused', () => {
  for(const at of [40,zip.length-40]){ // a file entry, then the central directory
    const tampered=Buffer.from(good); tampered[at>100?good.length-40:at]^=1;
    assert.throws(()=>verifyApkSigner(tampered,release.sha256),/contents do not match/);
  }
});

test('files without a usable signature are refused', () => {
  assert.throws(()=>verifyApkSigner(zip,release.sha256),/no APK signature/i);
  assert.throws(()=>verifyApkSigner(Buffer.from('PK\x03\x04junk'),release.sha256),/not a valid APK/i);
  assert.throws(()=>verifyApkSigner(good.subarray(0,good.length-10),release.sha256),/not a valid APK/i);
});
