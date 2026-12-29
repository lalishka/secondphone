import test, {after} from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync, writeFileSync, readFileSync, existsSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {setup, doctor, phoneRemoval} from '../lib/device.js';
import {PKG, ACCESS, LISTENER, VERSION, isAccessibilityBound} from '../lib/core.js';

const URL_MCP='https://device.sp.log8.kr/mcp';
// Nothing in this file reads or writes this computer's own settings folder, or calls an address outside it.
const SETTINGS=mkdtempSync(join(tmpdir(),'secondphone-settings-'));
process.env.XDG_CONFIG_HOME=SETTINGS;
globalThis.fetch=async input=>{throw new Error('a test called '+String(input));};
after(()=>rmSync(SETTINGS,{recursive:true,force:true}));
/** One patch below this CLI: the release GitHub still called latest. */
const OLDER=(([a,b,c])=>c>0?[a,b,c-1]:b>0?[a,b-1,99]:[a-1,99,99])(VERSION.split('.').map(Number)).join('.');

/** A phone that already has SecondPhone installed, every permission on and the relay live. @param {string[]} calls */
function readyPhone(calls,version=VERSION) {
  /** @param {string[]} args */
  const shell=args=>{
    const a=args.join(' ');
    calls.push(a);
    if(a.includes('ro.build.version.sdk'))return '37';
    if(a.includes('ro.build.version.release'))return '17';
    if(a.includes('ro.product.cpu.abi'))return 'arm64-v8a';
    if(a.startsWith('dumpsys package'))return 'versionName='+version+'\nUser 0: installed=true\n android.permission.POST_NOTIFICATIONS: granted=true';
    if(a.includes('get secure enabled_accessibility_services'))return ACCESS;
    if(a.includes('get secure enabled_notification_listeners'))return LISTENER;
    if(a.includes('get secure accessibility_enabled'))return '1';
    if(a==='dumpsys accessibility')return 'Bound services:{Service[id='+ACCESS+']}\nEnabled services:{}';
    if(a.startsWith('dumpsys notification'))return 'Live notification listeners (1):\n '+LISTENER+'\n 1. x\nNotificationRecord(0x0b1c2d3e: pkg='+PKG+' user=UserHandle{0} id=1 tag=null)\n android.text=String (Serving MCP through the relay.)';
    if(a.endsWith('AUTO_REVOKE_PERMISSIONS_IF_UNUSED'))return 'AUTO_REVOKE_PERMISSIONS_IF_UNUSED: ignore';
    if(a.startsWith('appops get'))return 'ACCESS_RESTRICTED_SETTINGS: allow';
    if(a==='dumpsys deviceidle whitelist')return 'user,'+PKG+',10123';
    return '';
  };
  return {serial:'abc',id:'abc',user:'0',shell,adb:args=>{calls.push('adb '+args.join(' '));return '';}};
}

/** GitHub answers with the installed version and the phone's /health is healthy. @param {string[]} seen */
function fakeFetch(seen) {
  return async input=>{
    const url=String(input);
    seen.push(url);
    if(url.startsWith('https://api.github.com/')){
      // As on 2026-12-21: the CLI of v0.3.4 ran while releases/latest still named v0.3.3, and 0.3.3 was installed.
      const tag=url.endsWith('/releases/latest')?'v'+OLDER:'v'+VERSION, base='https://github.com/sweetheart-dev/secondphone/releases/download/'+tag+'/';
      return Response.json({tag_name:tag,assets:['secondphone-'+tag+'.apk','SHA256SUMS.txt','secondphone-approval.json'].map(name=>({name,browser_download_url:base+name}))});
    }
    if(url==='https://device.sp.log8.kr/health')return Response.json({ok:true,service:'secondphone'});
    throw new Error('unexpected request: '+url);
  };
}

