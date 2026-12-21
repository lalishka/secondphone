// connect, status, uninstall, pause and relay against fake claude, codex, agy, adb and aws commands.
import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync, mkdirSync, writeFileSync, readFileSync, existsSync, rmSync, readdirSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {spawnSync} from 'node:child_process';
import {oauthCheck} from '../lib/agents.js';
import {deployPlan, userData, dnsRecords} from '../lib/relay-aws.js';

const URL1='https://phoneaaaaaaaaaaaaaaaaaaaaaaaa.sp.log8.kr/mcp';

/** An empty home and a PATH that holds only the fakes a test writes. */
function sandbox() {
  const dir=mkdtempSync(join(tmpdir(),'secondphone-remote-'));
  const home=join(dir,'home'), bin=join(dir,'bin'), log=join(dir,'calls');
  mkdirSync(home); mkdirSync(bin);
  /** @param {string} name @param {string} body JavaScript run with a = argv */
  const fake=(name,body)=>writeFileSync(join(bin,name),`#!${process.execPath}
const fs=require('node:fs'),path=require('node:path');const a=process.argv.slice(2);
fs.appendFileSync(${JSON.stringify(log)},${JSON.stringify(name)}+' '+a.join(' ').replace(/\\n/g,'⏎')+'\\n');
const state=path.join(${JSON.stringify(dir)},${JSON.stringify(name)}+'.state');
${body}`,{mode:0o755});
  const run=(args,input)=>spawnSync(process.execPath,['bin/secondphone.js',...args],{encoding:'utf8',input,
    env:{PATH:bin,HOME:home,XDG_CONFIG_HOME:join(home,'.config'),SECONDPHONE_NO_BROWSER:'1',SECONDPHONE_NO_NETWORK:'1'}});
  const calls=()=>existsSync(log)?readFileSync(log,'utf8').trim().split('\n'):[];
  return {dir,home,bin,fake,run,calls,done:()=>rmSync(dir,{recursive:true,force:true})};
}

// Each entry name keeps its own state file, as the real commands keep one entry per name.
const CLAUDE=`if(a[0]==='--version')process.exit(0);
const st=state+'.'+(a[1]==='add'?a[4]:a[2]);
if(a[1]==='add'){fs.writeFileSync(st,a[5]);process.exit(0);}
if(a[1]==='remove'){fs.rmSync(st,{force:true});process.exit(0);}
if(a[1]==='get'){if(!fs.existsSync(st))process.exit(1);console.log(a[2]+':\\n  Scope: User config (available in all your projects)\\n  URL: '+fs.readFileSync(st,'utf8'));}`;
const CODEX=`if(a[0]==='--version')process.exit(0);
const st=state+'.'+a[2];
if(a[1]==='add'){fs.writeFileSync(st,a[4]);process.exit(0);}
if(a[1]==='remove'){fs.rmSync(st,{force:true});process.exit(0);}
if(a[1]==='get'){if(!fs.existsSync(st))process.exit(1);console.log(JSON.stringify({name:a[2],transport:{type:'streamable_http',url:fs.readFileSync(st,'utf8')}}));}`;
// agy keeps its entries in ~/.gemini/config/mcp_config.json, which secondphone reads directly.
const AGY=`if(a[0]==='--version')process.exit(0);
const f=path.join(process.env.HOME,'.gemini','config','mcp_config.json');
const cfg=fs.existsSync(f)?JSON.parse(fs.readFileSync(f,'utf8')):{mcpServers:{}};
if(a[1]==='add'){cfg.mcpServers[a[4]]={serverUrl:a[5]};}
if(a[1]==='remove'){delete cfg.mcpServers[a[2]];}
fs.mkdirSync(path.dirname(f),{recursive:true});fs.writeFileSync(f,JSON.stringify(cfg));`;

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

