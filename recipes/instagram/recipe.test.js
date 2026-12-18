import {test} from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {spawnSync} from 'node:child_process';

const file = new URL('recipe.js', import.meta.url);
const source = readFileSync(file,'utf8');
const pkg = 'com.instagram.android';
const base = {album:'album-01',caption:'sample draft',audio:'GO!',schedule_at:'2026-12-20T20:50:00+09:00',expect_account:'example'};
const now = Date.parse('2026-12-18T20:41:00+09:00');
class Clock extends Date { static now(){return now;} }
const node = (res_id,text,other={}) => ({res_id,text,...other});
const label = text => node('',text);
const profile = [node('action_bar_username_container','example | 읽지 않은 알림'),node('profile_header_create_button','새로 만들기'),label('옵션')];
const results = rows => [node('action_bar_title','예약된 콘텐츠'),node('recycler_view'),...rows.map(t=>node('scheduled_content_item_container','sample draft | '+t+' 예약됨'))];
const settings = [label('설정 및 활동'),label('계정 유형 및 도구')];
const tools = [node('action_bar_title','계정 유형 및 도구'),label('예약된 콘텐츠')];
const grid = [node('new_post_title','새 게시물'),node('gallery_folder_menu_tv',base.album),node('next_button_textview','다음')];
const photos = order => Array.from({length:7},(_,i)=>node(order.length?'':'gallery_grid_item_thumbnail','',{
  desc:(order.includes(i)?'선택한 미디어 번호 '+(order.indexOf(i)+1):'선택 취소됨')+' 2026년 12월 18일 오후 7:52에 사진 썸네일 생성됨',
  bounds:[100*i,500,100*i+95,595]}));
const ready = [...grid,...photos([])];
function run(changes={},screens=[profile],options={}) {
  const calls=[],logs=[];
  let step=0;
  const current=()=>screens[Math.min(step,screens.length-1)];
  const record=(which,id)=>{ calls.push([which,id]);step++; if(options.unknown===step)throw Object.assign(Error('uncertain'),{outcome:'unknown'}); };
  const globals={args:{...base,...changes}, Date:Clock, log:(...items)=>logs.push(items),sleep:()=>{},output:()=>{},
    status:()=>({foreground_package:pkg,last_actions:options.history??[]}),
    read:()=>({package:options.other===step?'unexpected':pkg,nodes:current().map((x,i)=>({...x,node_id:i+1}))}),
    find:sel=>({package:pkg,matches:current().filter(n=>n.res_id===sel.res_id)}),
    click:(id,opt)=>{const n=current()[id-1];assert.ok(n);record(opt?.long_click?'hold':'tap',n.desc||n.text||n.res_id);},
    globalAction:action=>record(action),scroll:()=>record('scroll'),type:o=>record('type',o.text)};
  const js=source.replace(/verified: (true|false)/,'verified: '+!options.unverified);
  const result=new Function(...Object.keys(globals),js)(...Object.values(globals));
  return {result,calls,logs};
}

test('unverified revisions cannot touch the screen',()=>{
  const r=run({},[profile],{unverified:true});
  assert.equal(r.result?.status,'recipe_unverified');
  assert.deepEqual(r.calls,[]);
});
test('invalid input, including a truthy string or impossible KST date, never acts',()=>{
  for(const changes of [{count:1},{count:2.5},{count:21},{dry_run:'false'},{dry_run:null},{album:'../x'},{caption:' '},{expect_account:''},{audio:''},
    {schedule_at:'2026-12-20T20:50Z'},{schedule_at:'2026-12-20T20:52+09:00'},{schedule_at:'2026-02-30T20:50+09:00'},{schedule_at:'2025-12-20T20:50+09:00'}]){
    const r=run(changes);assert.equal(r.result?.status,'invalid_args');assert.deepEqual(r.calls,[]);
  }
});
test('cooldown is long enough for at most five starts in any ten minutes',()=>{
  for(const age of [0,60000,119999,-100]){
    const r=run({},[profile],{history:[{ts:now-age}]});assert.equal(r.result?.status,'rate_limited');assert.deepEqual(r.calls,[]);
  }
});
test('reject other accounts, other apps, DM and share sheets before any input',()=>{
  for(const [changes,screen,o,reason] of [
    [{expect_account:'exam'},profile,{},'wrong_account'],[{},profile,{other:0},'wrong_app'],
    [{},[...profile,label('메시지 보내기')],{},'unsafe_screen'],[{},[...profile,label('공유 대상')],{},'unsafe_screen']]){
    const r=run(changes,[screen],o);assert.equal(r.result?.status,reason);assert.deepEqual(r.calls,[]);
  }
});
const pre=[profile,settings,tools,results(['Dec 20, 4:50 PM']),results(['Dec 20, 4:50 PM']),tools,settings,profile,
  [node('','게시물',{desc:'새 게시물 만들기'})],[node('new_post_title','새 게시물'),node('gallery_folder_menu_tv','최근')]];