/** A `claude` command that records every call and behaves like `claude mcp get/add`. @param {string} dir */
function fakeClaude(dir) {
  const log=join(dir,'claude-calls'), state=join(dir,'claude-registered');
  writeFileSync(join(dir,'claude'),`#!/usr/bin/env node
const fs=require('node:fs');
const a=process.argv.slice(2);
fs.appendFileSync(${JSON.stringify(log)},a.join(' ')+'\\n');
if(a[0]==='mcp'&&a[1]==='add'){fs.writeFileSync(${JSON.stringify(state)},a[5]);process.exit(0);}
if(a[0]==='mcp'&&a[1]==='get'){
  if(!fs.existsSync(${JSON.stringify(state)}))process.exit(1);
  console.log('secondphone:\\n  Scope: User config (available in all your projects)\\n  URL: '+fs.readFileSync(${JSON.stringify(state)},'utf8'));
  process.exit(0);
}
process.exit(1);
`,{mode:0o755});
  return log;
}

/** @param {{noClaude?:boolean}} options */
async function runSetup(options,version,requests=[]) {
  const dir=mkdtempSync(join(tmpdir(),'secondphone-setup-'));
  const saved={PATH:process.env.PATH,XDG_CONFIG_HOME:process.env.XDG_CONFIG_HOME,fetch:globalThis.fetch};
  const calls=[];
  try {
    const log=fakeClaude(dir);
    process.env.PATH=dir+':'+saved.PATH;
    process.env.XDG_CONFIG_HOME=dir;
    globalThis.fetch=fakeFetch(requests);
    const result=await setup(readyPhone(calls,version),{...options,url:URL_MCP},()=>{},{otherPhones:()=>[]});
    return {result,calls,requests,claude:existsSync(log)?readFileSync(log,'utf8').trim().split('\n'):[]};
  } finally {
    process.env.PATH=saved.PATH;
    if(saved.XDG_CONFIG_HOME===undefined)delete process.env.XDG_CONFIG_HOME; else process.env.XDG_CONFIG_HOME=saved.XDG_CONFIG_HOME;
    globalThis.fetch=saved.fetch;
    rmSync(dir,{recursive:true,force:true});
  }
}

/** A phone whose certificate request met a limit: no healthy address, and the reason in its log. @param {string} certError */
async function limitedSetup(certError) {
  const calls=[], phone=readyPhone(calls), shell=phone.shell, saved=globalThis.fetch;
  phone.shell=args=>args[0]==='pidof'?'4321':args.join(' ').startsWith('dumpsys notification')?shell(args).replace('Serving MCP through the relay.','Starting'):shell(args);
  phone.adb=args=>args[0]==='logcat'?'I SecondPhone: [tsfunnel] MCP_URL='+URL_MCP+'\nI SecondPhone: [tsfunnel] CERT_ERROR='+certError+'\n':'';
  const github=fakeFetch([]);
  globalThis.fetch=async input=>{if(String(input).endsWith('/health'))throw new Error('no certificate');return github(input);};
  try{return {error:await setup(phone,{noClaude:true},()=>{},{otherPhones:()=>[]}).then(()=>undefined,e=>e),report:await doctor(phone,{})};}
  finally{globalThis.fetch=saved;}
}

test('setup and doctor say at once that the certificate limit is reached and when the phone tries again', {timeout:20000}, async () => {
  const {error,report}=await limitedSetup('certificate authority rate limit reached; retry after '+new Date(Date.now()+4*3600000-60000).toISOString());
  assert.match(error.message,/in about 4 h.*Leave SecondPhone on|약 4시간 뒤.*SecondPhone을 켜 두고/);
  const relay=report.checks.find(c=>c.name==='Relay / LIVE');
  assert.equal(relay.ok,false);
  assert.match(relay.detail,/in about 4 h|약 4시간 뒤/);
});

