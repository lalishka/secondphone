#!/usr/bin/env node
// Key 2: the owner's approval of a release, made on the owner's Mac and never in CI.
// docs/updates.md ("Two keys") is the why; this is the how.
//
//   node app/scripts/release-approve.mjs create-key            make key 2 in ~/.config/secondphone, print its public half
//   node app/scripts/release-approve.mjs approve v0.4.0         check CI's APK (signer, sums, provenance of the tag), sign, upload
//          [--not-before-hours 24] [--dry-run]
//   node app/scripts/release-approve.mjs halt v0.4.0           sign "halt": phones stop installing that release
//
// The private key is a file on the owner's MacBook only:
// ~/.config/secondphone/release-approval.key (0600, folder 0700), never in git
// or a backup, never printed. Signing needs no one's hand. The signature is
// plain Ed25519 over DOMAIN + payload, which a hardware key (YubiKey PIV 5.7+)
// can make the same way if the key ever moves to one.
import {createHash, createPrivateKey, generateKeyPairSync, sign, verify} from 'node:crypto';
import {spawnSync} from 'node:child_process';
import {chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, statSync, writeFileSync} from 'node:fs';
import {homedir, tmpdir} from 'node:os';
import {dirname, join, resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import {APPROVAL_FILE, APPROVAL_KEYS, PACKAGE, readApproval, signedBytes} from '../../lib/approval.js';
import {verifyApkSigner} from '../../lib/apk.js';

const REPO='sweetheart-dev/secondphone';
const KEY_FILE=join(homedir(),'.config/secondphone/release-approval.key');
const KEY_ID='k1';
const ROOT=resolve(dirname(fileURLToPath(import.meta.url)),'../..');
// What CI builds with (release.yml). A different JDK, build-tools or platform gives a different classes.dex.
const BUILD_ENV={BUILD_TOOLS_VERSION:'36.1.0',ANDROID_PLATFORM:'android-36.1'};

const die=m=>{console.error('release-approve: '+m);process.exit(1);};
/** @param {string} cmd @param {string[]} args @param {object} [o] */
function run(cmd,args,o={}){
  const r=spawnSync(cmd,args,{encoding:o.binary?'buffer':'utf8',maxBuffer:512<<20,...o});
  if(r.error||r.status!==0){
    if(o.optional)return undefined;
    die(cmd+' '+args.slice(0,2).join(' ')+' failed'+(r.stderr?': '+String(r.stderr).trim().split('\n').slice(-3).join(' | '):''));
  }
  return o.binary?r.stdout:r.stdout.trim();
}
const sha256=b=>createHash('sha256').update(b).digest('hex');

// ---- key 2, a file on the owner's MacBook ---------------------------------------------

function createKey(){
  if(existsSync(KEY_FILE))die(KEY_FILE+' already exists. Never make a second key with the same id.');
  mkdirSync(dirname(KEY_FILE),{recursive:true,mode:0o700});
  chmodSync(dirname(KEY_FILE),0o700);
  const {privateKey,publicKey}=generateKeyPairSync('ed25519');
  // 'wx': never over an existing file; 0600 from the first byte.
  writeFileSync(KEY_FILE,privateKey.export({format:'pem',type:'pkcs8'}),{mode:0o600,flag:'wx'});
  const probe=Buffer.from('secondphone key check '+Date.now());
  if(!verify(null,probe,publicKey,sign(null,probe,loadKey())))die('The key file did not sign.');
  const raw=publicKey.export({format:'der',type:'spki'}).subarray(12).toString('base64');
  console.log('Made key '+KEY_ID+' in '+KEY_FILE+' (0600, folder 0700).');
  console.log('Public key '+KEY_ID+': '+raw);
  console.log('Pin it in lib/approval.js (APPROVAL_KEYS) and UpdateRules.APPROVAL_KEYS.');
}

function loadKey(){
  const st=statSync(KEY_FILE);
  if((st.mode&0o077)!==0||(statSync(dirname(KEY_FILE)).mode&0o077)!==0)die(KEY_FILE+' or its folder can be read by others: chmod 600 the file and 700 the folder.');
  return createPrivateKey(readFileSync(KEY_FILE));
}

// ---- which commit CI built ----------------------------------------------------------------
// Nothing from the tagged tree runs here: this account holds key 2, so a build script
// from the repository could read it. CI's build is tied to the tag by GitHub's
// attestation; what the commit contains is for a person to review before approving.

function taggedCommit(tag){
  const commit=run('git',['-C',ROOT,'rev-parse',tag+'^{commit}']);
  // The tag GitHub has must be a commit this checkout already knows: a tag moved on GitHub alone fails here.
  const remote=run('git',['ls-remote','https://github.com/'+REPO+'.git','refs/tags/'+tag+'^{}']).split(/\s/)[0]
    ||run('git',['ls-remote','https://github.com/'+REPO+'.git','refs/tags/'+tag]).split(/\s/)[0];
  if(remote!==commit)die('GitHub\'s '+tag+' is '+remote+', this checkout has '+commit+'. Not approving.');
  run('git',['-C',ROOT,'merge-base','--is-ancestor',commit,'origin/main']);
  return commit;
}

function versionCode(apk){
  const bt=join(process.env.ANDROID_HOME??process.env.ANDROID_SDK_ROOT??'','build-tools',BUILD_ENV.BUILD_TOOLS_VERSION,'aapt2');
  const out=run(bt,['dump','badging',apk]);
  const m=out.match(/package: name='([^']+)' versionCode='(\d+)' versionName='([^']+)'/);
  if(!m||m[1]!==PACKAGE)die('Could not read the APK\'s package line.');
  return {code:Number(m[2]),name:m[3]};
}

/** The first three bullets of docs/releases/<tag>.md at that commit, as plain text (read, never run). */
function notes(commit,tag){
  const md=run('git',['-C',ROOT,'show',commit+':docs/releases/'+tag+'.md']);
  return md.split('\n').filter(l=>/^- /.test(l)).slice(0,3).map(l=>{
    const t=l.slice(2).replace(/\*\*([^*]+)\*\*/g,'$1').replace(/\[([^\]]+)\]\([^)]*\)/g,'$1').replace(/`/g,'');
    const first=t.match(/^(.+?[.!?])(\s|$)/);
    return (first?first[1]:t).slice(0,200);
  });
}

// ---- sign and publish -------------------------------------------------------------------

/** Serials only go up, even across releases: the last one is kept here. */
function nextSerial(){
  const dir=join(homedir(),'.secondphone');mkdirSync(dir,{recursive:true,mode:0o700});
  const file=join(dir,'approval-serial');
  const last=existsSync(file)?Number(readFileSync(file,'utf8')):0;
  const serial=Math.max(Math.floor(Date.now()/1000),last+1);
  return {serial,save:()=>writeFileSync(file,String(serial),{mode:0o600})};
}

function signAndUpload(tag,payload,work,dry){
  const bytes=Buffer.from(JSON.stringify(payload),'utf8');
  console.log('Payload: '+bytes.toString('utf8'));
  if(dry){console.log('--dry-run: not signing.');return;}
  const signature=sign(null,signedBytes(bytes),loadKey());
  const file=JSON.stringify({format:1,key:KEY_ID,payload:bytes.toString('base64'),signature:signature.toString('base64')})+'\n';
  readApproval(file); // with the pinned keys: a key or a format the app would refuse never leaves here
  const out=join(work,APPROVAL_FILE);
  writeFileSync(out,file);
  run('gh',['release','upload',tag,out,'--clobber','-R',REPO]);
  console.log('Uploaded '+APPROVAL_FILE+' to '+tag+' (serial '+payload.serial+(payload.halt?', HALT':'')+').');
}

async function approve(tag,{hours,dry}){
  if(!/^v\d+\.\d+\.\d+$/.test(tag??''))die('approve needs a tag like v0.4.0.');
  if(APPROVAL_KEYS[KEY_ID]?.length!==44)die('lib/approval.js has no pinned key '+KEY_ID+'.');
  const work=mkdtempSync(join(tmpdir(),'sp-approve-'));
  const name='secondphone-'+tag+'.apk';
  run('gh',['release','download',tag,'-R',REPO,'-p',name,'-p','SHA256SUMS.txt','-D',join(work,'ci')]);
  const ciApk=join(work,'ci',name);
  const bytes=readFileSync(ciApk);
  verifyApkSigner(bytes);
  const sums=readFileSync(join(work,'ci','SHA256SUMS.txt'),'utf8');
  if(!sums.includes(sha256(bytes)+'  '+name))die('SHA256SUMS.txt does not list this APK.');
  const commit=taggedCommit(tag);
  run('gh',['attestation','verify',ciApk,'-R',REPO,'--signer-workflow',REPO+'/.github/workflows/release.yml',
    '--source-ref','refs/tags/'+tag,'--source-digest',commit]);
  console.log('CI\'s APK: release signer, checksum, and provenance from '+tag+' ('+commit.slice(0,12)+') verified.');
  const v=versionCode(ciApk);
  if('v'+v.name!==tag)die('The APK says '+v.name+', not '+tag+'.');
  const {serial,save}=nextSerial();
  const now=Math.floor(Date.now()/1000);
  const payload={format:1,package:PACKAGE,serial,version:v.name,version_code:v.code,
    apk:{'arm64-v8a':sha256(bytes)},npm:v.name,approved_at:now,not_before:now+Math.round(hours*3600),
    expires:now+90*86400,halt:false,notes:notes(commit,tag)};
  signAndUpload(tag,payload,work,dry);
  if(dry)return;
  save();
  // npm gets the CLI only now, with both keys (npm-publish.yml checks the approval again).
  run('gh',['workflow','run','npm-publish.yml','--ref',tag,'-R',REPO]);
  console.log('Started npm-publish for '+tag+'.');
}

async function halt(tag,{dry}){
  const work=mkdtempSync(join(tmpdir(),'sp-halt-'));
  run('gh',['release','download',tag,'-R',REPO,'-p',APPROVAL_FILE,'-D',work]);
  const old=readApproval(readFileSync(join(work,APPROVAL_FILE)));
  const {serial,save}=nextSerial();
  const {key:_k,...rest}=old;
  const payload={...rest,serial,halt:true,approved_at:Math.floor(Date.now()/1000)};
  signAndUpload(tag,payload,mkdtempSync(join(tmpdir(),'sp-halt-out-')),dry);
  if(!dry)save();
}

const [cmd,tag,...rest]=process.argv.slice(2);
const opt={hours:24,dry:rest.includes('--dry-run')||tag==='--dry-run'};
const h=rest.indexOf('--not-before-hours');
if(h>=0){opt.hours=Number(rest[h+1]);if(!(opt.hours>=0&&opt.hours<=720))die('--not-before-hours is 0 to 720.');}
if(cmd==='create-key')createKey();
else if(cmd==='approve')await approve(tag,opt);
else if(cmd==='halt')await halt(tag,opt);
else die('usage: create-key | approve vX.Y.Z [--not-before-hours N] [--dry-run] | halt vX.Y.Z');
