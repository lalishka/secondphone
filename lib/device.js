import {spawnSync} from 'node:child_process';
import {mkdtempSync, mkdirSync, readFileSync, writeFileSync, rmSync} from 'node:fs';
import {tmpdir, homedir} from 'node:os';
import {join} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';
import {
  PKG,ACCESS,LISTENER,selectDevice,hasComponent,mergeComponent,isAccessibilityBound,
  parseDroidPodLogs,parseNotificationStatus,findAutomationOwners,validateMcpUrl,
  verifyChecksum,versionCompare,planPermissions,parseClaudeConfig
} from './core.js';

/** @param {string} program @param {string[]} args @param {{optional?:boolean,timeout?:number,label?:string}} [options] */
function run(program,args,options={}) {
  const result=spawnSync(program,args,{encoding:'utf8',timeout:options.timeout??30000,maxBuffer:32*1024*1024});
  if(result.error||result.status!==0) {
    if (options.optional) return undefined;
    // Never relay raw stderr or the command arguments: login URLs may contain credentials.
    if(result.error?.code==='ENOENT') throw new Error(program+' 명령을 찾을 수 없습니다.');
    throw new Error((options.label??program)+' 실행 실패'+(result.error?.code==='ETIMEDOUT'?' (시간 초과)':'')+'.');
  }
  return result.stdout.trim();
}

/** @param {string} arg */
function quote(arg){return "'"+arg.replaceAll("'","'\\''")+"'";}

/** @param {string} [requested] */
export function connectDevice(requested) {
  const serial=selectDevice(run('adb',['devices','-l']),requested);
  /** @param {string[]} args @param {{optional?:boolean,timeout?:number,label?:string}} [options] */
  const adb=(args,options)=>run('adb',['-s',serial,...args],options);
  /** @param {string[]} args @param {{optional?:boolean,timeout?:number,label?:string}} [options] */
  const shell=(args,options)=>adb(['shell',args.map(quote).join(' ')],options);
  const user=shell(['am','get-current-user']);
  if(!/^\d+$/.test(user)) throw new Error('안드로이드 현재 사용자를 확인하지 못했습니다.');
  return {serial,adb,shell,user};
}

/** @typedef {ReturnType<typeof connectDevice>} Device */
/** @param {Device} d @param {string} name */
const secureGet=(d,name)=>d.shell(['settings','--user',d.user,'get','secure',name]);
/** @param {Device} d @param {string} name @param {string} value */
const securePut=(d,name,value)=>d.shell(['settings','--user',d.user,'put','secure',name,value],{label:'보안 설정 '+name});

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
  const notificationDump=d.shell(['dumpsys','notification'],{optional:true})??'';
  const liveSection=notificationDump.split(/Live notification listeners[^\n]*\n/)[1]?.split(/\n\s*\d+\.\s|\n\s*Allowed |\n\s*User |\n\s*Notification assistant|\n\s*Condition providers/)[0]??'';
  const listenerBound=liveSection.includes(PKG+'/.NotificationBridgeService')||liveSection.includes(LISTENER);
  const restricted=sdk<33||/ACCESS_RESTRICTED_SETTINGS:\s*allow\b/.test(d.shell(['appops','get','--user',d.user,PKG,'ACCESS_RESTRICTED_SETTINGS'],{optional:true})??'');
  const battery=(d.shell(['dumpsys','deviceidle','whitelist'],{optional:true})??'').split('\n').some(l=>l.split(',')[1]===PKG);
  const owners=findAutomationOwners(d.shell(['ps','-A','-o','PID,ARGS'],{optional:true})??'');
  const status=parseNotificationStatus(d.shell(['dumpsys','notification','--noredact'],{optional:true})??'');
  return {sdk,android,abi,version:installed?version:undefined,installed,
    notifications:sdk<33||/android\.permission\.POST_NOTIFICATIONS:\s*granted=true/.test(userSection),
    restricted,accessibilityEnabled:hasComponent(enabled,ACCESS),accessibilityMaster:secureGet(d,'accessibility_enabled')==='1',
    accessibilityBound:isAccessibilityBound(ax),listenerGranted:hasComponent(listeners,LISTENER),listenerBound,battery,owners,status};
}

/** @param {Device} d */
function events(d) {
  const pid=d.shell(['pidof',PKG],{optional:true})?.split(/\s+/)[0];
  if(!pid||!/^\d+$/.test(pid)) return {ready:false};
  const logs=d.adb(['logcat','-d','-t','12000','--pid='+pid,'-s','DroidPod:I','*:S'],{optional:true,timeout:20000})??'';
  return parseDroidPodLogs(logs);
}