test('setup waits when the phone tries again for a certificate in minutes, and goes on by itself', {timeout:30000}, async () => {
  const calls=[], phone=readyPhone(calls), shell=phone.shell, saved=globalThis.fetch, said=[], start=Date.now(), retry=start+2000;
  const issued=()=>Date.now()>retry+1000;
  phone.shell=args=>args[0]==='pidof'?'4321':args.join(' ').startsWith('dumpsys notification')&&!issued()?shell(args).replace('Serving MCP through the relay.','Starting'):shell(args);
  phone.adb=args=>args[0]==='logcat'?'I SecondPhone: [tsfunnel] MCP_URL='+URL_MCP+'\nI SecondPhone: [tsfunnel] CERT_ERROR=certificate authority rate limit reached; retry after '+new Date(retry).toISOString()+' (second authority: no answer)\n'
    +(issued()?'I SecondPhone: [tsfunnel] CERT_READY=relay\nI SecondPhone: [tsfunnel] RELAY_READY\n':''):'';
  const github=fakeFetch([]);
  globalThis.fetch=async input=>{if(String(input).endsWith('/health')&&!issued())throw new Error('no certificate');return github(input);};
  try{assert.equal((await setup(phone,{noClaude:true},m=>said.push(m),{otherPhones:()=>[]})).mcpUrl,URL_MCP);}
  finally{globalThis.fetch=saved;}
  assert.ok(said.some(m=>/tries again by itself/.test(m)),said.join('\n'));
});

test('setup --no-claude never runs the claude command and says that registration was skipped', async () => {
  const {result,claude}=await runSetup({noClaude:true});
  assert.equal(result.mcpUrl,URL_MCP);
  assert.deepEqual(claude,[]);
  assert.ok(result.actions.includes('Skipped Claude Code registration (--no-claude): nothing was written to Claude Code'),result.actions.join('\n'));
  assert.doesNotMatch(result.actions.join('\n'),/Registered in user scope|Already registered/);
});

test('setup without --no-claude registers the phone in Claude Code user scope and verifies it', async () => {
  const {result,claude}=await runSetup({});
  // The first get checks that the name is not another phone's.
  // The first get looks for another phone already connected (then this one belongs behind it), the second checks the name.
  assert.deepEqual(claude,['mcp get secondphone','mcp get secondphone','mcp get secondphone','mcp add --transport http secondphone '+URL_MCP+' -s user','mcp get secondphone']);
  assert.ok(result.actions.includes('Claude Code: Registered in user scope'),result.actions.join('\n'));
});

test('on a phone that is already set up, setup changes nothing on the phone', async () => {
  const {result,calls}=await runSetup({noClaude:true});
  const writes=calls.filter(c=>/^adb |\b(put|grant|set|allow_listener|whitelist \+|kill|am start|install)\b/.test(c)&&!/^adb logcat/.test(c));
  assert.deepEqual(writes,[]);
  assert.ok(result.actions.includes('Existing SecondPhone '+VERSION+' retained'));
});

const TAG_API='https://api.github.com/repos/sweetheart-dev/secondphone/releases/tags/v'+VERSION;

test('setup asks GitHub for the release of its own version, not the latest one', async () => {
  const {requests,result}=await runSetup({noClaude:true});
  assert.ok(requests.includes(TAG_API),requests.join('\n'));
  assert.ok(!requests.some(u=>u.endsWith('/releases/latest')),requests.join('\n'));
  assert.equal(result.version,VERSION);
});

test('an older app on the phone is replaced with the APK of this version', async () => {
  // The fake GitHub answers no download, so the install stops there; what matters is which file it asked for.
  const requests=[];
  await assert.rejects(runSetup({noClaude:true},'0.0.1',requests),/Could not reach GitHub/);
  const base='https://github.com/sweetheart-dev/secondphone/releases/download/v'+VERSION+'/';
  assert.ok(requests.includes(base+'secondphone-v'+VERSION+'.apk'),requests.join('\n'));
});

test('a newer app on the phone is kept, and setup says so', async () => {
  const {result,calls}=await runSetup({noClaude:true},'99.0.0');
  assert.ok(result.actions.includes('SecondPhone 99.0.0 on the phone is newer than this setup ('+VERSION+'): kept'),result.actions.join('\n'));
  assert.ok(!calls.some(c=>/install/.test(c)));
});

