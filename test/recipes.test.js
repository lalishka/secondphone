import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {readdirSync} from 'node:fs';
import {spawnSync} from 'node:child_process';
import {recipePrompt} from '../lib/core.js';
import {loadRecipes,validateManifest} from '../lib/recipes.js';

const FILES={kakao_send:'kakaotalk/send.js',kakao_read:'kakaotalk/read.js',notification_summary:'system/notification_summary.js'};
const load=name=>readFileSync(new URL('../recipes/'+FILES[name],import.meta.url),'utf8');
const GLOBALS=['args','status','openApp','click','find','readList','readField','type','wait','globalAction','scroll','notifications','sleep','log','output'];

/** A small stand-in for the script runtime and a chat app. @param {any} o */
function phone(o) {
  const s={screen:'home',open:-1,draft:'',calls:[],rooms:o.rooms.map(r=>({messages:[],preview:'',...r}))};
  const err=(code,outcome='not_sent')=>Object.assign(new Error(code),{code,outcome});
  const mutate=(name,detail)=>s.calls.push(name+(detail===undefined?'':':'+detail));
  const api={
    status:()=>({}), sleep:()=>{}, log:()=>{}, output:()=>{},
    openApp:pkg=>{mutate('openApp',pkg); s.screen=o.startInRoom!==undefined?'room':'chats'; if(o.startInRoom!==undefined)s.open=o.startInRoom; return {launched:true};},
    globalAction:name=>{mutate('global',name); if(name==='back'&&s.screen==='room'){s.screen='chats';s.open=-1;} return {};},
    scroll:()=>({found:false}),
    find:sel=>{
      const q=String(sel.text).toLowerCase(); const matches=[];
      if(s.screen==='chats') s.rooms.forEach((r,i)=>{
        if(r.title.toLowerCase().includes(q))matches.push({node_id:100+i,text:r.title});
        if(r.preview.toLowerCase().includes(q))matches.push({node_id:200+i,text:r.preview});
      });
      if(s.screen==='room'){
        const r=s.rooms[s.open];
        if(r.title.toLowerCase().includes(q))matches.push({node_id:1,text:r.title});
        r.messages.forEach((m,i)=>{if(m.toLowerCase().includes(q))matches.push({node_id:300+i,text:m});});
      }
      return {count:matches.length,matches};
    },
    readList:()=>{
      if(s.screen==='chats')return {items:s.rooms.map(r=>({text:r.title+(r.preview?' | '+r.preview:'')})),reached_end:!o.longList,truncated:Boolean(o.longList)};
      if(s.screen==='room')return {items:s.rooms[s.open].messages.map(m=>({text:m})),reached_end:true};
      return {items:[],reached_end:true};
    },
    readField:sel=>{
      if(s.screen!=='room')throw err('no_match');
      return sel.res_id?s.rooms[s.open].title:s.draft;
    },
    type:t=>{if(s.screen!=='room')throw err('no_match'); mutate('type',t.text); s.draft=o.mangleDraft?t.text+'?':t.text; return {};},
    wait:sel=>{
      if(sel.class){ if(s.screen==='room')return {}; throw err('wait_timeout'); }
      if(s.screen==='room'&&s.rooms[s.open].messages.includes(sel.text))return {};
      throw err('wait_timeout');
    },
    click:target=>{
      if(typeof target==='number'){
        if(s.screen!=='chats'||target<100||target>=100+s.rooms.length)throw err('stale_node');
        mutate('openRoom',target-100); s.open=o.clickOpens??target-100; s.screen='room'; return {};
      }
      if(['채팅','Chats'].includes(target.desc)){
        if(s.screen!=='chats')throw err('no_match');
        mutate('tab'); return {};
      }
      if(['전송','Send'].includes(target.desc)){
        if(s.screen!=='room'||!s.draft)throw err('no_match');
        mutate('send',s.draft);
        if(o.sendUnknown)throw Object.assign(new Error('outcome unknown'),{fatal:true});
        if(!o.sendSwallowed)s.rooms[s.open].messages.push(s.draft);
        s.draft=''; return {};
      }
      throw err('no_match');
    },
    notifications:()=>({notifications:o.notifications??[]}),
  };
  return {s,api};
}

