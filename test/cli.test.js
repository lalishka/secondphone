import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync, writeFileSync, readFileSync, existsSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {spawnSync} from 'node:child_process';

test('setup --dry-run reports planned actions without adb writes or config changes', () => {
  const dir=mkdtempSync(join(tmpdir(),'secondphone-test-'));
  try {
    const marker=join(dir,'mutations');
    const adb=join(dir,'adb');
    writeFileSync(adb,`#!/usr/bin/env node
const fs=require('node:fs');
const a=process.argv.slice(2).join(' ');
if(a==='devices -l') console.log('List of devices attached\\nabc\\tdevice');
else if(a.includes('getprop') && a.includes('ro.build.version.sdk')) console.log('37');
else if(a.includes('getprop') && a.includes('ro.build.version.release')) console.log('17');
else if(a.includes('getprop') && a.includes('ro.product.cpu.abi')) console.log('arm64-v8a');
else if(a.includes('get-current-user')) console.log('0');
else if(a.includes('dumpsys') && a.includes('package')) console.log('Unable to find package');
else if(a.includes('settings') && a.includes('get')) console.log('null');
else if(a.includes('dumpsys') || a.includes('ps') || a.includes('appops') || a.includes('logcat')) console.log('');
else { fs.appendFileSync(process.env.MUTATION_LOG,a+'\\n'); process.exit(1); }
`,{mode:0o755});
    const r=spawnSync(process.execPath,['bin/secondphone.js','setup','--serial','abc','--dry-run','--json','--no-claude'],{encoding:'utf8',env:{...process.env,PATH:dir+':'+process.env.PATH,MUTATION_LOG:marker,XDG_CONFIG_HOME:dir}});
    assert.equal(r.status,0,r.stderr);
    const result=JSON.parse(r.stdout);
    assert.equal(result.dryRun,true);
    assert.ok(result.actions.some(x=>x.includes('SHA256')));
    assert.equal(existsSync(marker),false,existsSync(marker)?readFileSync(marker,'utf8'):'');
    assert.equal(existsSync(join(dir,'secondphone')),false);
  } finally {rmSync(dir,{recursive:true,force:true});}
});
