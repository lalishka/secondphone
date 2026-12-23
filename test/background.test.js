import test from 'node:test';
import assert from 'node:assert/strict';
import {allowBackground,readBackground,hasCredential,isGalaxy} from '../lib/background.js';

/** @param {{run?:string,unused?:string,refuses?:boolean,policy?:string,maker?:string}} o */
function phone({run='No operations.\nDefault mode: allow',unused='No operations.\nDefault mode: default',refuses=false,policy='',maker='Google'}={}){
  const calls=[], ops={RUN_ANY_IN_BACKGROUND:run,AUTO_REVOKE_PERMISSIONS_IF_UNUSED:unused};
  return {calls,user:'0',shell:args=>{
    const a=args.join(' ');
    calls.push(a);
    if(a.startsWith('appops get'))return ops[args.at(-1)];
    if(a.startsWith('appops set')){if(!refuses)ops[args.at(-2)]=args.at(-2)+': '+args.at(-1);return '';}
    if(a==='dumpsys window policy')return policy;
    if(a==='getprop ro.product.manufacturer')return maker;
    return undefined;
  }};
}
const sets=d=>d.calls.filter(c=>c.startsWith('appops set'));

test('a new phone: only the unused-app pause is switched off, for SecondPhone only', () => {
  const d=phone();
  assert.deepEqual(readBackground(d,36),{limited:false,pausable:true});
  assert.equal(allowBackground(d,36).length,1);
  assert.deepEqual(sets(d),['appops set --user 0 dev.sweetheart.secondphone AUTO_REVOKE_PERMISSIONS_IF_UNUSED ignore']);
  assert.deepEqual(allowBackground(d,36),[]);
  assert.equal(sets(d).length,1);
});

test('Restricted in the battery settings is found and allowed', () => {
  const d=phone({run:'RUN_ANY_IN_BACKGROUND: ignore; rejectTime=+1m ago',unused:'AUTO_REVOKE_PERMISSIONS_IF_UNUSED: ignore'});
  assert.equal(readBackground(d,36).limited,true);
  assert.match(allowBackground(d,36).join(),/was Restricted/);
  assert.equal(readBackground(d,36).limited,false);
});

test('a phone that refuses, or does not know the setting, is never reported as changed', () => {
  assert.deepEqual(allowBackground(phone({refuses:true}),36),[]);
  const old=phone({unused:'Error: Unknown operation string'}), gone=phone({run:null,unused:null});
  assert.deepEqual([...allowBackground(old,36),...allowBackground(gone,36),...allowBackground(phone(),30)],[]);
  assert.deepEqual([...sets(old)],[]);
});

test('the screen lock is read without trying a credential, and unknown stays unknown', () => {
  const d=phone({policy:'    KeyguardServiceDelegate\n      showing=true\n      secure=true\n'});
  assert.equal(hasCredential(d),true);
  assert.equal(hasCredential(phone({policy:'      secure=false\n'})),false);
  assert.equal(hasCredential(phone({policy:'mSimSecure=false\n'})),undefined);
  assert.ok(!d.calls.some(c=>c.includes('locksettings')));
  assert.equal(isGalaxy(phone({maker:'samsung'})),true);
  assert.equal(isGalaxy(d),false);
});