test('uninstall shows the plan, refuses without a yes, and removes registrations with --yes', () => {
  const s=sandbox();
  try {
    s.fake('claude',CLAUDE); s.fake('codex',CODEX); s.fake('agy',AGY);
    s.run(['connect','--agent','claude,codex,agy','--url',URL1]);
    const before=s.calls().length;
    const dry=JSON.parse(s.run(['uninstall','--agents','--dry-run','--json']).stdout);
    assert.equal(dry.planned.length,3);
    assert.ok(dry.manual.some(m=>/Revoke/.test(m)));
    const refused=s.run(['uninstall','--agents','--json'],'y\n');
    assert.equal(refused.status,1,'stdin is not a terminal, so no answer counts as yes');
    assert.ok(s.calls().slice(before).every(c=>!/ remove /.test(c)));
    const done=JSON.parse(s.run(['uninstall','--agents','--yes','--json']).stdout);
    assert.equal(done.removed.length,3);
    assert.deepEqual(s.calls().filter(c=>/ remove /.test(c)),['claude mcp remove secondphone -s user','codex mcp remove secondphone','agy mcp remove secondphone']);
  } finally {s.done();}
});

/** adb with one phone that has SecondPhone and another accessibility service. */
const ADB=`const j=a.join(' ');
if(j==='version'){console.log('Android Debug Bridge version 1.0.41');process.exit(0);}
if(j==='devices -l'){console.log('List of devices attached\\nphone2\\tdevice');process.exit(0);}
if(j.includes('get-current-user'))console.log('0');
else if(j.includes('dumpsys') && j.includes('package'))console.log('versionName=0.2.1\\n  User 0: installed=true');
else if(j.includes('enabled_accessibility_services') && j.includes('get'))console.log('com.other/.Svc:dev.sweetheart.secondphone/.PhoneAccessibilityService');
else if(j.includes('pm') && j.includes('uninstall'))console.log('Success');
else if(j.includes('pidof') || j.includes('getprop'))console.log('');
else if(/ (put|disallow_listener|whitelist|am start)/.test(j)||j.includes("'am' 'start'"))console.log('ok');`;