/** @param {string} serial */
function cachePath(serial) {
  if(!/^[A-Za-z0-9._:-]+$/.test(serial)) throw new Error('기기 시리얼이 유효하지 않습니다.');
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

/** @param {string} url */
async function health(url){
  try{
    const response=await fetch(new URL('/health',validateMcpUrl(url)),{redirect:'error',signal:AbortSignal.timeout(6000)});
    if(!response.ok)return false;
    const data=await response.json();
    return data.ok===true&&data.service==='droidpod';
  }catch{return false;}
}

/** @param {Device} d @param {import('./core.js').Options} options @param {ReturnType<typeof readState>} state */
async function network(d,options,state){
  const ev=events(d);
  const url=options.url??ev.mcpUrl??readCache(d.serial);
  const reachable=Boolean(url&&await health(url));
  const live=!state.status.paused&&reachable&&(state.status.live||ev.ready);
  return {url,reachable,live,paused:state.status.paused,mode:state.status.mode??ev.mode,loginUrl:ev.loginUrl};
}

/** @param {Device} d @param {import('./core.js').Options} options */
export async function doctor(d,options){
  const s=readState(d);
  const n=await network(d,options,s);
  /** @type {{name:string,ok:boolean,detail:string}[]} */
  const checks=[
    {name:'ADB',ok:true,detail:d.serial},
    {name:'Android / ABI',ok:s.sdk>=28&&s.abi==='arm64-v8a',detail:s.android+' / '+s.abi+' (SDK '+s.sdk+')'},
    {name:'DroidPod',ok:s.installed,detail:s.version??'미설치'},
    {name:'알림 권한',ok:s.notifications,detail:s.sdk<33?'Android 12 이하: 해당 없음':s.notifications?'허용':'미허용'},
    {name:'제한된 설정',ok:s.restricted,detail:s.sdk<33?'Android 12 이하: 해당 없음':s.restricted?'허용':'미허용'},
    {name:'접근성 설정',ok:s.accessibilityEnabled&&s.accessibilityMaster,detail:s.accessibilityEnabled&&s.accessibilityMaster?'켜짐':'꺼짐'},
    {name:'접근성 실제 연결',ok:s.accessibilityBound,detail:s.accessibilityBound?'bound':'미연결'},
    {name:'UiAutomation 점유',ok:s.owners.length===0,detail:s.owners.length?s.owners.map(o=>o.name+' (PID '+o.pid+')').join(', '):'알려진 점유 프로세스 없음'},
    {name:'알림 접근',ok:s.listenerGranted&&s.listenerBound,detail:s.listenerGranted&&s.listenerBound?'허용 및 연결':s.listenerGranted?'허용, 연결 대기':'미허용'},
    {name:'배터리 최적화 제외',ok:s.battery,detail:s.battery?'예외 등록':'미등록'},
    {name:'Tailscale / LIVE',ok:n.live,detail:n.paused?'일시정지됨':n.live?n.mode??'LIVE':n.url?'리스너 상태 미확인':'MCP URL 없음: --url 또는 setup 필요'},
    {name:'HTTPS /health',ok:n.reachable,detail:n.reachable?'정상 응답':n.url?'응답 실패':'주소 없음'}
  ];
  return {serial:d.serial,ok:checks.every(c=>c.ok),checks,mcpUrl:n.url};
}

/** @param {string} url @param {string} type */
async function fetchOfficial(url,type){
  let res;
  try{res=await fetch(url,{headers:{'User-Agent':'secondphone/0.1.0','Accept':type},signal:AbortSignal.timeout(90000)});}
  catch{throw new Error('GitHub 다운로드 연결에 실패했습니다.');}
  if(!res.ok)throw new Error('GitHub 다운로드 실패 (HTTP '+res.status+').');
  return res;
}

async function latestRelease(){
  const response=await fetchOfficial('https://api.github.com/repos/HyunSeob/droidpod/releases/latest','application/vnd.github+json');
  const data=await response.json();
  if(!/^v\d+\.\d+\.\d+$/.test(data.tag_name))throw new Error('안정 릴리스 버전을 확인할 수 없습니다.');
  const names=['droidpod-'+data.tag_name+'.apk','SHA256SUMS.txt'];
  const assets=names.map(name=>{
    const expected='https://github.com/HyunSeob/droidpod/releases/download/'+data.tag_name+'/'+name;
    const asset=data.assets.find(item=>item.name===name&&item.browser_download_url===expected);
    if(!asset)throw new Error('공식 릴리스 파일을 확인할 수 없습니다: '+name);
    return {name,url:expected};
  });
  return {version:data.tag_name.slice(1),apk:assets[0],sums:assets[1]};
}

/** @param {Device} d @param {Awaited<ReturnType<typeof latestRelease>>} release */
async function install(d,release){
  const [apkResponse,sumResponse]=await Promise.all([fetchOfficial(release.apk.url,'application/octet-stream'),fetchOfficial(release.sums.url,'text/plain')]);
  const [bytes,sums]=await Promise.all([apkResponse.arrayBuffer(),sumResponse.text()]);
  const buffer=Buffer.from(bytes);
  verifyChecksum(buffer,sums,release.apk.name);
  const directory=mkdtempSync(join(tmpdir(),'secondphone-'));
  try{
    const file=join(directory,release.apk.name);
    writeFileSync(file,buffer,{mode:0o600});
    const result=d.adb(['install','-r','--user',d.user,file],{timeout:180000,label:'DroidPod APK 설치'});
    if(!/Success/.test(result))throw new Error('DroidPod APK 설치 성공을 확인하지 못했습니다.');
  }finally{rmSync(directory,{recursive:true,force:true});}
}

/** @param {Device} d @param {string} step */
function applyPermission(d,step){
  switch(step){
    case 'notifications': d.shell(['pm','grant','--user',d.user,PKG,'android.permission.POST_NOTIFICATIONS']); break;
    case 'restricted': d.shell(['appops','set','--user',d.user,PKG,'ACCESS_RESTRICTED_SETTINGS','allow']); break;
    case 'accessibility': {
      const existing=secureGet(d,'enabled_accessibility_services');
      const merged=mergeComponent(existing,ACCESS);
      if(merged!==existing) securePut(d,'enabled_accessibility_services',merged);
      if(secureGet(d,'accessibility_enabled')!=='1')securePut(d,'accessibility_enabled','1');
      break;
    }
    case 'listener': d.shell(['cmd','notification','allow_listener',LISTENER,d.user]); break;
    case 'battery': d.shell(['cmd','deviceidle','whitelist','+'+PKG]); break;
  }
}

/** @param {Device} d @param {string} name */
function disableAnimation(d,name){
  if(d.shell(['settings','get','global',name])==='0.0'||d.shell(['settings','get','global',name])==='0')return;
  d.shell(['settings','put','global',name,'0']);
  if(Number(d.shell(['settings','get','global',name]))!==0)throw new Error(name+' 설정 검증 실패');
}

/** @param {Device} d @param {ReturnType<typeof readState>} s @param {boolean} fix */
async function ensureBound(d,s,fix){
  if(s.accessibilityBound)return s;
  await delay(1200);
  s=readState(d);
  if(s.accessibilityBound)return s;
  if(s.owners.length&&fix){
    for(const owner of s.owners){
      // Recheck the PID before stopping this known competing automation process.
      const current=findAutomationOwners(d.shell(['ps','-A','-o','PID,ARGS'])??'');
      if(current.some(p=>p.pid===owner.pid&&p.name===owner.name))d.shell(['kill',String(owner.pid)],{label:'UiAutomation 종료'});
    }
    await delay(1600);
    s=readState(d);
  }
  if(!s.accessibilityBound)throw new Error(s.owners.length?'접근성은 미연결입니다. UiAutomation 점유: '+s.owners.map(o=>o.name+' PID '+o.pid).join(', ')+'. 필요한 경우 --fix로 종료하세요.':'접근성은 활성화됐지만 실제 연결되지 않았습니다. DroidPod 접근성 서비스를 설정에서 확인하세요.');
  return s;
}

/** @param {string} url */
function addClaude(url){
  const existing=run('claude',['mcp','get','droidpod'],{optional:true,timeout:20000});
  const config=existing?parseClaudeConfig(existing):undefined;
  if(config){
    if(config.url!==url)throw new Error('Claude Code에 다른 droidpod 주소가 등록돼 있습니다. 기존 연결을 확인하세요.');
    if(!config.user)throw new Error('Claude Code에 프로젝트 또는 로컬 범위 droidpod가 이미 있습니다. 사용자 범위 등록을 확인하세요.');
    return '이미 등록됨';
  }
  run('claude',['mcp','add','--transport','http','droidpod',url,'-s','user'],{label:'Claude Code MCP 등록',timeout:30000});
  const verified=parseClaudeConfig(run('claude',['mcp','get','droidpod'],{label:'Claude Code MCP 검증',timeout:20000}));
  if(!verified?.user||verified.url!==url)throw new Error('Claude Code 사용자 범위 등록 검증 실패.');
  return '사용자 범위 등록 완료';
}

/** @param {Device} d @param {import('./core.js').Options} options @param {(s:string)=>void} progress */
export async function setup(d,options,progress){
  let state=readState(d);
  if(state.sdk<28||state.abi!=='arm64-v8a')throw new Error('Android 9 이상 arm64-v8a 기기만 v0.1에서 지원합니다.');
  const actions=[];
  if(options.dryRun){
    actions.push('공식 최신 릴리스 버전 확인, 필요한 경우 APK + SHA256SUMS 다운로드·검증 후 adb install -r');
    actions.push(...planPermissions(state).map(step=>'권한 적용 및 검증: '+step));
    if(!state.accessibilityBound)actions.push('접근성 실제 연결 확인'+(options.fix?', 알려진 UiAutomation 점유 종료':''));
    if(options.fast)actions.push('애니메이션 3종 0 적용·검증');
    actions.push('LIVE 및 HTTPS health 확인, 필요하면 DroidPod 실행·Tailscale 로그인 안내');
    if(!options.noClaude)actions.push('Claude Code 사용자 범위 droidpod MCP 등록 확인');
    actions.push('Muse·피클 연결 프롬프트 및 레시피 설치 안내');
    return {serial:d.serial,dryRun:true,actions,mcpUrl:options.url??readCache(d.serial)};
  }
  progress('공식 최신 릴리스 확인 중');
  const release=await latestRelease();
  if(!state.installed||versionCompare(state.version,release.version)<0){
    await install(d,release);
    state=readState(d);
    if(state.version!==release.version)throw new Error('설치 버전 검증 실패.');
    actions.push('APK SHA256 검증 및 설치 '+state.version);
  }else actions.push('기존 DroidPod '+state.version+' 유지');
  for(const step of planPermissions(state)){
    applyPermission(d,step);
    state=readState(d);
    if(planPermissions(state).includes(step))throw new Error(step+' 권한 검증 실패.');
    actions.push(step+' 권한 확인');
  }
  if(options.fast){
    for(const name of ['window_animation_scale','transition_animation_scale','animator_duration_scale'])disableAnimation(d,name);
    actions.push('애니메이션 3종 0 검증');
  }
  let n=await network(d,options,state);
  if(!n.live){
    if(n.paused)throw new Error('DroidPod 일시정지 상태입니다. 앱에서 재개 후 setup을 다시 실행하세요.');
    d.shell(['am','start','--user',d.user,'-n',PKG+'/.MainActivity'],{label:'DroidPod 앱 실행'});
    actions.push('DroidPod 실행');
  }
  state=await ensureBound(d,readState(d),Boolean(options.fix));
  if(!state.listenerBound){
    await delay(1500); state=readState(d);
    if(!state.listenerBound)throw new Error('알림 접근 권한이 실제 연결되지 않았습니다.');
  }
  let loginOpened=false;
  const deadline=Date.now()+180000;
  while(!n.live&&Date.now()<deadline){
    state=readState(d);
    n=await network(d,options,state);
    if(n.paused)throw new Error('DroidPod가 일시정지되었습니다.');
    if(n.live)break;
    if(n.loginUrl&&!loginOpened){
      d.shell(['am','start','--user',d.user,'-a','android.intent.action.VIEW','-d',n.loginUrl],{label:'Tailscale 로그인 열기'});
      loginOpened=true;
      progress('폰 브라우저에서 개인 Tailscale 계정을 선택하세요. 인증 링크는 출력하지 않습니다.');
    }else if(!loginOpened){
      progress('LIVE 대기 중. 필요하면 DroidPod의 Tailscale 로그인 버튼을 누르고 MagicDNS, HTTPS, Funnel 정책을 확인하세요.');
      loginOpened=true;
      // A marker can arrive after the initial status message.
      loginOpened=false;
    }
    await delay(4000);
  }
  if(!n.live||!n.url)throw new Error('LIVE 확인 시간 초과. 계정 로그인과 네트워크 정책을 확인하세요. 이미 연결된 폰에서 주소를 알면 --url로 지정할 수 있습니다.');
  writeCache(d.serial,n.url);
  actions.push('LIVE 및 HTTPS /health 확인');
  if(!options.noClaude)actions.push('Claude Code: '+addClaude(n.url));
  else actions.push('Claude Code 등록 생략');
  return {serial:d.serial,dryRun:false,actions,mcpUrl:n.url,mode:n.mode};
}
