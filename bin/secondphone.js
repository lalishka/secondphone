#!/usr/bin/env node
import {parseArgs,agentPrompt,recipePrompt} from '../lib/core.js';
import {connectDevice,doctor,setup} from '../lib/device.js';

function help(){
  console.log(`secondphone 0.1.0
  secondphone doctor [--serial SERIAL] [--url https://device.sp.log8.kr/mcp]
  secondphone setup [--serial SERIAL] [--url URL] [--apk FILE] [--fix] [--fast] [--no-claude] [--dry-run]
  secondphone recipes install
  Common options: --json, --dry-run, --serial
  --fix: stop known UiAutomation processes preventing accessibility binding
  --fast: set all three Android animation scales to 0
  --no-claude: skip Claude Code MCP registration
  --apk: install an explicitly selected local APK\n  --url: supply a known MCP address when the logcat entry has expired`);
}

let json=process.argv.includes('--json');
try{
  const {command,options}=parseArgs(process.argv.slice(2));
  json=Boolean(options.json);
  if(command==='help')help();
  else if(command==='version')console.log('0.1.0');
  else if(command==='recipes'){
    const result={dryRun:Boolean(options.dryRun),prompt:recipePrompt()};
    console.log(json?JSON.stringify(result,null,2):result.prompt);
  }else{
    const device=connectDevice(options.serial);
    if(command==='doctor'){
      const result=await doctor(device,options);
      if(json)console.log(JSON.stringify(result,null,2));
      else{
        for(const row of result.checks)console.log((row.ok?'✓':'✗')+' '+row.name+' | '+row.detail);
        if(result.mcpUrl)console.log('MCP URL: '+result.mcpUrl);
      }
      if(!result.ok)process.exitCode=1;
    }else{
      const result=await setup(device,options,s=>console.error(s));
      if(result.mcpUrl&&!result.dryRun)result.agentPrompt=agentPrompt(result.mcpUrl);
      result.recipePrompt=recipePrompt();
      if(json)console.log(JSON.stringify(result,null,2));
      else{
        if(result.dryRun)console.log('DRY RUN (no device changes)');
        for(const action of result.actions)console.log('- '+action);
        if(result.mcpUrl)console.log('MCP URL: '+result.mcpUrl);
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
