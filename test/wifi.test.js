import test from 'node:test';
import assert from 'node:assert/strict';
import {newPairing, parseMdnsServices, parsePairResult, pairOverWifi, renderQr} from '../lib/wifi.js';

const GUID='adb-R5TEST123-AbCdEf';

/** Scripted adb. @param {(args:string[],options:any,log:any[])=>string|undefined} handler */
function mockAdb(handler) {
  const log=[];
  const adb=(args,options={})=>{
    log.push({args,input:options.input});
    const out=handler(args,options,log);
    if(out===undefined){ if(options.optional) return undefined; throw new Error((options.label??'adb')+' failed.'); }
    return out;
  };
  return {adb,log};
}
const quick={timeoutMs:120,pollMs:5,connectTimeoutMs:120};

test('pairing secrets are unique, random and encoded in the ADB QR format', () => {
  const a=newPairing(), b=newPairing();
  assert.match(a.service,/^secondphone-[A-Za-z0-9]{10}$/);
  assert.match(a.password,/^[A-Za-z0-9]{20}$/);
  assert.notEqual(a.service,b.service);
  assert.notEqual(a.password,b.password);
  assert.equal(a.payload,'WIFI:T:ADB;S:'+a.service+';P:'+a.password+';;');
});

test('the QR renderer returns terminal blocks, never the payload text', () => {
  const p=newPairing();
  const qr=renderQr(p.payload);
  assert.ok(qr.split('\n').length>10);
  assert.equal(qr.includes(p.password),false);
  assert.equal(qr.includes(p.service),false);
});

test('mdns service lines are parsed with IPv4 and IPv6 endpoints; unusable addresses are dropped', () => {
  const out='List of discovered mdns services\n'+
    'adb-A-x\t_adb-tls-connect._tcp\t192.168.0.7:41001\n'+
    'studio-zz\t_adb-tls-pairing._tcp\t[fe80::1%en0]:37001\n'+
    'six\t_adb-tls-pairing._tcp\tfe80::2:37002\n'+
    'none\t_adb-tls-pairing._tcp\t:0\n'+
    'zero\t_adb-tls-pairing._tcp\t0.0.0.0:37003\n'+
    'garbage line\n';
  assert.deepEqual(parseMdnsServices(out),[
    {name:'adb-A-x',type:'_adb-tls-connect._tcp',address:'192.168.0.7:41001',v4:true},
    {name:'studio-zz',type:'_adb-tls-pairing._tcp',address:'[fe80::1%en0]:37001',v4:false},
    {name:'six',type:'_adb-tls-pairing._tcp',address:'[fe80::2]:37002',v4:false},
  ]);
});

test('pair output yields the device guid only on success', () => {
  assert.equal(parsePairResult('Enter pairing code: Successfully paired to 192.168.0.7:37001 [guid='+GUID+']'),GUID);
  assert.throws(()=>parsePairResult('Enter pairing code: Failed: Wrong password or connection was dropped.'),/Pairing failed/);
  assert.throws(()=>parsePairResult('Successfully paired to 1.2.3.4:5 [guid=bad guid;rm]'),/Pairing failed/);
});

test('wifi pairing pairs only with the service that scanned this QR, passes the password on stdin and uses the paired device', async () => {
  let payload='', service='';
  const {adb,log}=mockAdb((args,options,log)=>{
    const a=args.join(' ');
    if(a==='mdns check') return 'mdns daemon version [Openscreen discovery 0.0.0]';
    if(a==='mdns services') return 'List of discovered mdns services\n'+
      'studio-other\t_adb-tls-pairing._tcp\t192.168.0.99:30000\n'+
      'adb-OTHERPHONE-zzzzzz\t_adb-tls-connect._tcp\t192.168.0.99:40000\n'+
      (log.filter(l=>l.args.join(' ')==='mdns services').length>2?service+'\t_adb-tls-pairing._tcp\t192.168.0.7:37001\n':'');
    if(a==='pair 192.168.0.7:37001') return 'Enter pairing code: Successfully paired to 192.168.0.7:37001 [guid='+GUID+']';
    if(a==='devices') return 'List of devices attached\nUSBOTHER\tdevice\n'+
      (log.some(l=>l.args[0]==='pair')?GUID+'._adb-tls-connect._tcp\tdevice\n':'');
    if(a.includes('getprop ro.serialno')) return 'R5TEST123';
    return undefined;
  });
  const progress=[];
  const serial=await pairOverWifi({adb,progress:s=>progress.push(s),showQr:p=>{payload=p; service=p.match(/S:([^;]+);/)[1];},...quick});
  assert.equal(serial,GUID+'._adb-tls-connect._tcp');
  const pair=log.filter(l=>l.args[0]==='pair');
  assert.equal(pair.length,1);
  assert.deepEqual(pair[0].args,['pair','192.168.0.7:37001']);
  const password=payload.match(/P:([^;]+);/)[1];
  assert.equal(pair[0].input,password+'\n');
  assert.equal(log.some(l=>l.args.join(' ').includes(password)),false);
  assert.equal(progress.join('\n').includes(password),false);
  assert.equal(log.some(l=>['disconnect','kill-server','connect'].includes(l.args[0])),false);
});

