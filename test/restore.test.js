import test from 'node:test';
import assert from 'node:assert/strict';
import {allowRestore,restoreLine,RESTORE_REFUSED} from '../lib/restore.js';
import {setupSummary} from '../lib/summary.js';

const PERMISSION='android.permission.WRITE_SECURE_SETTINGS';

/** @param {{asks?:boolean,granted?:boolean,refuses?:boolean}} o */
function phone({asks=true,granted=false,refuses=false}={}){
  const calls=[];
  return {calls,user:'0',shell:args=>{
    const a=args.join(' ');
    calls.push(a);
    if(a.startsWith('pm grant')){granted=!refuses;return refuses?undefined:'';}
    if(a.startsWith('dumpsys package'))return 'versionName=0.4.12\n'+(asks?'requested permissions:\n  '+PERMISSION+'\ninstall permissions:\n  '+PERMISSION+': granted='+granted+'\n':'')+'User 0: installed=true\n';
    return '';
  }};
}
const grants=d=>d.calls.filter(c=>c.startsWith('pm '));

test('the cable grants exactly one permission, to SecondPhone, for the current user', () => {
  const d=phone();
  assert.equal(allowRestore(d),'granted');
  assert.deepEqual(grants(d),['pm grant --user 0 dev.sweetheart.secondphone '+PERMISSION]);
  assert.ok(!d.calls.some(c=>c.startsWith('settings')));
});

test('nothing is granted twice, nor to a version that does not ask', () => {
  const already=phone({granted:true}), old=phone({asks:false});
  assert.equal(allowRestore(already),'already');
  assert.equal(allowRestore(old),undefined);
  assert.deepEqual([...grants(already),...grants(old)],[]);
});

test('a phone that refuses is reported, not taken as granted', () => {
  assert.equal(allowRestore(phone({refuses:true})),false);
});

test('another user of the phone having it does not count, and does not stop the grant', () => {
  const calls=[]; let granted=false;
  const d={user:'0',shell:args=>{
    const a=args.join(' '); calls.push(a);
    if(a.startsWith('pm grant')){granted=true;return '';}
    return 'requested permissions:\n  '+PERMISSION+'\nUser 0: installed=true\n  runtime permissions:\n    '+PERMISSION+': granted='+granted
      +'\nUser 10: installed=true\n  runtime permissions:\n    '+PERMISSION+': granted=true\n';
  }};
  assert.equal(allowRestore(d),'granted');
  assert.equal(allowRestore({...d,user:'10'}),'already');
  assert.equal(calls.filter(c=>c.startsWith('pm grant')).length,1);
});

test('setup says what the permission does and how to take it back, only while the phone has it', () => {
  const r={serial:'abc',mcpUrl:'https://k7x2m.sp.log8.kr/mcp',name:'secondphone'};
  const out=setupSummary({...r,restore:true},['claude'],'en-US').split('\n');
  assert.equal(out.length,4);
  assert.match(out[2],/turn it on again .*own accessibility only.*stays off if you turn it off.*pm revoke/);
  assert.match(setupSummary({...r,restore:true},['claude'],'ko-KR'),/AI 가 다시 켤 수 있음.*주인이 끄면 그대로 둠/);
  assert.equal(setupSummary(r,['claude']).split('\n').length,3,'an app that does not ask for it');
  assert.equal(setupSummary({...r,restore:false},['claude']).split('\n')[2],RESTORE_REFUSED);
  assert.notEqual(restoreLine('en'),restoreLine('ko'));
});
