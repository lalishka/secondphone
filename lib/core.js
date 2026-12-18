import { createHash } from 'node:crypto';

export const PKG = 'me.hyunseob.droidpod';
export const ACCESS = PKG + '/' + PKG + '.PhoneAccessibilityService';
export const LISTENER = PKG + '/' + PKG + '.NotificationBridgeService';

/** @typedef {{serial?:string,url?:string,dryRun?:boolean,json?:boolean,fix?:boolean,fast?:boolean,noClaude?:boolean}} Options */

/** @param {string[]} argv @returns {{command:string,options:Options}} */
export function parseArgs(argv) {
  const command = argv[0] ?? 'help';
  if (['--help','-h','help'].includes(command)) return {command:'help',options:{}};
  if (['--version','-v'].includes(command)) return {command:'version',options:{}};
  if (!['doctor','setup','recipes'].includes(command)) throw new Error('명령을 확인하세요: doctor, setup, recipes install');
  let rest = argv.slice(1);
  if (command === 'recipes') {
    if (rest[0] !== 'install') throw new Error('recipes install 명령을 사용하세요.');
    rest = rest.slice(1);
  }
  /** @type {Options} */
  const options = {};
  const booleans = {'--dry-run':'dryRun','--json':'json','--fix':'fix','--fast':'fast','--no-claude':'noClaude'};
  for (let i=0; i<rest.length; i++) {
    const arg = rest[i];
    if (['--help','-h'].includes(arg)) return {command:'help',options:{}};
    if (arg === '--serial' || arg === '--url') {
      const value = rest[++i];
      if (!value || value.startsWith('--')) throw new Error(arg+' 값이 필요합니다.');
      if (arg === '--serial') {
        if (!/^[A-Za-z0-9._:-]+$/.test(value)) throw new Error('기기 시리얼 값이 유효하지 않습니다.');
        options.serial=value;
      } else options.url=validateMcpUrl(value);
    } else if (Object.hasOwn(booleans,arg)) {
      if (command !== 'setup' && ['--fix','--fast','--no-claude'].includes(arg)) throw new Error(arg+' 옵션은 setup 전용입니다.');
      options[booleans[arg]]=true;
    } else throw new Error('지원하지 않는 옵션입니다: '+arg);
  }
  return {command,options};
}

/** @param {string} output @param {string} [serial] @returns {string} */
export function selectDevice(output,serial) {
  const devices=output.split(/\r?\n/).map(line=>line.match(/^([^\s]+)\s+(device|unauthorized|offline|recovery|sideload|bootloader|no permissions)\b/)).filter(Boolean);
  if (serial) {
    const d=devices.find(v=>v[1]===serial);
    if (!d) throw new Error('지정 기기가 연결되지 않았습니다.');
    if (d[2]!=='device') throw new Error('지정 기기 상태: '+d[2]+'. USB 디버깅을 확인하세요.');
    return serial;
  }
  if (devices.length>1) throw new Error('기기가 여러 대입니다. --serial 로 지정하세요.');
  if (!devices.length) throw new Error('ADB 연결 기기가 없습니다.');
  if (devices[0][2]!=='device') throw new Error('기기 상태: '+devices[0][2]+'. USB 디버깅을 확인하세요.');
  return devices[0][1];
}

/** @param {string} component */
function normalizedComponent(component) {
  const [pkg,cls]=component.split('/');
  return cls?.startsWith('.') ? pkg+'/'+pkg+cls : component;
}

/** @param {string} current @param {string} component */
export function hasComponent(current,component) {
  return current.trim().split(':').some(item=>normalizedComponent(item)===normalizedComponent(component));
}

/** @param {string} current @param {string} component */
export function mergeComponent(current,component) {
  const original=current.trim();
  if (hasComponent(original,component)) return original;
  const entries=original==='null'||!original?[]:original.split(':').filter(Boolean);
  return [...entries,component].join(':');
}

/** @param {string} output */
export function isAccessibilityBound(output) {
  return output.split('\n').filter(line=>line.includes('Bound services:')).some(line=>
    line.includes(PKG+'/.PhoneAccessibilityService') || line.includes(ACCESS));
}

/** @param {string} value @returns {string} */
export function validateMcpUrl(value) {
  try {
    const url=new URL(value);
    if (url.protocol==='https:' && /^[a-z0-9-]+(?:\.[a-z0-9-]+)+\.ts\.net$/i.test(url.hostname) &&
        url.pathname==='/mcp' && !url.port && !url.username && !url.password && !url.search && !url.hash) return url.href;
  } catch {}
  throw new Error('MCP URL은 https://기기.tailnet.ts.net/mcp 형식이어야 합니다.');
}

/** @param {string} raw */
function safeLoginUrl(raw) {
  try {
    const url=new URL(raw);
    if (url.protocol==='https:' && url.hostname==='login.tailscale.com' && !url.username && !url.password && !url.port) return url.href;
  } catch {}
  return undefined;
}

