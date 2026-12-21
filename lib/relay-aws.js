// Your own relay on AWS Lightsail, with the AWS CLI and the user's own profile. Plans first; acts only with --yes.
import {spawnSync} from 'node:child_process';
import {mkdirSync, readFileSync, writeFileSync, renameSync, existsSync} from 'node:fs';
import {homedir} from 'node:os';
import {join} from 'node:path';
import {VERSION} from './core.js';

export const INSTANCE = 'secondphone-relay';
export const STATIC_IP = 'secondphone-relay-ip';
export const DEFAULT_REGION = 'ap-northeast-2';
export const BUNDLE = 'nano_3_0';
export const BLUEPRINT = 'ubuntu_24_04';
const GO = '1.26.4';
/** SHA-256 of the official Go archives (go.dev/dl), checked before they are unpacked. */
const GO_SHA256 = {
  amd64:'1153d3d50e0ac764b447adfe05c2bcf08e889d42a02e0fe0259bd47f6733ad7f',
  arm64:'ef758ae7c6cf9267c9c0ef080b8965f453d89ab2d25d9eb22de4405925238768',
};
const REPO = 'https://github.com/sweetheart-dev/secondphone';
const DOMAIN_RE = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;

const dir = () => join(process.env.XDG_CONFIG_HOME||join(homedir(),'.config'),'secondphone');
export const statePath = () => join(dir(),'relay-aws.json');

/** @typedef {{domain:string,region:string,profile?:string,instance:string,staticIp:string,ip?:string,createdAt?:string}} RelayState */

/** @returns {RelayState|undefined} */
export function readState(){
  try{return JSON.parse(readFileSync(statePath(),'utf8'));}catch{return undefined;}
}
/** @param {RelayState|undefined} s */
function writeState(s){
  mkdirSync(dir(),{recursive:true,mode:0o700});
  if(s)writeFileSync(statePath(),JSON.stringify(s,null,2)+'\n',{mode:0o600});
  else if(existsSync(statePath()))renameSync(statePath(),statePath()+'.removed-'+Date.now());
}

/**
 * Boot script: build the relay of this release (its tag, not main) with the official Go toolchain, checked against its
 * published SHA-256, and run it under systemd. @param {string} domain
 */
export function userData(domain){
  // It goes into a root script: a plain host name only.
  if(!DOMAIN_RE.test(domain))throw new Error('--domain must be a plain domain name, such as sp.example.com.');
  return `#!/bin/bash
set -euo pipefail
arch=$(dpkg --print-architecture)
case $arch in
amd64) sum=${GO_SHA256.amd64} ;;
arm64) sum=${GO_SHA256.arm64} ;;
*) echo "unsupported architecture $arch" >&2; exit 1 ;;
esac
work=$(mktemp -d)
curl -fsSL "https://go.dev/dl/go${GO}.linux-$arch.tar.gz" -o "$work/go.tgz"
echo "$sum  $work/go.tgz" | sha256sum -c -
rm -rf /usr/local/go && tar -C /usr/local -xzf "$work/go.tgz"
git clone --quiet --depth 1 --branch v${VERSION} ${REPO} "$work/src"
(cd "$work/src/relay" && HOME=/root GOFLAGS=-trimpath /usr/local/go/bin/go build -o /usr/local/bin/secondphone-relay ./cmd/secondphone-relay)
rm -rf "\${work:?}"
useradd --system --home /var/lib/secondphone-relay --create-home secondphone-relay || true
cat >/etc/systemd/system/secondphone-relay.service <<'UNIT'
[Unit]
Description=SecondPhone relay
After=network-online.target
Wants=network-online.target
[Service]
User=secondphone-relay
ExecStart=/usr/local/bin/secondphone-relay -domain ${domain} -cache /var/lib/secondphone-relay
AmbientCapabilities=CAP_NET_BIND_SERVICE
Restart=always
NoNewPrivileges=true
PrivateTmp=true
[Install]
WantedBy=multi-user.target
UNIT
# systemd holds port 443, so connections queue while the relay restarts (relay/deploy/).
cat >/etc/systemd/system/secondphone-relay.socket <<'UNIT'
[Unit]
Description=SecondPhone relay socket
[Socket]
ListenStream=443
NoDelay=true
[Install]
WantedBy=sockets.target
UNIT
mkdir -p /etc/systemd/system/secondphone-relay.service.d
cat >/etc/systemd/system/secondphone-relay.service.d/socket.conf <<'UNIT'
[Unit]
Requires=secondphone-relay.socket
After=secondphone-relay.socket
[Service]
TimeoutStopSec=30
UNIT
systemctl daemon-reload
systemctl enable --now secondphone-relay.socket
systemctl enable --now secondphone-relay
`;
}

