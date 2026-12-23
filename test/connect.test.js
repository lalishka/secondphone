// connect and status against fake claude, codex and agy commands. Apart from remote.test.js so the two run at once.
import test from 'node:test';
import assert from 'node:assert/strict';
import {AGY, CLAUDE, CODEX, URL1, sandbox} from './fakes.js';

const URL2=URL1.replace('phonea','phoneb');

test('connect registers Claude Code, Codex and agy with their own commands, and is idempotent', () => {
  const s=sandbox();
  try {
    s.fake('claude',CLAUDE); s.fake('codex',CODEX); s.fake('agy',AGY);
    const first=s.run(['connect','--agent','claude,codex,agy','--url',URL1,'--json']);
    assert.equal(first.status,0,first.stdout+first.stderr);
    const out=JSON.parse(first.stdout);
    assert.deepEqual(out.agents.map(a=>a.result),['Registered in user scope','Registered','Registered']);
    const writes=s.calls().filter(c=>/ (add|remove) /.test(c));
    assert.deepEqual(writes,[
      'claude mcp add --transport http secondphone '+URL1+' -s user',
      'codex mcp add secondphone --url '+URL1,
      'agy mcp add --type http secondphone '+URL1]);
    const again=JSON.parse(s.run(['connect','--agent','claude,codex,agy','--url',URL1,'--json']).stdout);
    assert.deepEqual(again.agents.map(a=>a.result),['Already registered','Already registered','Already registered']);
    // A server added during a session does not show in that session at first: Claude Code loads it with /reload-plugins, Codex and agy need a new session.
    assert.match(out.agents[0].steps[0],/\/reload-plugins.*\/mcp.*secondphone.*Authenticate/);
    assert.match(out.agents[1].steps.join(' '),/new Codex session/);
    assert.match(out.agents[2].steps[0],/new agy session/);
    const status=JSON.parse(s.run(['status','--json']).stdout);
    assert.deepEqual(status.agents.map(a=>a.url),[URL1,URL1,URL1]);
  } finally {s.done();}
});

test('an owner-link URL is registered as given but never printed with its key', () => {
  const s=sandbox();
  try {
    s.fake('claude',CLAUDE);
    const link='https://phoneaaaaaaaaaaaaaaaaaaaaaaaa.sp.log8.kr/k/'+'S'.repeat(32)+'/mcp';
    const r=s.run(['connect','--agent','claude','--url',link]);
    assert.equal(r.status,0,r.stderr);
    assert.ok(s.calls().includes('claude mcp add --transport http secondphone '+link+' -s user'));
    assert.doesNotMatch(r.stdout+r.stderr+s.run(['status']).stdout,/SSSS/);
  } finally {s.done();}
});

test('a second phone never overwrites secondphone: with no one to ask it gets secondphone-2 in every CLI agent', () => {
  const s=sandbox();
  try {
    s.fake('claude',CLAUDE); s.fake('codex',CODEX); s.fake('agy',AGY);
    assert.equal(s.run(['connect','--agent','claude,codex,agy','--url',URL1]).status,0);
    const r=s.run(['connect','--agent','claude,codex,agy','--url',URL2,'--json']);
    assert.equal(r.status,0,r.stdout+r.stderr);
    const out=JSON.parse(r.stdout);
    assert.equal(out.name,'secondphone-2');
    assert.match(out.renamed,/secondphone.*another phone.*secondphone-2/);
    assert.deepEqual(s.calls().filter(c=>/ (add|remove) /.test(c)).slice(3),[
      'claude mcp add --transport http secondphone-2 '+URL2+' -s user','codex mcp add secondphone-2 --url '+URL2,'agy mcp add --type http secondphone-2 '+URL2]);
    assert.match(out.agents[0].steps[0],/choose secondphone-2/);
    assert.match(out.agents[1].steps[0],/codex mcp login secondphone-2/);
    // The first phone keeps its entry.
    assert.match(s.run(['connect','--agent','claude','--url',URL1,'--json']).stdout,/Already registered/);
    // The same second phone again finds its own entry instead of making secondphone-3.
    const again=JSON.parse(s.run(['connect','--agent','claude,codex,agy','--url',URL2,'--json']).stdout);
    assert.equal(again.name,'secondphone-2');
    assert.deepEqual(again.agents.map(a=>a.result),['Already registered','Already registered','Already registered']);
  } finally {s.done();}
});

test('an explicit --name that is taken by another phone is refused, not overwritten', () => {
  const s=sandbox();
  try {
    s.fake('claude',CLAUDE); s.fake('codex',CODEX); s.fake('agy',AGY);
    s.run(['connect','--agent','codex','--url',URL1]);
    const r=s.run(['connect','--agent','codex','--name','secondphone','--url',URL2,'--json']);
    assert.equal(r.status,1);
    assert.match(JSON.parse(r.stdout).error,/already has another secondphone address.*--name/);
    assert.equal(s.calls().filter(c=>/ add /.test(c)).length,1);
  } finally {s.done();}
});