/** @param {string} name @param {any} args @param {any} o @param {boolean} [verified] */
function run(name,args,o,verified=true) {
  let code=load(name);
  if(verified){ assert.equal(code.split('verified: false').length,2); code=code.replace('verified: false','verified: true'); }
  const p=phone(o);
  const fn=new Function(...GLOBALS,code);
  const result=fn(Object.freeze({...args}),...GLOBALS.slice(1).map(g=>p.api[g]));
  return {result,calls:p.s.calls,rooms:p.s.rooms,state:p.s};
}
const sends=calls=>calls.filter(c=>c.startsWith('send')||c.startsWith('type'));
const ROOMS=[{title:'Family',preview:'see you'},{title:'Team',preview:'ok'},{title:'Team A',preview:'Team'}];

test('recipes ship inert until their selectors were checked on a real phone', () => {
  for(const name of ['kakao_send','kakao_read']){
    const r=run(name,{room:'Family',text:'hi',n:3},{rooms:ROOMS},false);
    assert.equal(r.result.status,'recipe_unverified');
    assert.deepEqual(r.calls,[]);
  }
});

test('kakao_send sends once to the one room whose name matches exactly', () => {
  const r=run('kakao_send',{room:'Family',text:'hello there'},{rooms:ROOMS});
  assert.deepEqual(r.result,{status:'sent',sent:true,confirmed:true,room:'Family'});
  assert.deepEqual(r.rooms[0].messages,['hello there']);
  assert.deepEqual(r.rooms[1].messages.concat(r.rooms[2].messages),[]);
  assert.equal(r.calls.filter(c=>c.startsWith('send')).length,1);
});

test('kakao_send works when the app reopens inside another chat room', () => {
  const r=run('kakao_send',{room:'Family',text:'hi'},{rooms:ROOMS,startInRoom:1});
  assert.equal(r.result.status,'sent');
  assert.deepEqual(r.rooms.map(x=>x.messages.length),[1,0,0]);
});

test('duplicate room names return candidates and send nothing', () => {
  const r=run('kakao_send',{room:'Team',text:'hi'},{rooms:[...ROOMS,{title:'Team',preview:'other'}]});
  assert.equal(r.result.status,'ambiguous_room');
  assert.equal(r.result.sent,false);
  assert.deepEqual(r.result.candidates,[{room:'Team',position:2},{room:'Team',position:4}]);
  assert.deepEqual(sends(r.calls),[]);
  assert.equal(r.calls.some(c=>c.startsWith('openRoom')),false);
  assert.equal(JSON.stringify(r.result).includes('other'),false);
});

test('a name that only appears as a substring or as a message preview is not a match', () => {
  const none=run('kakao_send',{room:'Tea',text:'hi'},{rooms:ROOMS});
  assert.equal(none.result.status,'room_not_found');
  assert.deepEqual(sends(none.calls),[]);
  // "Team" is a room title and also another room's preview: refuse rather than guess which node is the title.
  const preview=run('kakao_send',{room:'Team',text:'hi'},{rooms:ROOMS});
  assert.equal(preview.result.status,'ambiguous_on_screen');
  assert.deepEqual(sends(preview.calls),[]);
});

test('if the opened room is not the requested one, the script backs out without typing', () => {
  const r=run('kakao_send',{room:'Family',text:'hi'},{rooms:ROOMS,clickOpens:1});
  assert.equal(r.result.status,'wrong_room');
  assert.equal(r.result.sent,false);
  assert.deepEqual(sends(r.calls),[]);
  assert.equal(r.calls.at(-1),'global:back');
  assert.deepEqual(r.rooms.flatMap(x=>x.messages),[]);
});

test('a chat list that could not be read to its end is refused, since uniqueness is unproven', () => {
  const r=run('kakao_send',{room:'Family',text:'hi'},{rooms:ROOMS,longList:true});
  assert.equal(r.result.status,'chat_list_not_fully_read');
  assert.deepEqual(sends(r.calls),[]);
});

test('an uncertain send is never retried, and an unconfirmed one is reported as such', () => {
  let calls=[];
  assert.throws(()=>{
    const p=phone({rooms:ROOMS,sendUnknown:true}); calls=p.s.calls;
    new Function(...GLOBALS,load('kakao_send').replace('verified: false','verified: true'))(Object.freeze({room:'Family',text:'hi'}),...GLOBALS.slice(1).map(g=>p.api[g]));
  },/outcome unknown/);
  assert.equal(calls.filter(c=>c.startsWith('send')).length,1);
  const r=run('kakao_send',{room:'Family',text:'hi'},{rooms:ROOMS,sendSwallowed:true});
  assert.deepEqual(r.result,{status:'sent',sent:true,confirmed:false,room:'Family'});
  assert.equal(r.calls.filter(c=>c.startsWith('send')).length,1);
});