/** A hub phone over adb that answers hub_info and hub_add, and records them. @param {string[]} calls */
function hubPhone(calls){
  return {serial:'HUB',id:'HUB',user:'0',adb:()=>'',shell:args=>{
    const a=args.join(' '); calls.push('hub: '+a);
    if(a.includes('--method hub_info'))return 'Result: Bundle[{json={"ok":true,"name":"sp1","key":"hk","host":"h1.sp.log8.kr","remotes":[]}}]';
    if(a.includes('--method hub_add'))return 'Result: Bundle[{json={"ok":true}}]';
    return '';
  }};
}

/** readyPhone that also answers the hub provider (its own address, and the pin). @param {string[]} calls */
function behindHub(calls){
  const p=readyPhone(calls);
  return {...p,shell:args=>{
    const a=args.join(' ');
    if(a.includes('--method hub_info')){calls.push(a);return 'Result: Bundle[{json={"ok":true,"name":"sp","key":"pk","host":"p2.sp.log8.kr"}}]';}
    if(a.includes('--method hub_pin')){calls.push(a);return 'Result: Bundle[{json={"ok":true,"scope":"control"}}]';}
    return p.shell(args);
  }};
}

test('a second phone is tied to the hub by default, and gets no new AI entry', async () => {
  const calls=[], hubCalls=[];
  const saved=globalThis.fetch; globalThis.fetch=fakeFetch([]);
  try{
    const r=await setup(behindHub(calls),{noClaude:true,url:URL_MCP},()=>{},{otherPhones:()=>[hubPhone(hubCalls)]});
    assert.equal(r.hub.name,'sp2'); assert.equal(r.hub.hub,'sp1');
    assert.ok(hubCalls.some(c=>c.includes('--method hub_add')&&c.includes('"name":"sp2"')),hubCalls.join('\n'));
    assert.deepEqual(r.agents,[]);
    const no=await setup(behindHub([]),{noClaude:true,url:URL_MCP},()=>{},{otherPhones:()=>[hubPhone([])],ask:async()=>'n'});
    assert.equal(no.hub,undefined);
    const named=await setup(behindHub([]),{noClaude:true,url:URL_MCP,name:'tab1'},()=>{},{otherPhones:()=>[hubPhone([])]});
    assert.equal(named.hub.name,'tab1');
    const separate=await setup(behindHub([]),{noClaude:true,url:URL_MCP,noHub:true},()=>{},{otherPhones:()=>{throw new Error('not asked');}});
    assert.equal(separate.hub,undefined);
  }finally{globalThis.fetch=saved;}
});

test('setup reads whether AIs may approve others, says so when on, and never sets it', async () => {
  const byAi=(calls,answer,version)=>{const p=readyPhone(calls,version);const shell=p.shell;
    p.shell=a=>{if(!a.includes('by_ai'))return shell(a);calls.push(a.join(' '));return answer;};return p;};
  for(const [answer,want,version] of [['Result: Bundle[{json={"ok":true,"by_ai":true}}]',true],['Result: Bundle[{json={"ok":true,"by_ai":false}}]',false],
    ['',null,VERSION]]){
    const calls=[],saved=[globalThis.fetch,process.env.XDG_CONFIG_HOME],dir=mkdtempSync(join(tmpdir(),'secondphone-byai-'));
    try{
      globalThis.fetch=fakeFetch([]);process.env.XDG_CONFIG_HOME=dir;
      const r=await setup(byAi(calls,answer,version),{noClaude:true,url:URL_MCP},()=>{},{otherPhones:()=>[]});
      assert.equal(r.byAi,want);
      assert.equal(r.actions.some(a=>/--by-ai off/.test(a)),want===true);
      assert.equal(r.actions.some(a=>/Could not read whether/.test(a)),want===null,'an app that has the switch did not answer');
      const asked=calls.filter(c=>c.includes('by_ai'));
      assert.equal(asked.length,1);
      assert.doesNotMatch(asked[0],/--arg/);
    }finally{
      globalThis.fetch=saved[0];
      if(saved[1]===undefined)delete process.env.XDG_CONFIG_HOME;else process.env.XDG_CONFIG_HOME=saved[1];
      rmSync(dir,{recursive:true,force:true});
    }
  }
});

