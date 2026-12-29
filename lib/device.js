import {spawn, spawnSync} from 'node:child_process';
import {verifyApkSigner} from './apk.js';
import {mkdtempSync, mkdirSync, openSync, readFileSync, readdirSync, writeFileSync, rmSync, renameSync} from 'node:fs';
import {tmpdir, homedir} from 'node:os';
import {basename,dirname,join,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {setTimeout as delay} from 'node:timers/promises';
import {
  PKG,ACCESS,LISTENER,selectDevice,hasComponent,mergeComponent,isAccessibilityBound,
  certLimit,certRetryAt,parseSecondPhoneLogs,parseNotificationStatus,findAutomationOwners,validateMcpUrl,
  verifyChecksum,versionCompare,planPermissions,SERIAL,VERSION
} from './core.js';
import {AGENTS,chooseName,connectAgent,connectPlan} from './agents.js';
import {approvalByAi,armUsbApproval} from './usb-approval.js';
import {byAiLine} from './summary.js';
import {allowRestore,restoreLine,RESTORE_REFUSED} from './restore.js';
import {allowBackground,readBackground,hasCredential,isGalaxy,GALAXY,LOCK_ON,LOCK_OFF} from './background.js';
import {APPROVAL_FILE, checkApproved, readApproval, rememberApproval} from './approval.js';
import {setUpdates} from './update.js';
import {addToHub,findHub,hubInfo,nextName} from './hub.js';

/** Android's word for a phone that does not take the installer of record named with -i. */
const INSTALLER_REFUSED='INSTALL_FAILED_INVALID_INSTALLER', REFUSED_INSTALLER=/\bINSTALL_FAILED_INVALID_INSTALLER\b/;

/** @param {string} program @param {string[]} args @param {{optional?:boolean,timeout?:number,label?:string,input?:string}} [options] */
function run(program,args,options={}) {
  const result=spawnSync(program,args,{encoding:'utf8',input:options.input,timeout:options.timeout??30000,maxBuffer:32*1024*1024});
  if(result.error||result.status!==0) {
    if (options.optional) return undefined;
    // Never relay raw stderr or the command arguments: login URLs may contain credentials.
    if(result.error?.code==='ENOENT') throw new Error(program+' command was not found.');
    const error=new Error((options.label??program)+' failed'+(result.error?.code==='ETIMEDOUT'?' (timed out)':'')+'.');
    // The one reason a caller acts on, as a fixed word.
    if(REFUSED_INSTALLER.test(result.stdout+'\n'+result.stderr))error.code=INSTALLER_REFUSED;
    throw error;
  }
  return result.stdout.trim();
}

/** @param {string} arg */
function quote(arg){return "'"+arg.replaceAll("'","'\\''")+"'";}

let adbPath='adb';
/** Use a specific adb binary for every later call. @param {string} path */
export function useAdb(path){adbPath=path;}
/** Run adb without a device selector. @param {string[]} args @param {{optional?:boolean,timeout?:number,label?:string,input?:string}} [options] */
export const adbRun=(args,options)=>run(adbPath,args,options);

/** @param {string} [requested] */
export function connectDevice(requested) {
  const serial=selectDevice(adbRun(['devices','-l']),requested);
  /** @param {string[]} args @param {{optional?:boolean,timeout?:number,label?:string}} [options] */
  const adb=(args,options)=>adbRun(['-s',serial,...args],options);
  /** @param {string[]} args @param {{optional?:boolean,timeout?:number,label?:string}} [options] */
  const shell=(args,options)=>adb(['shell',args.map(quote).join(' ')],options);
  const user=shell(['am','get-current-user']);
  if(!/^\d+$/.test(user)) throw new Error('Could not identify the current Android user.');
  // Saved addresses are keyed by the phone, not by the transport: USB and Wi-Fi share one entry.
  const mdns=serial.match(/^adb-(.+)-[A-Za-z0-9]+\._adb-tls-connect\._tcp\.?$/)?.[1];
  const hardware=mdns??(/[:\[]/.test(serial)?shell(['getprop','ro.serialno'],{optional:true}):undefined);
  const id=hardware&&SERIAL.test(hardware)?hardware:serial;
  return {serial,id,adb,shell,user};
}

/** @typedef {ReturnType<typeof connectDevice>} Device */
/**
 * Pause over the cable (SecondPhone 0.4.0 and newer): every AI loses access until resume.
 * Returns false when the app on the phone is older and cannot be paused over adb.
 * @param {Device} d
 */
export function pause(d) {
  const reply=d.shell(['content','call','--user',d.user,'--uri','content://'+PKG+'.resume','--method','pause'],{optional:true})??'';
  return /^Result: Bundle\[\{ok=true\}\]$/.test(reply);
}

/** @param {Device} d */
export function resume(d) {
  const reply=d.shell(['content','call','--user',d.user,'--uri','content://'+PKG+'.resume','--method','resume']);
  // Android's content command can exit 0 even if the provider was missing or refused the request.
  if(!/^Result: Bundle\[\{ok=true\}\]$/.test(reply)) {
    throw new Error('Resume was not confirmed. Check that SecondPhone 0.2.1 or newer is installed on this phone.');
  }
  return {ok:true,serial:d.serial,paused:false};
}

/** @param {Device} d @param {string} name */
const secureGet=(d,name)=>d.shell(['settings','--user',d.user,'get','secure',name]);
/** @param {Device} d @param {string} name @param {string} value */
const securePut=(d,name,value)=>d.shell(['settings','--user',d.user,'put','secure',name,value],{label:'Secure setting '+name});

/** @param {{sdk:number,abi:string}} state */
const supported=state=>Number.isInteger(state.sdk)&&state.sdk>=26&&state.abi==='arm64-v8a';

/** @param {Device} d */
export function readState(d){
  const sdk=Number(d.shell(['getprop','ro.build.version.sdk']));
  const android=d.shell(['getprop','ro.build.version.release']);
  const abi=d.shell(['getprop','ro.product.cpu.abi']);
  const pkg=d.shell(['dumpsys','package',PKG],{optional:true})??'';
  const version=pkg.match(/\bversionName=([^\s]+)/)?.[1];
  const userStart=pkg.indexOf('User '+d.user+':');
  const userSection=userStart<0?'':pkg.slice(userStart).split(/\n\s*User \d+:/)[0];
  const installed=Boolean(version&&/\binstalled=true\b/.test(userSection));
  const enabled=secureGet(d,'enabled_accessibility_services');
  const listeners=secureGet(d,'enabled_notification_listeners');
  const ax=d.shell(['dumpsys','accessibility'],{optional:true})??'';
  const service=d.shell(['dumpsys','activity','services',PKG+'/.PhoneAccessibilityService'],{optional:true})??'';
  const notificationDump=d.shell(['dumpsys','notification'],{optional:true})??'';
  // Connected ones only, not the snoozed ones listed next, and for this user: each line ends its component with (user N).
  const liveSection=notificationDump.split(/Live notification listeners[^\n]*\n/)[1]?.split(/^\s*(?:\d+\.\s|Snoozed |Allowed |User |Notification assistant|Condition providers)/m)[0]??'';
  const listenerBound=liveSection.split('\n').some(line=>(line.includes(PKG+'/.NotificationBridgeService')||line.includes(LISTENER))
    &&(line.match(/\(user (-?\d+)\)/)?.[1]??d.user)===d.user);
  const restricted=sdk<33||/ACCESS_RESTRICTED_SETTINGS:\s*allow\b/.test(d.shell(['appops','get','--user',d.user,PKG,'ACCESS_RESTRICTED_SETTINGS'],{optional:true})??'');
  const battery=(d.shell(['dumpsys','deviceidle','whitelist'],{optional:true})??'').split('\n').some(l=>l.split(',')[1]===PKG);
  const owners=findAutomationOwners(d.shell(['ps','-A','-o','PID,ARGS'],{optional:true})??'');
  const status=parseNotificationStatus(d.shell(['dumpsys','notification','--noredact'],{optional:true})??'',d.user);
  return {sdk,android,abi,version:installed?version:undefined,installed,
    notifications:sdk<33||/android\.permission\.POST_NOTIFICATIONS:\s*granted=true/.test(userSection),
    // A version before 0.4.6 does not ask for CALL_PHONE: nothing to grant there.
    calls:!/android\.permission\.CALL_PHONE/.test(pkg)
      ||/android\.permission\.CALL_PHONE:\s*granted=true/.test(userSection),
    restricted,accessibilityEnabled:hasComponent(enabled,ACCESS),accessibilityMaster:secureGet(d,'accessibility_enabled')==='1',
    accessibilityBound:isAccessibilityBound(ax,service,d.user),listenerGranted:hasComponent(listeners,LISTENER),listenerBound,battery,owners,status};
}

/** @param {Device} d */
function events(d) {
  const pid=d.shell(['pidof',PKG],{optional:true})?.split(/\s+/)[0];
  if(!pid||!/^\d+$/.test(pid)) return {ready:false};
  const logs=d.adb(['logcat','-d','-t','12000','--pid='+pid,'-s','SecondPhone:I','*:S'],{optional:true,timeout:20000})??'';
  return parseSecondPhoneLogs(logs);
}

/** How far away the phone's next try for a certificate may be for setup to wait for it. */
const CERT_WAIT_MS=6*60000;

/** @param {string} serial */
function cachePath(serial) {
  if(!SERIAL.test(serial)) throw new Error('Invalid device serial.');
  const directory=join(process.env.XDG_CONFIG_HOME||join(homedir(),'.config'),'secondphone','devices');
  return {directory,file:join(directory,encodeURIComponent(serial)+'.json')};
}

/** @param {string} serial */
function readCache(serial){
  try{return validateMcpUrl(JSON.parse(readFileSync(cachePath(serial).file,'utf8')).url);}catch{return undefined;}
}

/** @param {string} serial @param {string} url */
function writeCache(serial,url) {
  const {directory,file}=cachePath(serial);
  mkdirSync(directory,{recursive:true,mode:0o700});
  writeFileSync(file,JSON.stringify({url:validateMcpUrl(url)},null,2)+'\n',{mode:0o600});
}

/** The MCP URL of a connected phone: from its log, else the address an earlier setup saved. @param {Device} d */
export const phoneUrl=d=>events(d).mcpUrl??readCache(d.id);

/** Addresses saved by earlier setups, without a phone. */
export function savedUrls(){
  const {directory}=cachePath('x');
  let names=[];
  try{names=readdirSync(directory).filter(n=>n.endsWith('.json'));}catch{}
  return [...new Set(names.map(n=>{try{return validateMcpUrl(JSON.parse(readFileSync(join(directory,n),'utf8')).url);}catch{return undefined;}}).filter(Boolean))];
}

/** @param {string} url */
export async function health(url){
  try{
    const response=await fetch(new URL('/health',validateMcpUrl(url)),{redirect:'error',signal:AbortSignal.timeout(6000)});
    if(!response.ok)return false;
    const data=await response.json();
    return data.ok===true&&data.service==='secondphone';
  }catch{return false;}
}

/** @param {Device} d @param {import('./core.js').Options} options @param {ReturnType<typeof readState>} state */
async function network(d,options,state){
  const ev=events(d);
  const url=options.url??ev.mcpUrl??readCache(d.id);
  const reachable=Boolean(url&&await health(url));
  const live=!state.status.paused&&reachable&&(state.status.live||ev.ready);
  return {url,reachable,live,paused:state.status.paused,mode:state.status.mode??ev.mode,certError:live?undefined:ev.certError};
}

/**
 * Reads the phone. The one thing it changes: it grants WRITE_SECURE_SETTINGS (allowRestore) where that is missing.
 * @param {Device} d @param {import('./core.js').Options} options @param {{detail:string}} [adb]
 */
export async function doctor(d,options,adb){
  const s=readState(d);
  const restore=s.installed?allowRestore(d):undefined;
  const bg=readBackground(d,s.sdk), credential=hasCredential(d);
  const n=await network(d,options,s);
  /** @type {{name:string,ok:boolean,detail:string}[]} */
  const checks=[
    ...(adb?[{name:'ADB binary',ok:true,detail:adb.detail}]:[]),
    {name:'ADB',ok:true,detail:d.serial},
    {name:'Android / ABI',ok:supported(s),detail:s.android+' / '+s.abi+' (SDK '+s.sdk+')'},
    {name:'SecondPhone',ok:s.installed,detail:s.version??'Not installed'},
    {name:'Notification permission',ok:s.notifications,detail:s.sdk<33?'Not required on Android 12 or earlier':s.notifications?'Granted':'Not granted'},
    {name:'Restricted settings',ok:s.restricted,detail:s.sdk<33?'Not required on Android 12 or earlier':s.restricted?'Granted':'Not granted'},
    {name:'Accessibility setting',ok:s.accessibilityEnabled&&s.accessibilityMaster,detail:s.accessibilityEnabled&&s.accessibilityMaster?'Enabled':'Disabled'},
    {name:'Accessibility service',ok:s.accessibilityBound,detail:s.accessibilityBound?'bound':'Not bound'},
    // Everything else works without it, so a phone that refuses is no failure.
    ...(restore===undefined?[]:[{name:'Turn accessibility back on',ok:true,detail:restore==='granted'?'Allowed now, over adb':restore?'Allowed':RESTORE_REFUSED}]),
    {name:'UiAutomation owners',ok:s.owners.length===0,detail:s.owners.length?s.owners.map(o=>o.name+' (PID '+o.pid+')').join(', '):'No known automation owner'},
    {name:'Notification access',ok:s.listenerGranted&&s.listenerBound,detail:s.listenerGranted&&s.listenerBound?'Granted and bound':s.listenerGranted?'Granted, waiting for binding':'Not granted'},
    {name:'Battery exemption',ok:s.battery,detail:s.battery?'Exempt':'Not exempt'},
    {name:'Background use',ok:!bg.limited,detail:bg.limited?'Restricted. On the phone: Settings → Apps → SecondPhone → Battery → Unrestricted; or run secondphone update':'Allowed'},
    // The owner's choice, so never a failure.
    ...(credential===undefined?[]:[{name:'Screen lock',ok:true,detail:credential?LOCK_ON:LOCK_OFF}]),
    ...(isGalaxy(d)?[{name:'Galaxy settings',ok:true,detail:'Not checked. '+GALAXY}]:[]),
    {name:'Relay / LIVE',ok:n.live,detail:n.paused?'Paused. Run secondphone resume to resume control.':n.live?n.mode??'LIVE':certLimit(n.certError)??(n.certError?'No HTTPS certificate yet, retrying: '+n.certError:n.url?'Listener readiness unconfirmed':'No MCP URL; use --url or setup')},
    {name:'HTTPS /health',ok:n.reachable,detail:n.reachable?'Healthy':n.url?'Unreachable':'No address'}
  ];
  return {serial:d.serial,ok:checks.every(c=>c.ok),checks,mcpUrl:n.url};
}

/** @param {string} url @param {string} type */
async function fetchOfficial(url,type){
  let res;
  try{res=await fetch(url,{headers:{'User-Agent':'secondphone/'+VERSION,'Accept':type},signal:AbortSignal.timeout(90000)});}
  catch{throw new Error('Could not reach GitHub.');}
  if(!res.ok)throw new Error('GitHub download failed (HTTP '+res.status+').');
  return res;
}

/** The release of this CLI's own version (v<VERSION>), or the latest release with --latest. @param {boolean} [latest] */
async function officialRelease(latest){
  const api='https://api.github.com/repos/sweetheart-dev/secondphone/releases/';
  const response=await fetchOfficial(api+(latest?'latest':'tags/v'+VERSION),'application/vnd.github+json');
  const data=await response.json();
  if(!/^v\d+\.\d+\.\d+$/.test(data.tag_name))throw new Error('Could not identify a stable release.');
  if(!latest&&data.tag_name!=='v'+VERSION)throw new Error('GitHub answered '+data.tag_name+' for v'+VERSION+'.');
  const names=['secondphone-'+data.tag_name+'.apk','SHA256SUMS.txt',APPROVAL_FILE];
  const assets=names.map(name=>{
    const expected='https://github.com/sweetheart-dev/secondphone/releases/download/'+data.tag_name+'/'+name;
    const asset=data.assets.find(item=>item.name===name&&item.browser_download_url===expected);
    if(!asset)throw new Error('Missing official release asset: '+name);
    return {name,url:expected};
  });
  return {version:data.tag_name.slice(1),apk:assets[0],sums:assets[1],approval:assets[2]};
}

/** @param {Device} d @param {Awaited<ReturnType<typeof officialRelease>>} release */
async function install(d,release){
  const [apkResponse,sumResponse,approvalResponse]=await Promise.all([fetchOfficial(release.apk.url,'application/octet-stream'),
    fetchOfficial(release.sums.url,'text/plain'),fetchOfficial(release.approval.url,'application/octet-stream')]);
  const [bytes,sums,approval]=await Promise.all([apkResponse.arrayBuffer(),sumResponse.text(),approvalResponse.text()]);
  const buffer=Buffer.from(bytes);
  verifyChecksum(buffer,sums,release.apk.name);
  // Key 2: the owner approved exactly these bytes (docs/updates.md).
  const approved=readApproval(approval);
  checkApproved(approved,release.version,buffer);
  rememberApproval(approved);
  installBytes(d,buffer,release.apk.name);
}

/** Install the same bytes that were verified. @param {Device} d @param {Buffer} bytes @param {string} filename */
export function installBytes(d,bytes,filename) {
  const sdk=Number(d.shell(['getprop','ro.build.version.sdk']));
  if(!Number.isInteger(sdk)||sdk<26)throw new Error('Installing SecondPhone requires Android 8.0 or newer.');
  verifyApkSigner(bytes,undefined,sdk); // Android 8 must have a verified v2 signature.
  const directory=mkdtempSync(join(tmpdir(),'secondphone-'));
  try {
    const file=join(directory,filename);
    writeFileSync(file,bytes,{mode:0o600});
    adbInstall(d,file,sdk);
  } finally {rmSync(directory,{recursive:true,force:true});}
}

/**
 * adb install, naming the app itself as installer of record: Android then lets the
 * app's own updater install later versions without asking (USER_ACTION_NOT_REQUIRED).
 * A phone that refuses that installer gets a plain install. Android 8 has no --pkg.
 * The signed approval binds the package and the precise APK bytes before either command.
 * @param {{user:string,adb:(args:string[],o?:object)=>string}} d @param {string} file @param {number} [sdk]
 */
export function adbInstall(d,file,sdk){
  const pkg=sdk===26||sdk===27?[]:['--pkg',PKG];
  const o={timeout:180000,label:'Install SecondPhone APK'};
  let result, refused=false;
  try{result=d.adb(['install','-r','--user',d.user,'-i',PKG,...pkg,file],o);refused=REFUSED_INSTALLER.test(result);}
  catch(error){
    if(error?.code!==INSTALLER_REFUSED)throw error;
    refused=true;
  }
  if(refused)result=d.adb(['install','-r','--user',d.user,...pkg,file],o);
  if(!/Success/.test(result))throw new Error('SecondPhone APK installation did not report success.');
}

/** Install an explicitly selected local APK without clearing the app's data. @param {Device} d @param {string} path */
function installLocal(d,path) {
  const file=resolve(path);
  let bytes;
  try { bytes=readFileSync(file); }
  catch { throw new Error('Could not read the local APK.'); }
  if(bytes.length<4||bytes.subarray(0,4).toString('hex')!=='504b0304') throw new Error('The local file is not an APK archive.');
  let sums;
  try { sums=readFileSync(join(dirname(file),'SHA256SUMS.txt'),'utf8'); }
  catch(error) { if(error.code!=='ENOENT')throw new Error('Could not read SHA256SUMS.txt.'); }
  if(sums!==undefined) verifyChecksum(bytes,sums,basename(file));
  verifyApkSigner(bytes);
  // Key 2 as for a download: the owner's approval of these bytes, next to the APK.
  let approval;
  try { approval=readFileSync(join(dirname(file),APPROVAL_FILE)); }
  catch { throw new Error('A local APK needs '+APPROVAL_FILE+' from the same release next to it (the owner\'s approval).'); }
  const p=readApproval(approval);
  checkApproved(p,p.version,bytes);
  rememberApproval(p);
  installBytes(d,bytes,basename(file));
  return sums!==undefined;
}

/** Android 8 lacks cmd notification. Change only this listener in the current user's list.
 * @param {Device} d @param {number} sdk @param {boolean} allow */
function notificationAccess(d,sdk,allow){
  if(sdk!==26&&sdk!==27){
    d.shell(['cmd','notification',allow?'allow_listener':'disallow_listener',LISTENER,d.user],
      {label:'Notification access',optional:!allow});
    return;
  }
  const key='enabled_notification_listeners', before=secureGet(d,key);
  const after=allow?mergeComponent(before,LISTENER):before.split(':').filter(c=>!hasComponent(c,LISTENER)).join(':');
  if(after!==before)securePut(d,key,after);
}

/** @param {Device} d @param {string} step @param {number} sdk */
function applyPermission(d,step,sdk){
  switch(step){
    case 'notifications': d.shell(['pm','grant','--user',d.user,PKG,'android.permission.POST_NOTIFICATIONS']); break;
    case 'calls': d.shell(['pm','grant','--user',d.user,PKG,'android.permission.CALL_PHONE']); break;
    case 'restricted': d.shell(['appops','set','--user',d.user,PKG,'ACCESS_RESTRICTED_SETTINGS','allow']); break;
    case 'accessibility': {
      const existing=secureGet(d,'enabled_accessibility_services');
      const merged=mergeComponent(existing,ACCESS);
      if(merged!==existing) securePut(d,'enabled_accessibility_services',merged);
      if(secureGet(d,'accessibility_enabled')!=='1')securePut(d,'accessibility_enabled','1');
      break;
    }
    case 'listener': notificationAccess(d,sdk,true); break;
    case 'battery': d.shell(['cmd','deviceidle','whitelist','+'+PKG]); break;
  }
}

/** @param {Device} d @param {string} name */
function disableAnimation(d,name){
  if(d.shell(['settings','get','global',name])==='0.0'||d.shell(['settings','get','global',name])==='0')return;
  d.shell(['settings','put','global',name,'0']);
  if(Number(d.shell(['settings','get','global',name]))!==0)throw new Error(name+' setting verification failed');
}

/** How long setup waits for Android to show what it was just told. A phone that has just installed the app takes a few seconds. */
const SETTLE_MS=10000;
/** How long one automation must hold the service off before setup names or stops it. A uiautomator dump ends sooner by itself. */
const HOLD_MS=3000;
const NOT_BOUND='Accessibility is enabled but not bound. Check the SecondPhone service in Android settings.';

/**
 * Reads the phone until ok, or until the time is up; the last reading either way. Android writes some settings and binds
 * services a moment after the command returns. @param {Device} d @param {(s:ReturnType<typeof readState>)=>boolean} ok @param {number} ms
 */
async function readUntil(d,ok,ms){
  const end=Date.now()+ms;
  for(;;){
    const s=readState(d);
    if(ok(s)||Date.now()>=end)return s;
    await delay(300);
  }
}

/**
 * Waits for Android to bind the accessibility service. A UiAutomation owner holds every accessibility service off for as long as
 * it runs; only one that keeps doing so, the same process all along, is named, and stopped with --fix. Of several, which one
 * holds it is not known: they are named, and none is stopped.
 * @param {Device} d @param {boolean} fix @param {{settle:number,hold:number}} wait
 */
async function ensureBound(d,fix,wait){
  const bound=s=>s.accessibilityBound, end=Date.now()+wait.settle;
  /** @param {{pid:number,name:string}[]} list @param {{pid:number,name:string}} o */
  const has=(list,o)=>list.some(p=>p.pid===o.pid&&p.name===o.name);
  let s, held=[];
  do{
    s=await readUntil(d,x=>bound(x)||x.owners.length>0,end-Date.now());
    if(bound(s)||!s.owners.length)break;
    held=s.owners;
    s=await readUntil(d,x=>{held=held.filter(o=>has(x.owners,o));return bound(x)||!held.length;},wait.hold);
  }while(!bound(s)&&!held.length&&Date.now()<end);
  if(!bound(s)&&held.length===1&&s.owners.length===1&&fix){
    // Look once more right before the stop: still the only one, with the same PID and name.
    const last=findAutomationOwners(d.shell(['ps','-A','-o','PID,ARGS'])??'');
    if(last.length>1)s={...s,owners:last};
    else{
      if(has(last,held[0]))d.shell(['kill',String(held[0].pid)],{label:'Stop UiAutomation owner'});
      s=await readUntil(d,bound,wait.settle);
    }
  }
  if(!bound(s))throw new Error(s.owners.length?'Accessibility is not bound. UiAutomation owners: '+s.owners.map(o=>o.name+' PID '+o.pid).join(', ')+(s.owners.length>1?'. More than one is running, so setup stops none: end the one that uses this phone, then run setup again.':'. Use --fix to stop the known owner if appropriate.'):NOT_BOUND);
  return s;
}

/** Waits until both services are there in one reading. @param {Device} d @param {boolean} fix @param {{settle:number,hold:number}} wait */
async function ensureServices(d,fix,wait){
  let s=await ensureBound(d,fix,wait);
  if(!s.listenerBound)s=await readUntil(d,x=>x.listenerBound&&x.accessibilityBound,wait.settle);
  if(!s.listenerBound)throw new Error('Notification access is granted but not bound.');
  if(!s.accessibilityBound)throw new Error(NOT_BOUND);
  return s;
}

/** The agents setup connects: --agent, or Claude Code unless --no-claude. @param {import('./core.js').Options} options */
export const setupAgents=options=>options.agents??(options.noClaude?[]:['claude']);

/** What setup would do. Without a device state, every conditional step is listed. @param {import('./core.js').Options} options @param {ReturnType<typeof readState>} [state] */
export function plan(options,state){
  const actions=[];
  actions.push(options.apk?'Validate local APK: adjacent SHA256SUMS.txt if present, and the release signing certificate; install with adb install -r':
    'Check the official release v'+VERSION+(options.latest?' (--latest: the latest release)':'')+'; download the APK, verify SHA256SUMS and the release signing certificate if the phone has an older one or none');
  if(state)actions.push(...planPermissions(state).map(step=>'Apply and verify permission: '+step));
  else actions.push('Apply and verify any missing permission: notifications, restricted settings, accessibility, notification access, battery exemption');
  actions.push('Let SecondPhone turn its own accessibility service on again if Android turns it off (grants WRITE_SECURE_SETTINGS over adb; nothing else is written with it)');
  actions.push('Allow background use, and switch off "Pause app activity if unused" for SecondPhone, where needed');
  if(!state?.accessibilityBound)actions.push('Verify accessibility binding'+(options.fix?'; stop known UiAutomation owners':''));
  if(options.fast)actions.push('Set and verify the three animation scales to 0');
  actions.push('Check relay readiness and HTTPS /health; launch SecondPhone if needed');
  for(const name of setupAgents(options)){
    if(name==='claude')actions.push('Verify Claude Code user-scope secondphone MCP registration');
    else actions.push(...connectPlan(name,options.url??'https://<phone-id>.sp.log8.kr/mcp'));
  }
  if(options.noClaude)actions.push('Skip Claude Code registration (--no-claude)');
  if(!options.agents)actions.push('Show Muse and Pickle connection prompt');
  if(!options.wifi&&setupAgents(options).length)actions.push('Arm approval over USB: the AI\'s sign-in is approved over adb (falls back to tapping the number)');
  return actions;
}

/**
 * Leave `secondphone approve` running after setup returns, so the AI's sign-in is approved over the cable.
 * Its outcome goes to ~/.secondphone/usb-approval.log; it stops after one approval or 30 minutes.
 * @param {Device} d
 */
function watchInBackground(d){
  const dir=join(homedir(),'.secondphone');
  mkdirSync(dir,{recursive:true,mode:0o700});
  const log=openSync(join(dir,'usb-approval.log'),'w',0o600);
  const bin=fileURLToPath(new URL('../bin/secondphone.js',import.meta.url));
  // setup armed already and opened the claim link: the watcher only waits and approves.
  spawn(process.execPath,[bin,'approve','--serial',d.serial,'--json'],{detached:true,stdio:['ignore',log,log],env:{...process.env,SECONDPHONE_USB_ARMED:'1'}}).unref();
}

/**
 * @param {Device} d @param {import('./core.js').Options} options @param {(s:string)=>void} progress
 * @param {{watch?:(d:Device)=>void,open?:(url:string)=>boolean,ask?:(question:string)=>Promise<string|undefined>,waitMs?:number,holdMs?:number}} [hooks] tests replace the background approval watcher and shorten the waits; ask names a second phone
 */
export async function setup(d,options,progress,hooks={}){
  const wait={settle:hooks.waitMs??SETTLE_MS,hold:hooks.holdMs??HOLD_MS};
  let state=readState(d);
  if(!supported(state))throw new Error('SecondPhone requires Android 8.0 or newer on arm64-v8a.');
  const actions=[];
  if(options.dryRun)return {serial:d.serial,dryRun:true,actions:plan(options,state),mcpUrl:options.url??events(d).mcpUrl??readCache(d.id)};
  if(options.apk){
    progress('Installing the selected local APK');
    const oldVersion=state.version;
    const verified=installLocal(d,options.apk);
    state=readState(d);
    if(!state.installed||oldVersion&&versionCompare(state.version,oldVersion)<0)throw new Error('Local APK installation verification failed.');
    actions.push('Local APK installed: '+state.version+(verified?' (SHA256, release signer and owner approval verified)':' (release signer and owner approval verified)'));
  }else{
    progress(options.latest?'Checking the latest official release':'Checking the official release v'+VERSION);
    const release=await officialRelease(Boolean(options.latest));
    const order=state.installed?versionCompare(state.version,release.version):-1;
    if(order<0){
      await install(d,release);
      state=readState(d);
      if(state.version!==release.version)throw new Error('Installed version verification failed: the phone has '+(state.version??'nothing')+', not '+release.version+'.');
      actions.push('APK SHA256, release signer and owner approval verified, installed: '+state.version);
    }else if(order>0)actions.push('SecondPhone '+state.version+' on the phone is newer than this setup ('+release.version+'): kept');
    else actions.push('Existing SecondPhone '+state.version+' retained');
  }
  // Updates: Automatic by default on a phone this setup installed; --updates sets it on any phone.
  const installedNow=actions.some(a=>/installed: /.test(a));
  if(options.updates||installedNow){
    const u=setUpdates(d,{mode:options.updates??'auto'});
    actions.push('Updates: '+u.mode+(u.mode==='auto'?' (an approved release installs a day after it is out, while the phone is idle; Settings → Updates to change)':''));
  }
  for(const step of planPermissions(state)){
    applyPermission(d,step,state.sdk);
    state=await readUntil(d,s=>!planPermissions(s).includes(step),wait.settle);
    if(planPermissions(state).includes(step))throw new Error(step+' permission verification failed.');
    actions.push(step+' permission verified');
  }
  const restored=allowRestore(d), restore=restored===undefined?undefined:Boolean(restored);
  if(restored!==undefined)actions.push(restored?restoreLine():RESTORE_REFUSED);
  actions.push(...allowBackground(d,state.sdk));
  if(isGalaxy(d))actions.push('Galaxy. '+GALAXY);
  if(options.fast){
    for(const name of ['window_animation_scale','transition_animation_scale','animator_duration_scale'])disableAnimation(d,name);
    actions.push('Verified all three animation scales are 0');
  }
  let n=await network(d,options,state);
  if(!n.live){
    if(n.paused)throw new Error('SecondPhone is paused. Resume it in the app, then run setup again.');
    d.shell(['am','start','--user',d.user,'-n',PKG+'/.MainActivity'],{label:'Launch SecondPhone'});
    actions.push('Launched SecondPhone');
  }
  state=await ensureServices(d,Boolean(options.fix),wait);
  let deadline=Date.now()+180000, waiting=false;
  if(!n.live)progress('Waiting for the relay and phone-owned HTTPS certificate');
  while(!n.live&&Date.now()<deadline){
    state=readState(d);
    n=await network(d,options,state);
    if(n.paused)throw new Error('SecondPhone is paused.');
    if(n.live)break;
    // The phone tries again by itself. Wait for that when it is minutes away; hours are not worth sitting here for.
    const retryAt=certRetryAt(n.certError);
    if(retryAt!==undefined&&!waiting){
      if(retryAt-Date.now()>CERT_WAIT_MS)throw new Error(certLimit(n.certError));
      waiting=true;
      deadline=Math.max(deadline,retryAt+120000);
      if(retryAt>Date.now())progress('No certificate yet: the phone tries again by itself in about '+Math.max(1,Math.ceil((retryAt-Date.now())/60000))+' min. Waiting for it');
    }
    await delay(4000);
  }
  const limited=n.live?undefined:certLimit(n.certError);
  if(limited)throw new Error(limited);
  if(!n.live&&n.certError)throw new Error('The phone could not get its HTTPS certificate yet: '+n.certError+'. It keeps trying by itself. Check its network, leave SecondPhone on and run this again in a while.');
  if(!n.live||!n.url)throw new Error('Relay readiness timed out. Check the network and app status. If the MCP address is known, pass --url.');
  // The wait above can take minutes: both services must still be there at its end.
  state=await ensureServices(d,Boolean(options.fix),wait);
  writeCache(d.id,n.url);
  actions.push('Relay LIVE and HTTPS /health verified');
  // On for a new install: setup says so, and never changes it.
  const byAi=approvalByAi(d,state.version);
  if(byAi!==undefined&&byAi!==false)actions.push(byAiLine(byAi));
  const tied=await tieToHub(d,options,n.url,hooks,progress);
  if(tied){
    actions.push(tied.message);
    return {serial:d.serial,dryRun:false,version:state.version,actions,mcpUrl:n.url,mode:n.mode,byAi,restore,hub:tied,agents:[],usbApproval:undefined};
  }
  const picked=await chooseName(setupAgents(options),n.url,{explicit:Boolean(options.name),ask:hooks.ask});
  if(picked.renamed)actions.push(picked.renamed);
  const agents=[];
  for(const name of setupAgents(options)){
    const r=await connectAgent(name,n.url);
    if(AGENTS[name].kind==='cli')actions.push(r.label+': '+r.result);
    agents.push(r);
  }
  if(options.noClaude)actions.push('Skipped Claude Code registration (--no-claude): nothing was written to Claude Code');
  // The cable is the owner's say-so: approve the AI's sign-in over adb. Wi-Fi keeps the one tap on the number.
  let usbApproval;
  if(!options.wifi&&setupAgents(options).length){
    const armed=armUsbApproval(d,n.url,{open:hooks.open});
    usbApproval={armed:armed.ok};
    if(armed.ok){
      (hooks.watch??watchInBackground)(d);
      actions.push('Approval over USB armed for 30 minutes, for this computer\'s browser only: a page opened in it. On the consent page, in the same browser, press Approve on the phone instead, and this computer approves it over the cable. Keep the cable in until then; if it does not go through, tap the number the page shows on the phone.');
    }else actions.push(armed.message);
  }
  return {serial:d.serial,dryRun:false,version:state.version,actions,mcpUrl:n.url,mode:n.mode,byAi,restore,name:picked.name,agents,usbApproval};
}

/** The other phones over adb, as devices. @param {Device} d */
function otherPhones(d){
  let list;
  try{list=adbRun(['devices','-l']);}catch{return [];}
  return list.split(/\r?\n/).map(l=>l.match(/^(\S+)\s+device\b/)?.[1]).filter(s=>s&&s!==d.serial)
    .flatMap(serial=>{try{return [connectDevice(serial)];}catch{return [];}});
}

/**
 * A second phone goes behind the first one (the hub) unless --no-hub: the AI keeps its one connection, to the hub,
 * and reaches this phone with device "<name>". Returns undefined when this phone stays a phone of its own.
 * @param {Device} d @param {import('./core.js').Options} options @param {string} url
 * @param {{ask?:(q:string)=>Promise<string|undefined>,otherPhones?:(d:Device)=>Device[]}} hooks @param {(s:string)=>void} progress
 */
async function tieToHub(d,options,url,hooks,progress){
  if(options.noHub)return undefined;
  const found=options.hubSerial?{device:connectDevice(options.hubSerial),info:hubInfo(connectDevice(options.hubSerial))}
    :findHub((hooks.otherPhones??otherPhones)(d));
  if(!found){
    // Another phone already holds the entry: this one belongs behind it, which needs both phones on the cable.
    const other=setupAgents(options).filter(n=>AGENTS[n].kind==='cli').some(n=>{try{const u=AGENTS[n].get();return u!==undefined&&u!==url;}catch{return false;}});
    if(other)throw new Error('Another phone is already connected to your AI. Plug that phone (the hub, an always-on phone) in too and run this again: this phone is then reached through it with device "'+(options.name??'sp2')+'". To connect this phone on its own instead, add --no-hub.');
    return undefined;
  }
  const hubName=found.info.name??'sp1';
  progress('A hub is an always-on phone. This phone can be reached through '+hubName+' ('+found.device.serial+').');
  const answer=hooks.ask?(await hooks.ask('Tie this phone to the hub '+hubName+'? [Y/n] '))?.trim():undefined;
  if(answer&&/^n(o)?$/i.test(answer))return undefined;
  const name=options.name??nextName(found.info);
  const r=addToHub(d,found.device,{name});
  return {...r,hubSerial:found.device.serial,message:'Tied to the hub '+r.hub+': your AI reaches this phone through it with device "'+r.name+'" (no new connection to approve).'};
}

/**
 * What removing SecondPhone from this phone takes, as steps that run only when called.
 * Permissions go first so that nothing is left behind if the uninstall itself is refused.
 * @param {Device} d
 */
export function phoneRemoval(d){
  const pkg=d.shell(['dumpsys','package',PKG],{optional:true})??'';
  if(!/\bversionName=/.test(pkg))return [];
  const enabled=secureGet(d,'enabled_accessibility_services');
  const others=enabled.trim()==='null'?'':enabled.trim().split(':').filter(c=>c&&!hasComponent(c,ACCESS)).join(':');
  const sdk=Number(d.shell(['getprop','ro.build.version.sdk']));
  const steps=[];
  if(hasComponent(enabled,ACCESS))steps.push({say:'Switch off the SecondPhone accessibility service (other services stay on)',
    run:()=>{
      // Android 8 rejects delete with --user. Keep the user explicit even for an empty list.
      if(others||sdk===26||sdk===27)return securePut(d,'enabled_accessibility_services',others);
      return d.shell(['settings','--user',d.user,'delete','secure','enabled_accessibility_services'],{label:'Accessibility setting'});
    }});
  steps.push({say:'Withdraw notification access',run:()=>notificationAccess(d,sdk,false)});
  steps.push({say:'Remove the battery optimization exemption',run:()=>d.shell(['cmd','deviceidle','whitelist','-'+PKG],{label:'Battery exemption',optional:true})});
  steps.push({say:'Uninstall the app '+PKG+' (deletes its key: a reinstall gets a new address)',run:()=>{
    const out=d.shell(['pm','uninstall',PKG],{label:'Uninstall'});
    if(!/Success/.test(out))throw new Error('Android did not confirm the uninstall.');
  }});
  steps.push({say:'Forget the address saved for this phone on this computer',run:()=>{try{renameSync(cachePath(d.id).file,cachePath(d.id).file+'.removed');}catch{}}});
  return steps;
}
