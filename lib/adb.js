import {spawnSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, writeFileSync} from 'node:fs';
import {homedir} from 'node:os';
import {dirname, join} from 'node:path';
import {inflateRawSync} from 'node:zlib';

// Google's SDK repository manifest. It publishes a size and a SHA-1 digest per archive, and nothing stronger.
export const ORIGIN = 'https://dl.google.com';
export const MANIFEST_URL = ORIGIN + '/android/repository/repository2-3.xml';
export const BOOTSTRAP_PLAN = 'Download the official Android Platform-Tools from dl.google.com, check the size and SHA-1 digest that Google publishes, and unpack adb into ~/.secondphone (PATH is not changed)';

/** @param {string} [platform] @param {string} [arch] @returns {'macosx'|'linux'} */
export function hostOs(platform = process.platform, arch = process.arch) {
  if (platform === 'darwin') return 'macosx';
  if (platform === 'linux') {
    if (arch === 'x64') return 'linux';
    throw new Error('Google publishes Platform-Tools for Linux x86_64 only. Install adb with your system package manager and run this again.');
  }
  throw new Error('Automatic adb download supports macOS and Linux. Install Android Platform-Tools and put adb on your PATH.');
}

/** Pick the stable platform-tools archive for one host. @param {string} xml @param {'macosx'|'linux'} os */
export function parseManifest(xml, os) {
  const bad = () => new Error('The Platform-Tools manifest from dl.google.com was not in the expected format.');
  const packages = xml.match(/<remotePackage path="platform-tools">[\s\S]*?<\/remotePackage>/g) ?? [];
  const stable = packages.filter(block => /<channelRef ref="channel-0"\s*\/>/.test(block));
  if (stable.length !== 1) throw bad();
  const revision = stable[0].match(/<revision>\s*<major>(\d+)<\/major>\s*<minor>(\d+)<\/minor>\s*<micro>(\d+)<\/micro>\s*<\/revision>/);
  const archives = (stable[0].match(/<archive>[\s\S]*?<\/archive>/g) ?? []).filter(block => block.includes('<host-os>' + os + '</host-os>'));
  if (!revision || archives.length !== 1) throw bad();
  const version = revision.slice(1, 4).join('.');
  const size = Number(archives[0].match(/<size>(\d+)<\/size>/)?.[1]);
  const sha1 = archives[0].match(/<checksum type="sha1">([0-9a-f]{40})<\/checksum>/)?.[1];
  const file = archives[0].match(/<url>([^<]+)<\/url>/)?.[1];
  const expected = 'platform-tools_r' + version + '-' + (os === 'macosx' ? 'darwin' : 'linux') + '.zip';
  if (!sha1 || !Number.isSafeInteger(size) || size <= 0 || file !== expected) throw bad();
  return {version, file, url: ORIGIN + '/android/repository/' + file, sha1, size};
}

/** Unpack a platform-tools ZIP. Every entry is validated before the first write. @param {Buffer} zip @param {string} destination */
export function extractZip(zip, destination) {
  const bad = () => new Error('The Platform-Tools archive has an unexpected layout. Nothing was unpacked.');
  let end = -1;
  for (let i = zip.length - 22; i >= Math.max(0, zip.length - 65557); i--) if (zip.readUInt32LE(i) === 0x06054b50) { end = i; break; }
  if (end < 0) throw bad();
  const count = zip.readUInt16LE(end + 10);
  let at = zip.readUInt32LE(end + 16);
  if (count === 0xffff || at === 0xffffffff) throw bad();
  /** @type {{name:string,directory:boolean,executable:boolean,method:number,compressed:number,size:number,local:number}[]} */
  const entries = [];
  for (let i = 0; i < count; i++) {
    if (at + 46 > zip.length || zip.readUInt32LE(at) !== 0x02014b50) throw bad();
    const flags = zip.readUInt16LE(at + 8), method = zip.readUInt16LE(at + 10);
    const compressed = zip.readUInt32LE(at + 20), size = zip.readUInt32LE(at + 24);
    const nameLength = zip.readUInt16LE(at + 28), extra = zip.readUInt16LE(at + 30), comment = zip.readUInt16LE(at + 32);
    const mode = zip.readUInt32LE(at + 38) >>> 16, local = zip.readUInt32LE(at + 42);
    const name = zip.subarray(at + 46, at + 46 + nameLength).toString('utf8');
    const parts = name.replace(/\/$/, '').split('/');
    const type = mode & 0o170000;
    if (flags & 1 || ![0, 8].includes(method) || compressed === 0xffffffff || size === 0xffffffff ||
        parts[0] !== 'platform-tools' || /[\\\0]/.test(name) || parts.some(part => !part || part === '.' || part === '..') ||
        (type && type !== 0o100000 && type !== 0o040000)) throw bad();
    entries.push({name: parts.join('/'), directory: name.endsWith('/'), executable: Boolean(mode & 0o111), method, compressed, size, local});
    at += 46 + nameLength + extra + comment;
  }
  if (!entries.some(entry => entry.name === 'platform-tools/adb' && !entry.directory)) throw bad();
  for (const entry of entries) {
    const target = join(destination, entry.name);
    if (entry.directory) { mkdirSync(target, {recursive: true, mode: 0o700}); continue; }
    if (entry.local + 30 > zip.length || zip.readUInt32LE(entry.local) !== 0x04034b50) throw bad();
    const start = entry.local + 30 + zip.readUInt16LE(entry.local + 26) + zip.readUInt16LE(entry.local + 28);
    const raw = zip.subarray(start, start + entry.compressed);
    const data = entry.method === 8 ? inflateRawSync(raw, {maxOutputLength: entry.size}) : raw;
    if (data.length !== entry.size) throw bad();
    mkdirSync(dirname(target), {recursive: true, mode: 0o700});
    writeFileSync(target, data, {mode: entry.executable ? 0o700 : 0o600, flag: 'wx'});
  }
}