/** A ready phone whose app asks for WRITE_SECURE_SETTINGS. @param {string[]} calls @param {boolean} [refuses] */
function restorePhone(calls,refuses=false){
  let granted=false;
  const d=readyPhone(calls), shell=d.shell, P='android.permission.WRITE_SECURE_SETTINGS';
  d.shell=args=>{
    const out=shell(args), a=args.join(' ');
    if(a.startsWith('pm grant')&&a.endsWith(P))granted=!refuses;
    return a.startsWith('dumpsys package')?P+': granted='+granted+'\n'+out:out;
  };
  return d;
}

test('doctor reports Restricted, not the pause of unused apps, which passes over a phone whose services are on', async () => {
  const saved=globalThis.fetch;
  globalThis.fetch=fakeFetch([]);
  try{
    /** @param {string} op @param {string} mode */
    const row=async(op,mode)=>{
      const d=readyPhone([]), shell=d.shell;
      d.shell=args=>args[0]==='appops'&&args.at(-1)===op?op+': '+mode:shell(args);
      return (await doctor(d,{url:URL_MCP})).checks.find(c=>c.name==='Background use');
    };
    assert.deepEqual(await row('AUTO_REVOKE_PERMISSIONS_IF_UNUSED','default'),{name:'Background use',ok:true,detail:'Allowed'});
    const limited=await row('RUN_ANY_IN_BACKGROUND','ignore');
    assert.equal(limited.ok,false);
    assert.match(limited.detail,/Restricted.*Battery.*Unrestricted.*secondphone update/);
  }finally{globalThis.fetch=saved;}
});

test('setup and doctor grant what turning accessibility back on needs, and a refusal stops neither', async () => {
  const saved=globalThis.fetch, dir=mkdtempSync(join(tmpdir(),'secondphone-restore-')), xdg=process.env.XDG_CONFIG_HOME;
  globalThis.fetch=fakeFetch([]);
  process.env.XDG_CONFIG_HOME=dir;
  try{
    const grants=calls=>calls.filter(c=>c.startsWith('pm grant'));
    const calls=[], r=await setup(restorePhone(calls),{url:URL_MCP,noClaude:true,noHub:true},()=>{});
    assert.equal(r.restore,true);
    assert.equal(grants(calls).length,1);
    const refused=[], r2=await setup(restorePhone(refused,true),{url:URL_MCP,noClaude:true,noHub:true},()=>{});
    assert.equal(r2.restore,false);
    assert.ok(r2.actions.some(a=>/Everything else works without it/.test(a)));

    const seen=[], phone=restorePhone(seen), row=async()=>(await doctor(phone,{url:URL_MCP})).checks.find(c=>c.name==='Turn accessibility back on');
    assert.deepEqual(await row(),{name:'Turn accessibility back on',ok:true,detail:'Allowed now, over adb'});
    assert.equal((await row()).detail,'Allowed');
    assert.equal(grants(seen).length,1);
    assert.equal((await doctor(restorePhone([],true),{url:URL_MCP})).checks.find(c=>c.name==='Turn accessibility back on').ok,true,"everything else works without it");
    const old=await doctor(readyPhone([]),{url:URL_MCP});
    assert.ok(!old.checks.some(c=>c.name==='Turn accessibility back on'));
  }finally{
    globalThis.fetch=saved;
    if(xdg===undefined)delete process.env.XDG_CONFIG_HOME;else process.env.XDG_CONFIG_HOME=xdg;
    rmSync(dir,{recursive:true,force:true});
  }
});

/** What Android printed about services in one state (test/data/service-state.txt). @param {string} name e.g. '13 bound ax' */
const printed=name=>readFileSync(new URL('./data/service-state.txt',import.meta.url),'utf8').split(/^=== /m).find(part=>part.startsWith(name+'\n')).slice(name.length+1);
const SERVICE='dumpsys activity services '+PKG+'/.PhoneAccessibilityService';

