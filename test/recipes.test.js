import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {readdirSync} from 'node:fs';
import {spawnSync} from 'node:child_process';
import {recipePrompt} from '../lib/core.js';
import {loadRecipes,validateManifest} from '../lib/recipes.js';

const FILES={kakao_share_send:'kakaotalk/share.js',notification_summary:'system/notification_summary.js',ig_schedule_carousel:'instagram/recipe.js'};
const load=name=>readFileSync(new URL('../recipes/'+FILES[name],import.meta.url),'utf8');
const GLOBALS=['args','openApp','click','find','read','readList','readField','type','wait','globalAction','notifications','sleep','log','output','recipeCheckpoint'];

test('manifests describe every shipped recipe, and the CLI list is built from them', () => {
  const recipes=loadRecipes();
  assert.deepEqual(recipes.map(r=>r.name).sort(),['ig_schedule_carousel','kakao_share_send','notification_summary']);
  for(const r of recipes){
    assert.equal(r.path,'recipes/'+FILES[r.name]);
    const code=load(r.name);
    for(const key of Object.keys(r.args))assert.ok(code.includes('args.'+key),r.name+' never reads args.'+key);
  }
  assert.deepEqual(recipes.filter(r=>r.built_in).map(r=>r.name),['kakao_share_send','notification_summary']);
  const prompt=recipePrompt(recipes);
  for(const r of recipes)assert.ok(prompt.includes(r.name));
  assert.match(prompt,/phone_recipe_run/);
  assert.match(prompt,/recipes\/instagram\/recipe\.js/);
  assert.doesNotMatch(prompt,/approv|mock|disabled by default/i);
  const cli=spawnSync(process.execPath,['bin/secondphone.js','recipes','install','--json'],{encoding:'utf8'});
  assert.equal(cli.status,0,cli.stderr);
  const out=JSON.parse(cli.stdout);
  assert.deepEqual(out.recipes.map(r=>r.name).sort(),['ig_schedule_carousel','kakao_share_send','notification_summary']);
  assert.equal(out.prompt,prompt);
});

test('the KakaoTalk share recipe is built in, on by default and asks for one exact recipient', () => {
  const r=loadRecipes().find(r=>r.name==='kakao_share_send');
  assert.equal(r.built_in,true);
  assert.equal(r.default_enabled,true);
  assert.equal(r.version,3);
  assert.equal(r.args.to.required,true);
  assert.equal(loadRecipes().some(r=>r.name==='kakao_send'||r.name==='kakao_read'),false);
});

