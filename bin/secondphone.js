#!/usr/bin/env node
import {parseArgs,agentPrompt,recipePrompt,VERSION, afterSetup, RISKS_URL} from '../lib/core.js';
import {connectDevice,doctor,resume,setup,plan,useAdb,adbRun} from '../lib/device.js';
import {ensureAdb,BOOTSTRAP_PLAN} from '../lib/adb.js';
import {pairOverWifi,renderQr,WIFI_PLAN} from '../lib/wifi.js';
import {loadRecipes} from '../lib/recipes.js';

function help(){
  console.log(`secondphone ${VERSION}
  secondphone doctor [--serial SERIAL] [--url https://device.sp.log8.kr/mcp]
  secondphone resume [--serial SERIAL]   (resume control over adb)
  secondphone setup [--wifi] [--serial SERIAL] [--url URL] [--apk FILE] [--fix] [--fast] [--no-claude] [--dry-run]
  secondphone recipes install   (lists the shipped recipes and how to save one; installs nothing)
  Common options: --json, --dry-run, --serial
  --wifi: pair over Wi-Fi by scanning a QR code with Android 11+ wireless debugging (no USB cable)
  --fix: stop known UiAutomation processes preventing accessibility binding
  --fast: set all three Android animation scales to 0
  --no-claude: skip Claude Code MCP registration; nothing is written to Claude Code
  --apk: install an explicitly selected local APK\n  --url: supply a known MCP address when the logcat entry has expired
  adb: used from PATH when present. Otherwise setup downloads the official Android Platform-Tools from
  dl.google.com into ~/.secondphone, after checking the size and SHA-1 digest that Google publishes.
  Use any Android phone you own or are authorized to use; a dedicated phone is recommended.
  setup never pairs an AI: each assistant needs the code you get by tapping Connect a new AI on the phone.
  Know the risks, and how to pause, revoke or uninstall: ${RISKS_URL}`);
}

let json=process.argv.includes('--json');
try{
  const {command,options}=parseArgs(process.argv.slice(2));
  json=Boolean(options.json);
  if(command==='help')help();
  else if(command==='version')console.log(VERSION);
  else if(command==='recipes'){
    const recipes=loadRecipes();
    const result={dryRun:Boolean(options.dryRun),recipes,prompt:recipePrompt(recipes)};
    console.log(json?JSON.stringify(result,null,2):result.prompt);
  }else{
    const progress=s=>console.error(s);
    const adb=await ensureAdb({dryRun:Boolean(options.dryRun),download:command==='setup',progress});
    if(adb.path)useAdb(adb.path);
    if(command==='resume' && options.dryRun){
      const action='Ask SecondPhone to resume over adb';
      console.log(json?JSON.stringify({dryRun:true,actions:[action]}):'DRY RUN: '+action);
    }else if(command==='doctor'||command==='resume'){
      if(!adb.path)throw new Error('adb was not found on PATH or in ~/.secondphone. Run secondphone setup to download the official Android Platform-Tools from dl.google.com (checked against the SHA-1 digest Google publishes), or install adb yourself.');
      const device=connectDevice(options.serial);
      if(command==='resume'){
        const result=resume(device);
        console.log(json?JSON.stringify(result):'SecondPhone is active on '+result.serial+'.');
      }else{
        const result=await doctor(device,options,adb);
        if(json)console.log(JSON.stringify(result,null,2));
        else{
          for(const row of result.checks)console.log((row.ok?'✓':'✗')+' '+row.name+' | '+row.detail);
          if(result.mcpUrl)console.log('MCP URL: '+result.mcpUrl);
        }
        if(!result.ok)process.exitCode=1;
      }
    }else{
      let result;
      if(options.dryRun&&(options.wifi||!adb.path)){
        // Nothing may touch the network, the cache or a phone here, so the plan is listed without reading a device.
        result={dryRun:true,actions:[...(adb.path?[]:[BOOTSTRAP_PLAN]),...(options.wifi?WIFI_PLAN:[]),...plan(options)]};
      }else{
        let serial=options.serial;
        if(options.wifi){
          const cancel=new AbortController();
          process.once('SIGINT',()=>cancel.abort());
          // The QR code goes to stderr so that --json output on stdout stays parseable.
          serial=await pairOverWifi({adb:adbRun,progress,showQr:payload=>process.stderr.write('\n'+renderQr(payload)+'\n'),signal:cancel.signal,expectSerial:options.serial});
        }
        result=await setup(connectDevice(serial),options,progress);
        if(options.wifi)result.actions.unshift('Paired and connected over Wi-Fi');
        if(adb.source==='downloaded')result.actions.unshift('Android Platform-Tools '+adb.version+' downloaded into ~/.secondphone (official SHA-1 checked)');
      }
      result.adb=adb.detail;
      if(result.mcpUrl&&!result.dryRun){result.agentPrompt=agentPrompt(result.mcpUrl);result.next=afterSetup(Boolean(options.wifi));}
      result.recipePrompt=recipePrompt(loadRecipes());
      if(json)console.log(JSON.stringify(result,null,2));
      else{
        if(result.dryRun)console.log('DRY RUN (no device changes)');
        for(const action of result.actions)console.log('- '+action);
        if(result.mcpUrl)console.log('MCP URL: '+result.mcpUrl);
        if(result.next)console.log('\n'+result.next);
        if(result.agentPrompt)console.log('\nPaste into Muse or Pickle\n'+result.agentPrompt);
        console.log('\nSaved scripts\n'+result.recipePrompt);
      }
    }
  }
}catch(error){
  const message=error instanceof Error?error.message:'Unknown error';
  if(json)console.log(JSON.stringify({ok:false,error:message}));
  else console.error('Error: '+message);
  process.exitCode=1;
}
