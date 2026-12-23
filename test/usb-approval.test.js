import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {armUsbApproval, approveOverUsb, disarmUsbApproval, setApprovalByAi, parseProviderReply, USB_URI} from '../lib/usb-approval.js';
import {setup} from '../lib/device.js';
import {parseArgs} from '../lib/commands.js';
import {phoneOnlySteps} from '../lib/guide.js';
import {useName} from '../lib/agents.js';
import {PKG, ACCESS, LISTENER, VERSION} from '../lib/core.js';
import {createHash} from 'node:crypto';

/** A phone whose UsbApprovalProvider answers from `replies`, per method, in order. */
function phone(replies, calls=[]) {
  const shell=args=>{
    const a=args.join(' ');
    calls.push(a);
    if(a.startsWith('content call')&&a.includes(USB_URI)){
      const method=args[args.indexOf('--method')+1];
      const list=replies[method]??[];
      const next=list.length>1?list.shift():list[0];
      if(next instanceof Error)throw next;
      return next===undefined?'':'Result: Bundle[{json='+JSON.stringify(next)+'}]';
    }
    if(a.includes('ro.build.version.sdk'))return '37';
    if(a.includes('ro.build.version.release'))return '17';
    if(a.includes('ro.product.cpu.abi'))return 'arm64-v8a';
    if(a.startsWith('dumpsys package'))return 'versionName='+VERSION+'\nUser 0: installed=true\n android.permission.POST_NOTIFICATIONS: granted=true';
    if(a.includes('get secure enabled_accessibility_services'))return ACCESS;
    if(a.includes('get secure enabled_notification_listeners'))return LISTENER;
    if(a.includes('get secure accessibility_enabled'))return '1';
    if(a==='dumpsys accessibility')return 'Bound services:{Service[id='+ACCESS+']}\nEnabled services:{}';
    if(a.startsWith('dumpsys notification'))return 'Live notification listeners (1):\n '+LISTENER+'\n 1. x\nNotificationRecord(pkg='+PKG+' id=1)\n android.text=String (Serving MCP through the relay.)';
    if(a.startsWith('appops get'))return 'ACCESS_RESTRICTED_SETTINGS: allow';
    if(a==='dumpsys deviceidle whitelist')return 'user,'+PKG+',10123';
    return '';
  };
  return {serial:'abc',id:'abc',user:'0',shell,adb:args=>{calls.push('adb '+args.join(' '));return '';}};
}

const fast={pollMs:1,sleep:async()=>{}};

test('the provider reply is read from its one json extra, whatever the client name holds', () => {
  assert.deepEqual(parseProviderReply('Result: Bundle[{json={"ok":true,"ref":"r1","client_name":"A, b}]"}}]'),{ok:true,ref:'r1',client_name:'A, b}]'});
  assert.equal(parseProviderReply('Error: no provider'),undefined);
  assert.equal(parseProviderReply(''),undefined);
});

test('USB approval PASS: waits for the bound request, then approves that ref alone over adb', async () => {
  const calls=[];
  const d=phone({pending:[{ok:true,armed:true},{ok:true,armed:true,bound:true,ref:'ref-7',client_name:'Claude Code (secondphone)'}],
    approve:[{ok:true,approved:true}]},calls);
  const r=await approveOverUsb(d,{timeoutMs:60000,...fast});
  assert.equal(r.approved,true);
  assert.equal(r.clientName,'Claude Code (secondphone)');
  const approve=calls.find(c=>c.includes('--method approve'));
  assert.ok(approve.includes('--arg {"ref":"ref-7"}'),approve);
  assert.ok(calls.every(c=>!c.includes('input tap')),'never taps the screen');
});

test('approve --by-ai sets the switch on the phone and believes only its answer', () => {
  const calls=[];
  const on=setApprovalByAi(phone({by_ai:[{ok:true,by_ai:true}]},calls),'on');
  assert.equal(on.ok,true);
  assert.ok(calls.some(c=>c.endsWith('--method by_ai --arg on')),calls.join('\n'));
  assert.equal(calls.length,1,'one command, no screen, no tap');
  assert.equal(setApprovalByAi(phone({by_ai:[{ok:true,by_ai:false}]}),'off').ok,true);
  assert.equal(setApprovalByAi(phone({by_ai:[{ok:true,by_ai:false}]}),'on').ok,false,'the phone kept it off');
  assert.equal(setApprovalByAi(phone({}),'on').ok,false,'an older app');
  const full=setApprovalByAi(phone({by_ai:[{ok:false,error:'persist_failed',by_ai:false}]}),'off');
  assert.equal(full.ok,false,'off now, but on again after a restart');
  assert.match(full.message,/could not save.*storage/);
  assert.doesNotMatch(full.message,/0\.4\.12/);
  assert.equal(setApprovalByAi(phone({by_ai:[new Error('adb')]}),'on').ok,false);
});