/** @param {string} input @returns {{mcpUrl?:string,loginUrl?:string,ready:boolean,mode?:string}} */
export function parseDroidPodLogs(input) {
  /** @type {{mcpUrl?:string,loginUrl?:string,ready:boolean,mode?:string}} */
  const result={ready:false};
  for (const line of input.split('\n')) {
    const event=line.split('[tsfunnel] ')[1]?.trim();
    if (!event) continue;
    if (event.startsWith('MCP_URL=')) {
      try {result.mcpUrl=validateMcpUrl(event.slice(8));} catch {}
    } else if (event.startsWith('TS_LOGIN_URL=') || event.startsWith('TS_NEEDS_LOGIN=')) {
      const login=safeLoginUrl(event.slice(event.indexOf('=')+1));
      if(login) result.loginUrl=login;
      result.ready=false;
    } else if (event.startsWith('READY Funnel listening') || event.startsWith('READY Tailnet-only listening')) {
      result.ready=true;
      result.mode=event.includes('Tailnet-only')?'Tailnet Only':'Public Funnel';
    } else if (event.startsWith('TS_OFFLINE=') || event.startsWith('FUNNEL_ERROR=') || event.startsWith('TAILNET_ERROR=')) {
      result.ready=false;
    }
  }
  return result;
}

/** @param {string} input */
export function parseNotificationStatus(input) {
  const records=input.split(/(?=NotificationRecord\()/).filter(block=>/^NotificationRecord\([^\n]*pkg=me\.hyunseob\.droidpod\b/.test(block));
  const text=records.map(block=>block.split('\n').slice(0,45).filter(line=>line.includes('android.text=')).join(' ')).join(' ');
  const paused=/Paused\. Remote access|일시정지됨|En pausa\.|已暂停/.test(text);
  const funnel=/Serving MCP over Tailscale Funnel|Tailscale Funnel로 MCP를 서비스|MCP disponible por Tailscale Funnel|通过 Tailscale Funnel 提供 MCP/.test(text);
  const tailnet=/Serving MCP on your Tailnet only|Tailnet 전용으로 MCP를 서비스|MCP disponible solo en tu tailnet|Tailnet 上提供 MCP/.test(text);
  return {live:!paused&&(funnel||tailnet),paused,mode:funnel?'Public Funnel':tailnet?'Tailnet Only':undefined};
}

/** @param {string} output @returns {{pid:number,name:string}[]} */
export function findAutomationOwners(output) {
  const owners=[];
  for (const line of output.split('\n')) {
    const match=line.match(/^\s*(\d+)\s+app_process\S*\s+.*?\b(com\.mobilenext\.mobilecli\.DeviceServer|com\.android\.commands\.uiautomator\.Launcher)\b/);
    if(match) owners.push({pid:Number(match[1]),name:match[2]});
  }
  return owners;
}

/** @param {Buffer} bytes @param {string} sums @param {string} filename */
export function verifyChecksum(bytes,sums,filename) {
  const matches=sums.split(/\r?\n/).map(line=>line.match(/^([0-9a-f]{64})\s+\*?([^\s]+)$/i)).filter(m=>m&&m[2]===filename);
  if(matches.length!==1 || createHash('sha256').update(bytes).digest('hex')!==matches[0][1].toLowerCase()) throw new Error('APK SHA256 검증 실패. 설치를 중단합니다.');
  return true;
}

/** @param {string} a @param {string} b */
export function versionCompare(a,b) {
  const parse=v=>v.replace(/^v/,'').split('.').map(Number);
  const aa=parse(a), bb=parse(b);
  if(aa.length!==3||bb.length!==3||[...aa,...bb].some(n=>!Number.isSafeInteger(n)||n<0)) throw new Error('버전 형식을 확인할 수 없습니다.');
  for(let i=0;i<3;i++) if(aa[i]!==bb[i]) return Math.sign(aa[i]-bb[i]);
  return 0;
}

/** @param {{sdk:number,notifications:boolean,restricted:boolean,accessibilityEnabled:boolean,accessibilityMaster:boolean,listenerGranted:boolean,battery:boolean}} state */
export function planPermissions(state) {
  const steps=[];
  if(state.sdk>=33&&!state.notifications) steps.push('notifications');
  if(state.sdk>=33&&!state.restricted) steps.push('restricted');
  if(!state.accessibilityEnabled||!state.accessibilityMaster) steps.push('accessibility');
  if(!state.listenerGranted) steps.push('listener');
  if(!state.battery) steps.push('battery');
  return steps;
}

/** @param {string} output */
export function parseClaudeConfig(output) {
  const match=output.match(/^\s*URL:\s*(\S+)\s*$/m);
  if(!match) return undefined;
  return {url:validateMcpUrl(match[1]),user:/Scope:\s*User config/.test(output)};
}

/** @param {string} url */
export function agentPrompt(url) {
  return 'DroidPod에 연결해 줘. MCP URL은 '+validateMcpUrl(url)+
    ' 이고 https://hyunseob.github.io/droidpod/agent-setup.md 를 따라 설정해. 원격 커넥터가 없거나 실패하면 직접 HTTPS 접근과 비밀 토큰 저장이 가능한지 확인하고 OAuth Device Flow로 연결해. 권한은 phone:read부터 요청하고, 제어가 필요하면 내가 승인할게. 동의 페이지의 주소와 요청 코드를 확인하고 페어링 6자리는 그 화면에만 입력할게. phone_status로 연결을 확인해.';
}

export function recipePrompt() {
  return 'secondphone 저장소 https://github.com/sweetheart-dev/secondphone 의 recipes/README.md와 recipes/kakao_send.js, recipes/kakao_read.js, recipes/open_url_in_app.js를 읽어 phone_scripts의 save로 각각 저장해 줘. 코드 원문과 이름을 유지하고 필요한 저장 승인을 받아. 실행할 때는 phone_run_script와 args를 사용해. 카카오톡 전송은 지정한 대화방과 내용을 확인한 후 한 번만 수행해.';
}
