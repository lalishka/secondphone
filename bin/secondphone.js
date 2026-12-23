#!/usr/bin/env node
import {createInterface} from 'node:readline/promises';
import {parseArgs,agentPrompt,recipePrompt,VERSION,afterSetup,PKG} from '../lib/core.js';
import {helpText} from '../lib/commands.js';
import {connectDevice,doctor,pause,resume,setup,plan,useAdb,adbRun,phoneUrl,savedUrls,health,phoneRemoval,setupAgents} from '../lib/device.js';
import {ensureAdb,BOOTSTRAP_PLAN} from '../lib/adb.js';
import {pairOverWifi,renderQr,WIFI_PLAN} from '../lib/wifi.js';
import {loadRecipes} from '../lib/recipes.js';
import {AGENTS,chooseName,connectAgent,connectPlan,registered,renameEntries,shown,useName} from '../lib/agents.js';
import {phoneOnlySteps,relayStep,APK_URL} from '../lib/guide.js';
import {bigQr,showQrPage} from '../lib/qr.js';
import * as relayAws from '../lib/relay-aws.js';
import {agentSteps,manualSteps} from '../lib/uninstall.js';
import {approveOverUsb,disarmUsbApproval,setApprovalByAi} from '../lib/usb-approval.js';
import {addToHub,removeFromHub,hubInfo,renamePhone} from '../lib/hub.js';
import {setUpdates,updatePhone} from '../lib/update.js';
import {restoreNote} from '../lib/restore.js';
import {byAiLine,setupSummary,connectSummary,phoneOnlySummary,DOCTOR} from '../lib/summary.js';

let json=process.argv.includes('--json');
let verbose=process.argv.includes('--verbose');
let progressShown=false;
/** Progress: every line with --verbose; otherwise one line that overwrites itself on a terminal, and nothing when piped. */
const progress=s=>{
  if(verbose)return console.error(s);
  if(!process.stderr.isTTY)return;
  process.stderr.write('\r\x1b[2K'+s);
  progressShown=true;
};
/** Clears the progress line before the result. */
const endProgress=()=>{if(progressShown){process.stderr.write('\r\x1b[2K');progressShown=false;}};
const print=(result,text)=>{endProgress();console.log(json?JSON.stringify(result,null,2):text);};
/** @param {{label:string,steps:string[]}[]} agents */
const agentText=agents=>agents.map(a=>'\n'+a.label+'\n'+a.steps.map((s,i)=>'  '+(i+1)+'. '+s).join('\n')).join('\n');

/** adb when present, never downloaded; a device only if one is plainly there. @param {string} [serial] */
async function optionalDevice(serial){
  const adb=await ensureAdb({dryRun:true,download:false});
  if(!adb.path)return undefined;
  useAdb(adb.path);
  try{return connectDevice(serial);}catch(error){if(serial)throw error;return undefined;}
}

/** The MCP URL to connect: --url, the phone over adb, or the one address saved by setup. @param {Record<string,any>} o */
async function resolveUrl(o){
  if(o.url)return o.url;
  const d=await optionalDevice(o.serial);
  const fromPhone=d?phoneUrl(d):undefined;
  if(fromPhone)return fromPhone;
  const saved=savedUrls();
  if(saved.length===1)return saved[0];
  if(saved.length>1)throw new Error('Several phones are saved on this computer. Pass --url with the MCP URL from the phone\'s Home tab.');
  return undefined;
}

/** A free-text answer, or undefined when no person is at the terminal. @param {string} question */
async function ask(question){
  if(!process.stdin.isTTY||json)return undefined;
  const rl=createInterface({input:process.stdin,output:process.stderr});
  try{return await rl.question(question);}finally{rl.close();}
}

/** @param {string} question */
async function confirm(question){
  if(!process.stdin.isTTY)return false;
  const rl=createInterface({input:process.stdin,output:process.stderr});
  try{return /^y(es)?$/i.test((await rl.question(question+' [y/N] ')).trim());}finally{rl.close();}
}

