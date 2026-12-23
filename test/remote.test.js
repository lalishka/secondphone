// uninstall, pause, relay and phone-only setup against fake claude, codex, agy, adb and aws commands.
import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync, readdirSync} from 'node:fs';
import {join} from 'node:path';
import {deployPlan, userData, dnsRecords} from '../lib/relay-aws.js';
import {AGY, CLAUDE, CODEX, URL1, sandbox} from './fakes.js';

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
    const r=s.run(['setup','--phone-only','--agent','muse,claude','--relay','self','--verbose','--no-open']);
    assert.equal(r.status,0,r.stderr);
    assert.match(r.stdout,/sweetheart-dev\.github\.io\/secondphone\/get\//);
    assert.match(r.stdout,/[▄█▀]/);
    assert.match(r.stdout,/releases\/latest\/download\/secondphone\.apk/);
    // Play Protect blocks a browser install of an app that asks for accessibility: say so first, and what to do.
    assert.match(r.stdout.split('Scan this')[0],/Play Protect.*--usb/s);
    assert.deepEqual(s.calls().filter(c=>!/^(open|xdg-open|cmd) /.test(c)),[]);
    const page=readFileSync(join(s.home,'.secondphone','install-qr.html'),'utf8');
    assert.match(page,/<svg[^>]*>.*<path d="M/s);
    assert.match(page,/releases\/latest\/download\/secondphone\.apk/);
    const j=JSON.parse(s.run(['setup','--phone-only','--json','--no-open']).stdout);
    assert.equal(j.agents[0].agent,'muse');
    assert.equal(j.apkUrl,'https://github.com/sweetheart-dev/secondphone/releases/latest/download/secondphone.apk');
  } finally {s.done();}
});
