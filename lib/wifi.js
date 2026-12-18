import {randomInt} from 'node:crypto';
import {setTimeout as delay} from 'node:timers/promises';
import qrcode from 'qrcode-terminal';

const PAIRING = '_adb-tls-pairing._tcp';
const CONNECT = '_adb-tls-connect._tcp';
const ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789';

export const WIFI_PLAN = [
  'Show a one-time QR code in this terminal (a fresh random service name and password; neither is printed as text)',
  'Wait for you to scan it on the phone: Settings > Developer options > Wireless debugging > Pair device with QR code (Android 11 or newer, same Wi-Fi network)',
  'Pair only with the ' + PAIRING + ' mDNS service that carries this QR code\'s name, then connect to that same phone\'s ' + CONNECT + ' service',
];

const PAIRED_NOTE = 'This computer is now in the phone\'s paired devices. To undo that, open Wireless debugging on the phone and choose Forget for this computer.';

/** @param {number} length */
const random = length => Array.from({length}, () => ALPHABET[randomInt(ALPHABET.length)]).join('');

/** One-time pairing secret in the format Android's "Pair device with QR code" scanner reads. */
export function newPairing() {
  const service = 'secondphone-' + random(10), password = random(20);
  return {service, password, payload: 'WIFI:T:ADB;S:' + service + ';P:' + password + ';;'};
}

/** @param {string} payload @returns {string} */
export function renderQr(payload) {
  let out = '';
  qrcode.generate(payload, {small: true}, text => { out = text; });
  return out;
}

/** Parse `adb mdns services`. @param {string} output @returns {{name:string,type:string,address:string,v4:boolean}[]} */
export function parseMdnsServices(output) {
  const services = [];
  for (const line of output.split(/\r?\n/)) {
    const fields = line.split('\t');
    if (fields.length !== 3 || !/^_adb[a-z-]*\._tcp$/.test(fields[1])) continue;
    const [name, type, endpoint] = fields.map(f => f.trim());
    const v4 = endpoint.match(/^(\d{1,3}(?:\.\d{1,3}){3}):(\d{1,5})$/);
    const v6 = endpoint.match(/^\[([0-9A-Fa-f:.]+(?:%[A-Za-z0-9._-]+)?)\]:(\d{1,5})$/) ?? endpoint.match(/^([0-9A-Fa-f:]*:[0-9A-Fa-f:]*):(\d{1,5})$/);
    if (v4 && v4[1] !== '0.0.0.0' && Number(v4[2]) > 0) services.push({name, type, address: endpoint, v4: true});
    else if (!v4 && v6 && Number(v6[2]) > 0) services.push({name, type, address: '[' + v6[1] + ']:' + v6[2], v4: false});
  }
  return services;
}

/** @param {string} output @returns {string} the paired device's guid, which is also its connect service name */
export function parsePairResult(output) {
  const guid = output.match(/Successfully paired to \S+ \[guid=(adb-[A-Za-z0-9._-]+)\]/)?.[1];
  if (!guid) throw new Error('Pairing failed. Close the QR screen on the phone, open "Pair device with QR code" again and rerun setup --wifi.');
  return guid;
}

/** @param {string} output @param {string} guid @returns {string|undefined} serial of the online transport that belongs to guid */
function onlineSerial(output, guid) {
  for (const line of output.split(/\r?\n/)) {
    const match = line.match(/^(\S+)\s+device\b/);
    if (match && (match[1] === guid || match[1].startsWith(guid + '.'))) return match[1];
  }
  return undefined;
}

/**
 * Pair with the phone that scans the QR code and return the serial of its wireless transport.
 * Other devices and existing connections are left alone.
 * @param {{adb:(args:string[],options?:{optional?:boolean,timeout?:number,label?:string,input?:string})=>string|undefined,
 *   progress:(s:string)=>void,showQr:(payload:string)=>void,signal?:AbortSignal,expectSerial?:string,timeoutMs?:number,pollMs?:number,connectTimeoutMs?:number}} o
 * @returns {Promise<string>}
 */
