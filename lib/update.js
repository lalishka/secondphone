// `secondphone update`: move a phone to the latest release over the cable, after the
// computer checked both keys (the APK signer and the owner's approval, docs/updates.md),
// and set how the phone updates itself. Only the adb shell reaches the provider used here.
import {createHash} from 'node:crypto';
import {allowBackground} from './background.js';
import {APPROVAL_FILE, APPROVAL_KEYS, checkApproved, readApproval, rememberApproval} from './approval.js';
import {PKG, VERSION, verifyChecksum, versionCompare} from './core.js';
import {installBytes} from './device.js';
import {allowRestore} from './restore.js';

export const UPDATE_URI='content://'+PKG+'.update';
export const MODES=['auto','notify','off'];
const REPO='https://github.com/sweetheart-dev/secondphone/releases/';

/** @typedef {import('./device.js').Device} Device */
/** @typedef {{fetch?:typeof fetch,keys?:Record<string,string>,now?:()=>number,install?:(d:Device,bytes:Buffer,name:string)=>void}} Deps */

/** @param {Device} d @param {string} method @param {string} [arg] */
function call(d,method,arg){
  const reply=d.shell(['content','call','--user',d.user,'--uri',UPDATE_URI,'--method',method,...(arg?['--arg',arg]:[])],{optional:true,label:'SecondPhone updates'})??'';
  const body=reply.match(/^Result: Bundle\[\{(.*)\}\]$/s)?.[1];
  if(body===undefined)throw new Error('This phone does not answer update settings over adb: it needs SecondPhone 0.4.0 or newer.');
  /** @type {Record<string,string>} */
  const out={};
  for(const part of body.split(', ')){const [k,...v]=part.split('=');out[k]=v.join('=');}
  return out;
}

/** The version of SecondPhone on the phone, or undefined. @param {Device} d */
const phoneVersion=d=>(d.shell(['dumpsys','package',PKG],{optional:true})??'').match(/\bversionName=([^\s]+)/)?.[1];

/**
 * Sets how the phone updates itself (mode) and whether its hub may start an update (hub).
 * @param {Device} d @param {{mode?:string,hub?:string}} o
 */
export function setUpdates(d,o){
  if(o.mode!==undefined&&!MODES.includes(o.mode))throw new Error('Updates are auto, notify or off.');
  if(o.hub!==undefined&&!['on','off'].includes(o.hub))throw new Error('Hub updates are on or off.');
  let r;
  if(o.mode)r=call(d,'mode',o.mode);
  if(o.mode&&o.mode!=='off')allowInstalls(d);
  if(o.hub)r=call(d,'hub',o.hub);
  r??=call(d,'status');
  return {mode:r.mode,hub:r.hub==='true',version:r.version,lastUpdatedAt:Number(r.last_updated_at)||0};
}

/** The phone installs its own updates only with Android's "install unknown apps" for SecondPhone. @param {Device} d */
export function allowInstalls(d){
  const now=d.shell(['appops','get','--user',d.user,PKG,'REQUEST_INSTALL_PACKAGES'],{optional:true})??'';
  if(!/REQUEST_INSTALL_PACKAGES: allow/.test(now))d.shell(['appops','set','--user',d.user,PKG,'REQUEST_INSTALL_PACKAGES','allow'],{label:'Allow SecondPhone to install its updates'});
}

/** @param {typeof fetch} f @param {string} url @param {string} type */
async function get(f,url,type){
  let res;
  try{res=await f(url,{headers:{'User-Agent':'secondphone/'+VERSION,'Accept':type},signal:AbortSignal.timeout(90000)});}
  catch{throw new Error('Could not reach GitHub.');}
  if(!res.ok)throw new Error('GitHub download failed (HTTP '+res.status+').');
  return res;
}

/**
 * The latest release and the owner's approval of it, checked (signature, fields).
 * @param {Deps} deps
 */