test('the accessibility service counts as bound by what Android lists for this very service', () => {
  for(const android of ['10','13','15']){
    const read=(state,user)=>isAccessibilityBound(printed(android+' '+state+' ax'),printed(android+' '+state+' sv'),user);
    assert.equal(read('bound'),true,android);
    assert.equal(read('both'),true,android+', next to another app');
    for(const state of ['held','other','off'])assert.equal(read(state),false,android+' '+state);
    assert.equal(read('bound','10'),false,android+', for another user of the phone');
    for(const part of ['requested','received','hasBound'])
      assert.equal(isAccessibilityBound(printed(android+' bound ax'),printed(android+' bound sv').replace(part+'=true',part+'=false')),false,android+', '+part+' is still false');
    assert.equal(isAccessibilityBound('',printed(android+' bound sv').replace('received=true','received=false')+'\n      requested=false received=true hasBound=false doRebind=false'),false,android+', two bindings do not add up to one');
  }
  // Some phones name the component in the first list.
  for(const id of [ACCESS,PKG+'/.PhoneAccessibilityService']){
    assert.equal(isAccessibilityBound('     Bound services:{Service[label=SecondPhone, id='+id+']}\n     Enabled services:{}'),true);
    assert.equal(isAccessibilityBound('     Bound services:{Service[label=Other, id=com.other/.Service]}\n     Enabled services:{{'+id+'}}'),false);
  }
  assert.equal(isAccessibilityBound('',''),false);
});

/**
 * A phone as Android 13 prints it, slow to say what changed. Each number counts readings of the phone: the notification access shows
 * after `listener`, the service is bound from `bound` until `lost`, the listener is connected from `connected` until `dropped`.
 * owner says which automation runs at a reading. @param {string[]} calls
 * @param {{listener?:number,bound?:number,lost?:number,connected?:number,dropped?:number,owner?:(reading:number)=>number|number[]|undefined}} late
 */
function slowPhone(calls,late){
  const phone=readyPhone(calls), shell=phone.shell, count={listener:0,bound:0,connected:0,owner:0}, killed=new Set();
  let granted=false;
  const pids=()=>[late.owner?.(count.owner)??[]].flat().filter(p=>!killed.has(p));
  const bound=()=>count.bound>=(late.bound??0)&&count.bound<(late.lost??Infinity)&&!pids().length;
  phone.shell=args=>{
    const a=args.join(' ');
    if(a.startsWith('cmd notification allow_listener'))granted=true;
    if(a.includes('get secure enabled_notification_listeners')&&late.listener!==undefined&&!(granted&&count.listener++>=late.listener))return shell(args)&&'null';
    if(a==='dumpsys accessibility')return shell(args)&&printed(bound()?'13 bound ax':'13 held ax');
    if(a===SERVICE){calls.push(a);const text=printed(bound()?'13 bound sv':'13 held sv');count.bound++;return text;}
    if(a==='dumpsys notification'&&(count.connected++<(late.connected??0)||count.connected>(late.dropped??Infinity)))return shell(args).replace(' '+LISTENER+'\n','');
    if(a.startsWith('ps -A')){const all=pids();count.owner++;calls.push(a);return all.length?'  PID ARGS\n'+all.map(p=>' '+p+' app_process / com.android.commands.uiautomator.Launcher dump').join('\n'):'';}
    if(a.startsWith('kill '))killed.add(Number(a.slice(5)));
    return shell(args);
  };
  return phone;
}
const setupOf=async(phone,options={},hooks={})=>{
  const saved=globalThis.fetch;
  globalThis.fetch=fakeFetch([]);
  try{return await setup(phone,{noClaude:true,url:URL_MCP,...options},()=>{},{otherPhones:()=>[],...hooks});}finally{globalThis.fetch=saved;}
};
const serviceCheck=async phone=>{
  const saved=globalThis.fetch;
  globalThis.fetch=fakeFetch([]);
  try{const {ok,detail}=(await doctor(phone,{url:URL_MCP})).checks.find(c=>c.name==='Accessibility service');return [ok,detail];}finally{globalThis.fetch=saved;}
};

