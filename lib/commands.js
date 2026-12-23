// The command table: what each command accepts, how its help reads, and the parser built on it.
import {SERIAL, RISKS_URL, validateConnectorUrl} from './core.js';

/** Names are lowercase letters, digits and -, starting with a letter (~/.agents naming rule). @param {string} v */
function checkPhoneName(v){
  if(/^[a-z][a-z0-9-]{0,40}$/.test(v))return v;
  const s=v.toLowerCase().replace(/[^a-z0-9-]+/g,'-').replace(/^[^a-z]+/,'').replace(/-+/g,'-').replace(/-$/,'');
  throw new Error('--name takes lowercase letters, digits and -, starting with a letter'+(s?': try --name '+s:'')+'.');
}

/** A name a hub reaches a phone by. @param {string} v */
function checkName(v){
  if(/^[a-z][a-z0-9-]{0,15}$/.test(v))return v;
  throw new Error(v+': a phone name takes lowercase letters, digits and -, starting with a letter, up to 16.');
}

export const AGENT_NAMES = ['muse','pickle','claude','codex','agy','chatgpt','duet'];

/** @typedef {{flag:string,key:string,value?:string,desc:string,repeat?:boolean,check?:(v:string)=>any}} Flag */

/** @type {Record<string,Flag>} */
const F = {
  usb: {flag:'--usb',key:'usb',desc:'Set up over a USB cable with USB debugging on (the default, and the recommended way)'},
  wifi: {flag:'--wifi',key:'wifi',desc:'Only when there is no cable: pair over Wi-Fi by scanning a QR code with Android 11+ wireless debugging'},
  phoneOnly: {flag:'--phone-only',key:'phoneOnly',desc:'Advanced, not recommended: a QR code that downloads the APK in the phone\'s browser, and the taps to do. Google Play Protect blocks that install on most phones with Google Play; then use --usb'},
  agent: {flag:'--agent',key:'agents',value:'NAME',repeat:true,desc:'AI to connect: '+AGENT_NAMES.join(', ')+'. Repeat it or use commas',
    check:v=>{const names=v.split(',').map(s=>s.trim().toLowerCase()).filter(Boolean);
      for(const n of names)if(!AGENT_NAMES.includes(n))throw new Error('Unknown agent: '+n+'. Choose from '+AGENT_NAMES.join(', ')+'.');
      if(!names.length)throw new Error('--agent requires a value.');
      return names;}},
  relay: {flag:'--relay',key:'relay',value:'public|self',desc:'public uses sp.log8.kr (the default); self uses your own relay (see secondphone relay -h)',
    check:v=>{if(!['public','self'].includes(v))throw new Error('--relay takes public or self.');return v;}},
  serial: {flag:'--serial',key:'serial',value:'SERIAL',desc:'Phone to use when several are connected',
    check:v=>{if(!SERIAL.test(v))throw new Error('Invalid device serial.');return v;}},
  url: {flag:'--url',key:'url',value:'URL',desc:'The MCP URL from the app\'s Home tab, when it cannot be read from the phone',check:v=>validateConnectorUrl(v)},
  apk: {flag:'--apk',key:'apk',value:'FILE',desc:'Install this local APK (checked against the release signer)'},
  fix: {flag:'--fix',key:'fix',desc:'Stop known UiAutomation processes preventing accessibility binding'},
  fast: {flag:'--fast',key:'fast',desc:'Set all three Android animation scales to 0'},
  noClaude: {flag:'--no-claude',key:'noClaude',desc:'Skip Claude Code MCP registration; nothing is written to Claude Code'},
  name: {flag:'--name',key:'name',value:'NAME',desc:'This phone\'s name, e.g. sp2: the device name behind a hub, or the entry secondphone-sp2 with --no-hub (default secondphone, then secondphone-2)',
    check:v=>checkPhoneName(v)},
  noHub: {flag:'--no-hub',key:'noHub',desc:'Connect this phone on its own instead of through the hub (the first phone)'},
  setupHub: {flag:'--hub-serial',key:'hubSerial',value:'SERIAL',desc:'The hub to tie this phone to, when several phones are plugged in',
    check:v=>{if(!SERIAL.test(v))throw new Error('Invalid device serial.');return v;}},
  timeout: {flag:'--timeout',key:'timeout',value:'SECONDS',desc:'How long to wait for the request, 1 to 1800 (default 1800)',
    check:v=>{const n=Number(v);if(!/^\d+$/.test(v)||n<1||n>1800)throw new Error('--timeout takes 1 to 1800 seconds.');return n;}},
  latest: {flag:'--latest',key:'latest',desc:'Install the latest release instead of the one matching this setup\'s version'},
  dryRun: {flag:'--dry-run',key:'dryRun',desc:'Show what would happen; change nothing'},
  noOpen: {flag:'--no-open',key:'noOpen',desc:'With --phone-only: do not open the QR code page in the browser'},
  json: {flag:'--json',key:'json',desc:'Print machine-readable JSON'},
  verbose: {flag:'--verbose',key:'verbose',desc:'Print every step, the prompts and the saved scripts, not only the next step'},
  yes: {flag:'--yes',key:'yes',desc:'Do it without asking for confirmation'},
  rmAgents: {flag:'--agents',key:'removeAgents',desc:'Remove AI connector registrations'},
  rmPhone: {flag:'--phone',key:'removePhone',desc:'Remove the app and its permissions from the phone'},
  rmRelay: {flag:'--relay',key:'removeRelay',desc:'Remove the relay that secondphone relay deploy created'},
  aws: {flag:'--aws',key:'aws',desc:'Use AWS Lightsail with your own AWS CLI profile'},
  region: {flag:'--region',key:'region',value:'REGION',desc:'AWS region (default ap-northeast-2)',
    check:v=>{if(!/^[a-z]{2}(-[a-z]+)+-\d$/.test(v))throw new Error('Invalid AWS region.');return v;}},
  domain: {flag:'--domain',key:'domain',value:'DOMAIN',desc:'Parent domain for phone names, e.g. sp.example.com',
    check:v=>{if(!/^(?=.{4,200}$)([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/i.test(v))throw new Error('Invalid domain.');return v.toLowerCase();}},
  hubSerial: {flag:'--hub-serial',key:'hubSerial',value:'SERIAL',desc:'The hub phone (the first phone, e.g. sp1), plugged in too',
    check:v=>{if(!SERIAL.test(v))throw new Error('Invalid device serial.');return v;}},
  hubName: {flag:'--hub-name',key:'hubName',value:'NAME',desc:'The hub\'s own name (default: what the hub calls itself, sp1)',
    check:v=>{if(!/^[a-z][a-z0-9-]{0,15}$/i.test(v))throw new Error('--hub-name takes a letter, then letters, digits and -, up to 16.');return v.toLowerCase();}},
  phoneName: {flag:'--name',key:'phoneName',value:'NAME',desc:'The name the hub reaches the phone by, e.g. mp1 or sp2',
    check:v=>{if(!/^[a-z][a-z0-9-]{0,15}$/i.test(v))throw new Error('--name takes a letter, then letters, digits and -, up to 16.');return v.toLowerCase();}},
  updates: {flag:'--updates',key:'updates',value:'auto|notify|off',desc:'How the phone updates itself (default auto on a phone setup installs): auto installs an approved release while the phone is idle; notify tells you; off never asks GitHub',
    check:v=>{if(!['auto','notify','off'].includes(v))throw new Error('--updates takes auto, notify or off.');return v;}},
  off: {flag:'--off',key:'off',desc:'Stop approving over USB now, and close the pairing window (it stops by itself after 30 minutes, or after one approval)'},
  byAi: {flag:'--by-ai',key:'byAi',value:'on|off',desc:'Whether an AI that is already connected may approve new AIs and revoke them (on for a new install, off on a phone that updated to 0.4.12)',
    check:v=>{if(!['on','off'].includes(v))throw new Error('--by-ai takes on or off.');return v;}},
  check: {flag:'--check',key:'check',desc:'Only say what is out and whether it is approved; change nothing'},
  mode: {flag:'--mode',key:'mode',value:'auto|notify|off',desc:'Set how the phone updates itself, and install nothing',
    check:v=>{if(!['auto','notify','off'].includes(v))throw new Error('--mode takes auto, notify or off.');return v;}},
  hubUpdates: {flag:'--hub',key:'hubUpdates',value:'on|off',desc:'Whether the phone\'s hub may start its update (also needs Let agents update on)',
    check:v=>{if(!['on','off'].includes(v))throw new Error('--hub takes on or off.');return v;}},
  readOnly: {flag:'--read-only',key:'readOnly',desc:'The hub may only read this phone (screen, tree, notifications), never tap or type'},
  profile: {flag:'--profile',key:'profile',value:'NAME',desc:'AWS CLI profile (default: AWS_PROFILE or default)',
    check:v=>{if(!/^[A-Za-z0-9_.-]{1,64}$/.test(v))throw new Error('Invalid AWS profile name.');return v;}},
};

/** @typedef {{summary:string,usage:string,flags:Flag[],examples?:string[],notes?:string[],sub?:string[]}} Command */

/** @type {Record<string,Command>} */
export const COMMANDS = {
  setup: {summary:'Install the app on a phone and connect your AI',
    usage:'secondphone setup [--usb | --wifi | --phone-only] [--agent NAME ...] [--relay public|self] [flags]',
    flags:[F.usb,F.wifi,F.phoneOnly,F.agent,F.relay,F.name,F.noHub,F.setupHub,F.serial,F.url,F.apk,F.updates,F.fix,F.fast,F.noClaude,F.noOpen,F.latest,F.dryRun,F.verbose,F.json],
    examples:['secondphone setup --usb --agent claude','secondphone setup --usb --agent muse','secondphone setup --wifi --agent claude,codex','secondphone setup --dry-run'],
    notes:['Without --agent, setup registers Claude Code as before; --no-claude skips it.',
      'adb: used from PATH when present. Otherwise setup downloads the official Android Platform-Tools from dl.google.com into ~/.secondphone, after checking the size and SHA-1 digest that Google publishes.',
      'Use any Android phone you own or are authorized to use; a dedicated phone is recommended.',
      'A second phone goes behind the first one (the hub): plug both in, and setup asks to tie them (yes when no one answers). The AI keeps one connection and reaches this phone with device "sp2" (or --name). With --no-hub it gets its own entry instead: secondphone-<name>, or secondphone-2 when no name is given. An existing entry is never overwritten.',
      'An MCP server added while an AI session is open does not show in that session at first. In Claude Code type /reload-plugins, then /mcp; in Codex and agy open a new session.',
      'Over USB, setup approves the AI\'s sign-in over the cable once you press Approve on the phone instead on the consent page (secondphone approve). With --wifi or --phone-only, approve on the phone: the code from Connect a new AI or one tap on the matching number.']},
  connect: {summary:'Connect one more AI to your phone',
    usage:'secondphone connect --agent NAME [--url URL] [--name NAME] [flags]',
    flags:[F.agent,F.url,F.name,F.serial,F.dryRun,F.verbose,F.json],
    examples:['secondphone connect --agent claude','secondphone connect --agent codex --url https://<phone-id>.sp.log8.kr/mcp','secondphone connect --agent claude --name phone2 --url https://<phone2-id>.sp.log8.kr/mcp','secondphone connect --agent chatgpt'],
    notes:['claude, codex and agy are registered for you. muse, pickle, chatgpt and duet get the steps to add a connector.',
      'The URL comes from --url, the phone over adb, or the address saved by an earlier setup.',
      'Registering gives no access: the AI still signs in once on the phone\'s consent page.',
      'An entry that holds another phone is never overwritten: you are asked for a name, or secondphone-2 is used when no one is at the terminal. A taken --name stops with an error. Check entries with claude mcp get NAME, codex mcp get NAME, agy mcp list.',
      'A server added while an AI session is open does not show in it at first. In Claude Code type /reload-plugins, then /mcp; in Codex and agy open a new session.']},
  approve: {summary:'Approve an AI\'s sign-in over the USB cable',
    usage:'secondphone approve [--off | --by-ai on|off] [--serial SERIAL] [--url URL] [--timeout SECONDS] [--json]',
    flags:[F.off,F.byAi,F.serial,F.url,F.timeout,F.json],
    examples:['secondphone approve','secondphone approve --serial SERIAL --timeout 120','secondphone approve --off','secondphone approve --by-ai on --serial SERIAL'],
    notes:['setup --usb starts this for you. Run it again if the 30 minutes ran out.',
      'It arms the phone over adb for this computer\'s browser only: it opens a page in that browser, which hands it a one-time ticket. Then it waits for the request that the consent page\'s Approve on the phone instead parks from that same browser, and approves that one request. A request from anywhere else is never approved this way.',
      'Any approval ends it, also one by the 6-digit code or a tap on the phone. approve --off ends it early.',
      '--by-ai is a switch, not an approval: it stays until you change it, here or on the phone\'s Home tab (0.4.12 or newer). On for a new install; a phone that updated from an older version stays off until you turn it on. While it is on, a connected AI uses the tool phone_connections to approve, decline and revoke, and the phone only shows a notice. An AI it approved can approve no one else, and revoking an AI also ends what it approved. No tool of the phone turns the switch on, but whoever has an adb shell on it can, also an AI that got one through the phone\'s own Wireless debugging.',
      'Only the adb shell can approve over USB; a remote AI cannot. If it fails, tap the number the page shows on the phone, or type the 6-digit code.']},
  status: {summary:'Show the phone, its address, and which AIs are connected',
    usage:'secondphone status [--serial SERIAL] [--url URL] [--name NAME] [--json]',
    flags:[F.serial,F.url,F.name,F.json],notes:['Read-only. Works without a cable when the address is known.']},
  doctor: {summary:'Check the phone, the app and the connection over adb',
    usage:'secondphone doctor [--serial SERIAL] [--url URL] [--json]',flags:[F.serial,F.url,F.json],
    notes:['It changes one thing: it lets SecondPhone 0.4.12 or newer turn its own accessibility service on again if Android turns it off (WRITE_SECURE_SETTINGS), when the phone does not allow that yet.']},
  pause: {summary:'Stop AI access to the phone until you resume (over adb)',
    usage:'secondphone pause [--serial SERIAL] [--dry-run] [--json]',flags:[F.serial,F.dryRun,F.json],
    notes:['The cable is the owner\'s: pause works over adb only, never through an AI. With SecondPhone older than 0.4.0 it opens the app so you can tap Pause.']},
  resume: {summary:'Let AI access the phone again (over adb)',
    usage:'secondphone resume [--serial SERIAL] [--dry-run] [--json]',flags:[F.serial,F.dryRun,F.json]},
  update: {summary:'Update the app on a phone over the cable, or set how it updates itself',
    usage:'secondphone update [--check] [--mode auto|notify|off] [--hub on|off] [--serial SERIAL] [--json]',
    flags:[F.check,F.mode,F.hubUpdates,F.serial,F.json],
    examples:['secondphone update --check','secondphone update','secondphone update --mode notify','secondphone update --serial MP1_SERIAL --mode off'],
    notes:['A release installs only when both keys check out: the APK is signed with the release key, and the owner approved these exact bytes (secondphone-approval.json, docs/updates.md).',
      'update installs now when you run it; the phone itself waits a day after a release, and installs only while idle or charging.',
      'It refuses while an agent is working on the phone or the phone is paused: try again in a few minutes.',
      'Over the cable it also gives the app WRITE_SECURE_SETTINGS where that is missing, and says so: with it an AI can turn SecondPhone\'s own accessibility back on (docs/security.md). --check gives nothing.',
      'It also lifts what stops the app in the background, as setup does: Restricted in the battery settings, and Android\'s pause of apps nobody opens.',
      'Android cannot go back to an older version. If an update breaks something, set --mode off and report it: a fixed version follows.']},
  recipes: {summary:'List the saved scripts that ship with SecondPhone',
    usage:'secondphone recipes install [--json]',sub:['install'],flags:[F.dryRun,F.json],
    notes:['Lists the recipes and how to save one; installs nothing.']},
  uninstall: {summary:'Remove SecondPhone from the phone, your AIs and this Mac',
    usage:'secondphone uninstall [--agents] [--phone] [--relay] [--yes] [flags]',
    flags:[F.rmAgents,F.rmPhone,F.rmRelay,F.name,F.serial,F.yes,F.dryRun,F.json],
    examples:['secondphone uninstall --dry-run','secondphone uninstall --agents','secondphone uninstall --phone --yes'],
    notes:['With no target flag it removes agents and phone. The relay is removed only with --relay.',
      'It shows what it will remove and asks first, unless --yes is given.',
      'Removing the app deletes the phone\'s key: a reinstall gets a new address and every AI must pair again.']},
  hub: {summary:'Reach more phones through the first one (the hub)',
    usage:'secondphone hub <add | remove | info> [--serial SERIAL] [--hub-serial SERIAL] [--name NAME] [flags]',
    sub:['add','remove','info'],flags:[F.serial,F.hubSerial,F.phoneName,F.hubName,F.readOnly,F.json],
    examples:['secondphone hub add --serial MP1_SERIAL --hub-serial SP1_SERIAL --name mp1','secondphone hub info --serial SP1_SERIAL','secondphone hub remove --serial MP1_SERIAL --hub-serial SP1_SERIAL --name mp1'],
    notes:['Every AI keeps one connection, to the hub. A tool call with no device runs on the hub; device "mp1" sends it to mp1. Only the exact name reaches another phone: there is no wildcard.',
      'add: plug in both phones. Over the cable it pins the hub\'s key on the phone (no approval needed afterwards) and tells the hub the phone\'s address. Both phones need SecondPhone 0.3.4 or newer.',
      'The phone records each call as "<AI> via <hub>". phone_resume never goes through a hub: a paused phone is resumed on that phone.',
      'To cut the hub off from the phone itself: Connected clients → "<hub> (hub)" → Revoke, or Revoke All. remove does the same over the cable.']},
  rename: {summary:'Call a phone by another name',
    usage:'secondphone rename OLD NEW [--serial SERIAL] [--hub-serial SERIAL] [--json]',
    flags:[F.serial,F.hubSerial,F.json],
    examples:['secondphone rename sp2 kitchen --serial SP2_SERIAL --hub-serial SP1_SERIAL','secondphone rename mp1 mp2'],
    notes:['Over the cable, on every plugged-in phone that knows OLD: the phone\'s own name, the name the hub reaches it by, and the name of a hub pinned on it. Plug in the phone and its hub.',
      'Keys, addresses and approvals stay: no AI has to pair again. AIs reach the phone with device "NEW" from then on.',
      'An AI entry of its own (secondphone-OLD, made with --no-hub) is moved to secondphone-NEW; sign in to it once more.',
      'NEW must not be a name in use on any plugged-in phone. A main phone keeps a name starting with mp. Both phones need SecondPhone 0.4.1 or newer.',
      'Renaming the hub: plug in every phone behind it, or run the same command again with each one later. A phone left out keeps the old name for its hub.']},
  relay: {summary:'Run your own relay server on AWS Lightsail',
    usage:'secondphone relay <deploy | status | remove> [--aws] [--region REGION] [--domain DOMAIN] [flags]',
    sub:['deploy','status','remove'],flags:[F.aws,F.region,F.domain,F.profile,F.yes,F.dryRun,F.json],
    examples:['secondphone relay deploy --aws --domain sp.example.com','secondphone relay deploy --aws --domain sp.example.com --yes','secondphone relay status','secondphone relay remove --aws --yes'],
    notes:['deploy and remove only show the plan unless --yes is given. They use your AWS CLI and your account.',
      'Which relay to use: docs/relay.md.']},
};

const GROUPS = [['SET UP',['setup','connect','approve','doctor']],['EVERY DAY',['status','update','pause','resume','recipes','hub','rename']],['REMOVE OR SELF-HOST',['uninstall','relay']]];

/** @param {[string,string][]} rows */
function table(rows,width=Math.max(...rows.map(r=>r[0].length))+3){
  return rows.map(([a,b])=>'  '+a.padEnd(width)+b).join('\n');
}

/** gh-style help. @param {string} [topic] */
export function helpText(topic){
  if(topic&&COMMANDS[topic]){
    const c=COMMANDS[topic];
    const parts=[c.summary+'.','','USAGE','  '+c.usage,'','FLAGS',
      table([...c.flags.map(f=>[f.flag+(f.value?' '+f.value:''),f.desc]),['-h, --help','Show help for this command']])];
    if(c.examples)parts.push('','EXAMPLES',...c.examples.map(e=>'  $ '+e));
    if(c.notes)parts.push('','NOTES',...c.notes.map(n=>'  '+n));
    parts.push('','LEARN MORE','  Know the risks, and how to pause, revoke or uninstall: '+RISKS_URL);
    return parts.join('\n');
  }
  const parts=['Give your AI a second phone: an Android phone it can see and use over MCP.','','USAGE','  secondphone <command> [flags]'];
  for(const [title,names] of GROUPS)parts.push('',title,table(names.map(n=>[n,COMMANDS[n].summary]),16));
  parts.push('','FLAGS',table([['-h, --help','Show help for a command'],['-v, --version','Show the version']],16),
    '','EXAMPLES','  $ secondphone setup --usb --agent claude','  $ secondphone setup --phone-only --agent muse',
    '  $ secondphone connect --agent codex','  $ secondphone uninstall --dry-run',
    '','LEARN MORE','  Use `secondphone <command> -h` for more about a command.',
    '  Know the risks, and how to pause, revoke or uninstall: '+RISKS_URL);
  return parts.join('\n');
}

/** @typedef {Record<string,any>} Options */

/** @param {string[]} argv @returns {{command:string,sub?:string,options:Options}} */
export function parseArgs(argv){
  const command=argv[0]??'help';
  if(['--help','-h'].includes(command))return {command:'help',options:{}};
  if(command==='help'){
    const topic=argv[1];
    if(topic&&!COMMANDS[topic])throw new Error('Unknown command: '+topic+'. Run secondphone -h.');
    return {command:'help',options:topic?{topic}:{}};
  }
  if(['--version','-v','version'].includes(command))return {command:'version',options:{}};
  const spec=COMMANDS[command];
  if(!spec)throw new Error('Unknown command: '+command+'. Choose one of: '+Object.keys(COMMANDS).join(', ')+'. Run secondphone -h.');
  let rest=argv.slice(1);
  if(rest.some(a=>a==='-h'||a==='--help'))return {command:'help',options:{topic:command}};
  let sub;
  /** @type {Options} */
  const named={};
  if(command==='rename'){
    // The two names are the words that are neither a flag nor a flag's value.
    const words=[],flags=[];
    for(let i=0;i<rest.length;i++){
      const f=spec.flags.find(x=>x.flag===rest[i]);
      if(f){flags.push(rest[i]);if(f.value&&i+1<rest.length)flags.push(rest[++i]);}
      else if(rest[i].startsWith('-'))flags.push(rest[i]);
      else words.push(rest[i]);
    }
    if(words.length!==2)throw new Error('rename needs the old name and the new name: secondphone rename OLD NEW.');
    named.from=checkName(words[0]);named.to=checkName(words[1]);
    if(named.from===named.to)throw new Error('The old and the new name are the same.');
    if(named.from.startsWith('mp')!==named.to.startsWith('mp'))throw new Error('A main phone keeps a name starting with mp, and only a main phone has one: mp is what keeps hub duty off it.');
    rest=flags;
  }
  if(spec.sub){
    sub=rest[0];
    if(!sub||!spec.sub.includes(sub))throw new Error('Use '+spec.sub.map(s=>command+' '+s).join(', ')+'.');
    rest=rest.slice(1);
  }
  /** @type {Options} */
  const options={...named};
  for(let i=0;i<rest.length;i++){
    const arg=rest[i];
    const flag=spec.flags.find(f=>f.flag===arg);
    if(!flag){
      if(command==='resume'&&arg==='--url')throw new Error('resume uses adb, not a URL.');
      const owners=Object.keys(COMMANDS).filter(n=>COMMANDS[n].flags.some(f=>f.flag===arg));
      if(owners.length)throw new Error(arg+' is only supported by '+owners.join(', ')+'.');
      throw new Error('Unsupported option: '+arg);
    }
    if(flag.value){
      const value=rest[++i];
      if(!value||value.startsWith('--'))throw new Error(arg+' requires a value.');
      const checked=flag.check?flag.check(value):value;
      if(flag.repeat)options[flag.key]=[...new Set([...(options[flag.key]??[]),...checked])];
      else options[flag.key]=checked;
    }else options[flag.key]=true;
  }
  validate(command,sub,options);
  return sub?{command,sub,options}:{command,options};
}

/** @param {string} command @param {string|undefined} sub @param {Options} o */
function validate(command,sub,o){
  if([o.usb,o.wifi,o.phoneOnly].filter(Boolean).length>1)throw new Error('Choose one of --usb, --wifi or --phone-only.');
  if(o.wifi&&o.serial&&!/^[A-Za-z0-9]+$/.test(o.serial))throw new Error('With --wifi, --serial must be the phone\'s hardware serial (Settings > About phone). Setup then accepts the QR scan from that phone only.');
  if(o.noClaude&&o.agents?.includes('claude'))throw new Error('--no-claude and --agent claude contradict each other.');
  if(o.phoneOnly&&(o.apk||o.fix||o.fast||o.serial))throw new Error('--phone-only does not use adb, so --serial, --apk, --fix and --fast do not apply.');
  if(command==='connect'&&!o.agents)throw new Error('connect needs --agent NAME.');
  if(command==='hub'&&sub!=='info'&&!o.phoneName)throw new Error('hub '+sub+' needs --name, the name the hub reaches the phone by (e.g. mp1).');
  if(command==='hub'&&sub==='add'&&(!o.serial||!o.hubSerial))throw new Error('hub add needs both phones plugged in: --serial for the phone and --hub-serial for the hub.');
  if(command==='hub'&&o.serial&&o.serial===o.hubSerial)throw new Error('--serial and --hub-serial must be two different phones.');
  if(command==='relay'&&sub!=='status'&&!o.aws)throw new Error('relay '+sub+' needs --aws (the only provider for now).');
  if(command==='update'&&o.check&&(o.mode||o.hubUpdates))throw new Error('--check changes nothing, so --mode and --hub do not apply.');
  if(command==='approve'&&o.byAi&&(o.off||o.url||o.timeout))throw new Error('--by-ai only sets the switch, so --off, --url and --timeout do not apply.');
  if(command==='relay'&&sub==='status'&&o.yes)throw new Error('relay status changes nothing, so --yes does not apply.');
}