test('--by-ai takes on or off, and nothing that belongs to an approval', () => {
  assert.equal(parseArgs(['approve','--by-ai','on','--serial','abc']).options.byAi,'on');
  assert.throws(()=>parseArgs(['approve','--by-ai']),/requires a value/);
  assert.throws(()=>parseArgs(['approve','--by-ai','yes']),/on or off/);
  for(const extra of [['--off'],['--timeout','5'],['--url','https://a.sp.log8.kr/mcp']])
    assert.throws(()=>parseArgs(['approve','--by-ai','on',...extra]),/only sets the switch/);
  assert.throws(()=>parseArgs(['setup','--by-ai','on']),/only supported by approve/);
});

// F1: a stranger's request (not from the browser this computer armed) is never approved.
test('USB approval never approves a request that is not bound to this computer\'s browser', async () => {
  const calls=[];
  let t=0;
  const d=phone({pending:[{ok:true,armed:true,bound:false,ref:'stranger',client_name:'Claude Code'}]},calls);
  const r=await approveOverUsb(d,{timeoutMs:10,pollMs:4,sleep:async ms=>{t+=ms;},now:()=>t});
  assert.equal(r.approved,false);
  assert.ok(!calls.some(c=>c.includes('--method approve')),calls.join('\n'));
});

test('arming makes a one-time ticket: the phone gets its SHA-256, the browser opens the claim link', () => {
  const calls=[], opened=[];
  const r=armUsbApproval(phone({arm:[{ok:true}]},calls),'https://dev.sp.log8.kr/mcp',{open:u=>{opened.push(u);return true;}});
  assert.equal(r.ok,true);
  assert.equal(opened.length,1);
  const u=new URL(opened[0]);
  assert.equal(u.origin+u.pathname,'https://dev.sp.log8.kr/oauth/usb-claim');
  const ticket=u.searchParams.get('t');
  assert.ok(ticket&&ticket.length>=40);
  const arm=calls.find(c=>c.includes('--method arm'));
  assert.ok(arm.includes('--arg {"ticket":"'+createHash('sha256').update(ticket).digest('hex')+'"}'),arm);
  assert.ok(!calls.some(c=>c.includes(ticket)),'the ticket itself never goes over adb');
  const again=[];
  armUsbApproval(phone({arm:[{ok:true}]}),'https://dev.sp.log8.kr/mcp',{open:u=>{again.push(u);return true;}});
  assert.notEqual(new URL(again[0]).searchParams.get('t'),ticket,'each arm has its own ticket');
});

test('arming with no browser to open ends the arm and falls back to the number', () => {
  const calls=[];
  const r=armUsbApproval(phone({arm:[{ok:true}],disarm:[{ok:true}]},calls),'https://dev.sp.log8.kr/mcp',{open:()=>false});
  assert.equal(r.ok,false);
  assert.ok(calls.some(c=>c.includes('--method disarm')));
  assert.match(r.message,/tap the number/);
});

test('after one approval the arm ends, and approve --off ends it early', () => {
  const calls=[];
  const d=phone({disarm:[{ok:true}]},calls);
  assert.equal(disarmUsbApproval(d).ok,true);
  assert.ok(calls.some(c=>c.includes('--method disarm')));
  assert.equal(disarmUsbApproval(phone({})).ok,false,'an older app does not confirm');
});

test('USB approval refused: the phone says no, so the AI is told to tap the number instead', async () => {
  const d=phone({pending:[{ok:true,armed:true,bound:true,ref:'ref-7',client_name:'X'}],approve:[{ok:false,error:'not_pending'}]});
  const r=await approveOverUsb(d,{timeoutMs:60000,...fast});
  assert.equal(r.approved,false);
  assert.match(r.message,/tap the number/);
});

test('USB approval with no request before the time runs out approves nothing', async () => {
  const calls=[];
  let t=0;
  const d=phone({pending:[{ok:true,armed:true}]},calls);
  const r=await approveOverUsb(d,{timeoutMs:10,pollMs:4,sleep:async ms=>{t+=ms;},now:()=>t});
  assert.equal(r.approved,false);
  assert.ok(!calls.some(c=>c.includes('--method approve')));
  assert.match(r.message,/tap the number/);
});