test('removing the last accessibility service stays in the selected user on Android 8', () => {
  const key='enabled_accessibility_services';
  for(const sdk of [26,27,28])for(const other of ['', 'other.app/.Service']){
    const writes=[];
    const phone={user:'10',shell(args){
      const cmd=args.join(' ');
      if(cmd==='dumpsys package '+PKG)return 'versionName='+VERSION;
      if(cmd==='getprop ro.build.version.sdk')return String(sdk);
      if(cmd==='settings --user 10 get secure '+key)return [ACCESS,other].filter(Boolean).join(':');
      if(sdk<28&&args.includes('delete'))throw new Error('--user not supported for delete and list.');
      writes.push(args);
    }};
    const steps=phoneRemoval(phone);
    assert.deepEqual(writes,[]);
    steps.find(s=>s.say.startsWith('Switch off')).run();
    assert.deepEqual(writes,[['settings','--user','10',...(other||sdk<28?['put','secure',key,other]:['delete','secure',key])]]);
  }
});

test('setup and doctor accept Android 8 on arm64 and leave other notification listeners alone', async () => {
  for(const [sdk,abi,ok] of [['25','arm64-v8a',false],['26','armeabi-v7a',false],['?','arm64-v8a',false],
    ['26','arm64-v8a',true],['27','arm64-v8a',true]]){
    const calls=[], phone=readyPhone(calls), shell=phone.shell;
    const other='other.pkg/.Listener:another.pkg/.Listener';
    let listeners=other;
    phone.shell=args=>{
      const cmd=args.join(' ');
      if(cmd==='getprop ro.build.version.sdk')return sdk;
      if(cmd==='getprop ro.product.cpu.abi')return abi;
      if(cmd.includes('get secure enabled_notification_listeners'))return listeners;
      if(cmd.includes('put secure enabled_notification_listeners'))listeners=args.at(-1);
      if(cmd.startsWith('cmd notification'))throw new Error('No shell command implementation');
      return shell(args);
    };
    const saved=globalThis.fetch;
    globalThis.fetch=fakeFetch([]);
    try{
      const check=(await doctor(phone,{url:URL_MCP})).checks.find(c=>c.name==='Android / ABI');
      assert.equal(check.ok,ok,sdk+' '+abi);
    }finally{globalThis.fetch=saved;}
    if(!ok){
      await assert.rejects(setupOf(phone,{dryRun:true}),/arm64-v8a/);
      assert.equal(listeners,other);
      continue;
    }
    await setupOf(phone,{},{waitMs:0});
    assert.equal(listeners,other+':'+LISTENER);
    assert.ok(!calls.some(c=>c.includes('RUN_ANY_IN_BACKGROUND')));
    phoneRemoval(phone).find(s=>s.say.includes('notification access')).run();
    assert.equal(listeners,other);
  }
});

test('setup reads again for an access that shows a moment later, without asking twice', {timeout:20000}, async () => {
  const calls=[], result=await setupOf(slowPhone(calls,{listener:2}));
  assert.ok(result.actions.includes('listener permission verified'),result.actions.join('\n'));
  assert.equal(calls.filter(c=>c.startsWith('cmd notification allow_listener')).length,1);
  await assert.rejects(setupOf(slowPhone([],{listener:Infinity}),{},{waitMs:900}),/listener permission verification failed/);
});

test('setup reads again until the accessibility service is bound', {timeout:20000}, async () => {
  assert.equal((await setupOf(slowPhone([],{bound:4}))).mcpUrl,URL_MCP);
  await assert.rejects(setupOf(slowPhone([],{bound:Infinity}),{},{waitMs:900}),/enabled but not bound/);
  assert.deepEqual(await serviceCheck(slowPhone([],{bound:Infinity})),[false,'Not bound']);
  assert.deepEqual(await serviceCheck(slowPhone([],{})),[true,'bound']);
});

test('setup reads again until the notification listener is connected', {timeout:20000}, async () => {
  assert.equal((await setupOf(slowPhone([],{connected:4}))).mcpUrl,URL_MCP);
  await assert.rejects(setupOf(slowPhone([],{connected:Infinity}),{},{waitMs:900}),/granted but not bound/);
});

