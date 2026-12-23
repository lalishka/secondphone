// connect and status against fake claude, codex and agy commands. Apart from remote.test.js so the two run at once.
import test from 'node:test';
import assert from 'node:assert/strict';
import {oauthCheck} from '../lib/agents.js';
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

test('connect --dry-run and chat-app agents run no agent command', () => {
  const s=sandbox();
  try {
    s.fake('claude',CLAUDE);
    const dry=s.run(['connect','--agent','claude','--url',URL1,'--dry-run','--json']);
    assert.equal(dry.status,0,dry.stderr);
    assert.match(JSON.parse(dry.stdout).actions.join('\n'),/claude mcp add --transport http secondphone/);
    for (const agent of ['muse','pickle','chatgpt','duet']) {
      const r=s.run(['connect','--agent',agent,'--json']);
      assert.equal(r.status,0,r.stdout+r.stderr);
      const steps=JSON.parse(r.stdout).agents[0].steps.join('\n');
      assert.match(steps,/Connect a new AI/);
      assert.match(steps,/<MCP URL from the Home tab>|Streamable HTTP/);
    }
    assert.deepEqual(s.calls(),[]);
    const missing=s.run(['connect','--agent','claude','--json']);
    assert.match(JSON.parse(missing.stdout).error,/No MCP URL found/);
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

test('oauthCheck follows the 401 to the protected-resource and authorization-server metadata', async () => {
  const saved=globalThis.fetch;
  const seen=[];
  globalThis.fetch=async (url,init)=>{
    seen.push(String(url));
    if(String(url)===URL1)return new Response('{}',{status:401,headers:{'www-authenticate':'Bearer resource_metadata="https://phoneaaaaaaaaaaaaaaaaaaaaaaaa.sp.log8.kr/.well-known/oauth-protected-resource"'}});
    if(String(url).endsWith('/oauth-protected-resource'))return Response.json({authorization_servers:['https://phoneaaaaaaaaaaaaaaaaaaaaaaaa.sp.log8.kr']});
    if(String(url).endsWith('/oauth-authorization-server'))return Response.json({authorization_endpoint:'a',token_endpoint:'t'});
    throw new Error('unexpected '+url);
  };
  try {
    assert.equal(await oauthCheck(URL1),'OAuth metadata OK');
    assert.equal(seen.length,3);
    globalThis.fetch=async()=>new Response('{}',{status:200});
    assert.match(await oauthCheck(URL1),/did not ask for sign-in/);
  } finally {globalThis.fetch=saved;}
});

test('--name gives a second phone its own entry, and a name that breaks the rule is refused', () => {
  const s=sandbox();
  try {
    s.fake('codex',CODEX);
    const add=name=>JSON.parse(s.run(['connect','--agent','codex','--name',name,'--url',URL1,'--json']).stdout);
    assert.match(add('sp2').agents[0].steps[0],/codex mcp login secondphone-sp2/);
    assert.match(add('My_Phone').error,/try --name my-phone/);
    assert.match(add('a b').error,/--name takes/);
    assert.deepEqual(s.calls().filter(c=>/ add /.test(c)),['codex mcp add secondphone-sp2 --url '+URL1]);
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

test('with a person at the terminal, the name for a second phone is asked, the free one offered', async () => {
  const s=sandbox();
  const saved={PATH:process.env.PATH,HOME:process.env.HOME};
  try {
    s.fake('claude',CLAUDE);
    assert.equal(s.run(['connect','--agent','claude','--url',URL1]).status,0);
    Object.assign(process.env,{PATH:s.bin,HOME:s.home});
    const {chooseName,useName}=await import('../lib/agents.js');
    const asked=[];
    const picked=await chooseName(['claude'],URL2,{ask:async q=>{asked.push(q);return 'phone-b';}});
    assert.equal(picked.name,'phone-b');
    assert.match(asked[0],/Claude Code already has secondphone for another phone/);
    assert.match(asked[0],/\[secondphone-2\]/);
    useName('secondphone');
    const kept=await chooseName(['claude'],URL2,{ask:async()=>''});
    assert.equal(kept.name,'secondphone-2');
    useName('secondphone');
    await assert.rejects(chooseName(['claude'],URL2,{ask:async()=>'secondphone'}),/taken/);
    await assert.rejects(chooseName(['claude'],URL2,{ask:async()=>'a b'}),/letters, digits/);
    useName('secondphone');
    const muse=await chooseName(['muse'],URL2,{});
    assert.equal(muse.name,'secondphone');
  } finally {Object.assign(process.env,saved); s.done();}
});
