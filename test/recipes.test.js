import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {readdirSync} from 'node:fs';
import {spawnSync} from 'node:child_process';
import {recipePrompt} from '../lib/core.js';
import {loadRecipes,validateManifest} from '../lib/recipes.js';

const FILES={kakao_send:'kakaotalk/send.js',kakao_read:'kakaotalk/read.js',kakao_share_send:'kakaotalk/share.js',notification_summary:'system/notification_summary.js',ig_schedule_carousel:'instagram/recipe.js'};
const load=name=>readFileSync(new URL('../recipes/'+FILES[name],import.meta.url),'utf8');
const GLOBALS=['args','openApp','click','find','read','readList','readField','type','wait','globalAction','notifications','sleep','log','output','recipeCheckpoint'];
const SELF='나와의 채팅 ';

/** A stand-in for the script runtime and for KakaoTalk's main screen, search, and chat room. @param {any} o */
function phone(o) {
  const s={boxLate:o.boxLate??0,focusFails:o.focusFails??0,hiddenFocus:o.hiddenFocus??0,hidden:'',screen:'home',open:-1,draft:'',query:'',tab:'all',opens:0,calls:[],rooms:o.rooms.map(r=>({messages:[],preview:'hi',...r}))};
  const err=(code,outcome='not_sent')=>Object.assign(new Error(code),{code,outcome});
  const mutate=(name,detail)=>s.calls.push(name+(detail===undefined?'':':'+detail));
  // Search lists rooms whose name or member list contains the query; a row reads "<name> <last message> <time>".
  const rows=()=>s.screen==='search'&&s.tab==='rooms'&&s.query?s.rooms.map((r,i)=>({r,i}))
    .filter(({r})=>(r.title+' '+(r.members??'')).toLowerCase().includes(s.query.toLowerCase()))
    .map(({r,i})=>({node_id:100+i,text:(r.self?SELF:'')+r.title+' '+r.preview+' 오후 1:00',desc:''})):[];
  const api={
    sleep:()=>{}, log:()=>{}, output:()=>{},
    recipeCheckpoint:o.noGuard?undefined:(stage,category)=>{mutate('checkpoint',stage+':'+category);return true;},
    openApp:pkg=>{mutate('openApp',pkg); if(o.startInRoom!==undefined){s.screen='room';s.open=o.startInRoom;}else s.screen='main'; return {launched:true};},
    globalAction:name=>{
      mutate('global',name);
      if(name!=='back')return {};
      if(s.screen==='main'){mutate('LEFT_APP');s.screen='home';}
      else {s.screen='main';s.open=-1;s.query='';s.tab='all';}
      return {};
    },
    find:sel=>{
      let matches=[];
      if(sel.res_id==='toolbar_main_title_text')matches=s.screen==='main'&&!o.noMainTitle?[{node_id:1,text:o.mainTab??'채팅'}]:[];
      else if(sel.res_id==='bubble')matches=s.screen==='room'&&!sel.text?s.rooms[s.open].messages.map((m,i)=>({node_id:300+i,text:''})):[]; // a bubble's own text is empty on the real app
      else if(sel.res_id==='toolbar_default_title_text')matches=s.screen==='room'?[{node_id:2,text:'',desc:s.rooms[s.open].title}]:[];
      else if(sel.res_id==='message_edit_text')matches=s.screen==='room'?[{node_id:3,text:s.draft,desc:''}]:[];
      // Reading order on the real screen: the hidden helper field comes first, the visible search box second.
      else if(sel.res_id==='input_focus')matches=s.screen==='search'?[{node_id:11,text:s.hidden,res_id:'input_focus'}]:[];
      else if(sel.class==='EditText')matches=s.screen!=='search'?[]:s.boxLate-->0?[{node_id:11,text:s.hidden,res_id:'input_focus'}]:[{node_id:11,text:s.hidden,res_id:'input_focus'},{node_id:10,text:s.query,res_id:'',hint:'search'}];
      // Chat list rows carry everything in the description: "[나, ]<name>, <last message>, <time>".
      else if(sel.class==='Button'&&sel.text&&s.screen==='main')matches=s.rooms.map((r,i)=>({node_id:400+i,text:'',desc:(r.self?'나, ':'')+r.title+', '+r.preview+', 오후 1:00',hidden:r.self&&o.selfOffList}))
        .filter(m=>!m.hidden&&m.desc.toLowerCase().includes(sel.text.toLowerCase()));
      else if(sel.class==='Button'&&sel.text)matches=rows().filter(m=>m.text.toLowerCase().includes(sel.text.toLowerCase()));
      return {package:s.screen==='home'?'com.sec.android.app.launcher':'com.kakao.talk',count:matches.length,matches};
    },
    // As on the real app: results that fit on screen are not a scrolling list at all, so readList has nothing to read.
    readList:()=>{s.calls.push('readList'); if(!o.moreResults&&!o.resultsScrolled)throw err('no_list'); return {items:rows().map(r=>({text:r.text})),reached_end:!o.moreResults,scrolls:1};},
    read:()=>({nodes:s.screen==='room'?[{res_id:'toolbar_default_title_text',desc:s.rooms[s.open].title},...s.rooms[s.open].messages.map((m,i)=>({node_id:300+i,res_id:'bubble',text:m})),{res_id:'message_edit_text',text:s.draft}]:s.screen==='main'?s.rooms.map((r,i)=>({node_id:400+i,class:'Button',text:(r.self?'나와의 채팅 | ':'')+r.title+' | '+r.preview+' | 오후 1:00',desc:(r.self?'나, ':'')+r.title+', '+r.preview+', 오후 1:00',hidden:r.self&&o.selfOffList})).filter(m=>!m.hidden):[]}),
    readField:()=>{throw new Error('recipes read fields through find(), which can skip the settle wait');},
    type:t=>{
      if(t.ime_fallback){
        if(s.screen!=='search'||s.focusFails-->0)throw err('no_focused_field');
        // Seen on the phone: focus can sit on KakaoTalk's hidden helper field, which takes the text and searches nothing.
        if(!s.boxFocused||s.hiddenFocus-->0){s.hidden=t.text;return {};}
        s.query=t.text; s.tab='all'; return {};
      }
      if(t.target&&t.target.res_id==='input_focus'){ if(s.screen!=='search')throw err('no_match'); s.hidden=t.text; return {}; }
      if(s.screen!=='room'||t.target.res_id!=='message_edit_text')throw err('no_match');
      mutate('type',t.text); s.draft=o.mangleDraft?t.text+'?':t.text; return {};
    },
    wait:sel=>{
      if(sel.res_id==='message_edit_text'){ if(s.screen==='room')return {}; throw err('wait_timeout'); }
      if(sel.text==='채팅방'){ if(s.screen==='search'&&s.query)return {}; throw err('wait_timeout'); }
      if(sel.class==='EditText'){ if(s.screen==='search')return {}; throw err('wait_timeout'); }
      if(sel.class==='ToggleButton'){ if(s.screen==='search'&&s.tab==='rooms')return {}; throw err('wait_timeout'); }
      if(sel.text&&!sel.res_id&&s.screen==='room'&&s.rooms[s.open].messages.includes(sel.text))return {};
      throw err('wait_timeout');
    },
    click:target=>{
      if(target===10||target===11){ if(s.screen!=='search')throw err('stale_node'); s.boxFocused=target===10; return {}; }
      if(typeof target==='number'){
        const fromList=s.screen==='main'&&target>=400&&target<400+s.rooms.length;
        if(!fromList&&!rows().some(r=>r.node_id===target))throw err('stale_node');
        const index=fromList?target-400:target-100;
        s.opens++; mutate(fromList?'openFromList':'openRoom',index);
        s.open=o.redirectOpen&&o.redirectOpen.at===s.opens?o.redirectOpen.to:index; s.screen='room'; return {};
      }
      if(target.desc==='검색'){
        if(s.screen==='room'){mutate('IN_ROOM_SEARCH');return {};}
        if(s.screen!=='main')throw err('no_match');
        mutate('search'); s.screen='search'; s.query=''; s.tab='all'; s.boxFocused=false; return {};
      }
      if(target.class==='EditText'){ if(s.screen!=='search')throw err('no_match'); s.boxFocused=false; return {}; } // index 0 is the hidden field
      if(target.text==='채팅방'){ if(s.screen!=='search'||!s.query)throw err('no_match'); s.tab='rooms'; return {}; }
      if(target.res_id==='send_button_layout'){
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

/** Run a recipe with its gate forced on (or off). @param {string} name @param {any} args @param {any} o @param {boolean} [verified] */
function run(name,args,o,verified=true) {
  const code=load(name);
  assert.equal(code.match(/^\s*verified: (?:true|false),$/mg).length,1);
  const p=phone(o);
  const fn=new Function(...GLOBALS,code.replace(/^(\s*verified: )(?:true|false),$/m,'$1'+verified+','));
  const result=fn(Object.freeze({...args}),...GLOBALS.slice(1).map(g=>p.api[g]));
  return {result,calls:p.s.calls,rooms:p.s.rooms,state:p.s};
}
const sends=calls=>calls.filter(c=>c.startsWith('send')||c.startsWith('type'));
const never=calls=>assert.equal(calls.some(c=>c==='LEFT_APP'||c==='IN_ROOM_SEARCH'),false,calls.join(','));
const ROOMS=[{title:'Family'},{title:'Team'},{title:'Team A'},{title:'Me',self:true},{title:'Club',members:'Family Tea'}];

test('Kakao recipes refuse before any phone access without self:true or the safety-capable app', () => {
  for(const name of ['kakao_send','kakao_read']){
    for(const self of [undefined,false]){
      const r=run(name,{room:'Me',text:'x',n:1,self},{rooms:ROOMS});
      assert.equal(r.result.status,'self_chat_required');
      assert.deepEqual(r.calls,[]);
    }
    const r=run(name,{room:'Me',text:'x',n:1,self:true},{rooms:ROOMS,noGuard:true});
    assert.equal(r.result.status,'recipe_requires_update');
    assert.deepEqual(r.calls,[]);
  }
});

test('Kakao recipes never search or open an unmarked row when the marked self chat is not visible', () => {
  for(const name of ['kakao_send','kakao_read']){
    for(const o of [{selfOffList:true},{mainTab:'친구'},{rooms:[{title:'Me',preview:'ordinary'}]}]){
      const r=run(name,{room:'Me',text:'x',n:1,self:true},{rooms:ROOMS,...o});
      assert.equal(r.result.status,'self_chat_not_visible');
      assert.equal(r.calls.some(c=>c==='search'||c.startsWith('openRoom')||c.startsWith('openFromList')),false);
    }
  }
  const forged=run('kakao_send',{room:'Me',text:'x',self:true},{rooms:[{title:'나',preview:'Me, misleading'}]});
  assert.equal(forged.result.status,'self_chat_not_visible');
  assert.equal(forged.calls.some(c=>c.startsWith('openFromList')),false);
});

test('Kakao send records a fixed-category audit trail without including arguments', () => {
  const r=run('kakao_send',{room:'Me',text:'private sample',self:true},{rooms:ROOMS});
  assert.equal(r.result.status,'sent');
  assert.deepEqual(r.calls.filter(c=>c.startsWith('checkpoint:')),['checkpoint:app_open:unknown','checkpoint:self_row_found:self','checkpoint:room_entered:self','checkpoint:send_tapped:self','checkpoint:send_confirmed:self']);
});

test('with the gate off a recipe does nothing', () => {
  for(const name of ['kakao_send','kakao_read']){
    const r=run(name,{room:'Family',text:'hi',n:3},{rooms:ROOMS},false);
    assert.equal(r.result.status,'recipe_unverified');
    assert.deepEqual(r.calls,[]);
  }
});

test('kakao_send sends once to the marked self-chat and confirms the new bubble', () => {
  const r=run('kakao_send',{room:'Me',text:'hello there',self:true},{rooms:ROOMS});
  assert.deepEqual(r.result,{status:'sent',sent:true,confirmed:true,room:'Me',self_chat:true});
  assert.deepEqual(r.rooms.map(x=>x.messages),[[],[],[],['hello there'],[]]);
  assert.equal(r.calls.filter(c=>c.startsWith('send')).length,1);
  never(r.calls);
});

test('kakao_send leaves an already open room and never uses search or sends there', () => {
  const r=run('kakao_send',{room:'Me',text:'hi',self:true},{rooms:ROOMS,startInRoom:1});
  assert.equal(r.result.status,'sent');
  assert.deepEqual(r.rooms.map(x=>x.messages.length),[0,0,0,1,0]);
  assert.equal(r.calls.includes('search'),false);
  never(r.calls);
});

test('backing out stops the moment KakaoTalk is no longer in front', () => {
  const r=run('kakao_send',{room:'Me',text:'hi',self:true},{rooms:ROOMS,noMainTitle:true});
  assert.equal(r.result.status,'chat_list_not_found');
  assert.equal(r.calls.filter(c=>c==='global:back').length,1);
  assert.deepEqual(sends(r.calls),[]);
  assert.equal(r.calls.some(c=>c==='IN_ROOM_SEARCH'),false);
});

test('a mismatched title after clicking the marked row stops before typing', () => {
  const r=run('kakao_send',{room:'Me',text:'hi',self:true},{rooms:ROOMS,redirectOpen:{at:1,to:1}});
  assert.equal(r.result.status,'room_not_found');
  assert.equal(r.result.sent,false);
  assert.deepEqual(sends(r.calls),[]);
  assert.deepEqual(r.rooms.flatMap(x=>x.messages),[]);
  assert.equal(r.state.screen,'main');
});

test('multiple marked rows refuse without opening any room', () => {
  const r=run('kakao_send',{room:'Me',text:'note',self:true},{rooms:[...ROOMS,{title:'Me',self:true}]});
  assert.equal(r.result.status,'self_chat_not_visible');
  assert.equal(r.calls.some(c=>c.startsWith('openFromList')||c.startsWith('openRoom')),false);
});

test('an uncertain send is never retried, and an unconfirmed one is reported as such', () => {
  let calls=[];
  assert.throws(()=>{
    const p=phone({rooms:ROOMS,sendUnknown:true}); calls=p.s.calls;
    new Function(...GLOBALS,load('kakao_send').replace(/^(\s*verified: )(?:true|false),$/m,'$1true,'))(Object.freeze({room:'Me',text:'hi',self:true}),...GLOBALS.slice(1).map(g=>p.api[g]));
  },/outcome unknown/);
  assert.equal(calls.filter(c=>c.startsWith('send')).length,1);
  const r=run('kakao_send',{room:'Me',text:'hi',self:true},{rooms:ROOMS,sendSwallowed:true});
  assert.deepEqual(r.result,{status:'sent',sent:true,confirmed:false,room:'Me',self_chat:true});
  assert.equal(r.calls.filter(c=>c.startsWith('send')).length,1);
  const repeat=run('kakao_send',{room:'Me',text:'same',self:true},{rooms:[{title:'Me',self:true,messages:['same']}]});
  assert.equal(repeat.result.confirmed,true);
  assert.deepEqual(repeat.rooms[0].messages,['same','same']);
});

test('a draft that does not equal the requested text is not sent', () => {
  const r=run('kakao_send',{room:'Me',text:'hi',self:true},{rooms:ROOMS,mangleDraft:true});
  assert.equal(r.result.status,'draft_mismatch');
  assert.equal(r.calls.some(c=>c.startsWith('send')),false);
});

test('bad arguments stop before the phone is touched', () => {
  for(const args of [{},{room:'Family'},{room:'',text:'x'},{room:' Family',text:'x'},{room:'Family',text:''},{room:5,text:'x'},{room:'Family',text:'x'.repeat(2001)},{room:'Family',text:'x',self:'yes'}]){
    const r=run('kakao_send',args,{rooms:ROOMS});
    assert.equal(r.result.status,'invalid_args');
    assert.deepEqual(r.calls,[]);
  }
  assert.equal(run('kakao_read',{room:'Family',n:0},{rooms:ROOMS}).result.status,'invalid_args');
  assert.equal(run('kakao_read',{room:'Family',n:51},{rooms:ROOMS}).result.status,'invalid_args');
});

test('kakao_read returns the last n messages of the exact room and counts only that room in notifications', () => {
  const rooms=[{title:'Me',self:true,messages:['a','b','c','d']},{title:'Team',messages:['secret']}];
  const notifications=[{package:'com.kakao.talk',title:'Me',text:'d'},{package:'com.kakao.talk',title:'Team',text:'secret'},{package:'com.kakao.talk',title:'Me',text:'c'}];
  const r=run('kakao_read',{room:'Me',n:2,self:true},{rooms,notifications});
  assert.deepEqual(r.result,{status:'read',room:'Me',self_chat:true,messages:['c','d'],count:2,pending_notifications:2});
  assert.deepEqual(sends(r.calls),[]);
  assert.equal(JSON.stringify(r.result).includes('secret'),false);
  const dup=run('kakao_read',{room:'Team',n:2,self:true},{rooms:[...rooms,{title:'Team'}],notifications});
  assert.equal(dup.result.status,'self_chat_not_visible');
  assert.equal(JSON.stringify(dup.result).includes('secret'),false);
  assert.deepEqual(sends(dup.calls),[]);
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
  assert.deepEqual(recipes.map(r=>r.name).sort(),['ig_schedule_carousel','kakao_read','kakao_send','kakao_share_send','notification_summary']);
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
  assert.deepEqual(out.recipes.map(r=>r.name).sort(),['ig_schedule_carousel','kakao_read','kakao_send','kakao_share_send','notification_summary']);
  assert.equal(out.prompt,prompt);
});

test('Kakao manifest and setup prompt disclose defaults and historical selector evidence', () => {
  const recipes=loadRecipes();
  for(const r of recipes.filter(r=>r.name.startsWith('kakao_'))){
    // Sending recipes are on once saved (owner decision 2026-12-21); reading stays off.
    assert.equal(r.default_enabled,r.name!=='kakao_read');
    if(r.name==='kakao_share_send'){
      // v2 sends only from a share screen known to be new (2026-12-22).
      assert.equal(r.version,2);
      assert.match(r.verification_note,/new share screen/);
      assert.equal(r.args.to.required,true);
      continue;
    }
    assert.equal(r.version,2);
    assert.equal(r.mock_only,true);
    assert.equal(r.args.self.required,true);
    assert.match(r.verification_note,/mock-tested/);
  }
  assert.match(recipePrompt(recipes),/disabled by default/);
  assert.match(recipePrompt(recipes),/mock-tested/);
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

/** KakaoTalk's share screen as the share recipe sees it. @param {any} o */
function sharePhone(o) {
  const s={screen:'home',query:'',chosen:[],calls:[]};
  // A sheet left open earlier still holds its own text and choice (2026-12-22).
  const leftover=o.leftover??[];
  const err=code=>Object.assign(new Error(code),{code,outcome:'not_sent'});
  const friends=()=>s.query?(o.friends??[]).filter(f=>f.includes(s.query)).map((f,i)=>({node_id:200+i,text:f,clickable:true,class:'ViewGroup'})):[];
  const chats=()=>s.query?[...(o.chats??[]).map(c=>[c,c+', 마지막 메시지']),...(o.groups??[]).map(g=>[g,g+', 3명, 마지막 메시지'])]
    .filter(([c])=>c.includes(s.query)).map(([c,d],i)=>({node_id:300+i,text:'프로필 사진 | '+c,desc:'선택안함, '+d,res_id:'chat_room_list_item',clickable:true})):[];
  const submit=()=>s.chosen.length?[{node_id:9,text:(o.label??(s.chosen.length+' 보내기')),res_id:'submit_button',clickable:true}]:[];
  const chips=()=>s.chosen.map((c,i)=>({node_id:500+i,text:'삭제 | '+(o.chipAs??c),class:'Button',clickable:true}));
  const api={
    sleep:()=>{}, log:()=>{}, output:()=>{}, openApp:()=>{throw new Error('no openApp');}, readList:()=>{throw err('no_list');}, readField:()=>{throw new Error('no');}, notifications:()=>({notifications:[]}),
    recipeCheckpoint:(stage,cat)=>{s.calls.push('checkpoint:'+stage+':'+cat);return true;},
    intent:p=>{s.calls.push('intent:'+p.package+':'+p.component+':'+p.text); const fresh=o.oldApp?{}:{fresh_task:true};
      if(o.noShare)return fresh; s.screen='share'; s.chosen=[...leftover]; return fresh;},
    globalAction:name=>{s.calls.push('global:'+name); if(name==='home')s.screen='home'; return {};},
    find:sel=>{
      let m=[];
      if(s.screen==='share'){
        if(sel.res_id==='edit_text')m=[{node_id:1,text:s.query}];
        else if(sel.res_id==='submit_button')m=submit();
        else if(sel.desc==='나에게')m=o.noSelf?[]:[{node_id:8,desc:o.selfDesc??'나에게',res_id:'container'}];
      }
      return {package:s.screen==='share'?'com.kakao.talk':'com.sec.android.app.launcher',count:m.length,matches:m};
    },
    read:()=>({nodes:s.screen==='share'?[{node_id:1,res_id:'edit_text',text:s.query},...chips(),...friends(),...chats(),...submit()]:[]}),
    type:t=>{ if(s.screen!=='share'||t.target.res_id!=='edit_text')throw err('no_match'); s.calls.push('type:'+t.text); s.query=t.text; return {}; },
    wait:sel=>{ if(s.screen==='share'&&(sel.res_id==='edit_text'||(sel.res_id==='submit_button'&&s.chosen.length)||sel.text))return {}; throw err('wait_timeout'); },
    click:id=>{
      if(id===9){ s.calls.push('send:'+s.chosen.join('+')); if(!o.stuck)s.screen='home'; return {}; }
      if(id===8){ s.calls.push('self'); if(o.selfSelects)s.chosen=['나에게']; else s.screen='home'; return {}; }
      const f=friends().find(n=>n.node_id===id), c=chats().find(n=>n.node_id===id);
      if(!f&&!c)throw err('stale_node');
      s.calls.push('choose:'+(f?f.text:c.desc)); s.query=''; s.chosen.push(f?f.text.split(' | ')[0]:c.desc.split(', ')[1]); return {};
    },
  };
  return {s,api};
}

function runShare(args,o,verified=true) {
  const code=readFileSync(new URL('../recipes/kakaotalk/share.js',import.meta.url),'utf8');
  assert.equal(code.match(/^\s*verified: (?:true|false),$/mg).length,1);
  const p=sharePhone(o);
  const names=[...GLOBALS,'intent'];
  const fn=new Function(...names,code.replace(/^(\s*verified: )(?:true|false),$/m,'$1'+verified+','));
  const result=fn(Object.freeze({...args}),...names.slice(1).map(g=>p.api[g]));
  return {result,calls:p.s.calls};
}
const sendTaps=calls=>calls.filter(c=>c.startsWith('send:')||c==='self');

test('kakao_share_send sends once to the one exact friend and leaves with Home', () => {
  const r=runShare({to:'Kim Bo',text:'[test] hi'},{friends:['Kim Bo','Kim Boa'],chats:['Kim Bo group']});
  assert.equal(r.result.status,'sent'); assert.equal(r.result.sent,true);
  assert.deepEqual(sendTaps(r.calls),['send:Kim Bo']);
  assert.ok(r.calls.includes('intent:com.kakao.talk:com.kakao.talk.activity.RecentExcludeIntentFilterActivity:[test] hi'));
  assert.equal(r.calls.some(c=>c==='global:back'),false);
  assert.equal(r.calls.at(-1),'global:home');
});

test('kakao_share_send stops before choosing when the name is not exactly one recipient', () => {
  for(const [o,status] of [[{friends:['Kim Bo','Kim Bo']},'recipient_not_unique'],[{friends:['Kim Boa']},'recipient_not_found'],
    [{chats:['Kim Bo','Kim Bo']},'recipient_not_unique'],[{noShare:true},'share_screen_not_found']]){
    const r=runShare({to:'Kim Bo',text:'x'},o);
    assert.equal(r.result.status,status); assert.equal(r.result.sent,false);
    assert.equal(r.calls.some(c=>c.startsWith('choose:')||c.startsWith('send:')),false,r.calls.join(','));
  }
  const chat=runShare({to:'Kim Bo',text:'x'},{chats:['Kim Bo']});
  assert.deepEqual(sendTaps(chat.calls),['send:Kim Bo']);
});

test('kakao_share_send never taps send when the choice does not read back', () => {
  for(const o of [{friends:['Kim Bo'],chipAs:'Lee'},{friends:['Kim Bo'],label:'2 보내기'}]){
    const r=runShare({to:'Kim Bo',text:'x'},o);
    assert.equal(r.result.status,'selection_mismatch'); assert.deepEqual(sendTaps(r.calls),[]);
  }
  const stuck=runShare({to:'Kim Bo',text:'x'},{friends:['Kim Bo'],stuck:true});
  // Not seen to close: unknown, never reported as sent, and never tapped again.
  assert.equal(stuck.result.status,'unknown'); assert.equal(stuck.result.sent,null);
  assert.deepEqual(sendTaps(stuck.calls),['send:Kim Bo']);
});

test('kakao_share_send to yourself uses the 나에게 button, then at most one send tap', () => {
  const direct=runShare({to:'나에게',text:'x'},{});
  assert.deepEqual(sendTaps(direct.calls),['self']); assert.equal(direct.result.status,'sent');
  const picked=runShare({to:'나에게',text:'x'},{selfSelects:true});
  assert.deepEqual(sendTaps(picked.calls),['self','send:나에게']);
  const missing=runShare({to:'나에게',text:'x'},{noSelf:true});
  assert.equal(missing.result.status,'recipient_not_found'); assert.deepEqual(sendTaps(missing.calls),[]);
});

test('kakao_share_send never sends from a share screen that is not known to be new', () => {
  for(const [o,to] of [[{oldApp:true,friends:['Kim Bo']},'Kim Bo'],[{oldApp:true},'나에게'],
    [{leftover:['Lee'],friends:['Kim Bo']},'Kim Bo'],[{leftover:['나에게']},'나에게']]){
    const r=runShare({to,text:'new text'},o);
    assert.equal(r.result.status,'share_screen_not_fresh',JSON.stringify(o)); assert.equal(r.result.sent,false);
    assert.deepEqual(sendTaps(r.calls),[]);
    assert.equal(r.calls.some(c=>c.startsWith('choose:')||c.startsWith('type:')),false,r.calls.join(','));
    assert.equal(r.calls.at(-1),'global:home');
  }
});

test('kakao_share_send counts a same-named friend whose row also shows a status, and never picks a group chat', () => {
  const folded=runShare({to:'Kim Bo',text:'x'},{friends:['Kim Bo','Kim Bo | 출장중']});
  assert.equal(folded.result.status,'recipient_not_unique'); assert.deepEqual(sendTaps(folded.calls),[]);
  const group=runShare({to:'Kim Bo',text:'x'},{groups:['Kim Bo']});
  assert.equal(group.result.status,'recipient_not_found'); assert.deepEqual(sendTaps(group.calls),[]);
  const oneToOne=runShare({to:'Kim Bo',text:'x'},{chats:['Kim Bo'],groups:['Kim Bo']});
  assert.deepEqual(sendTaps(oneToOne.calls),['send:Kim Bo']);
});

test('kakao_share_send to yourself asks for the exact 나에게 button and is unknown when nothing closes', () => {
  const src=readFileSync(new URL('../recipes/kakaotalk/share.js',import.meta.url),'utf8');
  assert.match(src,/selfButton: \{desc: '나에게', res_id: 'container'\}/);
  const near=runShare({to:'나에게',text:'x'},{selfDesc:'나에게 보내는 편지'});
  assert.equal(near.result.status,'recipient_not_found'); assert.deepEqual(sendTaps(near.calls),[]);
  const stuck=runShare({to:'나에게',text:'x'},{selfSelects:true,stuck:true});
  assert.equal(stuck.result.status,'unknown'); assert.deepEqual(sendTaps(stuck.calls),['self','send:나에게']);
});

test('kakao_share_send refuses bad arguments and does nothing unverified', () => {
  for(const args of [{text:'x'},{to:' Kim',text:'x'},{to:'Kim,Lee',text:'x'},{to:'Kim',text:'  '},{to:'Kim'},{to:3,text:'x'}]){
    const r=runShare(args,{friends:['Kim']});
    assert.equal(r.result.status,'invalid_args'); assert.deepEqual(r.calls,[]);
  }
  const r=runShare({to:'Kim',text:'x'},{friends:['Kim']},false);
  assert.equal(r.result.status,'recipe_unverified'); assert.deepEqual(r.calls,[]);
});
