import test from 'node:test';
import assert from 'node:assert/strict';
import {setupSummary,connectSummary,nextLine} from '../lib/summary.js';

const URL='https://k7x2m.sp.log8.kr/mcp';

test('setup prints three lines: what is ready, the next step, where to go when stuck', () => {
  const out=setupSummary({serial:'R5CT1234',version:'0.3.5',mcpUrl:URL,name:'secondphone',usbApproval:{armed:true}},['claude']).split('\n');
  assert.equal(out.length,3);
  assert.match(out[0],/^✓ SecondPhone 0\.3\.5 is ready on R5CT1234 · https:\/\/k7x2m/);
  assert.match(out[1],/^Next: .*\/reload-plugins.*\/mcp → secondphone → Authenticate.*Approve on the phone instead/);
  assert.match(out[2],/doctor.*--verbose/);
});

test('a second phone names its entry, and each AI gets its own next step', () => {
  const out=setupSummary({serial:'abc',mcpUrl:URL,name:'secondphone-2'},['codex','muse']);
  assert.match(out,/\(entry secondphone-2\)/);
  assert.match(out,/codex mcp login secondphone-2; in Muse add a custom connector with https:\/\/k7x2m/);
  assert.doesNotMatch(out,/Approve on the phone instead/);
});

test('without an AI the next step is to connect one', () => {
  assert.match(nextLine([],'secondphone',URL),/secondphone connect --agent/);
});

test('connect prints three lines', () => {
  const out=connectSummary([{agent:'claude',label:'Claude Code',result:'Registered in user scope'}],'secondphone',URL).split('\n');
  assert.equal(out.length,3);
  assert.match(out[0],/^✓ Claude Code: Registered in user scope$/);
});
