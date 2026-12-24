import { createHash } from 'node:crypto';

export const VERSION = '0.4.16';
export const PKG = 'dev.sweetheart.secondphone';
export const ACCESS = PKG + '/' + PKG + '.PhoneAccessibilityService';
export const LISTENER = PKG + '/' + PKG + '.NotificationBridgeService';

/** USB serials, host:port, bracketed IPv6 and mDNS transport names. */
export const SERIAL = /^[A-Za-z0-9._:%\[\]-]+$/;

/** @typedef {import('./commands.js').Options} Options */
export {parseArgs} from './commands.js';

/** What to tell a person when no phone answers over USB. */
export const USB_DEBUGGING_STEPS = 'No phone found over USB. To connect one:\n'+
  '  1. Plug the phone into this computer with a USB cable and unlock it.\n'+
  '  2. Turn on Developer options: Galaxy: Settings, About phone, Software information, tap Build number 7 times. Pixel and most others: Settings, About phone, tap Build number 7 times. Enter the phone\'s PIN if asked.\n'+
  '  3. Turn on USB debugging: Galaxy: Settings, Developer options (at the bottom), USB debugging. Pixel: Settings, System, Developer options, USB debugging.\n'+
  '  4. A box "Allow USB debugging?" appears on the phone: tick Always allow from this computer and tap Allow.\n'+
  '  5. Run this command again.\n'+
  'The phone charges but no box appears and nothing is found? The cable may charge only. Use the cable that came with the phone or another data cable, plug it straight into the computer (not a hub), and in the phone\'s USB notification pick File transfer.';
/** What to tell a person whose phone has not allowed this computer. */
export const USB_ALLOW_STEPS = 'The phone has not allowed this computer yet. Unlock it and look for the box "Allow USB debugging?": tick Always allow from this computer and tap Allow, then run this command again. '+
  'No box? Unplug the cable and plug it in again. Still none: in Developer options tap Revoke USB debugging authorizations, then plug in again.';

/** @param {string} state */
const stateError=state=>new Error(state==='unauthorized'?USB_ALLOW_STEPS:'Device state: '+state+'. Check USB debugging.');