/** @param {string} path @param {NodeJS.ProcessEnv} env @returns {string|undefined} adb's own version line */
function probe(path, env) {
  const result = spawnSync(path, ['version'], {encoding: 'utf8', timeout: 15000, env});
  if (result.error || result.status !== 0 || !/Android Debug Bridge/.test(result.stdout)) return undefined;
  return result.stdout.match(/^Version\s+(\S+)/m)?.[1] ?? result.stdout.split('\n')[0].trim();
}

/** @param {string} url @param {typeof fetch} fetchImpl */
async function download(url, fetchImpl) {
  let response;
  try { response = await fetchImpl(url, {redirect: 'error', signal: AbortSignal.timeout(180000)}); }
  catch { throw new Error('Could not reach dl.google.com to download Android Platform-Tools. Check the network, or install adb yourself.'); }
  if (!response.ok) throw new Error('Platform-Tools download from dl.google.com failed (HTTP ' + response.status + ').');
  return response;
}

/** @param {string} root @param {NodeJS.ProcessEnv} env */
function cached(root, env) {
  let versions;
  try { versions = readdirSync(root); } catch { return undefined; }
  const order = v => v.split('.').map(Number);
  versions = versions.filter(v => /^\d+\.\d+\.\d+$/.test(v)).sort((a, b) => { const x = order(a), y = order(b); return y[0] - x[0] || y[1] - x[1] || y[2] - x[2]; });
  for (const version of versions) {
    const path = join(root, version, 'platform-tools', 'adb');
    try {
      const marker = JSON.parse(readFileSync(join(root, version, 'verified.json'), 'utf8'));
      if (marker.version === version && /^[0-9a-f]{40}$/.test(marker.sha1) && probe(path, env)) return {path, version};
    } catch {}
  }
  return undefined;
}

/**
 * Find a working adb: PATH first, then a copy this tool verified earlier, then an official download.
 * @param {{home?:string,env?:NodeJS.ProcessEnv,dryRun?:boolean,download?:boolean,fetchImpl?:typeof fetch,progress?:(s:string)=>void,platform?:string,arch?:string}} [o]
 * @returns {Promise<{source:'path'|'cache'|'downloaded'|'missing',path?:string,version?:string,detail:string}>}
 */
export async function ensureAdb(o = {}) {
  const env = o.env ?? process.env;
  const onPath = probe('adb', env);
  if (onPath) return {source: 'path', path: 'adb', version: onPath, detail: 'On PATH (' + onPath + ')'};
  const home = o.home ?? join(homedir(), '.secondphone');
  const root = join(home, 'platform-tools');
  const hit = cached(root, env);
  if (hit) return {source: 'cache', ...hit, detail: 'Downloaded copy in ~/.secondphone (Platform-Tools ' + hit.version + ', official SHA-1 checked)'};
  if (o.dryRun || o.download === false) return {source: 'missing', detail: 'Not found on PATH or in ~/.secondphone'};

  const os = hostOs(o.platform, o.arch);
  const fetchImpl = o.fetchImpl ?? fetch;
  o.progress?.('adb was not found. Downloading the official Android Platform-Tools from dl.google.com');
  const archive = parseManifest(await (await download(MANIFEST_URL, fetchImpl)).text(), os);
  const zip = Buffer.from(await (await download(archive.url, fetchImpl)).arrayBuffer());
  if (zip.length !== archive.size || createHash('sha1').update(zip).digest('hex') !== archive.sha1)
    throw new Error('The downloaded Platform-Tools archive did not match the size and SHA-1 digest published by Google. Nothing was unpacked.');

  mkdirSync(home, {recursive: true, mode: 0o700});
  chmodSync(home, 0o700);
  mkdirSync(root, {recursive: true, mode: 0o700});
  const staging = mkdtempSync(join(home, '.tmp-'));
  const final = join(root, archive.version);
  try {
    extractZip(zip, staging);
    if (!probe(join(staging, 'platform-tools', 'adb'), env)) throw new Error('The downloaded adb did not run on this computer. Install Android Platform-Tools yourself and put adb on your PATH.');
    writeFileSync(join(staging, 'verified.json'), JSON.stringify({version: archive.version, url: archive.url, sha1: archive.sha1, size: archive.size}, null, 2) + '\n', {mode: 0o600});
    const raced = cached(root, env); // another run may have published a verified copy meanwhile; keep it
    if (raced?.version !== archive.version) {
      rmSync(final, {recursive: true, force: true}); // only an unverified leftover can be here
      renameSync(staging, final);
    }
  } finally { if (existsSync(staging)) rmSync(staging, {recursive: true, force: true}); }
  o.progress?.('Platform-Tools ' + archive.version + ' unpacked into ~/.secondphone (official SHA-1 checked)');
  return {source: 'downloaded', path: join(final, 'platform-tools', 'adb'), version: archive.version,
    detail: 'Downloaded copy in ~/.secondphone (Platform-Tools ' + archive.version + ', official SHA-1 checked)'};
}
