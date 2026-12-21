// The second key of a release ("key 2"): the owner's approval, signed outside CI.
// docs/updates.md says why and how. The app checks the same file the same way
// (Approval.java); keep the two in step.
import {createHash, createPublicKey, verify} from 'node:crypto';
import {existsSync, mkdirSync, readFileSync, writeFileSync} from 'node:fs';
import {homedir} from 'node:os';
import {dirname, join} from 'node:path';

export const APPROVAL_FILE='secondphone-approval.json';
/** Signed bytes are this prefix and the payload, so a signature made for anything else never fits. */
export const DOMAIN='secondphone-approval-v1\n';
/**
 * Public keys that may approve a release, by id: raw Ed25519, base64. The app pins
 * the same list (UpdateRules.APPROVAL_KEYS). A new key comes in an app update approved
 * by a key on this list; a key taken off it never comes back.
 */
export const APPROVAL_KEYS=Object.freeze({
  k1:'VoZ8hLwh8vLrMkvrGBqBIYEGu+OWKLlG7L+X86FaSw4=',
});
export const PACKAGE='dev.sweetheart.secondphone';
const VERSION_RE=/^\d{1,6}\.\d{1,6}\.\d{1,6}$/;
const HEX64=/^[0-9a-f]{64}$/;
const MAX_FILE=16*1024;

/** @param {string} b64 raw 32-byte Ed25519 public key */
export function publicKeyObject(b64){
  const raw=Buffer.from(b64,'base64');
  if(raw.length!==32)throw new Error('An approval key is 32 bytes.');
  // SubjectPublicKeyInfo for Ed25519 is a fixed 12-byte prefix and the raw key.
  return createPublicKey({key:Buffer.concat([Buffer.from('302a300506032b6570032100','hex'),raw]),format:'der',type:'spki'});
}

/** The bytes a key signs for this payload. @param {Buffer} payload */
export const signedBytes=payload=>Buffer.concat([Buffer.from(DOMAIN,'utf8'),payload]);

/**
 * Checks an approval file and returns its payload. Throws with a plain reason when
 * anything is off: a key not on the list, a bad signature, another package, a
 * malformed field.
 * @param {string|Buffer} text @param {{keys?:Record<string,string>}} [options]
 */
export function readApproval(text,options={}){
  const keys=options.keys??APPROVAL_KEYS;
  const raw=Buffer.isBuffer(text)?text:Buffer.from(String(text),'utf8');
  if(raw.length>MAX_FILE)throw new Error('The approval file is too large.');
  let outer;
  try{outer=JSON.parse(raw.toString('utf8'));}catch{throw new Error('The approval file is not JSON.');}
  if(!outer||outer.format!==1||typeof outer.key!=='string'||typeof outer.payload!=='string'||typeof outer.signature!=='string'){
    throw new Error('The approval file has an unknown shape.');
  }
  const pub=Object.hasOwn(keys,outer.key)?keys[outer.key]:undefined;
  if(!pub)throw new Error('The approval is signed with a key this version does not know ('+outer.key+').');
  const payload=Buffer.from(outer.payload,'base64');
  const signature=Buffer.from(outer.signature,'base64');
  if(signature.length!==64||!verify(null,signedBytes(payload),publicKeyObject(pub),signature)){
    throw new Error('The approval signature does not match.');
  }
  let p;
  try{p=JSON.parse(payload.toString('utf8'));}catch{throw new Error('The approved payload is not JSON.');}
  const int=v=>Number.isSafeInteger(v)&&v>0;
  if(!p||p.format!==1||p.package!==PACKAGE)throw new Error('The approval is not for SecondPhone.');
  if(!VERSION_RE.test(p.version??'')||!int(p.version_code)||!int(p.serial)||!int(p.not_before)||!int(p.expires)||typeof p.halt!=='boolean'){
    throw new Error('The approval has a malformed field.');
  }
  if(!p.apk||typeof p.apk!=='object'||!Object.values(p.apk).every(v=>HEX64.test(v))||!HEX64.test(p.apk['arm64-v8a']??'')){
    throw new Error('The approval has no APK checksum.');
  }
  if(p.npm!==undefined&&!VERSION_RE.test(p.npm))throw new Error('The approval has a malformed field.');
  if(!Array.isArray(p.notes)||p.notes.length>3||!p.notes.every(n=>typeof n==='string'&&n.length<=200)){
    throw new Error('The approval has a malformed field.');
  }
  return {...p,key:outer.key};
}

/**
 * Whether an approved payload lets this exact APK be installed now.
 * @param {ReturnType<typeof readApproval>} p @param {string} version @param {Buffer} apk @param {{now?:number,abi?:string}} [options] now in seconds
 */
export function checkApproved(p,version,apk,options={}){
  const now=options.now??Math.floor(Date.now()/1000);
  if(p.halt)throw new Error('Updates are halted by the owner (the approval says halt).');
  if(now>=p.expires)throw new Error('The approval has expired.');
  if(p.version!==version)throw new Error('The approval is for '+p.version+', not '+version+'.');
  const want=p.apk[options.abi??'arm64-v8a'];
  const got=createHash('sha256').update(apk).digest('hex');
  if(want!==got)throw new Error('This APK is not the one the owner approved.');
}

/** Where this computer keeps the newest approval it has used. */
export const SEEN_FILE=()=>join(process.env.XDG_CONFIG_HOME||join(homedir(),'.config'),'secondphone','approval-seen.json');

/**
 * Refuse an approval older than one this computer already used, or a different
 * payload under a serial already seen, as the app does: a halted release cannot
 * be brought back by re-uploading its earlier approval. Then remember it.
 * @param {ReturnType<typeof readApproval>} p @param {string} [file]
 */
export function rememberApproval(p,file=SEEN_FILE()){
  const {key,...payload}=p;
  const sha=createHash('sha256').update(JSON.stringify(payload)).digest('hex');
  let seen={serial:0,sha:''};
  try{if(existsSync(file))seen=JSON.parse(readFileSync(file,'utf8'));}catch{}
  if(p.serial<seen.serial)throw new Error('This is an older approval than one already used here (serial '+p.serial+' < '+seen.serial+'). Not installing.');
  if(p.serial===seen.serial&&sha!==seen.sha)throw new Error('This is another approval under a serial already used here. Not installing.');
  mkdirSync(dirname(file),{recursive:true,mode:0o700});
  writeFileSync(file,JSON.stringify({serial:p.serial,sha}),{mode:0o600});
}
