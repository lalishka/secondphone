import test from 'node:test';
import {readmeVersion} from '../scripts/docs-version.mjs';
import {VERSION} from '../lib/core.js';
import {createHash} from 'node:crypto';
import {makeSigner, makeZip, signApk} from './helpers.js';
import assert from 'node:assert/strict';
import {mkdtempSync, mkdirSync, writeFileSync, readFileSync, readdirSync, existsSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {spawnSync} from 'node:child_process';

test('setup --dry-run reports planned actions without adb writes or config changes', () => {
  const dir=mkdtempSync(join(tmpdir(),'secondphone-test-'));
  try {
    const marker=join(dir,'mutations');
    const adb=join(dir,'adb');
    writeFileSync(adb,`#!/usr/bin/env node
const fs=require('node:fs');
const a=process.argv.slice(2).join(' ');
if(a==='version') console.log('Android Debug Bridge version 1.0.41');
else if(a==='devices -l') console.log('List of devices attached\\nabc\\tdevice');
else if(a.includes('getprop') && a.includes('ro.build.version.sdk')) console.log('37');
else if(a.includes('getprop') && a.includes('ro.build.version.release')) console.log('17');
else if(a.includes('getprop') && a.includes('ro.product.cpu.abi')) console.log('arm64-v8a');
else if(a.includes('get-current-user')) console.log('0');
else if(a.includes('dumpsys') && a.includes('package')) console.log('Unable to find package');
else if(a.includes('settings') && a.includes('get')) console.log('null');
else if(a.includes('dumpsys') || a.includes('ps') || a.includes('appops') || a.includes('logcat') || a.includes('pidof')) console.log('');
else { fs.appendFileSync(process.env.MUTATION_LOG,a+'\\n'); process.exit(1); }
`,{mode:0o755});
    const r=spawnSync(process.execPath,['bin/secondphone.js','setup','--serial','abc','--dry-run','--json','--no-claude'],{encoding:'utf8',env:{...process.env,PATH:dir+':'+process.env.PATH,MUTATION_LOG:marker,XDG_CONFIG_HOME:dir}});
    assert.equal(r.status,0,r.stderr);
    const result=JSON.parse(r.stdout);
    assert.equal(result.dryRun,true);
    assert.ok(result.actions.some(x=>x.includes('SHA256')));
    assert.equal(existsSync(marker),false,existsSync(marker)?readFileSync(marker,'utf8'):'');
    assert.equal(existsSync(join(dir,'secondphone')),false);
  } finally {rmSync(dir,{recursive:true,force:true});}
});

test('local APK dry run and mismatched checksum never write to the phone', () => {
  const dir=mkdtempSync(join(tmpdir(),'secondphone-local-test-'));
  try {
    const apk=join(dir,'secondphone-v0.1.0.apk');
    writeFileSync(apk,Buffer.from([0x50,0x4b,0x03,0x04,0x61]));
    writeFileSync(join(dir,'SHA256SUMS.txt'),'0'.repeat(64)+'  secondphone-v0.1.0.apk\n');
    const marker=join(dir,'mutations');
    writeFileSync(join(dir,'adb'),`#!/usr/bin/env node
const fs=require('node:fs');
const a=process.argv.slice(2).join(' ');
if(a==='version') console.log('Android Debug Bridge version 1.0.41');
else if(a==='devices -l') console.log('List of devices attached\\nabc\\tdevice');
else if(a.includes('ro.build.version.sdk')) console.log('37');
else if(a.includes('ro.build.version.release')) console.log('17');
else if(a.includes('ro.product.cpu.abi')) console.log('arm64-v8a');
else if(a.includes('get-current-user')) console.log('0');
else if(a.includes('settings') && a.includes('get')) console.log('null');
else if(a.includes('dumpsys') || a.includes('ps') || a.includes('appops') || a.includes('pidof')) console.log('');
else {fs.appendFileSync(process.env.MUTATION_LOG,a+'\\n'); process.exit(1);}
`,{mode:0o755});
    const flags=['bin/secondphone.js','setup','--serial','abc','--apk',apk,'--json','--no-claude'];
    const env={...process.env,PATH:dir+':'+process.env.PATH,MUTATION_LOG:marker,XDG_CONFIG_HOME:dir};
    const dry=spawnSync(process.execPath,[...flags,'--dry-run'],{encoding:'utf8',env});
    assert.equal(dry.status,0,dry.stderr);
    assert.match(JSON.parse(dry.stdout).actions[0],/local APK/);
    const install=spawnSync(process.execPath,flags,{encoding:'utf8',env});
    assert.equal(install.status,1);
    assert.match(JSON.parse(install.stdout).error,/SHA256 verification failed/);
    assert.equal(existsSync(marker),false);
    // A well-formed APK with a matching checksum, but signed by someone else: refused before adb install.
    const foreign=signApk(makeZip([{name:'AndroidManifest.xml',data:'x'}]),[{scheme:'v2',signers:[{key:makeSigner()}]}]);
    writeFileSync(apk,foreign);
    writeFileSync(join(dir,'SHA256SUMS.txt'),createHash('sha256').update(foreign).digest('hex')+'  secondphone-v0.1.0.apk\n');
    const unsigned=spawnSync(process.execPath,flags,{encoding:'utf8',env});
    assert.equal(unsigned.status,1);
    assert.match(JSON.parse(unsigned.stdout).error,/not signed by the SecondPhone release key/);
    assert.equal(existsSync(marker),false);
  } finally {rmSync(dir,{recursive:true,force:true});}
});

/** A PATH that holds node only, so adb is absent. */
function isolated(prefix) {
  const dir=mkdtempSync(join(tmpdir(),prefix));
  const home=join(dir,'home'); const bin=join(dir,'bin');
  mkdirSync(home); mkdirSync(bin);
  return {dir,home,bin,env:{PATH:bin,HOME:home,XDG_CONFIG_HOME:join(home,'.config')}};
}

test('setup --wifi --dry-run prints the plan without QR, adb calls, pairing or files', () => {
  const s=isolated('secondphone-wifi-dry-');
  try {
    const marker=join(s.dir,'adb-calls');
    writeFileSync(join(s.bin,'adb'),'#!/bin/sh\necho "$@" >> "'+marker+'"\necho "Android Debug Bridge version 1.0.41"\n',{mode:0o755});
    const r=spawnSync(process.execPath,['bin/secondphone.js','setup','--wifi','--dry-run','--json','--no-claude'],{encoding:'utf8',env:s.env});
    assert.equal(r.status,0,r.stderr);
    const result=JSON.parse(r.stdout);
    assert.equal(result.dryRun,true);
    assert.match(result.actions.join('\n'),/Pair device with QR code/);
    assert.match(result.actions.join('\n'),/_adb-tls-pairing\._tcp/);
    assert.doesNotMatch(r.stdout+r.stderr,/WIFI:T:ADB|[▄█▀]/);
    assert.deepEqual(readFileSync(marker,'utf8').trim().split('\n'),['version']);
    assert.deepEqual(readdirSync(s.home),[]);
  } finally {rmSync(s.dir,{recursive:true,force:true});}
});

test('without adb, dry-run plans the official download and writes nothing; doctor explains the bootstrap', () => {
  const s=isolated('secondphone-noadb-');
  try {
    const dry=spawnSync(process.execPath,['bin/secondphone.js','setup','--dry-run','--json'],{encoding:'utf8',env:s.env});
    assert.equal(dry.status,0,dry.stderr);
    const plan=JSON.parse(dry.stdout);
    assert.match(plan.actions[0],/Platform-Tools.*dl\.google\.com.*SHA-1.*~\/\.secondphone/);
    assert.equal(plan.dryRun,true);
    assert.deepEqual(readdirSync(s.home),[]);
    const doc=spawnSync(process.execPath,['bin/secondphone.js','doctor','--json'],{encoding:'utf8',env:s.env});
    assert.equal(doc.status,1);
    assert.match(JSON.parse(doc.stdout).error,/adb was not found.*secondphone setup/);
    assert.deepEqual(readdirSync(s.home),[]);
  } finally {rmSync(s.dir,{recursive:true,force:true});}
});

test('doctor reports which adb binary is in use and keeps JSON parseable', () => {
  const dir=mkdtempSync(join(tmpdir(),'secondphone-doctor-'));
  try {
    writeFileSync(join(dir,'adb'),`#!/usr/bin/env node
const a=process.argv.slice(2).join(' ');
if(a==='version') console.log('Android Debug Bridge version 1.0.41\\nVersion 37.0.3-test');
else if(a==='devices -l') console.log('List of devices attached\\nabc\\tdevice');
else if(a.includes('ro.build.version.sdk')) console.log('37');
else if(a.includes('ro.build.version.release')) console.log('17');
else if(a.includes('ro.product.cpu.abi')) console.log('arm64-v8a');
else if(a.includes('get-current-user')) console.log('0');
else if(a.includes('settings') && a.includes('get')) console.log('null');
else console.log('');
`,{mode:0o755});
    const r=spawnSync(process.execPath,['bin/secondphone.js','doctor','--serial','abc','--json'],{encoding:'utf8',env:{...process.env,PATH:dir+':'+process.env.PATH,XDG_CONFIG_HOME:dir,HOME:dir}});
    const result=JSON.parse(r.stdout);
    const row=result.checks.find(c=>c.name==='ADB binary');
    assert.equal(row.ok,true);
    assert.match(row.detail,/PATH.*37\.0\.3-test/);
    assert.equal(result.checks.find(c=>c.name==='ADB').detail,'abc');
  } finally {rmSync(dir,{recursive:true,force:true});}
});

test('help says what --no-claude leaves alone, that pairing stays manual, and where the risks are listed', () => {
  const r=spawnSync(process.execPath,['bin/secondphone.js','setup','--help'],{encoding:'utf8'});
  assert.equal(r.status,0,r.stderr);
  assert.match(r.stdout,/--no-claude +Skip Claude Code MCP registration; nothing is written to Claude Code/);
  assert.match(r.stdout,/Over USB, setup approves the AI.s sign-in over the cable/);
  assert.match(r.stdout,/#know-the-risks/);
  assert.doesNotMatch(r.stdout,/spare/i);
});

test('every README section that the CLI and the docs link to exists in both languages', () => {
  const en=readFileSync('README.md','utf8'), ko=readFileSync('README.ko.md','utf8');
  for(const heading of ['## Which phone?','## Know the risks','### What setup does'])assert.ok(en.includes('\n'+heading),heading);
  for(const heading of ['## 어떤 폰을 쓰나','## 위험 알아 두기','### setup이 하는 일'])assert.ok(ko.includes('\n'+heading),heading);
  const {version}=JSON.parse(readFileSync('package.json','utf8'));
  assert.equal(VERSION,version);
  // The docs may stay on the release before until this one is approved (docs.test.js checks which versions they may name).
  const docs=readmeVersion();
  for(const text of [en,ko,readFileSync('SKILL.md','utf8'),readFileSync('skills/secondphone-setup/SKILL.md','utf8')]){
    assert.ok(text.includes('npx -y github:sweetheart-dev/secondphone#v'+docs+' setup'));
    assert.match(text,/phone_resume/);
    assert.match(text,/secondphone resume/);
    assert.match(text,/--no-claude/);
    assert.doesNotMatch(text,/--no-register/);
  }
});

test('resume targets only the selected user and requires a positive shell response', () => {
  const s=isolated('secondphone-resume-');
  try {
    const marker=join(s.dir,'calls');
    writeFileSync(join(s.bin,'adb'),`#!/bin/sh
echo "$@" >> "${marker}"
case "$*" in
  version) echo 'Android Debug Bridge version 1.0.41';;
  'devices -l') printf 'first device\\nsecond device\\n';;
  '-s second shell '*get-current-user*) echo 10;;
  '-s second shell '*content*call*--user*10*--uri*content://dev.sweetheart.secondphone.resume*--method*resume*) echo "$RESPONSE";;
  *) exit 2;;
esac
`,{mode:0o755});
    const run=(args,response='Result: Bundle[{ok=true}]')=>spawnSync(process.execPath,['bin/secondphone.js','resume','--json',...args],
      {encoding:'utf8',env:{...s.env,RESPONSE:response}});
    const selected=['--serial','second'];
    assert.match(JSON.parse(run([]).stdout).error,/Multiple devices/);
    assert.equal(run(['--serial','missing']).status,1);
    assert.equal(run(['--serial']).status,1);
    assert.equal(run([...selected,'--fix']).status,1);
    assert.equal(run([...selected,'--dry-run']).status,0);
    assert.doesNotMatch(readFileSync(marker,'utf8'),/content/);
    const result=run(selected);
    assert.equal(result.status,0,result.stdout);
    assert.equal(JSON.parse(result.stdout).ok,true);
    for(const reply of ['Result: Bundle[{ok=false}]','Error: provider unavailable','']){
      assert.equal(run(selected,reply).status,1);
    }
    assert.doesNotMatch(readFileSync(marker,'utf8'),/-s first|install|settings/);
  } finally {rmSync(s.dir,{recursive:true,force:true});}
});
