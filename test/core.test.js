import test from 'node:test';
import assert from 'node:assert/strict';
import {
  parseArgs, selectDevice, mergeComponent, parseSecondPhoneLogs, certLimit, parseNotificationStatus,
  findAutomationOwners, verifyChecksum, versionCompare, planPermissions,
  isAccessibilityBound, validateMcpUrl, parseClaudeConfig, recipePrompt, afterSetup} from '../lib/core.js';

test('explicit device selection refuses missing and unauthorized devices', () => {
  const devices = 'List of devices attached\nabc\tdevice product:one\ndef\tdevice product:two\nusb\tunauthorized\n';
  assert.throws(() => selectDevice(devices), /--serial/);
  assert.equal(selectDevice(devices, 'def'), 'def');
  assert.throws(() => selectDevice(devices, 'usb'), /not allowed this computer/);
  assert.throws(() => selectDevice(devices, 'missing'), /connected/);
  assert.equal(selectDevice('List of devices attached\nabc\tdevice\n'), 'abc');
});

test('CLI arguments reject invalid values before execution', () => {
  assert.deepEqual(parseArgs(['setup', '--serial', 'abc', '--dry-run', '--no-claude']).options,
    { serial: 'abc', dryRun: true, noClaude: true });
  assert.throws(() => parseArgs(['setup','--serial']), /value/);
  assert.throws(() => parseArgs(['setup','--nuke']), /option/);
  assert.throws(() => parseArgs(['doctor','--fast']), /setup/);
  assert.deepEqual(parseArgs(['setup','--apk','/tmp/local.apk']).options,{apk:'/tmp/local.apk'});
  assert.throws(() => parseArgs(['doctor','--apk','/tmp/local.apk']), /setup/);
  assert.throws(() => parseArgs(['setup','--url','http://evil.test/mcp']), /URL/);
});

test('accessibility settings are merged idempotently without deleting another service', () => {
  const target = 'dev.sweetheart.secondphone/dev.sweetheart.secondphone.PhoneAccessibilityService';
  assert.equal(mergeComponent('com.other/.Service', target), 'com.other/.Service:' + target);
  const short = 'com.other/.Service:dev.sweetheart.secondphone/.PhoneAccessibilityService';
  assert.equal(mergeComponent(short, target), short);
  assert.equal(mergeComponent('null', target), target);
});

