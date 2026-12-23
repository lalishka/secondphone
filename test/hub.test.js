import test from 'node:test';
import assert from 'node:assert/strict';
import {addToHub, findHub, removeFromHub} from '../lib/hub.js';
import {USB_URI} from '../lib/usb-approval.js';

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
