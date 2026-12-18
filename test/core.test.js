import test from 'node:test';
import assert from 'node:assert/strict';
import {
  parseArgs, selectDevice, mergeComponent, parseDroidPodLogs, parseNotificationStatus,
  findAutomationOwners, verifyChecksum, versionCompare, planPermissions,
  isAccessibilityBound, validateMcpUrl, parseClaudeConfig, recipePrompt
} from '../lib/core.js';

test('explicit device selection refuses missing and unauthorized devices', () => {
  const devices = 'List of devices attached\nabc\tdevice product:one\ndef\tdevice product:two\nusb\tunauthorized\n';
  assert.throws(() => selectDevice(devices), /--serial/);
  assert.equal(selectDevice(devices, 'def'), 'def');
  assert.throws(() => selectDevice(devices, 'usb'), /unauthorized/);
  assert.throws(() => selectDevice(devices, 'missing'), /연결/);
  assert.equal(selectDevice('List of devices attached\nabc\tdevice\n'), 'abc');
});

test('CLI arguments reject invalid values before execution', () => {
  assert.deepEqual(parseArgs(['setup', '--serial', 'abc', '--dry-run', '--no-claude']).options,
    { serial: 'abc', dryRun: true, noClaude: true });
  assert.throws(() => parseArgs(['setup','--serial']), /값/);
  assert.throws(() => parseArgs(['setup','--nuke']), /옵션/);
  assert.throws(() => parseArgs(['doctor','--fast']), /setup/);
  assert.throws(() => parseArgs(['setup','--url','https://evil.test/mcp']), /URL/);
});

test('accessibility settings are merged idempotently without deleting another service', () => {
  const target = 'me.hyunseob.droidpod/me.hyunseob.droidpod.PhoneAccessibilityService';
  assert.equal(mergeComponent('com.other/.Service', target), 'com.other/.Service:' + target);
  const short = 'com.other/.Service:me.hyunseob.droidpod/.PhoneAccessibilityService';
  assert.equal(mergeComponent(short, target), short);
  assert.equal(mergeComponent('null', target), target);
});

test('bound accessibility is distinct from enabled or binding', () => {
  const component = 'me.hyunseob.droidpod/.PhoneAccessibilityService';
  assert.equal(isAccessibilityBound('Enabled services:{{'+component+'}}\nBound services:{}'),false);
  assert.equal(isAccessibilityBound('Bound services:{Service[label=DroidPod, id='+component+', isDefault=true]}'),true);
});

test('log extraction validates the origin and never exposes login code to public diagnostics', () => {
  const log = '[tsfunnel] MCP_URL=https://phone.example.ts.net/mcp\n[tsfunnel] TS_LOGIN_URL=https://login.tailscale.com/a/sensitive\n[tsfunnel] READY Funnel listening\n';
  const events = parseDroidPodLogs(log);
  assert.equal(events.mcpUrl, 'https://phone.example.ts.net/mcp');
  assert.equal(events.loginUrl.startsWith('https://login.tailscale.com/'),true);
  assert.equal(events.ready,true);
  assert.equal(parseDroidPodLogs('[tsfunnel] MCP_URL=https://evil.example/mcp\n').mcpUrl,undefined);
  assert.equal(parseDroidPodLogs('[tsfunnel] TS_LOGIN_URL=https://login.tailscale.com.evil.test/a/x').loginUrl,undefined);
  assert.equal(parseDroidPodLogs(log+'[tsfunnel] TS_OFFLINE=needs_login\n').ready,false);
  assert.throws(() => validateMcpUrl('https://phone.example.ts.net/mcp?token=secret'), /URL/);
});

test('notification differentiates live and paused in English and Korean', () => {
  assert.equal(parseNotificationStatus('NotificationRecord(pkg=me.hyunseob.droidpod id=1)\n android.text=String (Tailscale Funnel로 MCP를 서비스하고 있습니다.)').live,true);
  assert.equal(parseNotificationStatus('NotificationRecord(pkg=me.hyunseob.droidpod id=1)\n android.text=String (Paused. Remote access is off until you resume.)').paused,true);
  assert.equal(parseNotificationStatus('NotificationRecord(pkg=other id=1)\n android.text=String (Serving MCP over Tailscale Funnel.)').live,false);
});

test('only known automation owners are reported, scrcpy is never killed', () => {
  const owners = findAutomationOwners('3219 app_process / com.genymobile.scrcpy.Server\n24959 app_process / com.mobilenext.mobilecli.DeviceServer --idle-timeout-ms=1\n120 app_process / com.android.commands.uiautomator.Launcher dump\n');
  assert.deepEqual(owners.map(x=>x.pid),[24959,120]);
});

test('APK checksum must match the exact requested file and downloaded bytes', () => {
  const sum='ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad';
  assert.equal(verifyChecksum(Buffer.from('abc'), sum+'  droidpod-v0.8.1.apk\n','droidpod-v0.8.1.apk'),true);
  assert.throws(()=>verifyChecksum(Buffer.from('abd'),sum+'  droidpod-v0.8.1.apk\n','droidpod-v0.8.1.apk'),/SHA256/);
  assert.throws(()=>verifyChecksum(Buffer.from('abc'),sum+'  other.apk\n','droidpod-v0.8.1.apk'),/SHA256/);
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
  assert.deepEqual(parseClaudeConfig('droidpod:\n Scope: User config (available in all your projects)\n URL: https://phone.example.ts.net/mcp\n'),{url:'https://phone.example.ts.net/mcp',user:true});
  assert.throws(()=>parseClaudeConfig('droidpod:\n URL: https://evil.example/mcp\n'),/URL/);
  for (const n of ['kakao_send','kakao_read','open_url_in_app','phone_scripts','phone_run_script']) assert.match(recipePrompt(),new RegExp(n));
});
