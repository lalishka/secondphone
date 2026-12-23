// Fake agent and phone commands on a PATH of their own (connect.test.js, remote.test.js).
import {mkdtempSync, mkdirSync, writeFileSync, readFileSync, existsSync, rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {spawnSync} from 'node:child_process';

export const URL1='https://phoneaaaaaaaaaaaaaaaaaaaaaaaa.sp.log8.kr/mcp';

/** An empty home and a PATH that holds only the fakes a test writes. */
export function sandbox() {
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
export const CLAUDE=`if(a[0]==='--version')process.exit(0);
const st=state+'.'+(a[1]==='add'?a[4]:a[2]);
if(a[1]==='add'){fs.writeFileSync(st,a[5]);process.exit(0);}
if(a[1]==='remove'){fs.rmSync(st,{force:true});process.exit(0);}
if(a[1]==='get'){if(!fs.existsSync(st))process.exit(1);console.log(a[2]+':\\n  Scope: User config (available in all your projects)\\n  URL: '+fs.readFileSync(st,'utf8'));}`;
export const CODEX=`if(a[0]==='--version')process.exit(0);
const st=state+'.'+a[2];
if(a[1]==='add'){fs.writeFileSync(st,a[4]);process.exit(0);}
if(a[1]==='remove'){fs.rmSync(st,{force:true});process.exit(0);}
if(a[1]==='get'){if(!fs.existsSync(st))process.exit(1);console.log(JSON.stringify({name:a[2],transport:{type:'streamable_http',url:fs.readFileSync(st,'utf8')}}));}`;
// agy keeps its entries in ~/.gemini/config/mcp_config.json, which secondphone reads directly.
export const AGY=`if(a[0]==='--version')process.exit(0);
const f=path.join(process.env.HOME,'.gemini','config','mcp_config.json');
const cfg=fs.existsSync(f)?JSON.parse(fs.readFileSync(f,'utf8')):{mcpServers:{}};
if(a[1]==='add'){cfg.mcpServers[a[4]]={serverUrl:a[5]};}
if(a[1]==='remove'){delete cfg.mcpServers[a[2]];}
fs.mkdirSync(path.dirname(f),{recursive:true});fs.writeFileSync(f,JSON.stringify(cfg));`;
