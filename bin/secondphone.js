#!/usr/bin/env node
import {parseArgs,agentPrompt,recipePrompt} from '../lib/core.js';
import {connectDevice,doctor,setup} from '../lib/device.js';

function help(){
  console.log(`secondphone 0.1.0
  secondphone doctor [--serial SERIAL] [--url https://device.tailnet.ts.net/mcp]
  secondphone setup [--serial SERIAL] [--url URL] [--fix] [--fast] [--no-claude] [--dry-run]
  secondphone recipes install
  공통 옵션: --json, --dry-run, --serial
  --fix: 접근성 연결을 막는 알려진 UiAutomation 프로세스 종료
  --fast: 안드로이드 애니메이션 3종을 0으로 설정
  --no-claude: Claude Code MCP 등록 생략
  --url: 기존 LIVE 기기의 logcat 주소가 만료된 경우 직접 지정`);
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
        if(result.dryRun)console.log('DRY RUN (기기 변경 없음)');
        for(const action of result.actions)console.log('- '+action);
        if(result.mcpUrl)console.log('MCP URL: '+result.mcpUrl);
        if(result.agentPrompt)console.log('\nMuse·피클에 붙여넣기\n'+result.agentPrompt);
        console.log('\n레시피 설치\n'+result.recipePrompt);
      }
    }
  }
}catch(error){
  const message=error instanceof Error?error.message:'알 수 없는 오류';
  if(json)console.log(JSON.stringify({ok:false,error:message}));
  else console.error('오류: '+message);
  process.exitCode=1;
}
