import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {spawnSync} from 'node:child_process';
import {parseArgs} from '../lib/core.js';
import {COMMANDS} from '../lib/commands.js';

const cli = args => spawnSync(process.execPath,['bin/secondphone.js',...args],{encoding:'utf8',env:{PATH:'/nonexistent',HOME:'/nonexistent'}});

test('every command prints its own help, however it is asked, and the top level lists them all', () => {
  const top=cli(['-h']);
  assert.equal(top.status,0,top.stderr);
  assert.equal(cli([]).stdout,top.stdout);
  for (const name of Object.keys(COMMANDS)) {
    assert.match(top.stdout,new RegExp('\\n  '+name+'\\s'));
    const r=cli([name,'-h']);
    assert.equal(r.status,0,name+r.stderr);
    assert.match(r.stdout,new RegExp('secondphone '+name));
  }
  assert.equal(cli(['help','setup']).stdout,cli(['setup','--agent','claude','--help']).stdout);
  assert.equal(cli(['relay','deploy','-h']).stdout,cli(['relay','-h']).stdout);
});

test('agent names, relay modes and setup paths are checked before anything runs', () => {
  assert.deepEqual(parseArgs(['setup','--agent','claude,Codex','--agent','claude']).options,{agents:['claude','codex']});
  assert.throws(()=>parseArgs(['setup','--agent','siri']),/Unknown agent: siri/);
  assert.throws(()=>parseArgs(['setup','--usb','--wifi']),/Choose one/);
  assert.throws(()=>parseArgs(['setup','--phone-only','--serial','abc']),/does not use adb/);
  assert.throws(()=>parseArgs(['setup','--relay','mine']),/public or self/);
  assert.throws(()=>parseArgs(['setup','--no-claude','--agent','claude']),/contradict/);
  assert.deepEqual(parseArgs(['setup','--relay','self','--phone-only']).options,{relay:'self',phoneOnly:true});
  assert.throws(()=>parseArgs(['connect']),/needs --agent/);
  assert.throws(()=>parseArgs(['connect','--agent','claude','--url','https://x.sp.log8.kr/k/short/mcp']),/MCP URL/);
  const link='https://abcd.sp.log8.kr/k/'+'A'.repeat(24)+'/mcp';
  assert.equal(parseArgs(['connect','--agent','claude','--url',link]).options.url,link);
});

test('uninstall, relay and pause keep their own flags', () => {
  assert.deepEqual(parseArgs(['uninstall','--relay','--yes']).options,{removeRelay:true,yes:true});
  assert.throws(()=>parseArgs(['uninstall','--agent','claude']),/only supported by setup, connect/);
  assert.deepEqual(parseArgs(['relay','deploy','--aws','--domain','SP.Example.com','--region','us-east-1']),
    {command:'relay',sub:'deploy',options:{aws:true,domain:'sp.example.com',region:'us-east-1'}});
  assert.throws(()=>parseArgs(['relay','deploy','--domain','sp.example.com']),/needs --aws/);
  assert.throws(()=>parseArgs(['relay','launch','--aws']),/relay deploy/);
  assert.throws(()=>parseArgs(['relay','deploy','--aws','--domain','-x.com']),/Invalid domain/);
  assert.throws(()=>parseArgs(['relay','deploy','--aws','--profile','a b']),/profile/);
  assert.throws(()=>parseArgs(['pause','--url','https://x.sp.log8.kr/mcp']),/only supported by/);
  assert.throws(()=>parseArgs(['resume','--url','https://x.sp.log8.kr/mcp']),/resume uses adb/);
  assert.throws(()=>parseArgs(['fly']),/Unknown command: fly/);
});

test('each AI has an English and a Korean guide, and every capture spot is on the capture list', () => {
  const list=readFileSync('docs/agents/captures.md','utf8');
  for (const name of ['muse','pickle','claude','codex','agy','chatgpt','duet']) {
    for (const file of ['docs/agents/'+name+'.md','docs/agents/'+name+'.ko.md']) {
      const text=readFileSync(file,'utf8');
      for (const [,capture] of text.matchAll(/<!-- capture: ([a-z-]+) -->/g)) assert.match(list,new RegExp('\\| '+capture+' \\|'),file+': '+capture);
      assert.doesNotMatch(text,/\u00ab|\u00bb/);
    }
  }
});

test('the four skills exist, are named after their folders, and are shipped in the package', () => {
  const pkg=JSON.parse(readFileSync('package.json','utf8'));
  assert.ok(pkg.files.includes('skills/'));
  for (const name of ['secondphone-setup','secondphone-connect','secondphone-uninstall','secondphone-relay']) {
    const text=readFileSync('skills/'+name+'/SKILL.md','utf8');
    assert.match(text,new RegExp('^---\\nname: '+name+'\\ndescription: Use when '));
    assert.ok(readFileSync('SKILL.md','utf8').includes('skills/'+name+'/SKILL.md'));
  }
});