test('a draft that does not equal the requested text is not sent', () => {
  const r=run('kakao_send',{room:'Family',text:'hi'},{rooms:ROOMS,mangleDraft:true});
  assert.equal(r.result.status,'draft_mismatch');
  assert.equal(r.calls.some(c=>c.startsWith('send')),false);
});

test('bad arguments stop before the phone is touched', () => {
  for(const args of [{},{room:'Family'},{room:'',text:'x'},{room:'A | B',text:'x'},{room:'Family',text:''},{room:5,text:'x'},{room:'Family',text:'x'.repeat(2001)}]){
    const r=run('kakao_send',args,{rooms:ROOMS});
    assert.equal(r.result.status,'invalid_args');
    assert.deepEqual(r.calls,[]);
  }
  assert.equal(run('kakao_read',{room:'Family',n:0},{rooms:ROOMS}).result.status,'invalid_args');
  assert.equal(run('kakao_read',{room:'Family',n:51},{rooms:ROOMS}).result.status,'invalid_args');
});

test('kakao_read returns the last n messages of the exact room and counts only that room in notifications', () => {
  const rooms=[{title:'Family',preview:'c',messages:['a','b','c','d']},{title:'Team',preview:'x',messages:['secret']}];
  const notifications=[{package:'com.kakao.talk',title:'Family',text:'d'},{package:'com.kakao.talk',title:'Team',text:'secret'},{package:'com.kakao.talk',title:'Family',text:'c'}];
  const r=run('kakao_read',{room:'Family',n:2},{rooms,notifications});
  assert.deepEqual(r.result,{status:'read',room:'Family',messages:['c','d'],count:2,pending_notifications:2});
  assert.deepEqual(sends(r.calls),[]);
  assert.equal(JSON.stringify(r.result).includes('secret'),false);
  const dup=run('kakao_read',{room:'Team',n:2},{rooms:[...rooms,{title:'Team',preview:'y'}],notifications});
  assert.equal(dup.result.status,'ambiguous_room');
  assert.equal(dup.calls.some(c=>c.startsWith('openRoom')),false);
  assert.equal(JSON.stringify(dup.result).includes('secret'),false);
});

