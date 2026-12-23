// Several phones behind one MCP address: the first phone is the hub (app/tsfunnel/hub.go).
// Over the cable, the hub's key is pinned on the other phone, and the hub learns that phone's address.
// Only the adb shell reaches the app's provider that does this; see docs/security.md ("Several phones").
import {USB_URI, approvalByAi, parseProviderReply} from './usb-approval.js';

/** @param {import('./device.js').Device} d @param {string} method @param {object} [arg] */
function call(d,method,arg){
  let reply;
  const extra=arg?['--arg',JSON.stringify(arg)]:[];
  try{reply=d.shell(['content','call','--user',d.user,'--uri',USB_URI,'--method',method,...extra],{optional:true,label:'SecondPhone hub'});}
  catch{return undefined;}
  return parseProviderReply(reply);
}

const OLD='needs SecondPhone 0.3.4 or newer on ';

/** This phone's hub key, address and name, the phones it reaches and the hubs pinned on it. @param {import('./device.js').Device} d */
export function hubInfo(d){
  const r=call(d,'hub_info');
  if(!r?.ok)throw new Error('Could not read the hub settings: '+(r?.error??OLD+d.serial)+'.');
  return r;
}

/**
 * Pin the hub's key on the phone and register that phone on the hub, both over adb.
 * @param {import('./device.js').Device} phone the phone the hub will reach (e.g. mp1)
 * @param {import('./device.js').Device} hub the hub (e.g. sp1)
 * @param {{name:string,hubName?:string,readOnly?:boolean}} o
 */
export function addToHub(phone,hub,o){
  if(phone.serial===hub.serial)throw new Error('The hub and the phone it reaches must be two different phones.');
  const h=hubInfo(hub), p=hubInfo(phone);
  if(!h.key||!h.host)throw new Error('The hub '+hub.serial+' is not online through the relay yet. Open SecondPhone on it and wait for its address.');
  if(!p.host||!p.key)throw new Error('The phone '+phone.serial+' is not online through the relay yet. Open SecondPhone on it and wait for its address.');
  const hubName=(o.hubName??h.name??'sp1').toLowerCase();
  const name=o.name.toLowerCase();
  const pin={name:hubName,key:h.key,host:h.host,...(o.readOnly?{read_only:true}:{})};
  // self tells the phone its own name; an app before 0.3.6 refuses the field, so pin again without it.
  const pinned=call(phone,'hub_pin',{...pin,self:name})??call(phone,'hub_pin',pin);
  if(!pinned?.ok)throw new Error('The phone '+phone.serial+' did not pin the hub ('+(pinned?.error??OLD+phone.serial)+').');
  const added=call(hub,'hub_add',{name,host:p.host,key:p.key,self:hubName});
  if(!added?.ok){
    const undone=call(phone,'hub_unpin',{name:hubName});
    throw new Error('The hub '+hub.serial+' did not take '+name+' ('+(added?.error??OLD+hub.serial)+'). '+
      (undone?.ok?'Nothing was kept.':'The pin on '+phone.serial+' may remain: run secondphone hub remove --serial '+phone.serial+' --name '+name+'.'));
  }
  // No consent page ever shows on this phone for the AIs of a hub, so say here what its switch gives them. A read-only pin cannot use it.
  const byAi=!o.readOnly&&approvalByAi(phone)===true;
  return {hub:hubName,name,scope:pinned.scope,
    message:hubName+' → '+name+' linked'+(o.readOnly?' (read only)':'')+'.\nUse device "'+name+'"; no device = '+hubName+'.'+
      (byAi?'\nAIs connected to '+hubName+' can also approve other AIs on '+name+' · turn off: secondphone approve --by-ai off --serial '+phone.serial:'')};
}

/**
 * Undo addToHub on whichever of the two phones is plugged in.
 * @param {import('./device.js').Device|undefined} phone @param {import('./device.js').Device|undefined} hub @param {{name:string,hubName?:string}} o
 */