test('when adb does not auto-connect, the paired guid is connected by its own mdns name, including over IPv6', async () => {
  let service='';
  let connected=false;
  const {adb,log}=mockAdb(args=>{
    const a=args.join(' ');
    if(a==='mdns check') return 'ok';
    if(a==='mdns services') return service+'\t_adb-tls-pairing._tcp\t[fe80::9%en0]:37001\n'+GUID+'\t_adb-tls-connect._tcp\t192.168.0.7:41001\nadb-OTHER-q\t_adb-tls-connect._tcp\t192.168.0.8:41002\n';
    if(a==='pair [fe80::9%en0]:37001') return 'Successfully paired to [fe80::9%en0]:37001 [guid='+GUID+']';
    if(a==='connect '+GUID+'._adb-tls-connect._tcp'){connected=true; return 'connected to '+GUID+'._adb-tls-connect._tcp';}
    if(a==='devices') return 'List of devices attached\n'+(connected?GUID+'._adb-tls-connect._tcp\tdevice\n':'');
    if(a.includes('getprop ro.serialno')) return 'R5TEST123';
    return undefined;
  });
  const serial=await pairOverWifi({adb,progress:()=>{},showQr:p=>{service=p.match(/S:([^;]+);/)[1];},...quick});
  assert.equal(serial,GUID+'._adb-tls-connect._tcp');
  assert.equal(log.filter(l=>l.args[0]==='connect').length,1);
});

test('no scan before the timeout fails without pairing with another advertised phone', async () => {
  const {adb,log}=mockAdb(args=>{
    const a=args.join(' ');
    if(a==='mdns check') return 'ok';
    if(a==='mdns services') return 'studio-other\t_adb-tls-pairing._tcp\t192.168.0.99:30000\nsecondphone-0000000000\t_adb-tls-pairing._tcp\t192.168.0.98:30001\n';
    if(a==='devices') return 'List of devices attached\n';
    return undefined;
  });
  await assert.rejects(pairOverWifi({adb,progress:()=>{},showQr:()=>{},...quick}),/No phone scanned the QR code/);
  assert.equal(log.some(l=>l.args[0]==='pair'||l.args[0]==='connect'),false);
});

test('a connected transport that reports another hardware serial is refused and released', async () => {
  let service='', connected=false;
  const {adb,log}=mockAdb(args=>{
    const a=args.join(' ');
    if(a==='mdns check') return 'ok';
    if(a==='mdns services') return service+'\t_adb-tls-pairing._tcp\t192.168.0.7:37001\n'+GUID+'\t_adb-tls-connect._tcp\t192.168.0.7:41001\n';
    if(a.startsWith('pair ')) return 'Successfully paired to 192.168.0.7:37001 [guid='+GUID+']';
    if(a==='connect '+GUID+'._adb-tls-connect._tcp'){connected=true; return 'connected';}
    if(a==='devices') return 'List of devices attached\n'+(connected?GUID+'._adb-tls-connect._tcp\tdevice\n':'');
    if(a.includes('getprop ro.serialno')) return 'SOMEONEELSE';
    if(a.startsWith('disconnect ')) return 'disconnected';
    return undefined;
  });
  await assert.rejects(pairOverWifi({adb,progress:()=>{},showQr:p=>{service=p.match(/S:([^;]+);/)[1];},...quick}),/does not match/);
  assert.deepEqual(log.at(-1).args,['disconnect',GUID+'._adb-tls-connect._tcp']);
});

test('wrong password, missing mdns support, a paired device that never appears and cancellation are explicit', async () => {
  let service='';
  const base=extra=>mockAdb(args=>{
    const a=args.join(' ');
    const custom=extra(a);
    if(custom!==null) return custom;
    if(a==='mdns check') return 'ok';
    if(a==='mdns services') return service+'\t_adb-tls-pairing._tcp\t192.168.0.7:37001\n';
    if(a==='devices') return 'List of devices attached\n';
    return undefined;
  }).adb;
  const showQr=p=>{service=p.match(/S:([^;]+);/)[1];};
  await assert.rejects(pairOverWifi({adb:base(a=>a==='mdns check'?undefined:null),progress:()=>{},showQr,...quick}),/mDNS/);
  await assert.rejects(pairOverWifi({adb:base(a=>a.startsWith('pair ')?'Failed: Wrong password or connection was dropped.':null),progress:()=>{},showQr,...quick}),/Pairing failed/);
  await assert.rejects(pairOverWifi({adb:base(a=>a.startsWith('pair ')?'Successfully paired to x [guid='+GUID+']':null),progress:()=>{},showQr,...quick}),/did not come online/);
  const controller=new AbortController();
  const pending=pairOverWifi({adb:base(a=>a==='mdns services'?'':null),progress:()=>{},showQr:()=>controller.abort(),signal:controller.signal,timeoutMs:5000,pollMs:5,connectTimeoutMs:50});
  await assert.rejects(pending,/cancelled/);
});