const album=[node('layout_container_bottom_sheet','사진첩 선택'),label('album-01 | 7')];
test('an existing slot on a later page prevents opening the composer',()=>{
  const r=run({},[...pre.slice(0,4),results(['Dec 20, 4:50 PM','Dec 20, 8:50 PM'])]);
  assert.equal(r.result?.status,'duplicate_schedule');assert.equal(r.calls.length,4);
});
test('same month/day but different time is free only after checking list end',()=>{
  const r=run({},[...pre,album,ready]);
  assert.equal(r.result?.status,'match_photos');assert.deepEqual(r.result.bounds,photos([]).map(x=>x.bounds));
  assert.ok(r.logs.length>=3);assert.doesNotMatch(JSON.stringify(r.logs),/album-01|sample draft|example/);
});
test('wrong count, ambiguous album, and album readback all stop before selection',()=>{
  for(const [screen,after,reason] of [[album.concat(label('album-01 | 7')),ready,'ambiguous_album'],
    [[album[0],label('album-01 | 6')],ready,'count_mismatch'],[album,ready.slice(0,-1),'count_mismatch'],
    [album,[grid[0],node('gallery_folder_menu_tv','another'),...photos([])],'wrong_album']]){
    const r=run({},[...pre,screen,after]);assert.equal(r.result?.status,reason);assert.ok(r.calls.length<=11);
  }
});

const order=[4,5,6,0,1,2,3];
const resume={_step:'compose',_at:now,_order:order,_bounds:photos([]).map(n=>n.bounds)};
const editor=[label('비율'),label('오디오'),node('media_thumbnail_tray_button','다음'),
  ...Array.from({length:7},()=>node('thumbnail_image','선택된 사진'))];
const song=node('audio_browser_track_0_x','GO! | 코르티스 • 2:50',{desc:'코르티스님의 GO! 트랙 선택, 2:50'});
const chosen=node('audio_bar_select_tap_target','',{desc:'트랙 선택 코르티스의 GO!'});
const title=node('action_bar_textview_title','새 게시물');
const caption=text=>node('caption_input_text_view',text,{desc:'문구 입력'});
const draft=[title,caption(base.caption),label('GO! | 코르티스'),node('metadata_row_people','사람 태그'),label('위치 추가'),
  label('함께 공유할 위치... | 해제'),node('share_footer_button','',{desc:'공유'}),node('footer_button_container','',{bounds:[0,2134,1080,2298]}),
  node('','옵션 더 보기',{bounds:[0,1998,1080,2134]})];
const field=[node('action_bar_textview_title','캡션'),node('next_button_textview','확인')];
const toggle=node('toggle','',{desc:'이 게시물 예약',checked:false});
const more=node('action_bar_title','옵션 더 보기');
const compose=[ready,...order.map((_,i)=>[...grid,...photos(order.slice(0,i+1))]),editor,
  [label('세로 방향')],[node('bottom_sheet_done_button','완료')],editor,[song],[chosen],
  [...editor,node('audio_pill_empty_background','GO! • 코르티스')],[title,caption(''),label('GO! | 코르티스')],
  [...field,caption('')],[...field,caption(base.caption)],draft,draft,[more,toggle]];
const wheels=(minute='50')=>[node('date_picker_sheet',''),...['12월 20일 (일)','8',minute,'오후'].map((v,i)=>node('numberpicker_input',v,{bounds:[i*200,400,i*200+150,530]})),
  node('bb_primary_action_container','완료'),node('','50',{class:'Button',bounds:[400,530,550,680]})];
