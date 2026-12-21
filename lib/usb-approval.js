// Approval over the USB cable: the adb shell answers the phone's one-tap request.
// Only the adb shell (uid 2000) reaches the app's UsbApprovalProvider; see docs/security.md ("Approval over USB").
import {setTimeout as delay} from 'node:timers/promises';
import {PKG} from './core.js';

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

/** Open the pairing window and arm one approval. @param {import('./device.js').Device} d */
export function armUsbApproval(d){
  const r=call(d,'arm');
  if(r?.ok)return {ok:true};
  const why=r?.error==='paused'?'SecondPhone is paused':r?'the phone did not arm it':'this app version cannot approve over USB';
  return {ok:false,error:r?.error??'unavailable',message:'Approval over USB is not available ('+why+'). '+FALLBACK};
}

/** End an arm early (secondphone approve --off): the pairing window closes too. @param {import('./device.js').Device} d */
export function disarmUsbApproval(d){
  const r=call(d,'disarm');
  return r?.ok?{ok:true,message:'Approval over USB is off, and the pairing window is closed.'}
    :{ok:false,message:'The phone did not confirm (it needs SecondPhone 0.4.0 or newer). It stops by itself 30 minutes after it was armed.'};
}

/**
 * Wait for the request the consent page parks on the phone, then approve exactly that one (its ref and client name).
 * @param {import('./device.js').Device} d
 * @param {{timeoutMs?:number,pollMs?:number,sleep?:(ms:number)=>Promise<unknown>,now?:()=>number,arm?:boolean}} [o]
 */
export async function approveOverUsb(d,o={}){
  const sleep=o.sleep??delay, now=o.now??Date.now, pollMs=o.pollMs??1500;
  if(o.arm){
    const armed=armUsbApproval(d);
    if(!armed.ok)return {approved:false,message:armed.message};
  }
  const deadline=now()+(o.timeoutMs??1800000);
  while(now()<deadline){
    const p=call(d,'pending');
    if(!p?.ok)return {approved:false,message:'The phone stopped answering over USB'+(p?.error==='paused'?' (paused)':'')+'. '+FALLBACK};
    if(!p.armed)return {approved:false,message:'Approval over USB is no longer armed. '+FALLBACK};
    if(p.ref&&p.client_name){
      const r=call(d,'approve',['--arg',JSON.stringify({ref:p.ref,client_name:p.client_name})]);
      if(r?.approved){call(d,'disarm');return {approved:true,clientName:p.client_name,message:'Approved '+p.client_name+' over USB.'};}
      return {approved:false,message:'The phone did not take the approval over USB ('+(r?.error??'no answer')+'). '+FALLBACK};
    }
    await sleep(pollMs);
  }
  return {approved:false,message:'No approval request reached the phone in time. '+FALLBACK};
}
