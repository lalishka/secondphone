// Checks who signed an APK, without the Android SDK: APK Signature Scheme v2, v3 and v3.1, as documented at
// https://source.android.com/docs/security/features/apksigning/v2 and .../v3. Only Node's own crypto is used.
import {X509Certificate, constants, createHash, createPublicKey, verify} from 'node:crypto';

/** SHA-256 of the release signing certificate. The app pins the same value for its own updates (UpdateRules.RELEASE_CERT). */
export const RELEASE_CERT='e87b2d11d37119353118ec86b1f15b22dd37236969fa548594af20812290c923';

const SCHEMES=[[0x7109871a,'v2'],[0xf05368c0,'v3'],[0x1b93ad61,'v3.1']];
const PSS=constants.RSA_PKCS1_PSS_PADDING;
/** Signature algorithm id → how to check it. Every one of these uses the 1 MB chunked content digest. */
const ALGORITHMS=new Map([
  [0x0101,{hash:'sha256',padding:PSS,saltLength:32}],[0x0102,{hash:'sha512',padding:PSS,saltLength:64}],
  [0x0103,{hash:'sha256'}],[0x0104,{hash:'sha512'}],[0x0201,{hash:'sha256'}],[0x0202,{hash:'sha512'}],
]);
const INVALID='This file is not a valid APK.';

/** Reads length-prefixed fields; any read past the end means the file is malformed. */
class Reader {
  /** @param {Buffer} bytes */
  constructor(bytes){this.bytes=bytes;this.at=0;}
  get done(){return this.at===this.bytes.length;}
  u32(){
    if(this.at+4>this.bytes.length)throw new Error(INVALID);
    this.at+=4; return this.bytes.readUInt32LE(this.at-4);
  }
  /** @param {number} length */
  take(length){
    if(this.at+length>this.bytes.length)throw new Error(INVALID);
    this.at+=length; return this.bytes.subarray(this.at-length,this.at);
  }
  field(){return new Reader(this.take(this.u32()));}
  /** @returns {Reader[]} */
  list(){const inner=this.field(), items=[]; while(!inner.done)items.push(inner.field()); return items;}
}

/** @param {Buffer} apk */
function layout(apk) {
  let end=-1;
  for(let at=apk.length-22;at>=Math.max(0,apk.length-65557);at--){
    if(apk.readUInt32LE(at)===0x06054b50&&at+22+apk.readUInt16LE(at+20)===apk.length){end=at;break;}
  }
  if(end<0)throw new Error(INVALID);
  const directory=apk.readUInt32LE(end+16);
  if(directory===0xffffffff||directory+apk.readUInt32LE(end+12)!==end)throw new Error(INVALID);
  if(directory<32||apk.subarray(directory-16,directory).toString('latin1')!=='APK Sig Block 42')throw new Error('This APK has no APK signature (scheme v2 or newer).');
  const size=apk.readBigUInt64LE(directory-24);
  if(size<24n||size+8n>BigInt(directory))throw new Error(INVALID);
  const start=directory-Number(size)-8;
  if(apk.readBigUInt64LE(start)!==size)throw new Error(INVALID);
  /** @type {Map<number,Buffer>} */
  const blocks=new Map();
  for(let at=start+8;at<directory-24;){
    if(at+12>directory-24)throw new Error(INVALID);
    const length=apk.readBigUInt64LE(at);
    if(length<4n||BigInt(at)+8n+length>BigInt(directory-24))throw new Error(INVALID);
    const id=apk.readUInt32LE(at+8);
    if(blocks.has(id))throw new Error(INVALID);
    blocks.set(id,apk.subarray(at+12,at+8+Number(length)));
    at+=8+Number(length);
  }
  const eocd=Buffer.from(apk.subarray(end)); eocd.writeUInt32LE(start,16); // signed as if the block were not there
  return {blocks,sections:[apk.subarray(0,start),apk.subarray(directory,end),eocd]};
}

