import test from 'node:test';
import assert from 'node:assert/strict';
import {createHash, generateKeyPairSync, sign} from 'node:crypto';
import {mkdtempSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {signedBytes} from '../lib/approval.js';
import {updatePhone, setUpdates, UPDATE_URI} from '../lib/update.js';
import {restoreNote} from '../lib/restore.js';
import {helpText} from '../lib/commands.js';

const {privateKey,publicKey}=generateKeyPairSync('ed25519');
const keys={t1:publicKey.export({format:'der',type:'spki'}).subarray(12).toString('base64')};
const apk=Buffer.from('pretend apk 0.4.1');
const sha=createHash('sha256').update(apk).digest('hex');
const NOW=1_900_000_000;
const payload=(o={})=>({format:1,package:'dev.sweetheart.secondphone',serial:7,version:'0.4.1',version_code:41,
  apk:{'arm64-v8a':sha},approved_at:NOW-10,not_before:NOW+86400,expires:NOW+90*86400,halt:false,notes:['Fixed a thing'],...o});
const approvalFile=p=>{const b=Buffer.from(JSON.stringify(p));
  return JSON.stringify({format:1,key:'t1',payload:b.toString('base64'),signature:sign(null,signedBytes(b),privateKey).toString('base64')});};
const sums='0'.repeat(64)+'  other.apk\n'+sha+'  secondphone-v0.4.1.apk\n';

/** GitHub with release v0.4.1 and the given approval file (undefined: no approval asset). */
function github(approval,seen=[]){
  const base='https://github.com/sweetheart-dev/secondphone/releases/download/v0.4.1/';
  const names=['secondphone-v0.4.1.apk','SHA256SUMS.txt',...(approval===undefined?[]:['secondphone-approval.json'])];
  return async input=>{
    const url=String(input); seen.push(url);
    if(url.endsWith('/releases/latest'))return Response.json({tag_name:'v0.4.1',assets:names.map(name=>({name,browser_download_url:base+name}))});
    if(url===base+'secondphone-v0.4.1.apk')return new Response(apk);
    if(url===base+'SHA256SUMS.txt')return new Response(sums);
    if(url===base+'secondphone-approval.json'&&approval!==undefined)return new Response(approval);
    throw new Error('unexpected '+url);
  };
}

/** A phone with 0.4.0 whose provider answers begin with ok (or busy). */
function phone(calls,{version='0.4.0',busy=false}={}){
  let installed=version;
  const shell=args=>{
    const a=args.join(' '); calls.push(a);
    if(a.startsWith('dumpsys package'))return 'versionName='+installed+'\n';
    if(a.includes(UPDATE_URI)&&a.includes('--method begin'))return 'Result: Bundle[{ok='+(!busy)+'}]';
    if(a.includes(UPDATE_URI))return 'Result: Bundle[{ok=true, mode=auto, hub=false, version='+installed+', last_updated_at=0}]';
    if(a.startsWith('appops get'))return 'REQUEST_INSTALL_PACKAGES: default';
    return '';
  };
  return {serial:'sp1',id:'sp1',user:'0',shell,adb:a=>{calls.push('adb '+a.join(' '));return '';},
    installed:(v)=>{installed=v;}};
}

const deps=(d,calls)=>({keys,now:()=>NOW,seenFile:join(mkdtempSync(join(tmpdir(),'sp-seen-')),'seen.json'),install:(dev,bytes,name)=>{calls.push('install '+name+' '+bytes.length);d.installed('0.4.1');}});

test('update --check says what is out and whether the owner approved it, and changes nothing', async () => {
  const calls=[], d=phone(calls);
  const r=await updatePhone(d,{check:true},{...deps(d,calls),fetch:github(approvalFile(payload()))});
  assert.equal(r.phone,'0.4.0'); assert.equal(r.latest,'0.4.1'); assert.equal(r.approved,true);
  assert.deepEqual(r.notes,['Fixed a thing']);
  assert.equal(calls.filter(c=>/install|--method (begin|mode|hub)/.test(c)).length,0,calls.join('\n'));
});

test('update installs an approved release over the cable, after the phone stops taking screen work', async () => {
  const calls=[], d=phone(calls);
  const r=await updatePhone(d,{},{...deps(d,calls),fetch:github(approvalFile(payload()))});
  assert.equal(r.updated,true); assert.equal(r.version,'0.4.1');
  const begin=calls.findIndex(c=>c.includes('--method begin')), inst=calls.findIndex(c=>c.startsWith('install '));
  assert.ok(begin>=0&&inst>begin,calls.join('\n'));
  assert.ok(!calls.some(c=>c.includes('--method end')),'end is for a failed install only');
});

test('update refuses a release with no approval, a halted one, an edited APK', async () => {
  for(const [approval,re] of [[undefined,/approval/i],[approvalFile(payload({halt:true})),/halted/],[approvalFile(payload({apk:{'arm64-v8a':'1'.repeat(64)}})),/not the one/]]){
    const calls=[], d=phone(calls);
    await assert.rejects(updatePhone(d,{},{...deps(d,calls),fetch:github(approval)}),re);
    assert.ok(!calls.some(c=>c.startsWith('install ')||c.includes('--method begin')),calls.join('\n'));
  }
});

test('update waits while an agent is working on the phone, and says so', async () => {
  const calls=[], d=phone(calls,{busy:true});
  await assert.rejects(updatePhone(d,{},{...deps(d,calls),fetch:github(approvalFile(payload()))}),/agent is working/);
  assert.ok(!calls.some(c=>c.startsWith('install ')),calls.join('\n'));
});

test('a failed install hands the screen back', async () => {
  const calls=[], d=phone(calls);
  const failing={...deps(d,calls),install:()=>{throw new Error('Android said no');},fetch:github(approvalFile(payload()))};
  await assert.rejects(updatePhone(d,{},failing),/Android said no/);
  assert.ok(calls.some(c=>c.includes('--method end')),calls.join('\n'));
});

test('an up-to-date phone is left alone', async () => {
  const calls=[], d=phone(calls,{version:'0.4.1'});
  const r=await updatePhone(d,{},{...deps(d,calls),fetch:github(approvalFile(payload()))});
  assert.equal(r.updated,false);
  assert.ok(!calls.some(c=>c.includes('--method begin')));
});

test('update grants CALL_PHONE over the cable, also on a phone that is already up to date', async () => {
  const calls=[]; let granted=false;
  const d=phone(calls,{version:'0.4.1'});
  const base=d.shell;
  d.shell=args=>{
    const a=args.join(' ');
    if(a.startsWith('pm grant')){calls.push(a);granted=true;return '';}
    if(a.startsWith('dumpsys package'))return base(args)+'requested permissions:\n  android.permission.CALL_PHONE\nUser 0: installed=true\n  android.permission.CALL_PHONE: granted='+granted+'\n';
    return base(args);
  };
  const r=await updatePhone(d,{},{...deps(d,calls),fetch:github(approvalFile(payload()))});
  assert.equal(r.updated,false);
  assert.equal(r.callsGranted,true);
  assert.ok(calls.includes('pm grant --user 0 dev.sweetheart.secondphone android.permission.CALL_PHONE'));
  const check=[];
  await updatePhone(phone(check,{version:'0.4.1'}),{check:true},{...deps(d,check),fetch:github(approvalFile(payload()))});
  assert.ok(!check.some(c=>c.startsWith('pm grant')),'--check changes nothing');
});

test('update says when it gives the app the permission to write secure settings, or that the phone refused', async () => {
  const PERMISSION='android.permission.WRITE_SECURE_SETTINGS';
  for(const version of ['0.4.0','0.4.1'])for(const [had,refuses,restore,line] of [[false,false,'granted',/pm revoke/],[false,true,false,/did not let/],[true,false,'already',undefined]]){
    const calls=[], d=phone(calls,{version}), base=d.shell; let granted=had;
    d.shell=args=>{
      const a=args.join(' ');
      if(a.startsWith('pm grant')&&a.endsWith(PERMISSION)){calls.push(a);granted=!refuses;return '';}
      return a.startsWith('dumpsys package')?base(args)+'  '+PERMISSION+': granted='+granted+'\n':base(args);
    };
    const r=await updatePhone(d,{},{...deps(d,calls),fetch:github(approvalFile(payload()))});
    assert.equal(r.restore,restore);
    if(line)assert.match(restoreNote(r.restore),line); else assert.equal(restoreNote(r.restore),'');
    assert.equal(calls.filter(c=>c.startsWith('pm grant')&&c.endsWith(PERMISSION)).length,had?0:1);
    const check=await updatePhone(d,{check:true},{...deps(d,calls),fetch:github(approvalFile(payload()))});
    assert.ok(!('restore' in check),'--check neither gives it nor speaks of it');
  }
  const calls=[], old=phone(calls,{version:'0.4.1'});
  assert.ok(!('restore' in await updatePhone(old,{},{...deps(old,calls),fetch:github(approvalFile(payload()))})),'an app that does not ask');
  assert.match(helpText('update'),/WRITE_SECURE_SETTINGS/);
});

test('update lifts what stops the app in the background, as setup does, also on a phone that is already up to date', async () => {
  // version on the phone, RUN_ANY_IN_BACKGROUND, AUTO_REVOKE_PERMISSIONS_IF_UNUSED, what is set
  for(const [version,run,unused,want] of [
    ['0.4.0','ignore','default',['RUN_ANY_IN_BACKGROUND allow','AUTO_REVOKE_PERMISSIONS_IF_UNUSED ignore']],
    ['0.4.1','allow','default',['AUTO_REVOKE_PERMISSIONS_IF_UNUSED ignore']],
    ['0.4.1','allow','ignore',[]]]){
    const calls=[], d=phone(calls,{version}), base=d.shell, ops={RUN_ANY_IN_BACKGROUND:run,AUTO_REVOKE_PERMISSIONS_IF_UNUSED:unused};
    d.shell=args=>{
      const op=args.find(a=>a in ops);
      if(args.join(' ')==='getprop ro.build.version.sdk')return '33';
      if(op&&args[1]==='get')return op+': '+ops[op];
      if(op&&args[1]==='set'){calls.push('set '+op+' '+args.at(-1));ops[op]=args.at(-1);return '';}
      return base(args);
    };
    const set=()=>calls.filter(c=>c.startsWith('set ')).map(c=>c.slice(4));
    const check=await updatePhone(d,{check:true},{...deps(d,calls),fetch:github(approvalFile(payload()))});
    assert.ok(!('background' in check)); assert.deepEqual(set(),[],'--check changes nothing');
    const r=await updatePhone(d,{},{...deps(d,calls),fetch:github(approvalFile(payload()))});
    assert.deepEqual(set(),want); assert.equal(r.background.length,want.length);
  }
});

test('setUpdates sets the mode and the hub switch through the adb-only provider', () => {
  const calls=[], d=phone(calls);
  const r=setUpdates(d,{mode:'notify',hub:'off'});
  assert.ok(calls.some(c=>c.includes(UPDATE_URI)&&c.includes('--method mode --arg notify')),calls.join('\n'));
  assert.ok(calls.some(c=>c.includes('--method hub --arg off')));
  assert.equal(r.mode,'auto'); // what the phone answered
  assert.throws(()=>setUpdates(d,{mode:'sometimes'}),/auto, notify or off/);
  const mp={...d,shell:a=>a.join(' ').includes('hub_info')?'Result: Bundle[{json={"ok":true,"name":"mp1"}}]':d.shell(a)};
  // A main phone may take hub updates too (owner decision 2026-12-21).
  assert.doesNotThrow(()=>setUpdates(mp,{hub:'on'}));
});

test('the CLI installs with the app as its own installer of record, so its later self-updates need no tap', async () => {
  const {adbInstall}=await import('../lib/device.js');
  const seen=[];
  adbInstall({user:'0',adb:a=>{seen.push(a);return 'Success';}},'/x.apk');
  assert.deepEqual(seen,[['install','-r','--user','0','-i','dev.sweetheart.secondphone','--pkg','dev.sweetheart.secondphone','/x.apk']]);
  const tries=[];
  adbInstall({user:'0',adb:a=>{tries.push(a);if(a.includes('-i'))throw new Error('Failure [INSTALL_FAILED_INVALID_INSTALLER]');return 'Success';}},'/x.apk');
  assert.equal(tries.length,2);
  assert.ok(!tries[1].includes('-i'));
  assert.throws(()=>adbInstall({user:'0',adb:()=>'Failure [INSTALL_FAILED_VERSION_DOWNGRADE]'},'/x.apk'),/did not report success/);
});
