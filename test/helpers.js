/** Build a stored (uncompressed) ZIP for tests. @param {{name:string,data?:string|Buffer,mode?:number}[]} entries @returns {Buffer} */
export function makeZip(entries) {
  const locals=[], centrals=[];
  let offset=0;
  for (const entry of entries) {
    const name=Buffer.from(entry.name);
    const data=Buffer.from(entry.data??'');
    const crc=0; // the extractor relies on the archive digest, not per-entry CRCs
    const local=Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50,0); local.writeUInt16LE(20,4);
    local.writeUInt32LE(crc,14); local.writeUInt32LE(data.length,18); local.writeUInt32LE(data.length,22);
    local.writeUInt16LE(name.length,26);
    const central=Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50,0); central.writeUInt16LE(0x031e,4); central.writeUInt16LE(20,6);
    central.writeUInt32LE(crc,16); central.writeUInt32LE(data.length,20); central.writeUInt32LE(data.length,24);
    central.writeUInt16LE(name.length,28);
    central.writeUInt32LE(((entry.mode??0o100644)<<16)>>>0,38);
    central.writeUInt32LE(offset,42);
    locals.push(local,name,data); centrals.push(central,name);
    offset+=30+name.length+data.length;
  }
  const directory=Buffer.concat(centrals);
  const end=Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50,0); end.writeUInt16LE(entries.length,8); end.writeUInt16LE(entries.length,10);
  end.writeUInt32LE(directory.length,12); end.writeUInt32LE(offset,16);
  return Buffer.concat([...locals,directory,end]);
}

import {createHash, generateKeyPairSync, sign as cryptoSign} from 'node:crypto';

/** @param {number} tag @param {...Buffer} parts */
function der(tag,...parts) {
  const body=Buffer.concat(parts);
  const length=body.length<128?[body.length]:body.length<256?[0x81,body.length]:[0x82,body.length>>8,body.length&255];
  return Buffer.concat([Buffer.from([tag,...length]),body]);
}

/** A throwaway RSA key with a self-signed certificate, made fresh for each test run. */
export function makeSigner() {
  const {privateKey,publicKey}=generateKeyPairSync('rsa',{modulusLength:2048});
  const spki=publicKey.export({type:'spki',format:'der'});
  const algorithm=der(0x30,der(0x06,Buffer.from('2a864886f70d01010b','hex')),der(0x05));
  const name=der(0x30,der(0x31,der(0x30,der(0x06,Buffer.from('550403','hex')),der(0x0c,Buffer.from('test')))));
  const validity=der(0x30,der(0x17,Buffer.from('250101000000Z')),der(0x17,Buffer.from('450101000000Z')));
  const tbs=der(0x30,der(0x02,Buffer.from([1])),algorithm,name,validity,name,spki);
  const cert=der(0x30,tbs,algorithm,der(0x03,Buffer.from([0]),cryptoSign('sha256',tbs,privateKey)));
  return {privateKey,spki,cert,sha256:createHash('sha256').update(cert).digest('hex')};
}

/** @param {Buffer} b */
const lp=b=>{const n=Buffer.alloc(4);n.writeUInt32LE(b.length);return Buffer.concat([n,b]);};
/** @param {number} v */
const u32=v=>{const n=Buffer.alloc(4);n.writeUInt32LE(v>>>0);return n;};

/** Content digest of APK Signature Scheme v2. @param {Buffer[]} sections */
function contentDigest(sections) {
  const chunks=[];
  for(const section of sections)for(let at=0;at<section.length;at+=1048576){
    const chunk=section.subarray(at,at+1048576);
    chunks.push(createHash('sha256').update(Buffer.concat([Buffer.from([0xa5]),u32(chunk.length),chunk])).digest());
  }
  return createHash('sha256').update(Buffer.concat([Buffer.from([0x5a]),u32(chunks.length),...chunks])).digest();
}

/**
 * Sign a ZIP as an APK. `blocks` lists the schemes to write; each names the key that signs and may claim another
 * certificate, so forged blocks can be built too.
 * @param {Buffer} zip
 * @param {{scheme:'v2'|'v3'|'v3.1',signers:{key:ReturnType<typeof makeSigner>,claim?:ReturnType<typeof makeSigner>}[]}[]} blocks
 */
export function signApk(zip,blocks) {
  const eocd=zip.subarray(zip.length-22), start=eocd.readUInt32LE(16);
  const contents=zip.subarray(0,start), directory=zip.subarray(start,zip.length-22);
  const digest=contentDigest([contents,directory,eocd]);
  const pairs=blocks.map(block=>{
    const v3=block.scheme!=='v2', sdk=v3?Buffer.concat([u32(24),u32(0x7fffffff)]):Buffer.alloc(0);
    const signers=block.signers.map(({key,claim})=>{
      const signed=Buffer.concat([lp(lp(Buffer.concat([u32(0x0103),lp(digest)]))),lp(lp((claim??key).cert)),sdk,lp(Buffer.alloc(0))]);
      const signature=cryptoSign('sha256',signed,key.privateKey);
      return lp(Buffer.concat([lp(signed),sdk,lp(lp(Buffer.concat([u32(0x0103),lp(signature)]))),lp((claim??key).spki)]));
    });
    const value=lp(Buffer.concat(signers));
    const id={v2:0x7109871a,v3:0xf05368c0,'v3.1':0x1b93ad61}[block.scheme];
    const head=Buffer.alloc(12); head.writeBigUInt64LE(BigInt(value.length+4)); head.writeUInt32LE(id,8);
    return Buffer.concat([head,value]);
  });
  const body=Buffer.concat(pairs), size=Buffer.alloc(8); size.writeBigUInt64LE(BigInt(body.length+24));
  const block=Buffer.concat([size,body,size,Buffer.from('APK Sig Block 42')]);
  const end=Buffer.from(eocd); end.writeUInt32LE(start+block.length,16);
  return Buffer.concat([contents,block,directory,end]);
}