export function removeFromHub(phone,hub,o){
  const out={removed:[]};
  const name=o.name.toLowerCase();
  if(hub){
    const hubName=(o.hubName??hubInfo(hub).name??'sp1').toLowerCase();
    const r=call(hub,'hub_remove',{name});
    if(!r?.ok)throw new Error('The hub did not remove '+name+' ('+(r?.error??'no answer')+').');
    if(r.removed)out.removed.push(hubName+' no longer reaches '+name);
    o={...o,hubName};
  }
  if(phone){
    let hubName=o.hubName?.toLowerCase();
    if(!hubName){
      const pins=hubInfo(phone).pins??[];
      if(pins.length>1)throw new Error('Several hubs are pinned on '+phone.serial+' ('+pins.map(p=>p.name).join(', ')+'). Pass --hub-name.');
      hubName=pins[0]?.name;
    }
    if(!hubName)return out;
    const r=call(phone,'hub_unpin',{name:hubName});
    if(!r?.ok)throw new Error('The phone did not remove the hub ('+(r?.error??'no answer')+').');
    if(r.removed)out.removed.push(name+' no longer accepts '+hubName);
  }
  return out;
}

/** Names a phone answers to: a letter, then letters, digits and -, up to 16. */
export const PHONE_NAME=/^[a-z][a-z0-9-]{0,15}$/;

/** The closest valid name to what was typed, for the error message. @param {string} raw */
export function suggestName(raw){
  const s=raw.toLowerCase().replace(/[^a-z0-9-]+/g,'-').replace(/^[^a-z]+/,'').replace(/-+/g,'-').replace(/-$/,'').slice(0,16);
  return PHONE_NAME.test(s)?s:'sp2';
}

/**
 * Which plugged-in phone can be this phone's hub: another phone with SecondPhone online, never one named as a
 * main phone (mp…). Undefined when there is none.
 * @param {import('./device.js').Device[]} others the other phones over adb
 */
export function findHub(others){
  const found=[];
  for(const d of others){
    let info;
    try{info=hubInfo(d);}catch{continue;}
    if(!info.key||!info.host||/^mp/.test(info.name??''))continue;
    found.push({device:d,info});
  }
  if(found.length>1)throw new Error('Several phones could be the hub ('+found.map(f=>f.info.name??f.device.serial).join(', ')+'). Pass --hub-serial, or unplug the others.');
  return found[0];
}

/** The first free name sp2, sp3, … on a hub. @param {{remotes?:{name:string}[],name?:string}} info */
export function nextName(info){
  const used=new Set([info.name,...(info.remotes??[]).map(r=>r.name)]);
  for(let i=2;i<100;i++)if(!used.has('sp'+i))return 'sp'+i;
  throw new Error('The hub already reaches sp2 to sp99. Pass --name.');
}

/**
 * Call a phone by another name on every plugged-in phone that knows it: the phone's own name, the name a hub
 * reaches it by, the name of a hub pinned on it. Keys and addresses stay. Checks every phone first, so a name in
 * use anywhere changes nothing. @param {import('./device.js').Device[]} devices @param {string} from @param {string} to
 */
export function renamePhone(devices,from,to){
  const infos=devices.map(d=>({d,info:hubInfo(d)}));
  const names=i=>[i.name,...(i.remotes??[]).map(r=>r.name),...(i.pins??[]).map(p=>p.name)];
  for(const {d,info} of infos)if(names(info).includes(to))throw new Error(to+' is already a phone name on '+d.serial+'. Pick another name; nothing was changed.');
  const knowing=infos.filter(({info})=>names(info).includes(from));
  if(!knowing.length)throw new Error('No plugged-in phone knows '+from+'. Plug in the phone or its hub; nothing was changed.');
  const renamed=[], hosts=new Set();
  for(const {d,info} of knowing){
    const r=call(d,'hub_rename',{name:from,to});
    // A phone that answers to the default name only (it was never given one) has nothing to rename.
    if(r?.error==='not_found')continue;
    if(!r?.ok)throw new Error(d.serial+' did not rename '+from+' ('+(r?.error??'needs SecondPhone 0.4.1 or newer')+').'+
      (renamed.length?' Already renamed on '+renamed.join(', ')+': run the same command again once it is fixed.':' Nothing was changed.'));
    renamed.push(d.serial);
    // Where the renamed phone lives: its own address, or the address its hub reaches it at.
    if(info.name===from&&info.host)hosts.add(info.host);
    for(const x of info.remotes??[])if(x.name===from&&x.host)hosts.add(x.host);
  }
  if(!renamed.length)throw new Error('No plugged-in phone knows '+from+'. Plug in the phone or its hub; nothing was changed.');
  return {from,to,renamed,hosts:[...hosts]};
}