const scheduled=[more,node('toggle','',{desc:'Sun, Dec 20, 8:50PM GMT+09:00',checked:true}),node('toggle','',{desc:'Facebook',checked:false})];
const final=[...draft.filter(n=>n.res_id!=='share_footer_button'&&n.text!=='GO! | 코르티스'),node('share_footer_button','',{desc:'예약'})];
const flow=[...compose,wheels('45'),wheels(),scheduled,final];
test('one long press, ordered selection, exact caption, read back time and stop by default',()=>{
  const r=run(resume,flow);
  assert.equal(r.result?.status,'dry_run');assert.equal(r.result.sent,false);
  assert.equal(r.calls.filter(c=>c[0]==='hold').length,1);
  assert.deepEqual(r.calls.filter(c=>c[0]==='type'),[['type',base.caption]]);
  assert.ok(r.calls.length<=30);assert.equal(r.calls.at(-1)[0],'back');
  assert.doesNotMatch(JSON.stringify(r.logs),/album-01|sample draft|GO!|example/);
});
test('malformed and stale image matches stop before selecting',()=>{
  for(const changes of [{_order:[0,0,1,2,3,4,5]},{_bounds:[]},{_at:now-120000}]){
    const r=run({...resume,...changes},flow);assert.equal(r.result?.status,'invalid_match');assert.deepEqual(r.calls,[]);
  }
});
test('fail closed on order, audio, account settings, time or immediate share button',()=>{
  for(const [i,screen,reason] of [
    [1,[...grid,...photos([0])],'selection_mismatch'],[12,[label('GO!')],'audio_not_found'],[12,[song,song],'ambiguous_audio'],
    [14,[label('공유 대상')],'unsafe_screen'],[17,[...field,caption('wrong')],'caption_mismatch'],
    [19,[...draft,label('AI 레이블')],'ai_label'],[19,draft.filter(n=>n.text!=='위치 추가'),'metadata_mismatch'],
    [19,draft.filter(n=>!n.text?.includes('해제')),'sharing_enabled'],[20,[more,{...toggle,enabled:false}],'schedule_disabled'],
    [23,[more,{...scheduled[1],checked:false}],'time_mismatch'],[24,draft,'schedule_button_missing']]){
    const r=run({...resume,dry_run:false},[...flow.slice(0,i),screen]);
    assert.equal(r.result?.status,reason,String(i));
    assert.equal(r.calls.some(c=>['공유','예약','게시'].includes(c[1])),false);
  }
});
test('explicit false schedules exactly once and requires list confirmation',()=>{
  for(const present of [true,false]){
    const listing=results([present?'Dec 20, 8:50 PM':'Dec 19, 8:50 PM']);
    const r=run({...resume,dry_run:false},[...flow,profile,settings,tools,listing,listing]);
    assert.equal(r.calls.filter(c=>c[1]==='예약').length,1);
    assert.equal(r.result.sent,true);assert.equal(r.result.status,'check_list');
    const checked=run({_step:'check',_at:r.result.at,dry_run:false},[profile,settings,tools,listing,listing]);
    assert.equal(checked.result.confirmed,present);assert.equal(checked.calls.some(c=>c[1]==='예약'),false);
  }
  assert.throws(()=>run({...resume,dry_run:false},flow,{unknown:25}),/uncertain/);
});

test('Mac entry binds a single request to photo matching and never accepts internal controls',async()=>{
  const {runCarousel}=await import('./run.mjs');
  const calls=[];
  const client=async(name,params)=>{
    if(name==='phone_status')return {foreground_package:pkg};
    calls.push(params);
    const data=[{status:'match_photos',at:now,bounds:resume._bounds},{status:'continue_time',at:now},{status:'dry_run',sent:false}][calls.length-1];
    return {ok:true,result:data,logs:[]};
  };
  assert.equal((await runCarousel(client,{...base,...resume},async()=>order)).status,'invalid_args');
  assert.equal(calls.length,0);
  const r=await runCarousel(client,base,async()=>order);
  assert.equal(r.status,'dry_run');
  assert.deepEqual(calls.map(c=>c.args._step),[undefined,'compose','time']);
  for(const c of calls)assert.equal(c.args.dry_run,true);
});
test('Mac entry stops on an uncertain call or an inconclusive image match',async()=>{
  const {runCarousel}=await import('./run.mjs');
  for(const result of [{outcome:'unknown'},{ok:true,result:{status:'match_photos',at:now,bounds:resume._bounds}}]){
    let calls=0;
    const r=await runCarousel(async()=>{calls++;return result;},base,async()=>null);
    assert.ok(['unknown','photo_mismatch'].includes(r.status));assert.equal(calls,1);
  }
});

test('thumbnail matcher requires a unique, strong match for every filename',t=>{
  const python=process.env.PYTHON || 'python3';
  if(spawnSync(python,['-c','import PIL']).status!==0)return t.skip('Set PYTHON to a Python with Pillow');
  const code=`
import importlib.util,sys
sys.dont_write_bytecode=True
from pathlib import Path
src=importlib.util.spec_from_file_location('match',Path('match.py'))
m=importlib.util.module_from_spec(src)
src.loader.exec_module(m)
assert m.assignment([[.2,.99],[.95,.1]])==[1,0]
for scores in ([[1,1],[.5,.9]],[[1,.2],[1,.2]],[[.5,.2],[.2,1]],[[.8]]):
    assert m.assignment(scores) is None
`;
  const p=spawnSync(python,['-c',code],{cwd:new URL('.',import.meta.url),encoding:'utf8'});
  assert.equal(p.status,0,p.stderr);
});