async function main(){
  const {command,sub,options}=parseArgs(process.argv.slice(2));
  json=Boolean(options.json);
  // --name sp2 is the entry secondphone-sp2; a full entry name is kept as it is.
  if(options.name)useName(/^secondphone(-|$)/.test(options.name)?options.name:'secondphone-'+options.name);
  if(command==='help')return console.log(helpText(options.topic));
  if(command==='version')return console.log(VERSION);
  if(command==='recipes'){
    const recipes=loadRecipes();
    const result={dryRun:Boolean(options.dryRun),recipes,prompt:recipePrompt(recipes)};
    return print(result,result.prompt);
  }
  if(command==='setup'&&options.phoneOnly){
    const result=phoneOnlySteps(options);
    if(!options.dryRun)result.qrPage=showQrPage(APK_URL,'Scan to install SecondPhone',result.steps,{open:!options.noOpen});
    const qr=json?'':bigQr(APK_URL);
    if(!options.verbose)return print(result,'Scan with the phone camera to download SecondPhone\n\n'+qr+'\n\n'+phoneOnlySummary('npx -y github:sweetheart-dev/secondphone setup --usb',result.qrPage));
    return print(result,'Set up SecondPhone on the phone alone. No computer is needed after this.\n'+result.warning+'\n\nScan this with the phone camera. It downloads '+APK_URL+'\n\n'+qr+'\n\n'+
      (result.qrPage?'The same QR code, larger: '+result.qrPage+(options.noOpen?'':' (opened in your browser)')+'\n\n':'')+
      result.steps.map((s,i)=>(i+1)+'. '+s).join('\n')+'\n\nConnect your AI'+agentText(result.agents));
  }
  if(command==='relay'){
    if(sub==='status'){
      const r=await relayAws.status(options);
      return print(r,r.deployed?'Relay '+r.domain+' ('+r.region+', '+r.ip+'): instance '+r.instance+', relay.'+r.domain+' '+(r.relayReachable?'answers':'does not answer yet'):r.detail);
    }
    const r=sub==='deploy'?await relayAws.deploy(options,progress):relayAws.remove(options);
    const head=r.dryRun?'DRY RUN: nothing was created or deleted. Add --yes to do it with your AWS account.\n':'';
    return print(r,head+r.actions.map(a=>'- '+a).join('\n')+
      (r.dns?'\n\nDNS records to create\n'+r.dns.map(x=>'  '+x.type+'  '+x.name+'  '+x.value).join('\n'):'')+
      (r.after?'\n\nThen\n'+r.after.map(a=>'  '+a).join('\n'):'')+(r.notes?'\n\nNotes\n'+r.notes.map(a=>'  '+a).join('\n'):'')+(r.cost?'\n\nCost: '+r.cost:''));
  }
  if(command==='connect'){
    const url=await resolveUrl(options);
    const cli=options.agents.filter(n=>AGENTS[n].kind==='cli');
    if(!url&&cli.length)throw new Error('No MCP URL found. Pass --url with the MCP URL from the phone\'s Home tab, or plug the phone in over adb.');
    const target=url??'<MCP URL from the Home tab>';
    if(options.dryRun){
      const r={dryRun:true,url:url?shown(url):undefined,actions:options.agents.flatMap(n=>connectPlan(n,target))};
      return print(r,'DRY RUN (nothing registered)\n'+r.actions.map(a=>'- '+a).join('\n'));
    }
    const picked=url?await chooseName(options.agents,url,{explicit:Boolean(options.name),ask}):undefined;
    const agents=[];
    for(const name of options.agents){
      if(AGENTS[name].kind==='app'&&!url)agents.push({agent:name,label:AGENTS[name].label,result:'Steps to add the connector',steps:AGENTS[name].signIn(target)});
      else agents.push(await connectAgent(name,url));
    }
    const head=picked?.renamed?picked.renamed+'\n\n':'';
    if(!options.verbose&&url)return print({url:shown(url),name:picked?.name,renamed:picked?.renamed,agents},connectSummary(agents,picked?.name??'secondphone',url));
    return print({url:url?shown(url):undefined,name:picked?.name,renamed:picked?.renamed,agents},head+agents.map(a=>a.label+': '+a.result+(a.oauth?' · '+a.oauth:'')+'\n'+a.steps.map((s,i)=>'  '+(i+1)+'. '+s).join('\n')+(a.doc?'\n  Guide: '+a.doc:'')).join('\n\n'));
  }
  if(command==='status'){
    /** @type {Record<string,any>} */
    const r={};
    let d;
    try{d=await optionalDevice(options.serial);}catch(error){r.phone={error:error.message};}
    if(d){
      const pkg=d.shell(['dumpsys','package',PKG],{optional:true})??'';
      r.phone={serial:d.serial,installed:/\bversionName=/.test(pkg),version:pkg.match(/\bversionName=([^\s]+)/)?.[1]};
    }
    const url=options.url??(d?phoneUrl(d):undefined)??(savedUrls().length===1?savedUrls()[0]:undefined);
    if(url){r.mcpUrl=shown(url);r.online=await health(url);}
    r.agents=registered();
    const relay=relayAws.readState();
    r.relay=relay?{self:true,domain:relay.domain,region:relay.region}:{self:false};
    return print(r,[
      'Phone   '+(r.phone?.error??(r.phone?(r.phone.installed?'SecondPhone '+r.phone.version+' on '+r.phone.serial:'SecondPhone is not installed on '+r.phone.serial):'not connected over adb')),
      'Address '+(r.mcpUrl?r.mcpUrl+' · '+(r.online?'online':'not answering'):'unknown (pass --url, or run setup)'),
      ...r.agents.map(a=>'AI      '+a.label.padEnd(22)+(a.installed?(a.url?'registered: '+a.url:'not registered'):'not installed')),
      'AI      Muse, Pickle, ChatGPT, Duet: see Paired AI on the phone\'s Home tab',
      'Relay   '+(relay?'your own: relay.'+relay.domain:'public sp.log8.kr (or what the phone\'s Settings, Network say)'),
    ].join('\n'));
  }
  if(command==='uninstall'){
    const any=options.removeAgents||options.removePhone||options.removeRelay;
    const t={agents:Boolean(options.removeAgents||!any),phone:Boolean(options.removePhone||!any),relay:Boolean(options.removeRelay)};
    const steps=[];
    if(t.agents)steps.push(...agentSteps());
    let d;
    if(t.phone){
      d=await optionalDevice(options.serial);
      if(d)steps.push(...phoneRemoval(d).map(s=>({target:'phone',...s})));
    }
    const relayPlan=t.relay?relayAws.remove({...options,yes:false}):undefined;
    if(relayPlan?.recorded)steps.push(...relayPlan.actions.map(a=>({target:'relay',say:a.split('\n')[0]})));
    const manual=manualSteps({...t,phoneReachable:Boolean(d)});
    const listing=steps.length?steps.map(s=>'- ['+s.target+'] '+s.say).join('\n'):'- Nothing to remove automatically on this computer'+(t.phone?' or over adb':'');
    const result={dryRun:true,removed:[],planned:steps.map(s=>({target:s.target,say:s.say})),manual};
    const manualText='\n\nYou do these yourself\n'+manual.map(m=>'  - '+m).join('\n');
    if(options.dryRun||!steps.length)return print(result,(options.dryRun?'DRY RUN: nothing was removed.\n':'')+(steps.length?'Would remove\n':'')+listing+manualText);
    if(!options.yes){
      if(!json)console.error('Will remove\n'+listing);
      if(!(await confirm('Remove these?')))throw new Error('Nothing was removed. Run again and answer y, or add --yes.');
    }
    for(const s of steps){
      if(s.target==='relay')continue;
      s.run();
      result.removed.push(s.say);
    }
    if(t.relay&&relayPlan?.recorded)result.removed.push(...relayAws.remove({...options,yes:true}).actions);
    result.dryRun=false;
    return print(result,'Removed\n'+result.removed.map(s=>'- '+s).join('\n')+manualText);
  }
  if(command==='pause'){
    if(options.dryRun)return print({dryRun:true,actions:['Pause SecondPhone over adb (an older app: open it so you can tap Pause)']},'DRY RUN: Pause SecondPhone over adb');
    const d=await optionalDevice(options.serial);
    if(!d)throw new Error('No phone over adb. On the phone, open SecondPhone and tap Pause on the Home tab.');
    if(pause(d))return print({serial:d.serial,paused:true},'SecondPhone is paused on '+d.serial+'. Every AI lost access until you run secondphone resume or tap Resume on the phone.');
    d.shell(['am','start','--user',d.user,'-n',PKG+'/.MainActivity'],{label:'Open SecondPhone'});
    return print({serial:d.serial,opened:true,paused:false},'SecondPhone is open on '+d.serial+'. Tap Pause on the Home tab. Every AI loses access until you tap Resume or run secondphone resume.');
  }

  const adb=await ensureAdb({dryRun:Boolean(options.dryRun),download:command==='setup',progress});
  if(adb.path)useAdb(adb.path);
  if(command==='resume'&&options.dryRun){
    const action='Ask SecondPhone to resume over adb';
    return console.log(json?JSON.stringify({dryRun:true,actions:[action]}):'DRY RUN: '+action);
  }
  if(command==='approve'){
    if(!adb.path)throw new Error('adb was not found. Approval over USB needs the cable and adb; otherwise tap the number the consent page shows on the phone.');
    if(options.byAi){
      const r=setApprovalByAi(connectDevice(options.serial),options.byAi);
      if(!r.ok)process.exitCode=1;
      return print(r,r.message);
    }
    if(options.off){
      const r=disarmUsbApproval(connectDevice(options.serial));
      if(!r.ok)process.exitCode=1;
      return print(r,r.message);
    }
    const d=connectDevice(options.serial);
    // setup's watcher finds the arm made already; run by hand, approve arms for this computer's browser.
    const r=await approveOverUsb(d,{arm:process.env.SECONDPHONE_USB_ARMED!=='1',url:options.url??phoneUrl(d),timeoutMs:(options.timeout??1800)*1000});
    if(!r.approved)process.exitCode=1;
    return print(r,r.message);
  }
  if(command==='hub'){
    if(!adb.path)throw new Error('adb was not found. The hub is set up over the USB cable.');
    if(sub==='info'){
      const r=hubInfo(connectDevice(options.serial));
      return print(r,'This phone: '+r.name+'\nReaches: '+(r.remotes.map(x=>x.name).join(', ')||'none')+'\nAccepts calls from hubs: '+(r.pins.map(x=>x.name+' ('+x.scope+')').join(', ')||'none'));
    }
    const phone=options.serial?connectDevice(options.serial):undefined;
    const hub=options.hubSerial?connectDevice(options.hubSerial):undefined;
    if(sub==='add'){
      const r=addToHub(phone,hub,{name:options.phoneName,hubName:options.hubName,readOnly:options.readOnly});
      return print(r,r.message);
    }
    if(!phone&&!hub)throw new Error('hub remove needs --serial (the phone), --hub-serial (the hub), or both.');
    const r=removeFromHub(phone,hub,{name:options.phoneName,hubName:options.hubName});
    return print(r,r.removed.length?r.removed.join('\n'):'Nothing to remove.');
  }
  if(command==='rename'){
    if(!adb.path)throw new Error('adb was not found. rename works over the USB cable.');
    const serials=[options.serial,options.hubSerial].filter(Boolean);
    // With no serial, every phone that is plugged in and ready.
    const ready=adbRun(['devices']).split(/\r?\n/).map(l=>l.match(/^(\S+)\tdevice$/)?.[1]).filter(Boolean);
    const devices=(serials.length?serials:ready).map(s=>connectDevice(s));
    const r=renamePhone(devices,options.from,options.to);
    const entries=renameEntries(options.from,options.to,r.hosts);
    const lines=[r.from+' is now '+r.to+' on '+r.renamed.join(', ')+'. Use device "'+r.to+'".'];
    if(entries.moved.length)lines.push('Moved secondphone-'+r.from+' to secondphone-'+r.to+' in '+entries.moved.join(', ')+': sign in to it once more.');
    if(entries.skipped.length)lines.push(entries.skipped.join(', ')+' already '+(entries.skipped.length>1?'have':'has')+' secondphone-'+r.to+'; secondphone-'+r.from+' was left as it is.');
    return print({...r,entries},lines.join('\n'));
  }
  if(command==='update'){
    if(!adb.path)throw new Error('adb was not found. update works over the USB cable; on the phone, Settings → Updates.');
    const d=connectDevice(options.serial);
    if(options.mode||options.hubUpdates){
      const r=setUpdates(d,{mode:options.mode,hub:options.hubUpdates});
      return print(r,'Updates on '+d.serial+': '+r.mode+(r.hub?' · the hub may start an update':'')+' · SecondPhone '+r.version);
    }
    const r=await updatePhone(d,{check:Boolean(options.check)});
    const approval=r.halted?'halted by the owner':r.approved?'approved':'not approved yet';
    const access=restoreNote(r.restore), more=[access,...(r.background??[])].filter(Boolean).map(l=>'\n'+l).join('');
    const notes=r.notes.length?'\n'+r.notes.map(n=>'  - '+n).join('\n'):'';
    if(r.updated)return print(r,'Updated '+d.serial+' from '+r.phone+' to '+r.version+'.'+notes+more);
    if(!r.newer)return print(r,'SecondPhone '+r.phone+' on '+d.serial+' is the latest.'+more);
    return print(r,'SecondPhone '+r.latest+' is out ('+approval+'); '+d.serial+' has '+r.phone+'.'+notes+(r.approved?'\nInstall it now: secondphone update':''));
  }
  if(command==='doctor'||command==='resume'){
    if(!adb.path)throw new Error('adb was not found on PATH or in ~/.secondphone. Run secondphone setup to download the official Android Platform-Tools from dl.google.com (checked against the SHA-1 digest Google publishes), or install adb yourself.');
    const device=connectDevice(options.serial);
    if(command==='resume'){
      const result=resume(device);
      return console.log(json?JSON.stringify(result):'SecondPhone is active on '+result.serial+'.');
    }
    const result=await doctor(device,options,adb);
    if(json)console.log(JSON.stringify(result,null,2));
    else{
      for(const row of result.checks)console.log((row.ok?'✓':'✗')+' '+row.name+' | '+row.detail);
      if(result.mcpUrl)console.log('MCP URL: '+result.mcpUrl);
    }
    if(!result.ok)process.exitCode=1;
    return;
  }
  // setup over USB (default) or Wi-Fi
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
      serial=await pairOverWifi({adb:adbRun,progress:s=>{endProgress();console.error(s);},showQr:payload=>process.stderr.write('\n'+renderQr(payload)+'\n'),signal:cancel.signal,expectSerial:options.serial});
    }
    if(options.relay==='self'&&!options.dryRun)progress(relayStep(relayAws.readState()?.domain));
    result=await setup(connectDevice(serial),options,progress,{ask});
    if(options.wifi)result.actions.unshift('Paired and connected over Wi-Fi');
    if(adb.source==='downloaded')result.actions.unshift('Android Platform-Tools '+adb.version+' downloaded into ~/.secondphone (official SHA-1 checked)');
  }
  if(options.relay==='self')result.relay=relayStep(relayAws.readState()?.domain);
  result.adb=adb.detail;
  if(result.mcpUrl&&!result.dryRun){
    result.next=afterSetup(Boolean(options.wifi),Boolean(result.usbApproval?.armed));
    if(!options.agents)result.agentPrompt=agentPrompt(result.mcpUrl);
  }
  result.recipePrompt=recipePrompt(loadRecipes());
  endProgress();
  if(json)return console.log(JSON.stringify(result,null,2));
  if(result.hub&&!options.verbose)return console.log(['SecondPhone '+result.version+' on '+result.serial+' is ready, behind the hub '+result.hub.hub+'.',
    'Next: ask your AI to call phone_list, then pass device "'+result.hub.name+'" to reach this phone.',...(result.byAi||result.byAi===null?[byAiLine(result.byAi)]:[]),...[restoreNote(result.restore)].filter(Boolean),'Stuck? '+DOCTOR+' · every step: --verbose'].join('\n'));
  if(!result.dryRun&&result.mcpUrl&&!options.verbose)return console.log(setupSummary(result,setupAgents(options)));
  if(result.dryRun)console.log('DRY RUN (no device changes)');
  for(const action of result.actions)console.log('- '+action);
  if(result.relay)console.log('\n'+result.relay);
  if(result.mcpUrl)console.log('MCP URL: '+result.mcpUrl);
  if(result.agents?.length)console.log('\nConnect your AI'+agentText(result.agents));
  if(result.next)console.log('\n'+result.next);
  if(result.agentPrompt)console.log('\nPaste into Muse or Pickle\n'+result.agentPrompt);
  if(!setupAgents(options).length&&!result.dryRun)console.log('\nConnect an AI later: secondphone connect --agent <name>');
  console.log('\nSaved scripts\n'+result.recipePrompt);
}

try{await main();}
catch(error){
  const message=error instanceof Error?error.message:'Unknown error';
  if(json)console.log(JSON.stringify({ok:false,error:message}));
  else{endProgress();console.error('Error: '+message);}
  process.exitCode=1;
}