export async function latestApproved(deps={}){
  const f=deps.fetch??globalThis.fetch;
  const data=await (await get(f,'https://api.github.com/repos/sweetheart-dev/secondphone/releases/latest','application/vnd.github+json')).json();
  if(!/^v\d+\.\d+\.\d+$/.test(data.tag_name??''))throw new Error('Could not identify a stable release.');
  const tag=data.tag_name, url=name=>REPO+'download/'+tag+'/'+name;
  const has=name=>data.assets?.some(a=>a.name===name&&a.browser_download_url===url(name));
  const apkName='secondphone-'+tag+'.apk';
  for(const name of [apkName,'SHA256SUMS.txt'])if(!has(name))throw new Error('Missing official release asset: '+name);
  let approval;
  if(has(APPROVAL_FILE)){
    const text=await (await get(f,url(APPROVAL_FILE),'application/octet-stream')).text();
    approval=readApproval(text,{keys:deps.keys??APPROVAL_KEYS});
    if(approval.version!==tag.slice(1))throw new Error('The approval is for '+approval.version+', not '+tag.slice(1)+'.');
  }
  return {version:tag.slice(1),apkName,apkUrl:url(apkName),sumsUrl:url('SHA256SUMS.txt'),approval};
}

/**
 * Checks for, or installs, the latest approved release on the phone. A person runs this,
 * so it does not wait for the approval's not_before; halt and expiry still stop it.
 * @param {Device} d @param {{check?:boolean}} o @param {Deps} deps
 */
/** Grants CALL_PHONE when the installed app asks for it. @param {{shell:Function,user:string}} d @returns {boolean|undefined} */
function grantCalls(d){
  const PKG='dev.sweetheart.secondphone', granted=/android\.permission\.CALL_PHONE:\s*granted=true/;
  const dump=()=>d.shell(['dumpsys','package',PKG],{optional:true})??'';
  if(!dump().includes('android.permission.CALL_PHONE'))return undefined;
  if(granted.test(dump()))return true;
  d.shell(['pm','grant','--user',d.user,PKG,'android.permission.CALL_PHONE'],{optional:true});
  return granted.test(dump());
}

/** What only the cable can give, the same as setup gives it: a phone that updated by itself gets it the next time it is plugged in. @param {Device} d */
function cableGrants(d){
  const callsGranted=grantCalls(d), restore=allowRestore(d);
  const background=allowBackground(d,Number(d.shell(['getprop','ro.build.version.sdk'],{optional:true})));
  return {...(callsGranted===undefined?{}:{callsGranted}),...(restore===undefined?{}:{restore}),background};
}

export async function updatePhone(d,o,deps={}){
  const f=deps.fetch??globalThis.fetch, now=(deps.now??(()=>Math.floor(Date.now()/1000)))();
  const current=phoneVersion(d);
  if(!current)throw new Error('SecondPhone is not installed on '+d.serial+'. Run secondphone setup.');
  const latest=await latestApproved(deps);
  const newer=versionCompare(latest.version,current)>0;
  const p=latest.approval;
  const approved=Boolean(p&&!p.halt&&now<p.expires);
  const base={serial:d.serial,phone:current,latest:latest.version,newer,approved,notes:p?.notes??[],
    notBefore:p?.not_before,halted:Boolean(p?.halt)};
  if(o.check)return {...base,updated:false};
  if(!newer)return {...base,updated:false,...cableGrants(d)};
  if(!p)throw new Error('SecondPhone '+latest.version+' has no owner approval yet, so it is not installed. Try again later.');
  const [apkRes,sumsRes]=await Promise.all([get(f,latest.apkUrl,'application/octet-stream'),get(f,latest.sumsUrl,'text/plain')]);
  const bytes=Buffer.from(await apkRes.arrayBuffer());
  verifyChecksum(bytes,await sumsRes.text(),latest.apkName);
  checkApproved(p,latest.version,bytes,{now});
  rememberApproval(p,deps.seenFile);
  // The phone stops taking screen work first; it refuses while an agent holds the screen or it is paused.
  if(call(d,'begin').ok!=='true')throw new Error('An agent is working on the phone, or it is paused. Nothing was installed; try again in a few minutes.');
  try{(deps.install??installBytes)(d,bytes,latest.apkName);}
  catch(error){try{call(d,'end');}catch{}throw error;}
  const after=phoneVersion(d);
  if(after!==latest.version)throw new Error('The phone has '+(after??'nothing')+' after the install, not '+latest.version+'.');
  return {...base,updated:true,version:after,sha256:createHash('sha256').update(bytes).digest('hex'),...cableGrants(d)};
}