/** @param {{region?:string,profile?:string}} o */
const common = o => ['--region',o.region??DEFAULT_REGION,...(o.profile?['--profile',o.profile]:[]),'--output','json'];

/** Every AWS CLI call deploy makes, in order. @param {{domain?:string,region?:string,profile?:string}} o */
export function deployPlan(o){
  const region=o.region??DEFAULT_REGION, c=common(o);
  return [
    {say:'Check which AWS account the profile uses',args:['sts','get-caller-identity',...c]},
    {say:'Create a Lightsail instance '+INSTANCE+' ('+BLUEPRINT+', '+BUNDLE+') in '+region+'a that builds and starts the relay at boot',
      args:['lightsail','create-instances','--instance-names',INSTANCE,'--availability-zone',region+'a','--blueprint-id',BLUEPRINT,'--bundle-id',BUNDLE,'--user-data','<boot script>',...c]},
    {say:'Allocate a static IP '+STATIC_IP,args:['lightsail','allocate-static-ip','--static-ip-name',STATIC_IP,...c]},
    {say:'Attach the static IP once the instance is running',args:['lightsail','attach-static-ip','--static-ip-name',STATIC_IP,'--instance-name',INSTANCE,...c]},
    {say:'Open TCP 443 for the relay and keep 22 for Lightsail browser SSH; close 80',args:['lightsail','put-instance-public-ports','--instance-name',INSTANCE,'--port-infos','fromPort=443,toPort=443,protocol=TCP','fromPort=22,toPort=22,protocol=TCP',...c]},
    {say:'Read the static IP address',args:['lightsail','get-static-ip','--static-ip-name',STATIC_IP,...c]},
  ];
}

/** @param {{region?:string,profile?:string}} o @param {RelayState} [s] */
export function removePlan(o,s){
  const c=common({region:s?.region??o.region,profile:o.profile??s?.profile});
  return [
    {say:'Delete the Lightsail instance '+INSTANCE,args:['lightsail','delete-instance','--instance-name',INSTANCE,...c]},
    {say:'Release the static IP '+STATIC_IP,args:['lightsail','release-static-ip','--static-ip-name',STATIC_IP,...c]},
  ];
}

/** DNS records the owner creates at their DNS provider. @param {string} domain @param {string} ip */
export const dnsRecords = (domain,ip) => [domain,'relay.'+domain,'*.'+domain].map(name=>({type:'A',name,value:ip}));

/** @param {string[]} args @param {{optional?:boolean}} [o] */
function aws(args,o={}){
  const r=spawnSync('aws',args,{encoding:'utf8',timeout:120000});
  if(r.error?.code==='ENOENT')throw new Error('The AWS CLI (aws) was not found. Install it and run aws configure first.');
  if(r.error||r.status!==0){
    if(o.optional)return undefined;
    throw new Error('aws '+args.slice(0,2).join(' ')+' failed: '+(r.stderr||'').split('\n').find(l=>/error|denied|exist/i.test(l))?.slice(0,200));
  }
  try{return JSON.parse(r.stdout||'{}');}catch{return {};}
}

