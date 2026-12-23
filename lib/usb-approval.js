// Approval over the USB cable: the adb shell answers the phone's one-tap request.
// Only the adb shell (uid 2000) reaches the app's UsbApprovalProvider; see docs/security.md ("Approval over USB").
import {setTimeout as delay} from 'node:timers/promises';
import {createHash,randomBytes} from 'node:crypto';
import {spawnSync} from 'node:child_process';
import {PKG,versionCompare} from './core.js';

export const USB_URI = 'content://'+PKG+'.usbapproval';
const FALLBACK = 'On the consent page, press Approve on the phone instead and tap the number the page shows on the phone, or type the 6-digit code from Connect a new AI.';

/** The provider answers one string extra, json. @param {string|undefined} reply */
export function parseProviderReply(reply){
  const m=/^Result: Bundle\[\{json=(.*)\}\]$/s.exec((reply??'').trim());
  if(!m)return undefined;
  try{return JSON.parse(m[1]);}catch{return undefined;}
}

/** @param {import('./device.js').Device} d @param {string} method @param {string[]} [extra] */
function call(d,method,extra=[]){
  let reply;
  try{reply=d.shell(['content','call','--user',d.user,'--uri',USB_URI,'--method',method,...extra],{optional:true,label:'USB approval'});}
  catch{return undefined;}
  return parseProviderReply(reply);
}

/** Open a link in this computer's default browser. @param {string} url */
export function openBrowser(url){
  const [cmd,args]=process.platform==='darwin'?['open',[url]]:process.platform==='win32'?['cmd',['/c','start','',url.replace(/&/g,'^&')]]:['xdg-open',[url]];
  const r=spawnSync(cmd,args,{stdio:'ignore',timeout:15000});
  return !r.error&&r.status===0;
}

/**
 * Arm one approval for this computer's browser only (docs/security.md, "Approval over USB"). A one-time ticket is made
 * here: the phone gets its SHA-256 over adb, and the browser opens the claim link with the ticket, which the phone
 * trades for a cookie. Only a request parked from that browser is approved. The ticket is never printed.
 * @param {import('./device.js').Device} d @param {string|undefined} url the phone's MCP URL
 * @param {{open?:(url:string)=>boolean}} [o]
 */
export function armUsbApproval(d,url,o={}){
  let claim;
  try{claim=new URL('/oauth/usb-claim',url);}catch{}
  if(!claim||claim.protocol!=='https:')return {ok:false,error:'no_url',message:'Approval over USB is not available (the phone\'s address is not known). '+FALLBACK};
  const ticket=randomBytes(32).toString('base64url');
  const r=call(d,'arm',['--arg',JSON.stringify({ticket:createHash('sha256').update(ticket).digest('hex')})]);
  if(!r?.ok){
    const why=r?.error==='paused'?'SecondPhone is paused':r?'the phone did not arm it':'this app version cannot approve over USB';
    return {ok:false,error:r?.error??'unavailable',message:'Approval over USB is not available ('+why+'). '+FALLBACK};
  }
  claim.searchParams.set('t',ticket);
  if(!(o.open??openBrowser)(claim.href)){
    call(d,'disarm');
    return {ok:false,error:'no_browser',message:'Approval over USB is not available (no browser opened on this computer). '+FALLBACK};
  }
  return {ok:true};
}

/** End an arm early (secondphone approve --off). @param {import('./device.js').Device} d */
export function disarmUsbApproval(d){
  const r=call(d,'disarm');
  return r?.ok?{ok:true,message:'Approval over USB is off.'}
    :{ok:false,message:'The phone did not confirm (it needs SecondPhone 0.4.0 or newer). It stops by itself 30 minutes after it was armed.'};
}

/**
 * The owner's switch: may a connected AI approve and revoke connections (phone_connections)?
 * @param {import('./device.js').Device} d @param {'on'|'off'} to
 */
export function setApprovalByAi(d,to){
  const r=call(d,'by_ai',['--arg',to]);
  if(r?.ok&&r.by_ai===(to==='on'))return {ok:true,serial:d.serial,byAi:r.by_ai,message:to==='on'
    ?'On '+d.serial+', a connected AI may now approve new AIs and revoke them (tool phone_connections). The phone shows a notice each time. Turn it off: secondphone approve --by-ai off'
    :'On '+d.serial+', only you approve and revoke AIs.'};
  if(r?.error==='persist_failed')return {ok:false,serial:d.serial,message:'Not changed for good on '+d.serial+': the phone could not save it'+(to==='off'?', so it may be on again after a restart':'')+'. Free some storage on the phone and run this again.'};
  return {ok:false,serial:d.serial,message:'Not changed on '+d.serial+': the phone did not confirm (it needs SecondPhone 0.4.12 or newer).'};
}

/**
 * Whether a connected AI may approve others on this phone. Undefined on an app before 0.4.12, which has no such switch;
 * null when an app that has it (version) did not answer.
 * @param {import('./device.js').Device} d @param {string} [version]
 */
export function approvalByAi(d,version){
  const r=call(d,'by_ai');
  if(r?.ok&&typeof r.by_ai==='boolean')return r.by_ai;
  return version&&versionCompare(version,'0.4.12')>=0?null:undefined;
}

/**
 * Wait for the request the consent page parks on the phone from this computer's browser (bound), then approve that one.
 * A request from anywhere else is left to the owner's tap or the 6-digit code.
 * @param {import('./device.js').Device} d
 * @param {{timeoutMs?:number,pollMs?:number,sleep?:(ms:number)=>Promise<unknown>,now?:()=>number,arm?:boolean,url?:string,open?:(url:string)=>boolean}} [o]
 */
export async function approveOverUsb(d,o={}){
  const sleep=o.sleep??delay, now=o.now??Date.now, pollMs=o.pollMs??1500;
  if(o.arm){
    const armed=armUsbApproval(d,o.url,{open:o.open});
    if(!armed.ok)return {approved:false,message:armed.message};
  }
  const deadline=now()+(o.timeoutMs??1800000);
  while(now()<deadline){
    const p=call(d,'pending');
    if(!p?.ok)return {approved:false,message:'The phone stopped answering over USB'+(p?.error==='paused'?' (paused)':'')+'. '+FALLBACK};
    if(!p.armed)return {approved:false,message:'Approval over USB is no longer armed. '+FALLBACK};
    if(p.bound===true&&p.ref){
      const r=call(d,'approve',['--arg',JSON.stringify({ref:p.ref})]);
      if(r?.approved){call(d,'disarm');return {approved:true,clientName:p.client_name,message:'Approved '+p.client_name+' over USB.'};}
      return {approved:false,message:'The phone did not take the approval over USB ('+(r?.error??'no answer')+'). '+FALLBACK};
    }
    await sleep(pollMs);
  }
  return {approved:false,message:'No approval request reached the phone in time. '+FALLBACK};
}