test('the unselected bottom navigation Messages tab on a verified profile is not a DM screen',()=>{
  const link=node('direct_tab','',{desc:'메시지'});
  const r=run({},[[...profile,link],...pre.slice(1),album,ready]);
  assert.equal(r.result.status,'match_photos');
  assert.equal(run({},[[...profile,{...link,selected:true}]]).result.status,'unsafe_screen');
});

test('the first numbered badge can appear before long-press selection accepts a second tap',()=>{
  const calls=[];
  const api={
    args:{...base,...resume},Date:Clock,log:()=>{},sleep:ms=>calls.push(ms),
    read:()=>({package:pkg,nodes:(calls.length?[...grid,...photos([4])]:ready).map((n,i)=>({...n,node_id:i+1}))}),
    click:(_,opts)=>{if(opts.long_click)calls.push('held');else throw Object.assign(Error('stop probe'),{reason:'stop'});}
  };
  new Function(...Object.keys(api),source.replace('verified: false','verified: true'))(...Object.values(api));
  assert.ok(calls.includes('held') && calls.slice(1).reduce((s,t)=>s+t,0)>=500);
});

test('CLI refuses missing arguments and a wrong folder before contacting MCP',()=>{
  for(const argv of [[],['/no/such/cuts']]){
    const p=spawnSync(process.execPath,['run.mjs',...argv],{cwd:new URL('.',import.meta.url),
      input:JSON.stringify(base),encoding:'utf8',env:{}});
    assert.equal(p.status,2);assert.doesNotMatch(p.stderr,/sample draft/);
  }
});
test('reject unexpected hosts, expose no authorization details and request only named tools',async()=>{
  const {connect}=await import('./run.mjs');
  for(const address of ['https://wrong.invalid/mcp','http://example.sp.log8.kr/mcp','https://example.sp.log8.kr/mcp?x=y']){
    assert.throws(()=>connect(address,'sample'),/endpoint/);
  }
  const called=[];
  const client=connect('https://example.sp.log8.kr/mcp','sample',async(url,init)=>{
    called.push(JSON.parse(init.body).params.name);
    return {ok:true,json:async()=>({result:{content:[{type:'image',data:'YWJj'},{type:'text',text:JSON.stringify({package:pkg,image_width:1080,screen_width:1080,image_height:2340,screen_height:2340})}]}})};
  });
  assert.equal((await client('phone_screenshot',{})).toString(),'abc');
  await assert.rejects(client('phone_click',{}));
  assert.deepEqual(called,['phone_screenshot']);
});

test('a schedule tap followed by a lost list response stays unconfirmed and is never retried',async()=>{
  const {runCarousel}=await import('./run.mjs');
  const calls=[];
  const client=async(name,{args})=>{
    calls.push(args._step);
    if(args._step==='check')throw Error('transport');
    return {ok:true,result:args._step?{status:'check_list',sent:true,at:now}:{status:'match_photos',at:now,bounds:resume._bounds}};
  };
  const r=await runCarousel(client,{...base,dry_run:false},async()=>order);
  assert.deepEqual(calls,[undefined,'compose','check']);
  assert.equal(r.status,'unconfirmed');assert.equal(r.sent,true);
});

test('the measured gate matches the manifest and the CLI discovers this recipe', async()=>{
  const {loadRecipes}=await import('../../lib/recipes.js');
  const entries=loadRecipes().filter(r=>r.name==='ig_schedule_carousel');
  assert.equal(entries.length,1);
  const [item]=entries;
  assert.equal(item.path,'recipes/instagram/recipe.js');
  assert.ok(Buffer.byteLength(source)<32*1024);
  assert.doesNotMatch(source.replace(/\/\/.*$/gm,''),/=>|\b(let|const|async|await)\b|\bclass\s+\w|`/);
  assert.equal(String(item.verified),source.match(/^\s*verified: (true|false),$/m)[1]);
  for(const key of Object.keys(item.args))assert.ok(source.includes('args.'+key));
  if(item.verified){
    assert.ok(item.timing_ms.n>=5);
    assert.match(item.verification_note,/dry.run/i);
    assert.match(item.verification_note,/mock/i);
  }
});

test('refuse a screenshot from a different app or with scaled bounds',async()=>{
  const {connect}=await import('./run.mjs');
  for(const meta of [{package:'other',image_width:1080,screen_width:1080},{package:pkg,image_width:720,screen_width:1080}]){
    const client=connect('https://example.sp.log8.kr/mcp','sample',async()=>({
      ok:true,json:async()=>({result:{content:[{type:'image',data:'YWJj'},{type:'text',text:JSON.stringify(meta)}]}})
    }));
    await assert.rejects(client('phone_screenshot',{}));
  }
});
