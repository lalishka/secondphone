// What setup and connect print by default: what was done, the one thing to do next, and where to go when stuck.
// Everything else (each step, the prompts, the saved scripts) is printed with --verbose and is always in --json.
import {shown} from './agents.js';
import {VERSION} from './core.js';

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

/** @param {{serial:string,version?:string,mcpUrl:string,name?:string,usbApproval?:{armed:boolean}}} r @param {string[]} agents */
export function setupSummary(r,agents){
  const entry=r.name&&r.name!=='secondphone'?' (entry '+r.name+')':'';
  return ['✓ SecondPhone '+(r.version?r.version+' ':'')+'is ready on '+r.serial+entry+' · '+shown(r.mcpUrl),
    nextLine(agents,r.name??'secondphone',r.mcpUrl,Boolean(r.usbApproval?.armed)),STUCK].join('\n');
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
