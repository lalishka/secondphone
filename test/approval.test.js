import test from 'node:test';
import assert from 'node:assert/strict';
import {createHash, generateKeyPairSync, sign} from 'node:crypto';
import {mkdtempSync, readFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {APPROVAL_KEYS, DOMAIN, checkApproved, readApproval, rememberApproval, signedBytes} from '../lib/approval.js';

const pair=()=>{const {privateKey,publicKey}=generateKeyPairSync('ed25519');
  return {privateKey,pub:publicKey.export({format:'der',type:'spki'}).subarray(12).toString('base64')};};
const k=pair(), other=pair();
const keys={t1:k.pub};
const apk=Buffer.from('pretend apk');
const sha=createHash('sha256').update(apk).digest('hex');
const base={format:1,package:'dev.sweetheart.secondphone',serial:100,version:'0.4.0',version_code:12,
  apk:{'arm64-v8a':sha},npm:'0.4.0',approved_at:1,not_before:2,expires:2_000_000_000,halt:false,notes:['a','b','c']};
/** @param {object} payload @param {{key?:string,priv?:any,raw?:Buffer}} [o] */
function file(payload,o={}){
  const bytes=o.raw??Buffer.from(JSON.stringify(payload));
  const sig=sign(null,signedBytes(bytes),o.priv??k.privateKey);
  return JSON.stringify({format:1,key:o.key??'t1',payload:bytes.toString('base64'),signature:sig.toString('base64')});
}

test('a file signed by a pinned key reads back its payload',()=>{
  const p=readApproval(file(base),{keys});
  assert.equal(p.version,'0.4.0');
  assert.equal(p.key,'t1');
  checkApproved(p,'0.4.0',apk,{now:10});
});

test('refuses: unknown key, another key, no domain prefix, edited payload',()=>{
  assert.throws(()=>readApproval(file(base,{key:'zz'}),{keys}),/does not know/);
  assert.throws(()=>readApproval(file(base,{priv:other.privateKey}),{keys}),/signature/);
  const bytes=Buffer.from(JSON.stringify(base));
  const bare=JSON.stringify({format:1,key:'t1',payload:bytes.toString('base64'),signature:sign(null,bytes,k.privateKey).toString('base64')});
  assert.throws(()=>readApproval(bare,{keys}),/signature/);
  const good=JSON.parse(file(base));
  good.payload=Buffer.from(JSON.stringify({...base,version:'0.4.1'})).toString('base64');
  assert.throws(()=>readApproval(JSON.stringify(good),{keys}),/signature/);
});

test('refuses malformed fields even when signed',()=>{
  for(const bad of [{package:'x'},{version:'0.4'},{version_code:0},{apk:{}},{apk:{'arm64-v8a':'XYZ'}},{halt:'no'},{notes:['1','2','3','4']},{expires:-1}]){
    assert.throws(()=>readApproval(file({...base,...bad}),{keys}),undefined,JSON.stringify(bad));
  }
});

test('checkApproved: halt, expiry, version and checksum',()=>{
  const p=readApproval(file(base),{keys});
  assert.throws(()=>checkApproved({...p,halt:true},'0.4.0',apk,{now:10}),/halted/);
  assert.throws(()=>checkApproved(p,'0.4.0',apk,{now:2_000_000_000}),/expired/);
  assert.throws(()=>checkApproved(p,'0.4.1',apk,{now:10}),/not 0.4.1/);
  assert.throws(()=>checkApproved(p,'0.4.0',Buffer.from('other'),{now:10}),/not the one/);
});

test('the app pins the same keys and domain as the CLI',()=>{
  const java=readFileSync(new URL('../app/android-app/src/dev/sweetheart/secondphone/UpdateRules.java',import.meta.url),'utf8');
  for(const [id,pub] of Object.entries(APPROVAL_KEYS)){
    assert.equal(pub.length,44,id);
    assert.ok(java.includes('"'+id+'", "'+pub+'"'),'UpdateRules.APPROVAL_KEYS lacks '+id);
  }
  assert.ok(java.includes(JSON.stringify(DOMAIN).slice(1,-1)),'UpdateRules.APPROVAL_DOMAIN differs');
});

test('an older approval, or another payload under a serial already seen, is refused',()=>{
  const seen=join(mkdtempSync(join(tmpdir(),'sp-seen-')),'approval-seen.json');
  const read=p=>readApproval(file(p),{keys});
  rememberApproval(read(base),seen);
  rememberApproval(read(base),seen); // the same file again is fine
  assert.throws(()=>rememberApproval(read({...base,serial:99}),seen),/older approval/);
  assert.throws(()=>rememberApproval(read({...base,notes:['x']}),seen),/older approval|another approval/);
  rememberApproval(read({...base,serial:101,halt:true}),seen);
  assert.throws(()=>rememberApproval(read(base),seen),/older approval/);
});
