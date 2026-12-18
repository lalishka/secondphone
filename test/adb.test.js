import test from 'node:test';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {mkdtempSync, mkdirSync, writeFileSync, readFileSync, existsSync, readdirSync, rmSync, statSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {spawnSync} from 'node:child_process';
import {hostOs, parseManifest, extractZip, ensureAdb, MANIFEST_URL} from '../lib/adb.js';
import {makeZip} from './helpers.js';

const FAKE_ADB='#!/bin/sh\necho "Android Debug Bridge version 1.0.41"\necho "Version 37.0.3-test"\n';
const sha1=bytes=>createHash('sha1').update(bytes).digest('hex');

/** @param {{sha1:string,size:number,file?:string}} darwin */
function manifest(darwin) {
  const archive=(os,file,sum,size)=>`<archive><complete><size>${size}</size><checksum type="sha1">${sum}</checksum><url>${file}</url></complete><host-os>${os}</host-os></archive>`;
  return `<?xml version="1.0" ?><sdk:sdk-repository>
  <remotePackage path="platform-tools"><revision><major>37</major><minor>0</minor><micro>4</micro></revision>
    <channelRef ref="channel-2"/><archives>${archive('macosx','platform-tools_r37.0.4-darwin.zip','f'.repeat(40),1)}</archives></remotePackage>
  <remotePackage path="platform-tools"><revision><major>37</major><minor>0</minor><micro>3</micro></revision>
    <channelRef ref="channel-0"/><archives>
    ${archive('linux','platform-tools_r37.0.3-linux.zip','a'.repeat(40),5)}
    ${archive('macosx',darwin.file??'platform-tools_r37.0.3-darwin.zip',darwin.sha1,darwin.size)}
    </archives></remotePackage>
  <remotePackage path="build-tools;37.0.0"><revision><major>37</major><minor>0</minor><micro>0</micro></revision><channelRef ref="channel-0"/><archives>${archive('macosx','build-tools_r37_macosx.zip','b'.repeat(40),9)}</archives></remotePackage>
  </sdk:sdk-repository>`;
}

/** @param {Buffer} zip @param {string} xml */
function fakeFetch(zip,xml) {
  const calls=[];
  const fetchImpl=async(url,init)=>{
    calls.push(String(url));
    assert.equal(init.redirect,'error');
    if(String(url)===MANIFEST_URL) return new Response(xml);
    if(String(url)==='https://dl.google.com/android/repository/platform-tools_r37.0.3-darwin.zip') return new Response(zip);
    return new Response('',{status:404});
  };
  return {calls,fetchImpl};
}

function sandbox() {
  const dir=mkdtempSync(join(tmpdir(),'secondphone-adb-test-'));
  const emptyBin=join(dir,'bin'); mkdirSync(emptyBin);
  return {dir,home:join(dir,'home','.secondphone'),env:{PATH:emptyBin},emptyBin};
}

const goodZip=()=>makeZip([{name:'platform-tools/'},{name:'platform-tools/adb',data:FAKE_ADB,mode:0o100755},{name:'platform-tools/NOTICE.txt',data:'notice'}]);

test('host mapping names supported hosts and refuses the rest explicitly', () => {
  assert.equal(hostOs('darwin','arm64'),'macosx');
  assert.equal(hostOs('darwin','x64'),'macosx');
  assert.equal(hostOs('linux','x64'),'linux');
  assert.throws(()=>hostOs('linux','arm64'),/Linux x86_64/);
  assert.throws(()=>hostOs('win32','x64'),/macOS and Linux/);
});

test('manifest parsing selects the stable platform-tools archive for this host from dl.google.com', () => {
  const m=parseManifest(manifest({sha1:'c'.repeat(40),size:42}),'macosx');
  assert.deepEqual(m,{version:'37.0.3',file:'platform-tools_r37.0.3-darwin.zip',
    url:'https://dl.google.com/android/repository/platform-tools_r37.0.3-darwin.zip',sha1:'c'.repeat(40),size:42});
  assert.equal(parseManifest(manifest({sha1:'c'.repeat(40),size:42}),'linux').file,'platform-tools_r37.0.3-linux.zip');
  assert.throws(()=>parseManifest(manifest({sha1:'c'.repeat(40),size:42,file:'https://evil.test/platform-tools_r37.0.3-darwin.zip'}),'macosx'),/manifest/);
  assert.throws(()=>parseManifest(manifest({sha1:'c'.repeat(40),size:42,file:'../platform-tools_r37.0.3-darwin.zip'}),'macosx'),/manifest/);
  assert.throws(()=>parseManifest(manifest({sha1:'nothex',size:42}),'macosx'),/manifest/);
  assert.throws(()=>parseManifest('<sdk/>','macosx'),/manifest/);
});

test('zip extraction refuses traversal, absolute paths, foreign roots and symlinks before writing anything', () => {
  for (const bad of [
    [{name:'platform-tools/adb',data:'x'},{name:'platform-tools/../../escape',data:'x'}],
    [{name:'/etc/escape',data:'x'}],
    [{name:'other/adb',data:'x'}],
    [{name:'platform-tools\\..\\escape',data:'x'}],
    [{name:'platform-tools/link',data:'/etc/passwd',mode:0o120777}],
  ]) {
    const dir=mkdtempSync(join(tmpdir(),'secondphone-zip-test-'));
    try {
      assert.throws(()=>extractZip(makeZip(bad),join(dir,'out')),/archive/);
      assert.deepEqual(readdirSync(dir).filter(n=>n!=='out'||readdirSync(join(dir,'out')).length),[]);
    } finally {rmSync(dir,{recursive:true,force:true});}
  }
});

test('adb already on PATH is used as is, with no download and no cache', async () => {
  const s=sandbox();
  try {
    writeFileSync(join(s.emptyBin,'adb'),FAKE_ADB,{mode:0o755});
    const f=fakeFetch(goodZip(),'');
    const adb=await ensureAdb({home:s.home,env:s.env,fetchImpl:f.fetchImpl});
    assert.equal(adb.source,'path');
    assert.equal(adb.path,'adb');
    assert.deepEqual(f.calls,[]);
    assert.equal(existsSync(s.home),false);
  } finally {rmSync(s.dir,{recursive:true,force:true});}
});

test('missing adb is downloaded, checked against the official digest, published atomically and reused', async () => {
  const s=sandbox();
  try {
    const zip=goodZip();
    const f=fakeFetch(zip,manifest({sha1:sha1(zip),size:zip.length}));
    const adb=await ensureAdb({home:s.home,env:s.env,fetchImpl:f.fetchImpl,platform:'darwin',arch:'arm64'});
    assert.equal(adb.source,'downloaded');
    assert.equal(adb.version,'37.0.3');
    assert.equal(adb.path,join(s.home,'platform-tools','37.0.3','platform-tools','adb'));
    assert.ok(statSync(adb.path).mode&0o100);
    assert.equal(statSync(s.home).mode&0o777,0o700);
    assert.deepEqual(readdirSync(join(s.home,'platform-tools')),['37.0.3']);
    assert.equal(JSON.parse(readFileSync(join(s.home,'platform-tools','37.0.3','verified.json'),'utf8')).sha1,sha1(zip));
    assert.match(spawnSync(adb.path,['version'],{encoding:'utf8'}).stdout,/Android Debug Bridge/);
    assert.equal(f.calls.length,2);

    const again=await ensureAdb({home:s.home,env:s.env,fetchImpl:async()=>{throw new Error('network must not be used');}});
    assert.equal(again.source,'cache');
    assert.equal(again.path,adb.path);
  } finally {rmSync(s.dir,{recursive:true,force:true});}
});

test('a digest or size mismatch stops before extraction and leaves no adb behind', async () => {
  const s=sandbox();
  try {
    const zip=goodZip();
    for (const m of [manifest({sha1:'0'.repeat(40),size:zip.length}),manifest({sha1:sha1(zip),size:zip.length+1})]) {
      const f=fakeFetch(zip,m);
      await assert.rejects(ensureAdb({home:s.home,env:s.env,fetchImpl:f.fetchImpl,platform:'darwin',arch:'arm64'}),/did not match/);
      const left=existsSync(s.home)?readdirSync(s.home,{recursive:true}).map(String):[];
      assert.deepEqual(left.filter(n=>/adb$|\.zip$|^\.tmp/.test(n)),[],left.join(','));
    }
  } finally {rmSync(s.dir,{recursive:true,force:true});}
});

test('a tampered cache entry is not trusted; dry-run and doctor mode never download', async () => {
  const s=sandbox();
  try {
    const broken=join(s.home,'platform-tools','37.0.3','platform-tools');
    mkdirSync(broken,{recursive:true});
    writeFileSync(join(broken,'adb'),FAKE_ADB,{mode:0o755}); // no verified.json marker
    const boom=async()=>{throw new Error('network must not be used');};
    const dry=await ensureAdb({home:s.home,env:s.env,fetchImpl:boom,dryRun:true});
    assert.equal(dry.source,'missing');
    assert.equal(dry.path,undefined);
    const doc=await ensureAdb({home:s.home,env:s.env,fetchImpl:boom,download:false});
    assert.equal(doc.source,'missing');
    const empty=sandbox();
    try {
      await ensureAdb({home:empty.home,env:empty.env,fetchImpl:boom,dryRun:true});
      assert.equal(existsSync(empty.home),false);
    } finally {rmSync(empty.dir,{recursive:true,force:true});}
  } finally {rmSync(s.dir,{recursive:true,force:true});}
});

test('download failures and unsupported hosts are explicit errors', async () => {
  const s=sandbox();
  try {
    await assert.rejects(ensureAdb({home:s.home,env:s.env,fetchImpl:async()=>new Response('',{status:503}),platform:'darwin',arch:'arm64'}),/HTTP 503/);
    await assert.rejects(ensureAdb({home:s.home,env:s.env,fetchImpl:async()=>{throw new Error('offline');},platform:'darwin',arch:'arm64'}),/Could not reach dl\.google\.com/);
    await assert.rejects(ensureAdb({home:s.home,env:s.env,fetchImpl:async()=>new Response(''),platform:'win32',arch:'x64'}),/macOS and Linux/);
    const zip=makeZip([{name:'platform-tools/adb',data:'#!/bin/sh\nexit 1\n',mode:0o100755}]);
    const f=fakeFetch(zip,manifest({sha1:sha1(zip),size:zip.length}));
    await assert.rejects(ensureAdb({home:s.home,env:s.env,fetchImpl:f.fetchImpl,platform:'darwin',arch:'arm64'}),/did not run/);
    assert.equal(existsSync(join(s.home,'platform-tools','37.0.3')),false);
  } finally {rmSync(s.dir,{recursive:true,force:true});}
});