test('bound accessibility is distinct from enabled or binding', () => {
  const component = 'dev.sweetheart.secondphone/.PhoneAccessibilityService';
  assert.equal(isAccessibilityBound('Enabled services:{{'+component+'}}\nBound services:{}'),false);
  assert.equal(isAccessibilityBound('Bound services:{Service[label=Other, id=other/.Service]},\n Service[label=SecondPhone, id='+component+', isDefault=true]}\nEnabled services:{}'),true);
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

test('a used-up certificate limit is told with the time, and forgotten once there is a certificate', () => {
  const limited='[tsfunnel] MCP_URL=https://device.sp.log8.kr/mcp\n[tsfunnel] CERT_PROVISIONING=relay\n[tsfunnel] CERT_ERROR=certificate authority rate limit reached; retry after 2026-12-22T14:00:00Z\n';
  assert.equal(parseSecondPhoneLogs(limited).certError,'certificate authority rate limit reached; retry after 2026-12-22T14:00:00Z');
  assert.equal(parseSecondPhoneLogs(limited+'[tsfunnel] CERT_READY=relay\n').certError,undefined);
  const now=Date.parse('2026-12-22T10:30:00Z');
  const said=certLimit(parseSecondPhoneLogs(limited).certError,now);
  assert.match(said,/limit is reached/);
  assert.match(said,/in about 4 h/);
  assert.match(said,/Leave SecondPhone on/);
  assert.match(certLimit('certificate authority rate limit reached; retry after 2026-12-22T14:00:00Z',Date.parse('2026-12-23T00:00:00Z')),/in about 1 h/);
  for(const other of [undefined,'','dial tcp: i/o timeout','rate limit reached; retry after soon','rate limit reached; retry after 2026-99-99T00:00:00Z'])
    assert.equal(certLimit(other,now),undefined);
});

test('notification differentiates live and paused in English and Korean', () => {
  assert.equal(parseNotificationStatus('NotificationRecord(pkg=dev.sweetheart.secondphone id=1)\n android.text=String (중계를 통해 MCP를 서비스하고 있습니다.)').live,true);
  assert.equal(parseNotificationStatus('NotificationRecord(pkg=dev.sweetheart.secondphone id=1)\n android.text=String (Serving MCP through the relay.)').live,true);
  assert.equal(parseNotificationStatus('NotificationRecord(pkg=dev.sweetheart.secondphone id=1)\n android.text=String (Paused. Remote access is off until you resume.)').paused,true);
  assert.equal(parseNotificationStatus('NotificationRecord(pkg=other id=1)\n android.text=String (Serving MCP through the relay.)').live,false);
});

test('only known automation owners are reported, scrcpy is never killed', () => {
  const owners = findAutomationOwners('3219 app_process / com.genymobile.scrcpy.Server\n24959 app_process / com.mobilenext.mobilecli.DeviceServer --idle-timeout-ms=1\n120 app_process / com.android.commands.uiautomator.Launcher dump\n');
  assert.deepEqual(owners.map(x=>x.pid),[24959,120]);
});

test('APK checksum must match the exact requested file and downloaded bytes', () => {
  const sum='ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad';
  assert.equal(verifyChecksum(Buffer.from('abc'), sum+'  secondphone-v0.8.1.apk\n','secondphone-v0.8.1.apk'),true);
  assert.throws(()=>verifyChecksum(Buffer.from('abd'),sum+'  secondphone-v0.8.1.apk\n','secondphone-v0.8.1.apk'),/SHA256/);
  assert.throws(()=>verifyChecksum(Buffer.from('abc'),sum+'  other.apk\n','secondphone-v0.8.1.apk'),/SHA256/);
  assert.equal(versionCompare('0.10.0','0.8.1'),1);
  assert.equal(versionCompare('0.8.1','0.8.1'),0);
});

test('already granted permissions have no writes; SDK 28 omits modern permissions', () => {
  const all = {sdk:37, notifications:true, restricted:true, accessibilityEnabled:true, accessibilityMaster:true, listenerGranted:true, battery:true};
  assert.deepEqual(planPermissions(all),[]);
  const missing = {...all, sdk:28, notifications:false,restricted:false,accessibilityEnabled:false};
  assert.deepEqual(planPermissions(missing),['accessibility']);
});

test('existing Claude MCP URL is parsed without credential contents and recipe help names all recipes', () => {
  assert.deepEqual(parseClaudeConfig('secondphone:\n Scope: User config (available in all your projects)\n URL: https://device.sp.log8.kr/mcp\n'),{url:'https://device.sp.log8.kr/mcp',user:true});
  assert.throws(()=>parseClaudeConfig('secondphone:\n URL: https://evil.example/mcp?token=secret\n'),/URL/);
  for (const n of ['phone_scripts','phone_run_script']) assert.match(recipePrompt([]),new RegExp(n));
});

test('--wifi is a setup-only flag ; with it --serial names the expected phone', () => {
  assert.deepEqual(parseArgs(['setup','--wifi','--dry-run']).options,{wifi:true,dryRun:true});
  assert.throws(()=>parseArgs(['doctor','--wifi']),/setup/);
  assert.deepEqual(parseArgs(['setup','--wifi','--serial','R5TEST123']).options,{wifi:true,serial:'R5TEST123'});
  assert.throws(()=>parseArgs(['setup','--wifi','--serial','192.168.0.7:5555']),/hardware serial/);
});

test('one phone visible over USB and wireless debugging is one device; wireless serials are selectable', () => {
  const both='List of devices attached\nR5TEST123\tdevice\nadb-R5TEST123-AbCdEf._adb-tls-connect._tcp\tdevice\n';
  assert.equal(selectDevice(both),'R5TEST123');
  assert.equal(selectDevice(both,'adb-R5TEST123-AbCdEf._adb-tls-connect._tcp'),'adb-R5TEST123-AbCdEf._adb-tls-connect._tcp');
  assert.throws(()=>selectDevice(both+'adb-OTHER-zz._adb-tls-connect._tcp\tdevice\n'),/--serial/);
  assert.equal(selectDevice('List of devices attached\nadb-R5TEST123-AbCdEf._adb-tls-connect._tcp\tdevice\n'),'adb-R5TEST123-AbCdEf._adb-tls-connect._tcp');
  assert.equal(parseArgs(['doctor','--serial','[fe80::1%en0]:5555']).options.serial,'[fe80::1%en0]:5555');
});

test('the note after setup tells the user what to disconnect and what the phone still needs', () => {
  assert.match(afterSetup(false),/unplug the USB cable/);
  assert.doesNotMatch(afterSetup(false),/Wireless debugging/);
  assert.match(afterSetup(true),/turn Wireless debugging off/);
  for(const wifi of [true,false]){
    assert.match(afterSetup(wifi),/charged and connected to the internet/);
    // Android starts the app again after a reboot only once the phone has been unlocked; no timing is promised.
    assert.match(afterSetup(wifi),/After the phone restarts, unlock it once/);
    assert.doesNotMatch(afterSetup(wifi),/\d+ ?(seconds|minutes|s\b)/);
    assert.match(afterSetup(wifi),/Know the risks.*https:\/\/github\.com\/sweetheart-dev\/secondphone#know-the-risks/);
  }
});

test('no phone or an unallowed one gets the USB debugging steps, cable included', () => {
  assert.throws(() => selectDevice('List of devices attached\n'),
    e => /Build number 7 times/.test(e.message) && /Software information/.test(e.message) && /System, Developer options/.test(e.message)
      && /USB debugging/.test(e.message) && /Allow/.test(e.message) && /charge/.test(e.message) && /File transfer/.test(e.message));
  assert.throws(() => selectDevice('List of devices attached\nabc\tunauthorized\n'),
    e => /Allow USB debugging\?/.test(e.message) && /Always allow from this computer/.test(e.message) && /Revoke USB debugging authorizations/.test(e.message));
});
