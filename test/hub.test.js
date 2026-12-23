import test from 'node:test';
import assert from 'node:assert/strict';
import {addToHub, removeFromHub, hubInfo} from '../lib/hub.js';
import {USB_URI} from '../lib/usb-approval.js';
import {parseArgs, helpText} from '../lib/commands.js';

/** A phone whose provider answers hub actions from `replies` and records what it got. */
function phone(serial, replies) {
  const got=[];
  const shell=args=>{
    if(!(args[0]==='content'&&args.includes(USB_URI)))return '';
    const method=args[args.indexOf('--method')+1];
    const i=args.indexOf('--arg');
    const arg=i>=0?JSON.parse(args[i+1]):undefined;
    got.push({method,arg});
    const r=typeof replies[method]==='function'?replies[method](arg):replies[method];
    return r===undefined?'':'Result: Bundle[{json='+JSON.stringify(r)+'}]';
  };
  return {serial,id:serial,user:'0',shell,adb:()=>'',got};
}

const sp1=()=>phone('SP1',{hub_info:{ok:true,key:'HUBKEY',host:'h1.sp.log8.kr',name:'sp1',remotes:[],pins:[]},
  hub_add:{ok:true,name:'mp1',self:'sp1'},hub_remove:{ok:true,removed:true}});
const mp1=()=>phone('MP1',{hub_info:{ok:true,key:'MPKEY',host:'m1.sp.log8.kr',name:'sp1',remotes:[],pins:[]},
  hub_pin:{ok:true,scope:'phone:read phone:control'},hub_unpin:{ok:true,removed:true}});

test('hub add pins the hub key on the phone and registers the phone on the hub', () => {
  const p=mp1(), h=sp1();
  const r=addToHub(p,h,{name:'MP1'});
  // The phone learns its own name too, so hub info on it says mp1, not the default sp1.
  assert.deepEqual(p.got.find(c=>c.method==='hub_pin').arg,{name:'sp1',key:'HUBKEY',host:'h1.sp.log8.kr',self:'mp1'});
  assert.deepEqual(h.got.find(c=>c.method==='hub_add').arg,{name:'mp1',host:'m1.sp.log8.kr',key:'MPKEY',self:'sp1'});
  assert.match(r.message,/device "mp1"/);
  assert.ok(r.message.split('\n').length<=3);
});

test('hub add says when the AIs of the hub may approve others on this phone', () => {
  const says=(by_ai,o={})=>{
    const p=phone('MP1',{hub_info:{ok:true,key:'MPKEY',host:'m1.sp.log8.kr',name:'sp1'},hub_pin:{ok:true},by_ai});
    const r=addToHub(p,sp1(),{name:'mp1',...o});
    assert.ok(p.got.filter(c=>c.method==='by_ai').every(c=>c.arg===undefined),'only reads it');
    return r.message;
  };
  assert.match(says({ok:true,by_ai:true}),/AIs connected to sp1 can also approve other AIs on mp1.*approve --by-ai off --serial MP1$/);
  // A read-only hub cannot, and off or an older app leaves nothing to say.
  for(const quiet of [says({ok:true,by_ai:false}),says(undefined),says({ok:true,by_ai:true},{readOnly:true})])assert.doesNotMatch(quiet,/by-ai/);
});

test('hub add on a phone whose app does not know self pins without it', () => {
  const p=phone('MP1',{hub_info:{ok:true,key:'MPKEY',host:'m1.sp.log8.kr',name:'sp1'},hub_pin:arg=>arg.self?undefined:{ok:true}});
  const r=addToHub(p,sp1(),{name:'mp1'});
  assert.deepEqual(p.got.filter(c=>c.method==='hub_pin').map(c=>c.arg.self),['mp1',undefined]);
  assert.equal(r.name,'mp1');
});

test('hub add --read-only asks for a read-only pin', () => {
  const p=mp1(), h=sp1();
  addToHub(p,h,{name:'mp1',readOnly:true});
  assert.equal(p.got.find(c=>c.method==='hub_pin').arg.read_only,true);
});

test('hub add keeps nothing when the hub refuses the phone', () => {
  const p=mp1(), h=phone('SP1',{hub_info:{ok:true,key:'HUBKEY',host:'h1.sp.log8.kr',name:'sp1'},hub_add:{ok:false,error:'invalid_host'}});
  assert.throws(()=>addToHub(p,h,{name:'mp1'}),/invalid_host.*Nothing was kept/);
  const stuck=phone('MP1',{hub_info:{ok:true,key:'MPKEY',host:'m1.sp.log8.kr'},hub_pin:{ok:true}});
  assert.throws(()=>addToHub(stuck,h,{name:'mp1'}),/may remain/);
  assert.deepEqual(p.got.at(-1),{method:'hub_unpin',arg:{name:'sp1'}});
});