/** Show (default) or carry out the deployment. @param {{domain?:string,region?:string,profile?:string,yes?:boolean,dryRun?:boolean}} o @param {(s:string)=>void} progress */
export async function deploy(o,progress=()=>{}){
  const steps=deployPlan(o);
  const after=['Create DNS A records for '+(o.domain??'<domain>')+', relay.'+(o.domain??'<domain>')+' and *.'+(o.domain??'<domain>')+' pointing at the static IP. No proxying CDN.',
    'On each phone: '+'Settings, Network, Relay address (host:port) = relay.'+(o.domain??'<domain>')+':443',
    'Check with: secondphone relay status'];
  if(!o.yes||o.dryRun)return {dryRun:true,actions:steps.map(s=>s.say+'\n    aws '+s.args.join(' ')),after,cost:'Lightsail '+BUNDLE+' is billed monthly to your AWS account; see aws.amazon.com/lightsail/pricing.'};
  if(!o.domain)throw new Error('relay deploy --yes needs --domain.');
  const existing=readState();
  if(existing)throw new Error('A relay is already recorded in '+statePath()+' ('+existing.domain+'). Remove it first with secondphone relay remove --aws.');
  const done=[];
  for(const [i,step] of steps.entries()){
    progress(step.say);
    const args=step.args.map(a=>a==='<boot script>'?userData(o.domain):a);
    if(i===3){ // attach needs a running instance
      for(let t=0;t<40;t++){
        const s=aws(['lightsail','get-instance-state','--instance-name',INSTANCE,...common(o)],{optional:true});
        if(s?.state?.name==='running')break;
        await new Promise(r=>setTimeout(r,6000));
      }
    }
    const out=aws(args);
    if(i===0)done.push('AWS account '+String(out.Account??'').replace(/^(\d{4})\d+/,'$1…'));
    else if(i===5){
      const ip=out.staticIp?.ipAddress;
      writeState({domain:o.domain,region:o.region??DEFAULT_REGION,profile:o.profile,instance:INSTANCE,staticIp:STATIC_IP,ip,createdAt:new Date().toISOString()});
      done.push('Static IP '+ip);
      return {dryRun:false,actions:done,dns:dnsRecords(o.domain,ip),after};
    }else done.push(step.say);
  }
  throw new Error('Deployment did not finish.');
}

/** Read-only state of the recorded relay. @param {{profile?:string}} o */
export async function status(o){
  const s=readState();
  if(!s)return {deployed:false,detail:'No relay deployed by secondphone on this computer. The phone uses the public relay sp.log8.kr unless its Settings say otherwise.'};
  const inst=aws(['lightsail','get-instance-state','--instance-name',s.instance,...common({region:s.region,profile:o.profile??s.profile})],{optional:true});
  let reachable=false;
  try{reachable=(await fetch('https://relay.'+s.domain+'/',{redirect:'manual',signal:AbortSignal.timeout(6000)})).status<500;}catch{}
  return {deployed:true,domain:s.domain,region:s.region,ip:s.ip,instance:inst?.state?.name??'unknown (aws could not be reached)',relayReachable:reachable};
}

/** Show (default) or remove the recorded relay. @param {{region?:string,profile?:string,yes?:boolean,dryRun?:boolean}} o */
export function remove(o){
  const s=readState();
  const steps=removePlan(o,s);
  const notes=['Phones that use this relay go offline until you set them back to relay.sp.log8.kr:443 (Settings, Network).','Delete the DNS records you created for '+(s?.domain??'the relay domain')+'.'];
  if(!o.yes||o.dryRun)return {dryRun:true,recorded:Boolean(s),actions:steps.map(x=>x.say+'\n    aws '+x.args.join(' ')),notes};
  if(!s)throw new Error('No relay deployed by secondphone is recorded in '+statePath()+'. Nothing was removed.');
  for(const x of steps)aws(x.args);
  writeState(undefined);
  return {dryRun:false,actions:steps.map(x=>x.say),notes};
}