test('setup looks at both services once more before it says that the phone is ready', {timeout:20000}, async () => {
  await assert.rejects(setupOf(slowPhone([],{lost:2}),{},{waitMs:900}),/enabled but not bound/);
  await assert.rejects(setupOf(slowPhone([],{dropped:2}),{},{waitMs:900}),/granted but not bound/);
  // Both at the same time: the accessibility service goes while setup waits for the listener.
  await assert.rejects(setupOf(slowPhone([],{lost:3,connected:4}),{},{waitMs:900}),/enabled but not bound/);
});

test('the notification listener counts only for the current user and only while it is connected', async () => {
  const row=async live=>{
    const phone=readyPhone([]), shell=phone.shell, saved=globalThis.fetch;
    phone.shell=args=>args.join(' ')==='dumpsys notification'?live:shell(args);
    globalThis.fetch=fakeFetch([]);
    try{return (await doctor(phone,{url:URL_MCP})).checks.find(c=>c.name==='Notification access').ok;}finally{globalThis.fetch=saved;}
  };
  const line=user=>'      ComponentInfo{'+LISTENER+'} (user '+user+'): android.service.notification.INotificationListener$Stub$Proxy@542ece1\n';
  const list=(live,snoozed='')=>'    Live notification listeners (1):\n'+live+'    Snoozed notification listeners (1):\n'+snoozed+'    mListenerHints: 0\n';
  assert.equal(await row(list(line(0))),true);
  assert.equal(await row(list(line(10)+line(0))),true);
  assert.equal(await row(list(line(10))),false);
  assert.equal(await row(list('',line(0))),false);
});

test('setup --fix stops only the automation that keeps holding the service off', {timeout:20000}, async () => {
  const wait={waitMs:3000,holdMs:700}, kills=calls=>calls.filter(c=>c.startsWith('kill'));
  // One that stays: named without --fix, stopped with it.
  await assert.rejects(setupOf(slowPhone([],{owner:()=>4321}),{},wait),/UiAutomation owners: com\.android\.commands\.uiautomator\.Launcher PID 4321/);
  const stays=[];
  assert.equal((await setupOf(slowPhone(stays,{owner:()=>4321}),{fix:true},wait)).mcpUrl,URL_MCP);
  assert.deepEqual(kills(stays),['kill 4321']);
  // Two that stay: which one holds it is not known, so both are named and none is stopped.
  const two=[];
  await assert.rejects(setupOf(slowPhone(two,{owner:()=>[4321,4322]}),{fix:true},wait),e=>/PID 4321/.test(e.message)&&/PID 4322/.test(e.message)&&/More than one/.test(e.message)&&!/--fix/.test(e.message));
  assert.deepEqual(kills(two),[]);
  // One that stayed, and others in the last look before the stop: the last list counts, and it is the one that is named.
  for(const last of [[4321,4322],[4322]]){
    const late=[];
    let looks=0;
    const phone=slowPhone(late,{owner:()=>4321}), shell=phone.shell;
    phone.shell=(args,options)=>args.join(' ')==='ps -A -o PID,ARGS'&&options===undefined&&++looks
      ?'  PID ARGS\n'+last.map(p=>' '+p+' app_process / com.android.commands.uiautomator.Launcher dump').join('\n'):shell(args,options);
    await assert.rejects(setupOf(phone,{fix:true},wait),e=>looks===1&&(last.length===1||/PID 4321/.test(e.message)&&/PID 4322/.test(e.message)&&/More than one/.test(e.message)));
    assert.deepEqual(kills(late),[]);
  }
  // One that ends by itself: waited for, with or without --fix.
  for(const fix of [true,false]){
    const short=[];
    assert.equal((await setupOf(slowPhone(short,{owner:n=>n<4?555:undefined}),{fix},{waitMs:3000,holdMs:1500})).mcpUrl,URL_MCP);
    assert.deepEqual(kills(short),[]);
  }
  // Short ones in turn: none of them holds long enough to be stopped.
  const turns=[];
  await assert.rejects(setupOf(slowPhone(turns,{owner:n=>600+n}),{fix:true},{waitMs:2000,holdMs:700}),/UiAutomation owners/);
  assert.deepEqual(kills(turns),[]);
});