test('hub add on an old app says which phone needs 0.3.4', () => {
  const old=phone('MP1',{});
  assert.throws(()=>addToHub(old,sp1(),{name:'mp1'}),/0\.3\.4 or newer on MP1/);
  assert.throws(()=>hubInfo(old),/0\.3\.4/);
});

test('hub add refuses one phone as both ends, and a hub not yet online', () => {
  assert.throws(()=>addToHub(mp1(),phone('MP1',{}),{name:'mp1'}),/two different phones/);
  const offline=phone('SP1',{hub_info:{ok:true,key:'',host:'',name:'sp1'}});
  assert.throws(()=>addToHub(mp1(),offline,{name:'mp1'}),/not online/);
});

test('hub remove undoes it on whichever phone is plugged in', () => {
  const p=mp1(), h=sp1();
  const r=removeFromHub(p,h,{name:'mp1'});
  assert.deepEqual(h.got.find(c=>c.method==='hub_remove').arg,{name:'mp1'});
  assert.deepEqual(p.got.find(c=>c.method==='hub_unpin').arg,{name:'sp1'});
  assert.equal(r.removed.length,2);
  const only=phone('MP1',{hub_info:{ok:true,name:'sp1',pins:[{name:'hub-a'}]},hub_unpin:{ok:true,removed:true}});
  assert.equal(removeFromHub(only,undefined,{name:'mp1'}).removed.length,1);
  assert.deepEqual(only.got.at(-1),{method:'hub_unpin',arg:{name:'hub-a'}});
  const two=phone('MP1',{hub_info:{ok:true,pins:[{name:'a'},{name:'b'}]}});
  assert.throws(()=>removeFromHub(two,undefined,{name:'mp1'}),/--hub-name/);
});

test('hub command flags', () => {
  assert.deepEqual(parseArgs(['hub','add','--serial','MP1','--hub-serial','SP1','--name','MP1']),
    {command:'hub',sub:'add',options:{serial:'MP1',hubSerial:'SP1',phoneName:'mp1'}});
  assert.throws(()=>parseArgs(['hub','add','--serial','MP1','--name','mp1']),/both phones/);
  assert.throws(()=>parseArgs(['hub','add','--serial','A','--hub-serial','A','--name','mp1']),/two different/);
  assert.throws(()=>parseArgs(['hub','remove','--serial','A']),/needs --name/);
  assert.throws(()=>parseArgs(['hub','add','--serial','A','--hub-serial','B','--name','*']),/--name takes/);
  assert.equal(parseArgs(['hub','info','--serial','A']).sub,'info');
  assert.match(helpText('hub'),/no wildcard/);
});

import {findHub, nextName, suggestName, PHONE_NAME} from '../lib/hub.js';

/** A phone whose hub_info answers info (undefined: an app too old to answer). */
const hubPhone=(serial,info)=>({serial,id:serial,user:'0',adb:()=>'',shell:args=>{
  const a=args.join(' ');
  if(a.includes('--method hub_info'))return info?'Result: Bundle[{json='+JSON.stringify({ok:true,...info})+'}]':'';
  return '';
}});

test('the hub is the one other phone online with SecondPhone, never a main phone', () => {
  const sp1=hubPhone('S1',{name:'sp1',key:'k',host:'h1',remotes:[{name:'sp2'}]});
  const mp1=hubPhone('M1',{name:'mp1',key:'k',host:'h2'});
  const old=hubPhone('O1',undefined);
  assert.equal(findHub([mp1,old,sp1]).device.serial,'S1');
  assert.equal(findHub([mp1,old]),undefined);
  assert.equal(findHub([]),undefined);
  assert.throws(()=>findHub([sp1,hubPhone('S3',{name:'sp3',key:'k',host:'h3'})]),/Several phones could be the hub/);
});

test('names: the next free spN, and a suggestion for one that breaks the rule', () => {
  assert.equal(nextName({name:'sp1',remotes:[{name:'sp2'},{name:'mp1'}]}),'sp3');
  assert.equal(nextName({name:'sp1'}),'sp2');
  assert.equal(suggestName('My_Phone 2'),'my-phone-2');
  assert.ok(PHONE_NAME.test(suggestName('__')));
});

test('rename renames the phone on every phone plugged in, after checking the new name is free on all', async () => {
  const {renamePhone}=await import('../lib/hub.js');
  const h=sp1(), p=phone('MP1',{hub_info:{ok:true,key:'MPKEY',host:'m1.sp.log8.kr',name:'mp1',remotes:[],pins:[{name:'sp1'}]},hub_rename:{ok:true,renamed:true}});
  h.got.length=0;
  const hub=phone('SP1',{hub_info:{ok:true,key:'HUBKEY',host:'h1.sp.log8.kr',name:'sp1',remotes:[{name:'mp1',host:'m1'}],pins:[]},hub_rename:{ok:true,renamed:true}});
  const r=renamePhone([hub,p],'mp1','mp2');
  assert.deepEqual(hub.got.filter(c=>c.method==='hub_rename').map(c=>c.arg),[{name:'mp1',to:'mp2'}]);
  assert.deepEqual(p.got.filter(c=>c.method==='hub_rename').map(c=>c.arg),[{name:'mp1',to:'mp2'}]);
  assert.deepEqual(r.renamed,['SP1','MP1']);
});

