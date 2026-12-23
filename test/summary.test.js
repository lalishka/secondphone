import test from 'node:test';
import assert from 'node:assert/strict';
import {byAiLine,setupSummary,connectSummary,nextLine} from '../lib/summary.js';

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

test('setup says in one more line that a connected AI may approve others, only while that is on', () => {
  const r={serial:'abc',mcpUrl:URL,name:'secondphone'};
  const out=setupSummary({...r,byAi:true},['claude'],'en-US').split('\n');
  assert.equal(out.length,4);
  assert.match(out[2],/^A connected AI can also approve other AIs · turn off: .*--by-ai off$/);
  assert.match(setupSummary({...r,byAi:true},['claude'],'ko-KR').split('\n')[2],/^연결된 AI 가 다른 AI 도 승인할 수 있음 · 끄기: .*--by-ai off$/);
  for(const byAi of [false,undefined])assert.equal(setupSummary({...r,byAi},['claude']).split('\n').length,3);
  assert.notEqual(byAiLine(true,'en'),byAiLine(true,'ko'));
  assert.match(setupSummary({...r,byAi:null},['claude'],'en-US').split('\n')[2],/^Could not read whether a connected AI may approve other AIs · look: Home /);
  assert.match(setupSummary({...r,byAi:null},['claude'],'ko-KR').split('\n')[2],/^연결된 AI 가 다른 AI 를 승인할 수 있는지 확인하지 못함 · 볼 곳: /);
});