export async function pairOverWifi(o) {
  const pollMs = o.pollMs ?? 1000;
  let paired = false;
  const wait = async () => {
    try { await delay(pollMs, undefined, {signal: o.signal}); } catch {}
    if (o.signal?.aborted) throw new Error(paired ? 'Wi-Fi setup was cancelled after pairing. ' + PAIRED_NOTE + ' Nothing else was changed.'
      : 'Wi-Fi pairing was cancelled before pairing. Nothing was changed on the phone.');
  };
  const services = () => parseMdnsServices(o.adb(['mdns', 'services'], {optional: true, timeout: 15000}) ?? '');
  const host = address => address.slice(0, address.lastIndexOf(':'));
  if (o.adb(['mdns', 'check'], {optional: true, timeout: 15000}) === undefined)
    throw new Error('This adb cannot find devices over mDNS. Update Android Platform-Tools, or plug the phone in and run setup without --wifi.');
  const pairing = newPairing();
  o.showQr(pairing.payload);
  o.progress('On the phone open Settings > Developer options > Wireless debugging > Pair device with QR code, and scan the code above. The phone and this computer must be on the same Wi-Fi network.');

  let target;
  for (const deadline = Date.now() + (o.timeoutMs ?? 120000); ;) {
    const seen = services();
    const matches = seen.filter(s => s.type === PAIRING && s.name === pairing.service);
    target = matches.find(s => s.v4) ?? matches[0];
    if (target) {
      // With an expected serial, the scanning phone must be the one advertising that serial, checked before any trust is added.
      const owned = seen.some(s => s.type === CONNECT && s.name.startsWith('adb-' + o.expectSerial + '-') && host(s.address) === host(target.address));
      if (o.expectSerial && !owned) throw new Error('The QR code was scanned by another phone, or the phone with serial ' + o.expectSerial + ' is not advertising wireless debugging on this network. Nothing was paired.');
      break;
    }
    if (Date.now() >= deadline) throw new Error('No phone scanned the QR code in time. Check that Wireless debugging is on, that both devices are on the same Wi-Fi network, and that the network allows mDNS (guest networks often block it). USB setup works without it.');
    await wait();
  }
  o.progress('Phone found. Pairing');
  // The password goes to adb on stdin so that it never appears in a process list.
  const guid = parsePairResult(o.adb(['pair', target.address], {input: pairing.password + '\n', timeout: 30000, label: 'Wireless debugging pairing'}) ?? '');
  paired = true;
  const hardware = guid.slice(4, guid.lastIndexOf('-'));
  if (o.expectSerial && hardware !== o.expectSerial)
    throw new Error('The paired phone does not match the expected serial ' + o.expectSerial + '. Setup stopped. ' + PAIRED_NOTE);

  const name = guid + '.' + CONNECT;
  let serial, connectedHere = false;
  for (const deadline = Date.now() + (o.connectTimeoutMs ?? 45000); ;) {
    serial = onlineSerial(o.adb(['devices'], {timeout: 15000}) ?? '', guid);
    if (serial) break;
    if (Date.now() >= deadline) throw new Error('Paired, but the phone did not come online over Wi-Fi. Keep Wireless debugging open on the phone and run setup --wifi again. ' + PAIRED_NOTE);
    // Connect by the paired device's own service name, never by a guessed address.
    if (services().some(s => s.type === CONNECT && s.name === guid) && o.adb(['connect', name], {optional: true, timeout: 20000}) !== undefined) connectedHere = true;
    await wait();
  }
  const actual = o.adb(['-s', serial, 'shell', 'getprop ro.serialno'], {optional: true, timeout: 15000});
  if (actual && hardware && actual !== hardware) {
    if (connectedHere) o.adb(['disconnect', serial], {optional: true, timeout: 15000});
    throw new Error('The connected device does not match the phone that was paired. Setup stopped before installing or changing settings. ' + PAIRED_NOTE);
  }
  o.progress('Connected over Wi-Fi');
  return serial;
}