test('a manifest is checked field by field', () => {
  const base={name:'demo_recipe',file:'recipe.js',description:'Does one thing.',args:{room:{type:'string',required:true,description:'Exact name'}}};
  const ok=r=>validateManifest({recipes:[r]},'demo');
  assert.equal(ok(base)[0].name,'demo_recipe');
  const tested={app_version:'1.2.3',android:'17',device:'SM-TEST',date:'2026-12-18'};
  assert.deepEqual(ok({...base,tested_with:tested,timing_ms:{median:4200,n:5}})[0].tested_with,tested);
  assert.throws(()=>ok({...base,tested_with:{...tested,date:'yesterday'}}),/tested_with/);
  assert.throws(()=>ok({...base,timing_ms:{median:0,n:0}}),/timing_ms/);
  assert.throws(()=>ok({...base,replaces:['nothex']}),/replaces/);
  assert.throws(()=>ok({...base,built_in:'yes'}),/built_in/);
  assert.throws(()=>ok({...base,verified:true}),/tested_with/);
  assert.throws(()=>ok({...base,verified:true,tested_with:tested}),/timing_ms/);
  assert.throws(()=>ok({...base,verified:'yes'}),/verified/);
  assert.throws(()=>ok({...base,name:'Bad Name'}),/name/);
  assert.throws(()=>ok({...base,file:'../escape.js'}),/file/);
  assert.throws(()=>ok({...base,args:{room:{type:'object'}}}),/args/);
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
  const s={screen:'home',query:'',chosen:[],calls:[],sheetLeft:false};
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
      if(o.noShare)return fresh; s.screen='share'; s.sheetLeft=true; s.chosen=[...leftover]; return fresh;},
    globalAction:name=>{s.calls.push('global:'+name); if(name==='home')s.screen='home';
      // Back leaves the search first, then closes the sheet onto the chat list.
      if(name==='back'){ if(s.screen!=='share')throw new Error('Back outside the share screen'); if(s.query)s.query=''; else {s.screen='chats'; s.sheetLeft=false;} } return {};},
    find:sel=>{
      let m=[];
      if(s.screen==='share'){
        if(sel.res_id==='edit_text')m=[{node_id:1,text:s.query}];
        else if(sel.res_id==='handle_container')m=[{node_id:2}];
        else if(sel.res_id==='submit_button')m=submit();
        else if(sel.desc==='나에게')m=o.noSelf?[]:[{node_id:8,desc:o.selfDesc??'나에게',res_id:'container'}];
      }
      return {package:s.screen!=='home'?'com.kakao.talk':'com.sec.android.app.launcher',count:m.length,matches:m};
    },
    read:()=>({nodes:s.screen==='share'?[{node_id:1,res_id:'edit_text',text:s.query},...chips(),...friends(),...chats(),...submit()]:[]}),
    type:t=>{ if(s.screen!=='share'||t.target.res_id!=='edit_text')throw err('no_match'); s.calls.push('type:'+t.text); s.query=t.text; if(o.typeThrows)throw err('set_text_failed'); return {}; },
    wait:sel=>{ if(s.screen==='share'&&(sel.res_id==='edit_text'||(sel.res_id==='submit_button'&&s.chosen.length)||sel.text))return {}; throw err('wait_timeout'); },
    click:id=>{
      if(id===9){ s.calls.push('send:'+s.chosen.join('+')); if(o.sendThrows)throw err('no_match_after'); if(!o.stuck){s.screen='home';s.sheetLeft=false;} return {}; }
      if(id===8){ s.calls.push('self'); if(o.selfSelects)s.chosen=['나에게']; else {s.screen='home';s.sheetLeft=false;} return {}; }
      if(o.chooseThrows)throw err('obscured');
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
  let result, error;
  try { result=fn(Object.freeze({...args}),...names.slice(1).map(g=>p.api[g])); } catch(e) { if(!o.typeThrows&&!o.chooseThrows&&!o.sendThrows)throw e; error=e; }
  return {result,error,calls:p.s.calls,sheetLeft:p.s.sheetLeft};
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

test('kakao_share_send closes its share screen however it ends', () => {
  const cases=[[{},'recipient_not_found'],[{friends:['Kim Bo','Kim Bo']},'recipient_not_unique'],[{friends:['Kim Bo'],chipAs:'Lee'},'selection_mismatch'],
    [{leftover:['Lee'],friends:['Kim Bo']},'share_screen_not_fresh'],[{friends:['Kim Bo'],stuck:true},'unknown'],[{friends:['Kim Bo']},'sent']];
  for(const [o,status] of cases){
    const r=runShare({to:'Kim Bo',text:'x'},o);
    assert.equal(r.result.status,status); assert.equal(r.sheetLeft,false,status); assert.equal(r.calls.at(-1),'global:home');
  }
  // A step that fails is still reported as that error, after the screen is closed.
  for(const [o,code] of [[{typeThrows:true},'set_text_failed'],[{friends:['Kim Bo'],chooseThrows:true},'obscured'],[{friends:['Kim Bo'],sendThrows:true},'no_match_after']]){
    const r=runShare({to:'Kim Bo',text:'x'},o);
    assert.equal(r.error?.code,code); assert.equal(r.sheetLeft,false,code); assert.equal(r.calls.at(-1),'global:home');
  }
  // Without a task known to be new, what lies under the sheet is unknown: Home only.
  assert.equal(runShare({to:'Kim Bo',text:'x'},{oldApp:true}).calls.includes('global:back'),false);
});