test('arming fails on an app without the provider, with a fallback to the number', () => {
  const opened=[];
  const r=armUsbApproval(phone({}),'https://dev.sp.log8.kr/mcp',{open:u=>{opened.push(u);return true;}});
  assert.equal(r.ok,false);
  assert.match(r.message,/tap the number/);
  assert.deepEqual(opened,[],'no claim link when nothing was armed');
  assert.equal(armUsbApproval(phone({arm:[{ok:true,expires_in_ms:600000}]}),'https://dev.sp.log8.kr/mcp',{open:()=>true}).ok,true);
});

async function runSetup(d,options){
  const dir=mkdtempSync(join(tmpdir(),'secondphone-usb-'));
  const saved={XDG_CONFIG_HOME:process.env.XDG_CONFIG_HOME,fetch:globalThis.fetch};
  const watched=[];
  try{
    process.env.XDG_CONFIG_HOME=dir;
    globalThis.fetch=async input=>{
      const url=String(input);
      if(url.startsWith('https://api.github.com/')){
        const tag='v'+VERSION, base='https://github.com/sweetheart-dev/secondphone/releases/download/'+tag+'/';
        return Response.json({tag_name:tag,assets:['secondphone-'+tag+'.apk','SHA256SUMS.txt','secondphone-approval.json'].map(name=>({name,browser_download_url:base+name}))});
      }
      if(url==='https://device.sp.log8.kr/health')return Response.json({ok:true,service:'secondphone'});
      throw new Error('unexpected request: '+url);
    };
    const result=await setup(d,{agents:['chatgpt'],url:'https://device.sp.log8.kr/mcp',...options},()=>{},{watch:dev=>watched.push(dev.serial),open:()=>true,otherPhones:()=>[]});
    return {result,watched};
  }finally{
    if(saved.XDG_CONFIG_HOME===undefined)delete process.env.XDG_CONFIG_HOME; else process.env.XDG_CONFIG_HOME=saved.XDG_CONFIG_HOME;
    globalThis.fetch=saved.fetch;
    rmSync(dir,{recursive:true,force:true});
  }
}

test('setup --usb arms approval over USB and starts the watcher', async () => {
  const calls=[];
  const {result,watched}=await runSetup(phone({arm:[{ok:true,expires_in_ms:600000}]},calls),{usb:true});
  assert.ok(calls.some(c=>c.includes(USB_URI)&&c.includes('--method arm')));
  assert.deepEqual(watched,['abc']);
  assert.equal(result.usbApproval.armed,true);
  assert.ok(result.actions.some(a=>/Approval over USB armed/.test(a)),result.actions.join('\n'));
});

test('setup --usb on a phone that cannot arm says to tap the number, and starts no watcher', async () => {
  const {result,watched}=await runSetup(phone({}),{usb:true});
  assert.deepEqual(watched,[]);
  assert.equal(result.usbApproval.armed,false);
  assert.ok(result.actions.some(a=>/tap the number/.test(a)),result.actions.join('\n'));
});

test('setup --wifi keeps the one tap on the number: nothing is armed', async () => {
  const calls=[];
  const {result,watched}=await runSetup(phone({arm:[{ok:true}]},calls),{wifi:true});
  assert.deepEqual(watched,[]);
  assert.equal(result.usbApproval,undefined);
  // Setup only reads the switch AIs connect other AIs there.
  assert.ok(!calls.some(c=>c.includes(USB_URI)&&!c.endsWith('--method by_ai')));
});

test('approval over USB waits up to 30 minutes by default', async () => {
  let t=0;
  const r=await approveOverUsb(phone({pending:Array(2000).fill({ok:true,armed:true})}),{pollMs:60000,sleep:async ms=>{t+=ms;},now:()=>t});
  assert.equal(r.approved,false);
  assert.equal(t,1800000);
});

test('approve is a command, and takes --serial and --timeout', () => {
  assert.deepEqual(parseArgs(['approve','--serial','abc','--timeout','30']),{command:'approve',options:{serial:'abc',timeout:30}});
  assert.throws(()=>parseArgs(['approve','--timeout','0']),/--timeout/);
  assert.equal(parseArgs(['approve','--timeout','1800']).options.timeout,1800);
  assert.throws(()=>parseArgs(['approve','--timeout','1801']),/--timeout/);
});

test('setup --phone-only --name keeps the name in the connect line', () => {
  useName('phone2');
  try{
    const r=phoneOnlySteps({agents:['claude'],name:'phone2'});
    assert.match(r.agents[0].steps[0],/connect --agent claude --name phone2 --url/);
  }finally{useName('secondphone');}
  const plain=phoneOnlySteps({agents:['claude']});
  assert.doesNotMatch(plain.agents[0].steps[0],/--name/);
});