test('uninstall --phone dry run reads the phone only; with --yes it keeps other accessibility services', () => {
  const s=sandbox();
  try {
    s.fake('adb',ADB);
    const dry=JSON.parse(s.run(['uninstall','--phone','--dry-run','--json']).stdout);
    assert.deepEqual(dry.planned.map(p=>p.target),['phone','phone','phone','phone','phone']);
    assert.ok(s.calls().every(c=>!/put|uninstall|disallow|whitelist/.test(c)),s.calls().join('\n'));
    const done=s.run(['uninstall','--phone','--yes','--json']);
    assert.equal(done.status,0,done.stdout+done.stderr);
    const writes=s.calls().filter(c=>/put|uninstall|disallow|whitelist/.test(c));
    assert.equal(writes.length,4,writes.join('\n'));
    assert.match(writes[0],/put.*secure.*enabled_accessibility_services.*com\.other\/\.Svc'?$/);
    assert.match(writes[3],/pm.*uninstall.*dev\.sweetheart\.secondphone/);
  } finally {s.done();}
});

test('pause opens the app over adb and never pretends it paused', () => {
  const s=sandbox();
  try {
    s.fake('adb',ADB);
    assert.equal(s.run(['pause','--dry-run']).status,0);
    assert.ok(!s.calls().some(c=>/start/.test(c)));
    const r=JSON.parse(s.run(['pause','--json']).stdout);
    assert.equal(r.opened,true); assert.equal(r.paused,false);
  } finally {s.done();}
});

test('pause over adb pauses a 0.4.0 phone and says so', () => {
  const s=sandbox();
  try {
    s.fake('adb',ADB.replace("if(j.includes('get-current-user'))","if(j.includes('--method')&&j.includes('pause')){console.log('Result: Bundle[{ok=true}]');process.exit(0);}\nif(j.includes('get-current-user'))"));
    const r=JSON.parse(s.run(['pause','--json']).stdout);
    assert.equal(r.paused,true);
    assert.ok(!s.calls().some(c=>/'am' 'start'|am start/.test(c)),s.calls().join('\n'));
  } finally {s.done();}
});

test('relay deploy and remove only plan without --yes, and never call aws then', () => {
  const s=sandbox();
  try {
    s.fake('aws','process.exit(3);');
    for (const args of [['relay','deploy','--aws','--domain','sp.example.com'],['relay','remove','--aws'],['relay','deploy','--aws','--domain','sp.example.com','--yes','--dry-run']]) {
      const r=s.run([...args,'--json']);
      assert.equal(r.status,0,r.stdout+r.stderr);
      assert.equal(JSON.parse(r.stdout).dryRun,true);
    }
    assert.deepEqual(s.calls(),[]);
    assert.deepEqual(readdirSync(s.home),[]);
  } finally {s.done();}
});

test('relay deploy --yes runs the planned aws calls with the profile, records the relay, and remove undoes it', () => {
  const s=sandbox();
  try {
    s.fake('aws',`const j=a.join(' ');
if(j.startsWith('sts '))console.log(JSON.stringify({Account:'123456789012'}));
else if(j.startsWith('lightsail get-instance-state'))console.log(JSON.stringify({state:{name:'running'}}));
else if(j.startsWith('lightsail get-static-ip'))console.log(JSON.stringify({staticIp:{ipAddress:'203.0.113.7'}}));
else console.log('{}');`);
    const r=s.run(['relay','deploy','--aws','--domain','sp.example.com','--profile','mine','--yes','--json']);
    assert.equal(r.status,0,r.stdout+r.stderr);
    const out=JSON.parse(r.stdout);
    assert.deepEqual(out.dns.map(d=>d.name),['sp.example.com','relay.sp.example.com','*.sp.example.com']);
    assert.doesNotMatch(r.stdout,/123456789012/);
    const verbs=s.calls().map(c=>c.split(' ').slice(1,3).join(' '));
    assert.deepEqual(verbs,['sts get-caller-identity','lightsail create-instances','lightsail allocate-static-ip','lightsail get-instance-state','lightsail attach-static-ip','lightsail put-instance-public-ports','lightsail get-static-ip']);
    assert.ok(s.calls().every(c=>c.includes('--profile mine')));
    const again=s.run(['relay','deploy','--aws','--domain','sp.example.com','--yes','--json']);
    assert.match(JSON.parse(again.stdout).error,/already recorded/);
    const removed=JSON.parse(s.run(['relay','remove','--aws','--yes','--json']).stdout);
    assert.equal(removed.dryRun,false);
    assert.deepEqual(s.calls().slice(-2).map(c=>c.split(' ')[2]),['delete-instance','release-static-ip']);
    assert.match(JSON.parse(s.run(['relay','status','--json']).stdout).detail,/No relay deployed/);
  } finally {s.done();}
});

test('the relay boot script pins the domain and the plan matches what deploy runs', () => {
  const script=userData('sp.example.com');
  assert.match(script,/-domain sp\.example\.com/);
  assert.match(script,/CAP_NET_BIND_SERVICE/);
  assert.doesNotMatch(script,/\$\{domain\}/);
  // A new relay restarts without dropping calls, like relay/deploy/deploy.sh sets up.
  assert.match(script,/secondphone-relay\.socket/);
  assert.match(script,/ListenStream=443/);
  assert.match(script,/Requires=secondphone-relay\.socket/);
  assert.ok(script.indexOf('enable --now secondphone-relay.socket')<script.indexOf('enable --now secondphone-relay\n'));
  // L8: the Go download is checked against its published SHA-256, and the relay is built from this release's tag.
  assert.match(script,/sha256sum -c/);
  assert.match(script,/1153d3d50e0ac764b447adfe05c2bcf08e889d42a02e0fe0259bd47f6733ad7f/);
  assert.match(script,/--branch v\d+\.\d+\.\d+/);
  assert.doesNotMatch(script,/@main/);
  assert.doesNotMatch(script,/\/tmp\/go\.tgz/);
  for(const bad of ['a b.com','x.com;reboot','$(id).com','-x.com','x.com\nrm -rf /'])assert.throws(()=>userData(bad),/domain/,bad);
  assert.equal(deployPlan({}).length,6);
  assert.deepEqual(dnsRecords('a.b','1.2.3.4').map(r=>r.name),['a.b','relay.a.b','*.a.b']);
});

test('setup --phone-only prints the install page, a QR code and the phone steps without adb', () => {
  const s=sandbox();
  try {
    s.fake('adb','process.exit(9);');
    // By default: the QR code, one line on what comes next, and where to go when stuck.
    const short=s.run(['setup','--phone-only','--agent','muse,claude','--relay','self','--no-open']);
    assert.equal(short.status,0,short.stderr);
    assert.match(short.stdout,/[▄█▀]/);
    assert.deepEqual(short.stdout.trim().split('\n').filter(l=>!/[█]/.test(l)&&l.trim()).length,4,short.stdout);
    assert.match(short.stdout,/Play Protect.*setup --usb/);
    assert.match(short.stdout,/doctor.*--verbose/);
    const r=s.run(['setup','--phone-only','--agent','muse,claude','--relay','self','--verbose','--no-open']);
    assert.equal(r.status,0,r.stderr);
    assert.match(r.stdout,/sweetheart-dev\.github\.io\/secondphone\/get\//);
    assert.match(r.stdout,/[▄█▀]/);
    assert.match(r.stdout,/Allow restricted settings/);
    assert.match(r.stdout,/Relay address \(host:port\)/);
    assert.match(r.stdout,/secondphone connect --agent claude --url/);
    assert.match(r.stdout,/releases\/latest\/download\/secondphone\.apk/);
    assert.match(r.stdout,/Approve on the phone instead/);
    // Play Protect blocks a browser install of an app that asks for accessibility: say so first, and what to do.
    assert.match(r.stdout.split('Scan this')[0],/Play Protect.*--usb/s);
    assert.match(r.stdout,/App blocked to protect your device.*only OK.*setup --usb/s);
    assert.match(r.stdout,/\/reload-plugins/);
    assert.deepEqual(s.calls().filter(c=>!/^(open|xdg-open|cmd) /.test(c)),[]);
    const page=readFileSync(join(s.home,'.secondphone','install-qr.html'),'utf8');
    assert.match(page,/<svg[^>]*>.*<path d="M/s);
    assert.match(page,/releases\/latest\/download\/secondphone\.apk/);
    const j=JSON.parse(s.run(['setup','--phone-only','--json','--no-open']).stdout);
    assert.equal(j.agents[0].agent,'muse');
    assert.equal(j.apkUrl,'https://github.com/sweetheart-dev/secondphone/releases/latest/download/secondphone.apk');
  } finally {s.done();}
});

test('--name gives a second phone its own entry in every CLI agent', () => {
  const s=sandbox();
  try {
    s.fake('claude',CLAUDE); s.fake('codex',CODEX); s.fake('agy',AGY);
    const r=s.run(['connect','--agent','claude,codex,agy','--name','sp2','--url',URL1,'--json']);
    assert.equal(r.status,0,r.stdout+r.stderr);
    assert.deepEqual(s.calls().filter(c=>/ add /.test(c)),[
      'claude mcp add --transport http secondphone-sp2 '+URL1+' -s user','codex mcp add secondphone-sp2 --url '+URL1,'agy mcp add --type http secondphone-sp2 '+URL1]);
    assert.match(JSON.parse(r.stdout).agents[1].steps[0],/codex mcp login secondphone-sp2/);
    assert.match(JSON.parse(s.run(['connect','--agent','claude','--name','My_Phone','--url',URL1,'--json']).stdout).error,/try --name my-phone/);
    assert.throws(()=>{throw new Error(JSON.parse(s.run(['connect','--agent','claude','--name','a b','--url',URL1,'--json']).stdout).error);},/--name takes/);
  } finally {s.done();}
});

const URL2=URL1.replace('phonea','phoneb');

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
    // The text output names the entry it used.
    const text=s.run(['connect','--agent','codex','--url',URL2]).stdout;
    assert.match(text,/secondphone-2/);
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
