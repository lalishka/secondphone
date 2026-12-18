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
