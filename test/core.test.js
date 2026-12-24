import test from 'node:test';
import assert from 'node:assert/strict';
import {parseArgs, selectDevice, mergeComponent, parseSecondPhoneLogs, parseNotificationStatus, verifyChecksum, versionCompare, validateMcpUrl} from '../lib/core.js';

test('explicit device selection refuses missing and unauthorized devices', () => {
  const devices = 'List of devices attached\nabc\tdevice product:one\ndef\tdevice product:two\nusb\tunauthorized\n';
  assert.throws(() => selectDevice(devices), /--serial/);
  assert.equal(selectDevice(devices, 'def'), 'def');
  assert.throws(() => selectDevice(devices, 'usb'), /not allowed this computer/);
  assert.throws(() => selectDevice(devices, 'missing'), /connected/);
  assert.equal(selectDevice('List of devices attached\nabc\tdevice\n'), 'abc');
});

test('accessibility settings are merged idempotently without deleting another service', () => {
  const target = 'dev.sweetheart.secondphone/dev.sweetheart.secondphone.PhoneAccessibilityService';
  assert.equal(mergeComponent('com.other/.Service', target), 'com.other/.Service:' + target);
  const short = 'com.other/.Service:dev.sweetheart.secondphone/.PhoneAccessibilityService';
  assert.equal(mergeComponent(short, target), short);
  assert.equal(mergeComponent('null', target), target);
});

test('relay events track readiness and accept self-hosted HTTPS URLs without credentials', () => {
  const log = '[tsfunnel] RELAY_CONNECTING\n[tsfunnel] RELAY_ONLINE\n[tsfunnel] PUBLIC_BASE=https://device.sp.log8.kr\n[tsfunnel] RELAY_READY\n';
  const events = parseSecondPhoneLogs(log);
  assert.equal(events.mcpUrl, 'https://device.sp.log8.kr/mcp');
  assert.equal(events.ready,true);
  assert.equal(parseSecondPhoneLogs(log+'[tsfunnel] RELAY_OFFLINE\n').ready,false);
  assert.equal(parseSecondPhoneLogs('[tsfunnel] MCP_URL=https://device.example.com/mcp\n').mcpUrl,'https://device.example.com/mcp');
  assert.equal(parseSecondPhoneLogs('[tsfunnel] MCP_URL=https://device.example.com/mcp?token=secret\n').mcpUrl,undefined);
  assert.throws(() => validateMcpUrl('https://device.sp.log8.kr/mcp?token=secret'), /URL/);
});

test('notification differentiates live and paused in English and Korean', () => {
  assert.equal(parseNotificationStatus('NotificationRecord(0x0b1c2d3e: pkg=dev.sweetheart.secondphone user=UserHandle{0} id=1 tag=null)\n android.text=String (중계를 통해 MCP를 서비스하고 있습니다.)').live,true);
  assert.equal(parseNotificationStatus('NotificationRecord(0x0b1c2d3e: pkg=dev.sweetheart.secondphone user=UserHandle{0} id=1 tag=null)\n android.text=String (Serving MCP through the relay.)').live,true);
  assert.equal(parseNotificationStatus('NotificationRecord(0x0b1c2d3e: pkg=dev.sweetheart.secondphone user=UserHandle{0} id=1 tag=null)\n android.text=String (Paused. Remote access is off until you resume.)').paused,true);
  assert.equal(parseNotificationStatus('NotificationRecord(0x0b1c2d3e: pkg=other user=UserHandle{0} id=1 tag=null)\n android.text=String (Serving MCP through the relay.)').live,false);
});