/** @param {string} output @param {string} [serial] @returns {string} */
export function selectDevice(output,serial) {
  let devices=output.split(/\r?\n/).map(line=>line.match(/^([^\s]+)\s+(device|unauthorized|offline|recovery|sideload|bootloader|no permissions)\b/)).filter(Boolean);
  if (serial) {
    const d=devices.find(v=>v[1]===serial);
    if (!d) throw new Error('The requested device is not connected.');
    if (d[2]!=='device') throw stateError(d[2]);
    return serial;
  }
  // A phone reachable over USB and wireless debugging at once is one device; prefer its USB transport.
  const usb=new Set(devices.map(v=>v[1]));
  devices=devices.filter(v=>{const hw=v[1].match(/^adb-(.+)-[A-Za-z0-9]+\._adb-tls-connect\._tcp\.?$/)?.[1]; return !hw||!usb.has(hw);});
  if (devices.length>1) throw new Error('Multiple devices are connected. Choose one with --serial.');
  if (!devices.length) throw new Error(USB_DEBUGGING_STEPS);
  if (devices[0][2]!=='device') throw stateError(devices[0][2]);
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

/**
 * Whether Android has SecondPhone's accessibility service bound. Some phones name the component in dumpsys accessibility; others
 * list only the label an app shows, which any app may choose and which follows the phone's language. So the service itself counts too:
 * only Android can bind it (BIND_ACCESSIBILITY_SERVICE), and dumpsys activity services shows its record, by component and user.
 * There one binding must have been asked for, answered by the app (received) and be in use (hasBound).
 * @param {string} accessibility dumpsys accessibility @param {string} [services] dumpsys activity services <the service>
 * @param {string} [user] The phone's current user.
 */
export function isAccessibilityBound(accessibility,services='',user='0') {
  const bound=accessibility.split('Bound services:')[1]?.split(/\n\s*(?:Enabled|Binding|Crashed|Installed) services:/)[0]??'';
  if(bound.includes(PKG+'/.PhoneAccessibilityService') || bound.includes(ACCESS))return true;
  const own=new RegExp('^\\S+ u'+user+' dev\\.sweetheart\\.secondphone/(?:dev\\.sweetheart\\.secondphone)?\\.PhoneAccessibilityService[ }]');
  return services.split(/^ *Connection bindings to services:/m)[0].split(/^ *\* ServiceRecord\{/m).slice(1)
    .some(record=>own.test(record)&&/^ *requested=true received=true hasBound=true\b/m.test(record));
}

/** @param {string} value @returns {string} */
export function validateMcpUrl(value) {
  try {
    const url=new URL(value);
    const labels=url.hostname.split('.');
    const dns=labels.length>=2 && labels.every(label=>/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(label))
      && /[a-z]/i.test(labels.at(-1));
    if (url.protocol==='https:' && dns && url.pathname==='/mcp' &&
        !url.port && !url.username && !url.password && !url.search && !url.hash) return url.href;
  } catch {}
  throw new Error('MCP URL must be an HTTPS DNS hostname ending in /mcp, without credentials or query parameters.');
}

/**
 * A URL an AI connects to: the phone's MCP URL, or the same URL under the owner's private link
 * (https://<host>/k/<key>/mcp). @param {string} value @returns {string}
 */
export function validateConnectorUrl(value) {
  try {
    const url=new URL(value);
    const link=url.pathname.match(/^\/k\/[A-Za-z0-9_-]{20,64}\/mcp$/);
    if (link) return validateMcpUrl(url.origin+'/mcp').replace(/\/mcp$/,url.pathname);
  } catch {}
  return validateMcpUrl(value);
}

/** Hide the owner-link key and most of the phone ID before a URL is printed. @param {string} url */
export function maskUrl(url) {
  try {
    const u=new URL(url);
    const [id,...zone]=u.hostname.split('.');
    const host=(id.length>6?id.slice(0,4)+'…':id)+(zone.length?'.'+zone.join('.'):'');
    return u.protocol+'//'+host+u.pathname.replace(/\/k\/[^/]+/,'/k/…');
  } catch {return '(invalid URL)';}
}

/**
 * When the phone tries again after a certificate authority refused it (relay/client/cert.go), or undefined
 * when that is not the problem. The phone names the sooner time of its two authorities.
 * @param {string|undefined} certError
 */
export function certRetryAt(certError) {
  const at=Date.parse(certError?.match(/rate limit reached; retry after (\S+Z)/)?.[1]??'');
  return Number.isNaN(at)?undefined:at;
}

/**
 * What to tell the owner while no authority gives a certificate, or undefined when that is not the problem.
 * @param {string|undefined} certError @param {number} [now] @param {string} [locale]
 */
export function certLimit(certError,now=Date.now(),locale=Intl.DateTimeFormat().resolvedOptions().locale) {
  const at=certRetryAt(certError);
  if(at===undefined)return undefined;
  const ko=/^ko\b/i.test(locale), minutes=Math.max(1,Math.ceil((at-now)/60000)), hours=Math.ceil(minutes/60);
  const clock=new Date(at).toLocaleString(ko?'ko-KR':'en-US',{month:'short',day:'numeric',hour:'numeric',minute:'2-digit'});
  const when=at<=now?(ko?'곧':'any moment now'):ko?'약 '+(minutes<60?minutes+'분':hours+'시간')+' 뒤('+clock+')에':'in about '+(minutes<60?minutes+' min':hours+' h')+' ('+clock+')';
  return ko?'인증서 발급 기관의 한도가 차서 폰이 아직 HTTPS 인증서를 받지 못했습니다. '+when+' 폰이 알아서 다시 시도합니다. SecondPhone을 켜 두고, 그때 이 명령을 다시 실행하세요. 앱을 다시 설치해도 빨라지지 않습니다.'
    :'The certificate authority\'s limit is reached, so the phone cannot get its HTTPS certificate yet. It tries again by itself '+when+'. Leave SecondPhone on, then run this again. Do not reinstall the app: that does not help.';
}

/** @param {string} input @returns {{mcpUrl?:string,ready:boolean,mode?:string,certError?:string}} */
export function parseSecondPhoneLogs(input) {
  /** @type {{mcpUrl?:string,ready:boolean,mode?:string,certError?:string}} */
  const result={ready:false};
  for (const line of input.split('\n')) {
    const event=line.split('[tsfunnel] ')[1]?.trim();
    if (!event) continue;
    if (event.startsWith('MCP_URL=')) {
      try {result.mcpUrl=validateMcpUrl(event.slice(8));} catch {}
    } else if (event.startsWith('PUBLIC_BASE=')) {
      try {
        const base=new URL(event.slice(12));
        if(base.pathname==='/'&&!base.search&&!base.hash) result.mcpUrl=validateMcpUrl(base.href+'mcp');
      } catch {}
    } else if (event.startsWith('CERT_ERROR=')) {
      result.certError=event.slice(11);
    } else if (event.startsWith('CERT_READY=')) {
      delete result.certError;
    } else if (event==='RELAY_READY') {
      result.ready=true;
      result.mode='Relay';
    } else if (['RELAY_OFFLINE','RELAY_CONNECTING','RELAY_ONLINE'].includes(event)) {
      result.ready=false;
    }
  }
  return result;
}

/** @param {string} input What dumpsys notification says. @param {string} [user] The phone's current user. */
export function parseNotificationStatus(input,user='0') {
  // Only the notifications that are up, which Android lists apart from those it has yet to show, for this user and from
  // this very app.
  const lines=input.split(/\r?\n/);
  const up=lines.slice(lines.findIndex(line=>/^ *Notification List:$/.test(line))+1);
  const end=up.findIndex(line=>/^ *Enqueued Notification List:$/.test(line));
  const own=new RegExp('^ *NotificationRecord\\(\\S+ pkg=dev\\.sweetheart\\.secondphone user=UserHandle\\{'+user+'\\} id=(\\d+) ');
  const records=up.slice(0,end<0?undefined:end).join('\n').split(/^(?= *NotificationRecord\()/m)
    .map(block=>({id:own.exec(block)?.[1],block}));
  // The status notification is id 1. Id 8 is there only while paused; it counts when the owner turned the other one off.
  const status=records.filter(record=>record.id==='1');
  if(!status.length&&records.some(record=>record.id==='8'))return {live:false,paused:true,mode:undefined};
  const text=status.map(({block})=>block.split('\n').filter(line=>line.includes('android.text=')).join(' ')).join(' ');
  const paused=/Paused\. Remote access|일시정지됨|En pausa\.|已暂停/.test(text);
  const relay=/Serving MCP through the relay|중계를 통해 MCP를 서비스/.test(text);
  return {live:!paused&&relay,paused,mode:relay?'Relay':undefined};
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
  if(matches.length!==1 || createHash('sha256').update(bytes).digest('hex')!==matches[0][1].toLowerCase()) throw new Error('APK SHA256 verification failed. Installation stopped.');
  return true;
}

/** @param {string} a @param {string} b */
export function versionCompare(a,b) {
  const parse=v=>v.replace(/^v/,'').split('.').map(Number);
  const aa=parse(a), bb=parse(b);
  if(aa.length!==3||bb.length!==3||[...aa,...bb].some(n=>!Number.isSafeInteger(n)||n<0)) throw new Error('Invalid version format.');
  for(let i=0;i<3;i++) if(aa[i]!==bb[i]) return Math.sign(aa[i]-bb[i]);
  return 0;
}

/** @param {{sdk:number,notifications:boolean,calls?:boolean,restricted:boolean,accessibilityEnabled:boolean,accessibilityMaster:boolean,listenerGranted:boolean,battery:boolean}} state */
export function planPermissions(state) {
  const steps=[];
  if(state.sdk>=33&&!state.notifications) steps.push('notifications');
  // phone_intent CALL needs it; a phone updated without a cable asks the owner instead.
  if(state.calls===false) steps.push('calls');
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
  return 'Connect to my SecondPhone at '+validateMcpUrl(url)+' using Streamable HTTP and OAuth. '+
    'Add a custom MCP connector named SecondPhone. If a native connector is unavailable, use OAuth Device Flow (RFC 8628) if advertised. '+
    'Request phone:read first, and phone:control only when I authorize it. Keep tokens private, show the consent link, and let me enter the pairing code on the verified SecondPhone consent page. I get that code by tapping Connect a new AI on the phone; it is valid for 10 minutes. '+
    'After approval, call phone_status.';
}

/** @param {import('./recipes.js').Recipe[]} recipes */
export function recipePrompt(recipes) {
  const line=r=>'- '+r.name+' (args: '+(Object.keys(r.args).join(', ')||'none')+'): '+r.description+
    (r.tested_with&&r.timing_ms?' Tested on '+r.tested_with.device+', Android '+r.tested_with.android+', median '+r.timing_ms.median+' ms over '+r.timing_ms.n+' runs.':'');
  const built=recipes.filter(r=>r.built_in), files=recipes.filter(r=>!r.built_in);
  return (built.length?'Built into SecondPhone 0.4.6 and newer (nothing to save): call phone_recipe_run with the name and args. The owner can switch one off on the phone.\n'+built.map(line).join('\n')+'\n':'')+
    (files.length?'Plain script files in this package ('+files.map(r=>r.path).join(', ')+'):\n'+files.map(line).join('\n')+'\n':'')+
    'A script file is not built in: show it to me, and only if I agree save it with phone_scripts (action save) and run it with phone_run_script.';
}

export const RISKS_URL = 'https://github.com/sweetheart-dev/secondphone#know-the-risks';

/** What to tell the user once setup succeeded. adb was only needed for setup.
 * @param {boolean} wifi @param {boolean} [usbApproval] approval over USB is armed */
export function afterSetup(wifi,usbApproval) {
  return 'Setup only needed adb. You can now '+(wifi?'turn Wireless debugging off on the phone':usbApproval?'unplug the USB cable once your AI is approved':'unplug the USB cable')+
    '. From here the phone is reached through the relay: keep it charged and connected to the internet.\n'+
    'After the phone restarts, unlock it once: Android starts SecondPhone again only after the first unlock.\n'+
    'Know the risks, and how to pause, revoke or uninstall: '+RISKS_URL;
}
