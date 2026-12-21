// Connect an AI to the phone: register the MCP server in CLI agents, or print the steps for chat apps.
import {spawnSync} from 'node:child_process';
import {readFileSync} from 'node:fs';
import {homedir} from 'node:os';
import {join} from 'node:path';
import {validateConnectorUrl, agentPrompt} from './core.js';

export let NAME = 'secondphone';
/** Use another entry name, so a second phone does not collide with the first. @param {string} name */
export function useName(name){NAME=name;}
const DOCS = 'https://github.com/sweetheart-dev/secondphone/blob/main/docs/agents/';
const CODE = 'tap Connect a new AI on the phone\'s Home tab, then type the code it shows (it lasts 10 minutes), or press Approve on the phone instead and tap the number the page shows';

/** Hide an owner-link key in anything printed. @param {string} url */
export const shown = url => url.replace(/\/k\/[A-Za-z0-9_-]+\//,'/k/…/');

/** @param {string} program @param {string[]} args @param {{optional?:boolean,label?:string}} [o] */
function run(program,args,o={}){
  const r=spawnSync(program,args,{encoding:'utf8',timeout:30000});
  if(r.error||r.status!==0){
    if(o.optional)return undefined;
    // Never relay raw output or arguments: they can hold the owner-link key.
    if(r.error?.code==='ENOENT')throw new Error(program+' command was not found. Install it, or pick another --agent.');
    throw new Error((o.label??program)+' failed.');
  }
  return r.stdout.trim();
}

/** @typedef {{label:string,kind:'cli'|'app',program?:string,get?:()=>string|undefined,add?:(url:string)=>string[],remove?:()=>string[],signIn:(url:string)=>string[]}} Agent */

/** URL of the agy (Antigravity CLI) entry, read from its config file. */
function agyUrl(){
  try{return JSON.parse(readFileSync(join(homedir(),'.gemini','config','mcp_config.json'),'utf8')).mcpServers?.[NAME]?.serverUrl;}catch{return undefined;}
}

/** @type {Record<string,Agent>} */
export const AGENTS = {
  claude:{label:'Claude Code',kind:'cli',program:'claude',
    get:()=>{
      const out=run('claude',['mcp','get',NAME],{optional:true});
      const raw=out?.match(/^\s*URL:\s*(\S+)\s*$/m)?.[1];
      if(!raw)return undefined;
      if(!/Scope:\s*User config/.test(out??''))throw new Error('A project or local '+NAME+' entry exists in Claude Code. Check it with claude mcp get '+NAME+'.');
      return raw;},
    add:url=>['mcp','add','--transport','http',NAME,url,'-s','user'],
    remove:()=>['mcp','remove',NAME,'-s','user'],
    signIn:()=>['In the Claude Code session that is already open, type /reload-plugins: it loads the new server, so no new session is needed (if '+NAME+' still does not show in /mcp, open a new session). Then run /mcp, choose '+NAME+', then Authenticate. Your browser opens the phone\'s consent page: '+CODE+'.',
      'Check the entry with claude mcp get '+NAME+'. Claude Code keeps the token and refreshes it, so this happens once. It works from any network: the phone is reached through the relay.']},
  codex:{label:'Codex CLI',kind:'cli',program:'codex',
    get:()=>{try{return JSON.parse(run('codex',['mcp','get',NAME,'--json'],{optional:true})??'').transport?.url;}catch{return undefined;}},
    add:url=>['mcp','add',NAME,'--url',url],
    remove:()=>['mcp','remove',NAME],
    signIn:()=>['Run: codex mcp login '+NAME+'. Your browser opens the phone\'s consent page: '+CODE+'.','Then open a new Codex session: one that was already open does not load the new server. Check the entry with codex mcp get '+NAME+' (saved in ~/.codex/config.toml as [mcp_servers.'+NAME+']).']},
  agy:{label:'Antigravity CLI (agy)',kind:'cli',program:'agy',
    get:agyUrl,
    add:url=>['mcp','add','--type','http',NAME,url],
    remove:()=>['mcp','remove',NAME],
    signIn:()=>['Start a new agy session (one that was already open does not load the new server) and ask it to call phone_status. Check the entry with agy mcp list (saved in ~/.gemini/config/mcp_config.json as '+NAME+').',
      'If agy opens a sign-in page, '+CODE+'. If it reports 401 and offers no sign-in, give agy the setup prompt from secondphone connect --agent pickle instead.']},
  muse:{label:'Meta Muse',kind:'app',signIn:url=>[
    'Open muse.ai in a browser (the connector belongs to your account, so it then works from every device).',
    'Open Settings, then Connectors, then Add custom connector.',
    'Name: SecondPhone. URL: '+shown(url)+'. Save, then Connect.',
    'The phone\'s consent page opens: '+CODE+'.',
    'Ask Muse: "Call phone_status on SecondPhone." When Muse asks to allow the site, choose to remember it for log8.kr.']},
  pickle:{label:'Pickle',kind:'app',signIn:url=>[
    'Pickle connects from a prompt. Paste this into a Pickle chat:',url.startsWith('https://')?agentPrompt(url):agentPrompt('https://device.sp.log8.kr/mcp').replace('https://device.sp.log8.kr/mcp',url),
    'Pickle shows a consent link. Open it: '+CODE+'.']},
  chatgpt:{label:'ChatGPT (Dot)',kind:'app',signIn:url=>[
    'In ChatGPT, open Settings, then Apps & Connectors. Turn on Developer mode under Advanced if Create is not shown.',
    'Create a connector. Name: SecondPhone. MCP server URL: '+shown(url)+'. Authentication: OAuth.',
    'Connect. On the phone\'s consent page, '+CODE+'.',
    'In a new chat, add SecondPhone from the tools menu and ask it to call phone_status.']},
  duet:{label:'Claude Duet',kind:'app',signIn:url=>[
    'Duet uses the connectors of your Claude account. Open claude.ai, then Settings, then Connectors.',
    'Add custom connector. Name: SecondPhone. URL: '+shown(url)+'. Add, then Connect.',
    'On the phone\'s consent page, '+CODE+'.',
    'In Duet, ask it to call phone_status on SecondPhone.']},
};

const NAME_RE=/^[A-Za-z0-9][A-Za-z0-9_-]{0,40}$/;

/**
 * Pick the entry name for this phone, so a second phone never overwrites the first. An entry that holds this same
 * URL is reused. A taken name given with --name is refused. Otherwise a person at the terminal is asked, with the
 * first free name (secondphone-2, -3, …) offered; with no one to ask, that free name is used.
 * Sets the name for every later call. @param {string[]} agents @param {string} url
 * @param {{explicit?:boolean,ask?:(question:string)=>Promise<string|undefined>}} [o]
 * @returns {Promise<{name:string,renamed?:string}>}
 */
export async function chooseName(agents,url,o={}){
  const cli=agents.filter(n=>AGENTS[n].kind==='cli');
  const base=NAME;
  /** Which agents hold this name for another phone. @param {string} name */
  const holders=name=>{
    useName(name);
    return cli.filter(n=>{try{const u=AGENTS[n].get();return u!==undefined&&u!==url;}catch{return true;}}).map(n=>AGENTS[n].label);
  };
  const taken=holders(base);
  if(!taken.length){useName(base);return {name:base};}
  const who=taken.join(' and ')+' already '+(taken.length>1?'have ':'has ');
  const say=who+base+' for another phone';
  if(o.explicit){useName(base);throw new Error(who+'another '+base+' address. Pick another --name; nothing was overwritten.');}
  let free;
  for(let i=2;i<100&&!free;i++)if(!holders(base+'-'+i).length)free=base+'-'+i;
  if(!free){useName(base);throw new Error(say+', and so do '+base+'-2 to '+base+'-99. Pass --name.');}
  let name=free;
  const answer=o.ask?(await o.ask(say+'. Name for this phone ['+free+']: '))?.trim():undefined;
  if(answer){
    if(!NAME_RE.test(answer)){useName(base);throw new Error('A name takes letters, digits, - and _.');}
    if(holders(answer).length){useName(base);throw new Error(answer+' is taken by another phone. Run again with another name.');}
    name=answer;
  }
  useName(name);
  return {name,renamed:say+', so this phone is '+name+'. Nothing was overwritten.'};
}

/**
 * Move each CLI agent's own entry secondphone-FROM to secondphone-TO (same address), for a phone set up with
 * --no-hub, when the entry points at the renamed phone (one of hosts). An agent that already has
 * secondphone-TO is left alone. Returns the agents moved. @param {string} from @param {string} to @param {string[]} hosts
 */
export function renameEntries(from,to,hosts){
  const saved=NAME, moved=[], skipped=[];
  try{
    for(const a of Object.values(AGENTS)){
      if(a.kind!=='cli'||!a.get||!a.add||!a.remove||spawnSync(a.program,['--version'],{timeout:15000}).error)continue;
      useName('secondphone-'+from);
      let url;try{url=a.get();}catch{}
      let host;try{host=url&&new URL(url).hostname;}catch{}
      if(!host||!hosts.includes(host))continue;
      useName('secondphone-'+to);
      let taken;try{taken=a.get();}catch{taken='?';}
      if(taken){skipped.push(a.label);continue;}
      run(a.program,a.add(url),{label:'Add '+a.label+' entry'});
      useName('secondphone-'+from);
      run(a.program,a.remove(),{label:'Remove '+a.label+' entry'});
      moved.push(a.label);
    }
  }finally{useName(saved);}
  return {moved,skipped};
}

/** What connect would do, without running anything. @param {string} name @param {string} url */
export function connectPlan(name,url){
  const a=AGENTS[name];
  if(a.kind==='app')return ['Show the steps to add SecondPhone in '+a.label+':',...a.signIn(url).map(step=>'  '+step)];
  return ['Check '+a.program+' for an existing '+NAME+' entry','Run: '+a.program+' '+a.add(shown(url)).join(' '),'Verify the entry, and read the phone\'s OAuth metadata'];
}

/**
 * Register a CLI agent, or return the steps for a chat app.
 * @param {string} name @param {string} url
 * @returns {Promise<{agent:string,label:string,result:string,steps:string[],doc:string,oauth?:string}>}
 */
export async function connectAgent(name,url){
  url=validateConnectorUrl(url);
  const a=AGENTS[name];
  const doc=DOCS+name+'.md';
  if(a.kind==='app')return {agent:name,label:a.label,result:'Steps to add the connector',steps:a.signIn(url),doc};
  const existing=a.get();
  let result;
  if(existing){
    if(existing!==url)throw new Error(a.label+' already has another '+NAME+' address. Remove it first: '+a.program+' '+a.remove().join(' '));
    result='Already registered';
  }else{
    run(a.program,a.add(url),{label:'Register '+a.label});
    if(a.get()!==url)throw new Error(a.label+' registration could not be verified.');
    result=name==='claude'?'Registered in user scope':'Registered';
  }
  const oauth=await oauthCheck(url);
  return {agent:name,label:a.label,result,steps:a.signIn(url),doc,oauth};
}

/** Read the phone's OAuth metadata the way an MCP client discovers it. @param {string} url */
export async function oauthCheck(url){
  if(process.env.SECONDPHONE_NO_NETWORK)return 'Not checked (offline).';
  try{
    const r=await fetch(url,{method:'POST',headers:{'content-type':'application/json'},body:'{}',redirect:'error',signal:AbortSignal.timeout(8000)});
    const meta=r.headers.get('www-authenticate')?.match(/resource_metadata="([^"]+)"/)?.[1];
    if(r.status!==401||!meta)return 'The phone did not ask for sign-in as expected (HTTP '+r.status+'). Check that the app shows Live.';
    const m=await (await fetch(meta,{redirect:'error',signal:AbortSignal.timeout(8000)})).json();
    const issuer=m.authorization_servers?.[0];
    if(!issuer)return 'OAuth metadata has no authorization server.';
    const as=await (await fetch(new URL('/.well-known/oauth-authorization-server'+new URL(issuer).pathname.replace(/\/$/,''),issuer),{redirect:'error',signal:AbortSignal.timeout(8000)})).json();
    return as.authorization_endpoint&&as.token_endpoint?'OAuth metadata OK':'OAuth metadata is incomplete.';
  }catch{return 'Could not reach the phone to read OAuth metadata. The entry is saved; sign in when the phone is online.';}
}

