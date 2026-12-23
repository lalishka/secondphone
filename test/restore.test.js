import test from 'node:test';
import assert from 'node:assert/strict';
import {allowRestore} from '../lib/restore.js';

const PERMISSION='android.permission.WRITE_SECURE_SETTINGS';

function phone(){
  const calls=[];
  let granted=false;
  return {calls,user:'0',shell:args=>{
    const a=args.join(' ');
    calls.push(a);
    if(a.startsWith('pm grant')){granted=true;return '';}
    if(a.startsWith('dumpsys package'))return 'versionName=0.4.12\n'+'requested permissions:\n  '+PERMISSION+'\ninstall permissions:\n  '+PERMISSION+': granted='+granted+'\nUser 0: installed=true\n';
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