test('rename refuses a name in use and changes nothing', async () => {
  const {renamePhone}=await import('../lib/hub.js');
  const hub=phone('SP1',{hub_info:{ok:true,name:'sp1',remotes:[{name:'mp1'},{name:'sp2'}],pins:[]},hub_rename:{ok:true,renamed:true}});
  assert.throws(()=>renamePhone([hub],'mp1','sp2'),/sp2 is already a phone name on SP1/);
  assert.throws(()=>renamePhone([hub],'nobody','x1'),/No plugged-in phone knows nobody/);
  assert.equal(hub.got.filter(c=>c.method==='hub_rename').length,0);
});

test('rename parses two names and checks the name rule', () => {
  assert.deepEqual(parseArgs(['rename','mp1','mp2']),{command:'rename',options:{from:'mp1',to:'mp2'}});
  assert.deepEqual(parseArgs(['rename','--serial','ABC123','mp1','mp2']),{command:'rename',options:{serial:'ABC123',from:'mp1',to:'mp2'}});
  assert.throws(()=>parseArgs(['rename','mp1','kitchen']),/main phone/);
  assert.throws(()=>parseArgs(['rename','mp1','Phone 2']),/lowercase letters, digits and -/);
  assert.throws(()=>parseArgs(['rename','mp1']),/rename needs the old name and the new name/);
  assert.throws(()=>parseArgs(['rename','mp1','mp1']),/the same/);
  assert.match(helpText('rename'),/secondphone rename OLD NEW/);
});

test('secondphone rename runs over adb on both phones and needs no AI entry', async () => {
  const {mkdtempSync,writeFileSync,readFileSync,rmSync}=await import('node:fs');
  const {tmpdir}=await import('node:os');
  const {join}=await import('node:path');
  const {spawnSync}=await import('node:child_process');
  const dir=mkdtempSync(join(tmpdir(),'secondphone-rename-'));
  try{
    const log=join(dir,'log');
    writeFileSync(join(dir,'adb'),`#!/usr/bin/env node
const fs=require('node:fs');
const a=process.argv.slice(2);const s=a.join(' ');
if(s==='version')console.log('Android Debug Bridge version 1.0.41');
else if(s==='devices'||s==='devices -l')console.log('List of devices attached\\nSP1\\tdevice\\nMP1\\tdevice');
else if(s.includes('get-current-user'))console.log('0');
else if(s.includes('hub_info')){const sp=a[1]==='SP1';console.log('Result: Bundle[{json='+JSON.stringify(sp?{ok:true,name:'sp1',remotes:[{name:'mp1'}],pins:[]}:{ok:true,name:'mp1',remotes:[],pins:[{name:'sp1'}]})+'}]');}
else if(s.includes('hub_rename')){fs.appendFileSync(process.env.LOG,a[1]+' '+s.slice(s.indexOf('--arg'))+'\\n');console.log('Result: Bundle[{json={"ok":true,"renamed":true}}]');}
else console.log('');
`,{mode:0o755});
    const r=spawnSync(process.execPath,['bin/secondphone.js','rename','mp1','mp2'],{encoding:'utf8',
      env:{...process.env,PATH:dir+':'+process.execPath.replace(/\/node$/,'')+':/usr/bin:/bin',LOG:log,XDG_CONFIG_HOME:dir,HOME:dir}});
    assert.equal(r.status,0,r.stderr);
    assert.match(r.stdout,/mp1 is now mp2 on SP1, MP1\. Use device "mp2"/);
    assert.equal(readFileSync(log,'utf8').trim().split('\n').length,2);
  }finally{rmSync(dir,{recursive:true,force:true});}
});

test('rename skips a phone that does not know the name, and fails only when none does', async () => {
  const {renamePhone}=await import('../lib/hub.js');
  const hub=phone('SP1',{hub_info:{ok:true,name:'sp1',host:'h1',remotes:[{name:'sp2',host:'s2'}],pins:[]},hub_rename:{ok:true,renamed:true}});
  const fresh=phone('NEW',{hub_info:{ok:true,name:'sp1',host:'n1',remotes:[],pins:[]},hub_rename:{ok:false,error:'not_found'}});
  const r=renamePhone([hub,fresh],'sp2','sp3');
  assert.deepEqual(r.renamed,['SP1']); assert.deepEqual(r.hosts,['s2']);
  assert.throws(()=>renamePhone([fresh],'sp1','home'),/No plugged-in phone knows sp1/);
});