/** Which CLI agents have a SecondPhone entry. Read-only. */
export function registered(){
  /** @type {{agent:string,label:string,url?:string,installed:boolean}[]} */
  const rows=[];
  for(const [name,a] of Object.entries(AGENTS)){
    if(a.kind!=='cli')continue;
    const installed=!spawnSync(a.program,['--version'],{timeout:15000}).error;
    let url;
    try{url=installed?a.get():undefined;}catch{url='(another scope)';}
    rows.push({agent:name,label:a.label,installed,url:url?shown(url):undefined});
  }
  return rows;
}

/** Commands that remove every CLI registration that exists. */
export function removalPlan(){
  const rows=[];
  for(const [name,a] of Object.entries(AGENTS)){
    if(a.kind!=='cli')continue;
    let present=false;
    try{present=Boolean(a.get());}catch{}
    if(present)rows.push({agent:name,label:a.label,program:a.program,args:a.remove()});
  }
  return rows;
}

/** @param {{program:string,args:string[],label:string}} row */
export function removeRegistration(row){run(row.program,row.args,{label:'Remove '+row.label+' entry'});}

/** Steps to remove a connector from chat apps, which only their owner can do. */
export const APP_REMOVAL = [
  'Meta Muse: muse.ai, Settings, Connectors, SecondPhone, Remove.',
  'ChatGPT: Settings, Apps & Connectors, SecondPhone, Delete.',
  'Claude Duet and claude.ai: Settings, Connectors, SecondPhone, Remove.',
  'Pickle: ask it to forget the SecondPhone connection, then tap Revoke for it in the app.',
  'On the phone, Paired AI on the Home tab: Revoke cuts one AI off at once, Revoke All cuts off every one.',
];