/** @param {Buffer[]} sections @param {string} hash */
function contentDigest(sections,hash) {
  const chunks=[], head=Buffer.alloc(5);
  for(const section of sections)for(let at=0;at<section.length;at+=1048576){
    const chunk=section.subarray(at,at+1048576);
    head[0]=0xa5; head.writeUInt32LE(chunk.length,1);
    chunks.push(createHash(hash).update(head).update(chunk).digest());
  }
  head[0]=0x5a; head.writeUInt32LE(chunks.length,1);
  return createHash(hash).update(head).update(Buffer.concat(chunks)).digest();
}

/**
 * Checks one signer block the way a phone does, and returns the SHA-256 of its certificate.
 * @param {Reader} signer @param {boolean} v3 @param {(hash:string)=>Buffer} digestOf
 */
function checkSigner(signer,v3,digestOf) {
  const signedData=signer.field();
  if(v3)signer.take(8); // min and max SDK
  const signatures=signer.list(), publicKey=signer.field().bytes;
  if(!signer.done||!signatures.length)throw new Error(INVALID);
  let key;
  try{key=createPublicKey({key:publicKey,format:'der',type:'spki'});}catch{throw new Error(INVALID);}
  const signedIds=[];
  for(const entry of signatures){
    const id=entry.u32(), algorithm=ALGORITHMS.get(id), signature=entry.field().bytes;
    if(!algorithm)throw new Error('This APK uses a signature algorithm this tool cannot check (0x'+id.toString(16)+').');
    let valid=false;
    try{valid=verify(algorithm.hash,signedData.bytes,{key,padding:algorithm.padding,saltLength:algorithm.saltLength},signature);}catch{}
    if(!valid)throw new Error('The APK signature is not valid.');
    signedIds.push(id);
  }
  const digests=signedData.list(), certificates=signedData.list();
  if(digests.length!==signedIds.length||!certificates.length)throw new Error(INVALID);
  digests.forEach((entry,index)=>{
    const id=entry.u32(), digest=entry.field().bytes;
    if(id!==signedIds[index])throw new Error(INVALID);
    if(!digest.equals(digestOf(/** @type {{hash:string}} */(ALGORITHMS.get(id)).hash)))throw new Error('The APK contents do not match its signature.');
  });
  const certificate=certificates[0].bytes;
  let certificateKey;
  try{certificateKey=new X509Certificate(certificate).publicKey.export({type:'spki',format:'der'});}catch{throw new Error(INVALID);}
  if(!certificateKey.equals(publicKey))throw new Error('The APK signing certificate does not match its public key.');
  return createHash('sha256').update(certificate).digest('hex');
}

/**
 * Verifies that every signature scheme a phone could use (v2, v3, v3.1) is validly signed by exactly one signer whose
 * certificate has the expected SHA-256. Throws with a plain reason otherwise.
 * @param {Buffer} apk @param {string} [expected] SHA-256 of the certificate, lowercase hex
 * @param {number} [sdk] Android API level of the target phone
 * @returns {{schemes:string[],certificate:string}}
 */
export function verifyApkSigner(apk,expected=RELEASE_CERT,sdk) {
  if(apk.length<22)throw new Error(INVALID);
  const {blocks,sections}=layout(apk);
  /** @type {Map<string,Buffer>} */
  const cache=new Map();
  const digestOf=(/** @type {string} */hash)=>cache.get(hash)??/** @type {Buffer} */(cache.set(hash,contentDigest(sections,hash)).get(hash));
  const schemes=[];
  for(const [id,name] of /** @type {[number,string][]} */(SCHEMES)){
    const block=blocks.get(id);
    if(!block)continue;
    const signers=new Reader(block).list();
    if(signers.length!==1)throw new Error('This APK must have exactly one signer ('+name+' has '+signers.length+').');
    if(checkSigner(signers[0],name!=='v2',digestOf)!==expected)throw new Error('This APK is not signed by the SecondPhone release key.');
    schemes.push(name);
  }
  if(!schemes.length)throw new Error('This APK has no APK signature (scheme v2 or newer).');
  if(sdk!==undefined&&sdk<28&&!schemes.includes('v2'))throw new Error('Android 8 requires an APK signature v2.');
  return {schemes,certificate:expected};
}