test('recipes fit the script runtime: shared room check, ES5 syntax, size limit, no private names', () => {
  const block=code=>code.split('// --- shared: open one exact room ---')[1].split('// --- end shared ---')[0];
  assert.equal(block(load('kakao_send')),block(load('kakao_read')));
  for(const name of ['kakao_send','kakao_read']){
    const code=load(name);
    assert.ok(Buffer.byteLength(code)<32*1024);
    assert.doesNotMatch(code.replace(/\/\/.*$/gm,''),/=>|\b(let|const|async|await)\b|\bclass\s+\w|`/);
    assert.doesNotMatch(code,/김덕환/);
  }
});

test('manifests describe every shipped recipe, and the CLI list is built from them', () => {
  const recipes=loadRecipes();
  assert.deepEqual(recipes.map(r=>r.name).sort(),['kakao_read','kakao_send','notification_summary']);
  for(const r of recipes){
    assert.equal(r.path,'recipes/'+FILES[r.name]);
    assert.match(r.name,/^[a-z0-9][a-z0-9_-]{0,63}$/);
    const code=load(r.name);
    const gate=code.match(/^\s*verified: (true|false),$/m);
    if(gate)assert.equal(String(r.verified),gate[1],r.name+': manifest and script gate must agree');
    for(const key of Object.keys(r.args))assert.ok(code.includes('args.'+key),r.name+' never reads args.'+key);
  }
  const prompt=recipePrompt(recipes);
  for(const r of recipes){assert.ok(prompt.includes(r.name)); assert.ok(prompt.includes(r.path));}
  for(const n of ['phone_scripts','phone_run_script','approv','room, text','not verified on a real phone'])assert.ok(prompt.includes(n),n);
  assert.match(prompt,/not installed automatically/);
  const cli=spawnSync(process.execPath,['bin/secondphone.js','recipes','install','--json'],{encoding:'utf8'});
  assert.equal(cli.status,0,cli.stderr);
  const out=JSON.parse(cli.stdout);
  assert.deepEqual(out.recipes.map(r=>r.name).sort(),['kakao_read','kakao_send','notification_summary']);
  assert.equal(out.prompt,prompt);
});

test('a manifest cannot claim verified without a tested device and timing', () => {
  const base={name:'demo_recipe',file:'recipe.js',description:'Does one thing.',args:{room:{type:'string',required:true,description:'Exact name'}},verified:false,tested_with:null,timing_ms:null};
  const ok=r=>validateManifest({recipes:[r]},'demo');
  assert.equal(ok(base)[0].name,'demo_recipe');
  const tested={app_version:'1.2.3',android:'17',device:'SM-TEST',date:'2026-12-18'};
  assert.equal(ok({...base,verified:true,tested_with:tested,timing_ms:{median:4200,n:5}})[0].verified,true);
  assert.throws(()=>ok({...base,verified:true}),/tested_with/);
  assert.throws(()=>ok({...base,verified:true,tested_with:tested}),/timing_ms/);
  assert.throws(()=>ok({...base,verified:true,tested_with:{...tested,date:'yesterday'},timing_ms:{median:1,n:5}}),/tested_with/);
  assert.throws(()=>ok({...base,verified:true,tested_with:tested,timing_ms:{median:0,n:0}}),/timing_ms/);
  assert.throws(()=>ok({...base,name:'Bad Name'}),/name/);
  assert.throws(()=>ok({...base,file:'../escape.js'}),/file/);
  assert.throws(()=>ok({...base,args:{room:{type:'object'}}}),/args/);
  assert.throws(()=>ok({...base,verified:'yes'}),/verified/);
  assert.throws(()=>validateManifest({},'demo'),/recipes/);
});

test('the template is a valid starting point and every recipe folder has its three documents', () => {
  const root=new URL('../recipes/',import.meta.url);
  for(const dir of ['_template','kakaotalk','system']){
    const names=readdirSync(new URL(dir+'/',root));
    for(const need of ['README.md','manifest.json'])assert.ok(names.includes(need),dir+'/'+need);
    validateManifest(JSON.parse(readFileSync(new URL(dir+'/manifest.json',root),'utf8')),dir);
  }
  assert.ok(readdirSync(new URL('_template/',root)).includes('recipe.js'));
  assert.ok(readdirSync(new URL('_template/',root)).includes('recipe.test.js'));
  assert.equal(loadRecipes().some(r=>r.path.includes('_template')),false);
});

/** @param {any} args @param {any[]} list */
function summary(args,list) {
  const calls=[];
  const fn=new Function('args','notifications',load('notification_summary'));
  const result=fn(Object.freeze({...args}),opts=>{calls.push(opts); return {count:list.length,notifications:opts.package_filter?list.filter(n=>n.package===opts.package_filter):list};});
  return {result,calls};
}

test('notification_summary counts by app and conversation from read-only data and never returns message text', () => {
  const list=[
    {package:'com.kakao.talk',title:'Family',text:'private one',posted_at:300,reply_key:'k1'},
    {package:'com.kakao.talk',title:'Family',text:'private two',posted_at:500},
    {package:'com.kakao.talk',title:'Team',text:'private three',posted_at:400,reply_key:'k3'},
    {package:'com.bank.app',title:'Transfer',text:'1,000,000 won',posted_at:100},
  ];
  const all=summary({},list);
  assert.deepEqual(all.calls,[{limit:50}]);
  assert.deepEqual(all.result,{status:'ok',total:4,groups:[
    {package:'com.kakao.talk',title:'Family',count:2,latest_posted_at:500,replyable:true},
    {package:'com.kakao.talk',title:'Team',count:1,latest_posted_at:400,replyable:true},
    {package:'com.bank.app',title:'Transfer',count:1,latest_posted_at:100,replyable:false},
  ]});
  assert.doesNotMatch(JSON.stringify(all.result),/private|won|k1|k3/);
  const one=summary({package:'com.kakao.talk',limit:10},list);
  assert.deepEqual(one.calls,[{limit:10,package_filter:'com.kakao.talk'}]);
  assert.equal(one.result.total,3);
  assert.equal(summary({},[]).result.total,0);
  for(const bad of [{limit:0},{limit:51},{limit:1.5},{package:5},{package:''}]){
    const r=summary(bad,list);
    assert.equal(r.result.status,'invalid_args');
    assert.deepEqual(r.calls,[]);
  }
  const code=load('notification_summary').replace(/\/\/.*$/gm,'');
  assert.doesNotMatch(code,/\b(click|type|openApp|replyNotification|globalAction|scroll)\s*\(/);
  assert.doesNotMatch(code,/=>|\b(let|const)\b|`/);
});