test('only the status notification says whether the phone is paused', () => {
  const record=(id,channel,text)=>'    NotificationRecord(0x0b1c2d3e: pkg=dev.sweetheart.secondphone user=UserHandle{0} id='+id+' tag=null importance=3 key=0|dev.sweetheart.secondphone|'+id+'|null|10234: Notification(channel='+channel+'))\n      android.text=String ('+text+')\n';
  const live='Serving MCP through the relay.', off='Paused. Remote access is off.';
  const status=text=>record(1,'droidpod_channel',text), notice=record(8,'droidpod_paused','Press Resume to let the AI use the phone again.'), other=record(12,'droidpod_alerts',off);
  for(const input of [notice+status(live)+other,status(live)+notice,other+status(live)]){
    assert.deepEqual(parseNotificationStatus(input),{live:true,paused:false,mode:'Relay'});
  }
  for(const input of [notice+status(off),status(off)+notice,status(off)])assert.equal(parseNotificationStatus(input).paused,true);
  // The owner turned the everyday notification off: the other one is there only while paused.
  assert.deepEqual(parseNotificationStatus(notice+other),{live:false,paused:true,mode:undefined});
  assert.equal(parseNotificationStatus(other).paused,false);
  // Only one that is up, for this user, from this very app.
  const list='  Notification List:\n', queue='  Enqueued Notification List:\n';
  assert.equal(parseNotificationStatus(list+notice).paused,true);
  assert.equal(parseNotificationStatus(list+other+queue+notice).paused,false);
  assert.equal(parseNotificationStatus(queue+notice+list+other).paused,false);
  const work=notice.replace('UserHandle{0}','UserHandle{10}');
  assert.equal(parseNotificationStatus(list+work).paused,false);
  assert.equal(parseNotificationStatus(list+work,'10').paused,true);
  assert.equal(parseNotificationStatus(list+notice,'10').paused,false);
  assert.equal(parseNotificationStatus(list+notice.replaceAll('sweetheart.secondphone','sweetheart.secondphone.debug')).paused,false);
  // A text of several lines can look like a title of Android's own.
  const lines=one=>'    NotificationRecord(0x0b1c2d3f: pkg=com.example.notes user=UserHandle{0} id=3 tag=null importance=3)\n      android.text=String ('+one+')\n';
  assert.equal(parseNotificationStatus(list+lines('Milk\n  Apples\n  Bread')+notice).paused,true);
  // The same goes for the status notification.
  const one=(who,body,pkg='dev.sweetheart.secondphone')=>'    NotificationRecord(0x0b1c2d3e: pkg='+pkg+' user=UserHandle{'+who+'} id=1 tag=null importance=2)\n      android.text=String ('+body+')\n';
  assert.deepEqual(parseNotificationStatus(list+one(10,live)+notice),{live:false,paused:true,mode:undefined});
  assert.deepEqual(parseNotificationStatus(list+one(0,live)+one(10,off)),{live:true,paused:false,mode:'Relay'});
  assert.equal(parseNotificationStatus(list+one(0,live,'dev.sweetheart.secondphone.debug')+notice).paused,true);
  assert.equal(parseNotificationStatus(list+notice+queue+one(0,live)).paused,true);
  assert.equal(parseNotificationStatus(list+one(0,live)+queue+one(0,off)).live,true);
  assert.equal(parseNotificationStatus((list+one(0,live)+queue+one(0,off)).replaceAll('\n','\r\n')).live,true);
});

test('APK checksum must match the exact requested file and downloaded bytes', () => {
  const sum='ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad';
  assert.equal(verifyChecksum(Buffer.from('abc'), sum+'  secondphone-v0.8.1.apk\n','secondphone-v0.8.1.apk'),true);
  assert.throws(()=>verifyChecksum(Buffer.from('abd'),sum+'  secondphone-v0.8.1.apk\n','secondphone-v0.8.1.apk'),/SHA256/);
  assert.throws(()=>verifyChecksum(Buffer.from('abc'),sum+'  other.apk\n','secondphone-v0.8.1.apk'),/SHA256/);
  assert.equal(versionCompare('0.10.0','0.8.1'),1);
  assert.equal(versionCompare('0.8.1','0.8.1'),0);
});

test('one phone visible over USB and wireless debugging is one device; wireless serials are selectable', () => {
  const both='List of devices attached\nR5TEST123\tdevice\nadb-R5TEST123-AbCdEf._adb-tls-connect._tcp\tdevice\n';
  assert.equal(selectDevice(both),'R5TEST123');
  assert.equal(selectDevice(both,'adb-R5TEST123-AbCdEf._adb-tls-connect._tcp'),'adb-R5TEST123-AbCdEf._adb-tls-connect._tcp');
  assert.throws(()=>selectDevice(both+'adb-OTHER-zz._adb-tls-connect._tcp\tdevice\n'),/--serial/);
  assert.equal(selectDevice('List of devices attached\nadb-R5TEST123-AbCdEf._adb-tls-connect._tcp\tdevice\n'),'adb-R5TEST123-AbCdEf._adb-tls-connect._tcp');
  assert.equal(parseArgs(['doctor','--serial','[fe80::1%en0]:5555']).options.serial,'[fe80::1%en0]:5555');
});
