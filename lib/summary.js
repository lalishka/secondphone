// What setup and connect print by default: what was done, the one thing to do next, and where to go when stuck.
// Everything else (each step, the prompts, the saved scripts) is printed with --verbose and is always in --json.
import {shown} from './agents.js';
import {VERSION} from './core.js';
import {restoreNote} from './restore.js';

export const DOCTOR = 'npx -y github:sweetheart-dev/secondphone#v'+VERSION+' doctor';
const STUCK = 'Stuck? '+DOCTOR+' · every step: --verbose';

/** The first thing to do in each AI, in one line. @type {Record<string,(name:string,url:string)=>string>} */
const NEXT = {
  claude:name=>'in Claude Code type /reload-plugins, then /mcp → '+name+' → Authenticate',
  codex:name=>'run codex mcp login '+name,
  agy:()=>'start a new agy session and ask it to call phone_status',
  muse:(_,url)=>'in Muse add a custom connector with '+url,
  pickle:()=>'paste the Pickle prompt into a chat (shown with --verbose)',
  chatgpt:(_,url)=>'in ChatGPT create a connector with '+url+' (OAuth)',
  duet:(_,url)=>'at claude.ai add a custom connector with '+url,
};

/** @param {string[]} agents @param {string} name @param {string} url @param {boolean} [usb] approval over USB is armed */
export function nextLine(agents,name,url,usb){
  if(!agents.length)return 'Next: connect an AI: secondphone connect --agent <name>';
  const steps=agents.map(a=>NEXT[a](name,shown(url))).join('; ');
  return 'Next: '+steps+(usb?'. On the consent page press Approve on the phone instead: the cable approves it.':'.');
}

/** What the switch AIs connect other AIs means, while it is on; null: it could not be read. @param {boolean|null} [on] @param {string} [locale] */
export function byAiLine(on=true,locale=Intl.DateTimeFormat().resolvedOptions().locale){
  const ko=/^ko\b/i.test(locale);
  if(on===null)return ko?'연결된 AI 가 다른 AI 를 승인할 수 있는지 확인하지 못함 · 볼 곳: 폰의 홈 → 보호 및 활동 → AI 가 다른 AI 연결하기'
    :'Could not read whether a connected AI may approve other AIs · look: Home → Protection & activity → AIs connect other AIs on the phone';
  return ko?'연결된 AI 가 다른 AI 도 승인할 수 있음 · 끄기: 폰의 홈 → 보호 및 활동 → AI 가 다른 AI 연결하기, 또는 secondphone approve --by-ai off'
    :'A connected AI can also approve other AIs · turn off: Home → Protection & activity → AIs connect other AIs on the phone, or secondphone approve --by-ai off';
}

/** @param {{serial:string,version?:string,mcpUrl:string,name?:string,byAi?:boolean|null,restore?:boolean,usbApproval?:{armed:boolean}}} r @param {string[]} agents @param {string} [locale] */
export function setupSummary(r,agents,locale){
  const entry=r.name&&r.name!=='secondphone'?' (entry '+r.name+')':'';
  return ['✓ SecondPhone '+(r.version?r.version+' ':'')+'is ready on '+r.serial+entry+' · '+shown(r.mcpUrl),
    nextLine(agents,r.name??'secondphone',r.mcpUrl,Boolean(r.usbApproval?.armed)),...(r.byAi||r.byAi===null?[byAiLine(r.byAi,locale)]:[]),...[restoreNote(r.restore,locale)].filter(Boolean),STUCK].join('\n');
}

/** @param {{label:string,result:string,agent:string}[]} agents @param {string} name @param {string} url */
export function connectSummary(agents,name,url){
  return ['✓ '+agents.map(a=>a.label+': '+a.result).join(' · ')+(name!=='secondphone'?' (entry '+name+')':''),
    nextLine(agents.map(a=>a.agent),name,url),STUCK].join('\n');
}

/** --phone-only, after the QR code. @param {string} usbCommand @param {string} [page] */
export function phoneOnlySummary(usbCommand,page){
  return ['Then open SecondPhone on the phone: it shows each next step.'+(page?' Larger QR code: '+page:''),
    'Play Protect blocks the install? Use the cable: '+usbCommand,STUCK].join('\n');
}