test('a paired phone that is advertised and accepts connect but never comes online still hits the deadline', async () => {
  let service='';
  const {adb,log}=mockAdb(args=>{
    const a=args.join(' ');
    if(a==='mdns check') return 'ok';
    if(a==='mdns services') return service+'\t_adb-tls-pairing._tcp\t192.168.0.7:37001\n'+GUID+'\t_adb-tls-connect._tcp\t192.168.0.7:41001\n';
    if(a.startsWith('pair ')) return 'Successfully paired to 192.168.0.7:37001 [guid='+GUID+']';
    if(a.startsWith('connect ')) return 'failed to connect to '+GUID;
    if(a==='devices') return 'List of devices attached\n'+GUID+'._adb-tls-connect._tcp\toffline\n';
    return undefined;
  });
  const started=Date.now();
  await assert.rejects(pairOverWifi({adb,progress:()=>{},showQr:p=>{service=p.match(/S:([^;]+);/)[1];},timeoutMs:120,pollMs:5,connectTimeoutMs:60}),/did not come online/);
  assert.ok(Date.now()-started<2000);
  assert.ok(log.filter(l=>l.args[0]==='connect').length>=1);
});

test('cancelling says what really happened at each stage', async () => {
  let service='';
  const before=new AbortController();
  await assert.rejects(pairOverWifi({adb:mockAdb(args=>args.join(' ')==='mdns check'?'ok':args[0]==='mdns'?'':undefined).adb,progress:()=>{},
    showQr:()=>before.abort(),signal:before.signal,timeoutMs:5000,pollMs:5}),/cancelled before pairing\. Nothing was changed/);
  const after=new AbortController();
  const {adb}=mockAdb(args=>{
    const a=args.join(' ');
    if(a==='mdns check') return 'ok';
    if(a==='mdns services') return service+'\t_adb-tls-pairing._tcp\t192.168.0.7:37001\n';
    if(a.startsWith('pair ')){after.abort(); return 'Successfully paired to 192.168.0.7:37001 [guid='+GUID+']';}
    if(a==='devices') return 'List of devices attached\n';
    return undefined;
  });
  await assert.rejects(pairOverWifi({adb,progress:()=>{},showQr:p=>{service=p.match(/S:([^;]+);/)[1];},signal:after.signal,timeoutMs:5000,pollMs:5,connectTimeoutMs:5000}),
    /cancelled after pairing\. This computer is now in the phone's paired devices.*Forget/s);
});

test('with an expected hardware serial, a QR scanned by another phone is refused before pairing', async () => {
  let service='';
  const services=pairingIp=>()=>service+'\t_adb-tls-pairing._tcp\t'+pairingIp+':37001\n'+
    'adb-R5TEST123-AbCdEf\t_adb-tls-connect._tcp\t192.168.0.7:41001\nadb-OTHERPHONE-zzzzzz\t_adb-tls-connect._tcp\t192.168.0.99:40000\n';
  const make=(list,guid)=>mockAdb(args=>{
    const a=args.join(' ');
    if(a==='mdns check') return 'ok';
    if(a==='mdns services') return list();
    if(a.startsWith('pair ')) return 'Successfully paired to x [guid='+guid+']';
    if(a==='devices') return 'List of devices attached\n'+guid+'._adb-tls-connect._tcp\tdevice\n';
    if(a.includes('getprop ro.serialno')) return guid.split('-')[1];
    return undefined;
  });
  const showQr=p=>{service=p.match(/S:([^;]+);/)[1];};
  const wrong=make(services('192.168.0.99'),'adb-OTHERPHONE-zzzzzz');
  await assert.rejects(pairOverWifi({adb:wrong.adb,progress:()=>{},showQr,expectSerial:'R5TEST123',...quick}),/another phone.*R5TEST123.*Nothing was paired/s);
  assert.equal(wrong.log.some(l=>l.args[0]==='pair'),false);
  const right=make(services('192.168.0.7'),GUID);
  assert.equal(await pairOverWifi({adb:right.adb,progress:()=>{},showQr,expectSerial:'R5TEST123',...quick}),GUID+'._adb-tls-connect._tcp');
  const lying=make(services('192.168.0.7'),'adb-OTHERPHONE-zzzzzz');
  await assert.rejects(pairOverWifi({adb:lying.adb,progress:()=>{},showQr,expectSerial:'R5TEST123',...quick}),/does not match/);
});
