// SecondPhone recipe: ig_schedule_carousel. Korean Instagram, KST.
// One Mac call coordinates bounded saved-script runs. Only the last screen
// can issue one schedule tap. Never retry unknown outcomes.
var UI = {
  verified: true,
  pkg: 'com.instagram.android'
};
var FAST = {return_tree:false, settle:'fast'};
var count = args.count === undefined ? 7 : args.count;
var account = args.expect_account === undefined ? 'morningssi_cider' : args.expect_account;
var dry = args.dry_run !== false;
var stage = 'start', sent = false, actions = 0, screen, target;
var months = 'Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec'.split(' ');

function mark(name) { stage = name; log(Date.now(), stage); }
function result(code) { return {status:code, sent:sent, stage:stage}; }
function fail(reason) { throw {reason:reason}; }
function validText(s, n) {
  return typeof s === 'string' && s.length && s.length <= n && s.trim() === s && s.indexOf('\0') < 0;
}
function parseSlot(s) {
  var m = typeof s === 'string' && /^(\d{4})-(\d\d)-(\d\d)T([01]\d|2[0-3]):([0-5][05])(?::00)?\+09:00$/.exec(s);
  if (!m) return null;
  var utc = Date.UTC(+m[1], +m[2]-1, +m[3], +m[4], +m[5]);
  var d = new Date(utc), delta = utc - 32400000 - Date.now();
  if (d.toISOString().slice(0,16) !== s.slice(0,16) || delta < 900000 || delta > 75*86400000) return null;
  var h = +m[4] % 12 || 12, pm = +m[4] >= 12;
  var date = months[+m[2]-1] + ' ' + (+m[3]), clock = h + ':' + m[5];
  return {day:+m[3], month:+m[2], date:date, hour:h, minute:+m[5], pm:pm,
    list:date + ', ' + clock + (pm?' PM':' AM') + ' 예약됨',
    label:'일월화수목금토'.charAt(d.getUTCDay()), clock:clock+(pm?'PM':'AM'), utc:utc};
}
function validate() {
  target = parseSlot(args.schedule_at);
  if (!target || !validText(args.album,100) || /[\/\\|\r\n]/.test(args.album) || /^\.{1,2}$/.test(args.album) ||
      typeof count !== 'number' || count % 1 !== 0 || count < 2 || count > 7 ||
      !validText(args.caption,499) || !validText(args.audio,80) ||
      typeof account !== 'string' || !/^[a-zA-Z0-9._]{1,30}$/.test(account) ||
      (args.dry_run !== undefined && typeof args.dry_run !== 'boolean')) fail('invalid_args');
}
function has(n, label) { return n.text === label || n.desc === label; }
function byId(id) { return function(n){return n.res_id === id;}; }
function named(s) { return function(n){return has(n,s);}; }
function rows(pred) { return screen.nodes.filter(pred); }
function refresh() {
  screen = read({max_nodes:300,settle:'none'});
  if (screen['package'] !== UI.pkg) fail('wrong_app');
  if (screen.truncated) fail('incomplete_screen');
  for (var i=0; i<screen.nodes.length; i++) {
    var n=screen.nodes[i];
    if (n.res_id==='direct_tab' && !n.selected && rows(byId('action_bar_username_container')).length===1) continue;
    if (/^(direct_|inbox_|share_sheet|direct_share)/.test(n.res_id || '') ||
        /^(메시지 보내기|메시지|공유 대상|공유하기|받는 사람|보내기|채팅|Direct|DM|공유할 사람|계정 상태 확인|다시 시도하세요)$/.test(n.text || n.desc || '') ||
        (has(n,'공유') && n.res_id !== 'share_footer_button')) fail('unsafe_screen');
    if (/^AI (레이블|라벨|콘텐츠)/.test(n.desc || n.text || '') && n.checked !== false) fail('ai_label');
  }
}
function until(test,reason) {
  for (var k=0; k<14; k++) {
    if (k) sleep(170);
    refresh();
    if (test()) return;
  }
  fail(reason);
}
function one(pred,reason) {
  var matches = rows(pred);
  if (matches.length !== 1) fail(matches.length ? 'ambiguous_target' : reason);
  if (matches[0].enabled === false) fail('disabled');
  return matches[0];
}
function expect(pred,reason) {
  until(function(){return rows(pred).length;},reason);
  return one(pred,reason);
}
function budget() { if (++actions > 30) fail('input_limit'); }
function tap(n,hold) {
  if (n.enabled === false || n.res_id === 'share_footer_button' ||
      /^(공유|예약|게시|전송|보내기|게시하기|지금 공유)$/.test(n.desc || n.text || '')) fail('unsafe_target');
  budget();
  click(n.node_id,hold ? {long_click:true,return_tree:false,settle:'fast'} : FAST);
}
function back() { budget(); globalAction('back',FAST); }
function swipe(x,y,toX,toY,ms) {
  budget();
  scroll({x1:x,y1:y,x2:toX,y2:toY,duration_ms:ms,return_tree:false,settle:'normal'});
}
function profile() {
  var n=expect(byId('action_bar_username_container'),'profile_required');
  if ((n.text || '').split(' | ')[0] !== account) fail('wrong_account');
  one(byId('profile_header_create_button'),'profile_required');
}
function checkLimit() {
  var history=status().last_actions;
  if (!Array.isArray(history)) fail('history_unavailable');
  for (var i=0;i<history.length;i++) {
    if (typeof history[i].ts !== 'number') fail('history_unavailable');
    if (Date.now()-history[i].ts < 120000) fail('rate_limited');
  }
}
function listTimes() {
  var list=rows(byId('scheduled_content_item_container')), times=[];
  for(var i=0;i<list.length;i++){
    var time=(list[i].text || '').split(' | ').pop();
    if (/^[A-Z][a-z]{2} \d{1,2}, \d{1,2}:\d\d [AP]M 예약됨$/.test(time)) times.push(time);
    else if (list[i].bounds && list[i].bounds[3]-list[i].bounds[1]>220) fail('schedule_unreadable');
  }
  return times;
}
function scanSchedule() {
  mark(sent?'confirm':'check_schedule');
  profile();
  tap(one(named('옵션'),'menu_not_found'));
  expect(named('설정 및 활동'),'settings_not_found');
  if (!rows(named('계정 유형 및 도구')).length) swipe(500,1980,500,800,400);
  tap(expect(named('계정 유형 및 도구'),'tools_not_found'));
  tap(expect(named('예약된 콘텐츠'),'schedule_not_found'));
  var previous=null;
  for(var page=0;page<10;page++){
    until(function(){return rows(byId('action_bar_title')).some(named('예약된 콘텐츠')) &&
      (rows(byId('scheduled_content_item_container')).length || rows(named('예약된 콘텐츠 없음')).length);},'schedule_unreadable');
    if (rows(named('예약된 콘텐츠 없음')).length) return false;
    var times=listTimes();
    if (!times.length) fail('schedule_unreadable');
    if (times.indexOf(target.list)>=0) return true;
    if (previous) {
      if (previous.join()===times.join()) return false;
      if (times.indexOf(previous[previous.length-1])<0) fail('list_gap');
    }
    previous=times;
    swipe(510,1790,510,710,530);
    sleep(250);
  }
  fail('schedule_unreadable');
}
function gallery() {
  var album=one(byId('gallery_folder_menu_tv'),'wrong_album');
  if(!has(album,args.album)) fail('wrong_album');
  var pics=rows(function(n){return /에 사진 썸네일 생성됨$/.test(n.desc || '');});
  if(pics.length!==count || rows(function(n){return /동영상 썸네일/.test(n.desc || '');}).length) fail('count_mismatch');
  return pics;
}
function start() {
  checkLimit();
  mark('account');
  if (scanSchedule()) fail('duplicate_schedule');
  back(); expect(named('계정 유형 및 도구'),'tools_not_found');
  back(); expect(named('설정 및 활동'),'settings_not_found');
  back(); profile();
  mark('create');
  tap(one(byId('profile_header_create_button'),'create_not_found'));
  tap(expect(named('새 게시물 만들기'),'post_not_found'));
  var menu=expect(byId('gallery_folder_menu_tv'),'gallery_not_found');
  one(byId('new_post_title'),'gallery_not_found');
  tap(menu);
  mark('album');
  expect(named('사진첩 선택'),'album_not_found');
  var albums=rows(function(n){return (n.text || '').split(' | ')[0]===args.album;});
  if (!albums.length) fail('album_not_found');
  if (albums.length>1) fail('ambiguous_album');
  if (albums[0].text!==args.album+' | '+count) fail('count_mismatch');
  tap(albums[0]);
  until(function(){return !rows(named('사진첩 선택')).length && rows(byId('gallery_folder_menu_tv')).length;},'wrong_album');
  var pics=gallery(), out=result('match_photos');
  out.bounds=pics.map(function(n){return n.bounds;});
  out.at=Date.now();
  return out;
}
function orderPhotos() {
  mark('photos');
  var order=args._order, b=args._bounds, age=Date.now()-args._at;
  if (!(age>=0 && age<=30000) || !Array.isArray(order) || order.length!==count ||
      !Array.isArray(b) || b.length!==count) fail('invalid_match');
  for(var i=0;i<count;i++) if(order.indexOf(i)<0) fail('invalid_match');
  refresh();
  var pics=gallery();
  function selected(total) {
    pics=gallery();
    for(var j=0;j<count;j++){
      var n=pics[order[j]], m=/^선택한 미디어 번호 (\d+) /.exec(n.desc);
      if (String(n.bounds)!==String(b[order[j]])) fail('invalid_match');
      if (j<total ? !m || +m[1]!==j+1 : !!m) return false;
    }
    return true;
  }
  if(!selected(0)) fail('selection_mismatch');
  for(i=0;i<count;i++){
    tap(pics[order[i]],i===0);
    // A numbered badge may precede the end of the multi-select animation.
    sleep(i===0 ? 700 : 275);
    until(function(){return selected(i+1);},'selection_mismatch');
  }
  tap(one(byId('next_button_textview'),'next_not_found'));
}
function edit() {
  mark('portrait');
  var ratio=expect(named('비율'),'editor_not_found');
  if(rows(byId('thumbnail_image')).length!==count) fail('count_mismatch');
  tap(ratio);
  tap(expect(named('세로 방향'),'portrait_not_found'));
  tap(expect(byId('bottom_sheet_done_button'),'portrait_not_found'));
  mark('audio');
  until(function(){return !rows(byId('bottom_sheet_done_button')).length && rows(named('오디오')).length;},'editor_not_found');
  tap(one(named('오디오'),'audio_not_found'));
  function track(n) {
    return /^audio_browser_track_/.test(n.res_id || '') &&
      (n.desc || '').split(', ')[0]==='코르티스님의 '+args.audio+' 트랙 선택';
  }
  until(function(){return rows(track).length;},'audio_not_found');
  if(rows(track).length!==1) fail('ambiguous_audio');
  tap(one(track,'audio_not_found'));
  var add=expect(byId('audio_bar_select_tap_target'),'audio_not_found');
  if(!has(add,'트랙 선택 코르티스의 '+args.audio)) fail('audio_not_found');
  tap(add);
  until(function(){return rows(byId('audio_pill_empty_background')).some(named(args.audio+' • 코르티스'));},'audio_not_found');
  tap(one(byId('media_thumbnail_tray_button'),'next_not_found'));
}
function captionOk() {
  var fields=rows(byId('caption_input_text_view'));
  if(fields.length!==1) return false;
  if(args.caption.length<=299) return fields[0].text===args.caption;
  var f=find({res_id:'caption_input_text_view'},{settle:'none'});
  return f['package']===UI.pkg && f.matches.length===1 && f.matches[0].text===args.caption;
}
function checkDraft() {
  if(!rows(byId('action_bar_textview_title')).some(named('새 게시물')) || !captionOk()) fail('caption_mismatch');
  if(!rows(byId('metadata_row_people')).some(named('사람 태그')) || !rows(named('위치 추가')).length ||
      rows(function(n){return /^(위치 삭제|사람 태그 \||위치 추가 \|)/.test(n.text || n.desc || '');}).length) fail('metadata_mismatch');
  if(rows(named('함께 공유할 위치... | 해제')).length!==1) fail('sharing_enabled');
}
function writeCaption() {
  mark('caption');
  var field=expect(byId('caption_input_text_view'),'caption_not_found');
  one(named(args.audio+' | 코르티스'),'audio_not_found');
  if(field.text && field.text!=='문구 입력') fail('existing_draft');
  tap(field);
  expect(named('캡션'),'caption_not_found');
  field=one(byId('caption_input_text_view'),'caption_not_found');
  budget();
  type({node_id:field.node_id,text:args.caption,return_tree:false});
  until(captionOk,'caption_mismatch');
  tap(one(named('확인'),'caption_not_found'));
  expect(named('새 게시물'),'composer_not_found');
  if(!captionOk()) fail('caption_mismatch');
  swipe(511,1870,511,710,430);
  expect(named('옵션 더 보기'),'options_not_found');
  checkDraft();
  one(named(args.audio+' | 코르티스'),'audio_not_found');
  var opt=one(named('옵션 더 보기'),'options_not_found');
  var footer=one(byId('footer_button_container'),'footer_missing');
  if(opt.bounds[3]>footer.bounds[1]) fail('obscured_options');
  tap(opt);
  mark('settings');
  expect(named('옵션 더 보기'),'options_not_found');
  until(function(){return rows(byId('action_bar_title')).some(named('옵션 더 보기'));},'options_not_found');
  var toggles=rows(function(n){return n.res_id==='toggle' && has(n,'이 게시물 예약');});
  if(toggles.length!==1 || toggles[0].checked!==false || toggles[0].enabled===false) fail('schedule_disabled');
  tap(toggles[0]);
}
function readWheels() {
  var fields=rows(byId('numberpicker_input'));
  if(fields.length!==4 || rows(byId('date_picker_sheet')).length!==1) fail('picker_not_found');
  return fields;
}
function stepWheel(field,dir) {
  var button=one(function(n){
    var b=n.bounds, f=field.bounds;
    return n['class']==='Button' && b[0]===f[0] && b[2]===f[2] &&
      (dir>0 ? b[1]===f[3] : b[3]===f[1]);
  },'time_unreachable');
  var next=button.text;
  tap(button);
  sleep(270);
  until(function(){return readWheels().some(function(n){return n.bounds[0]===field.bounds[0] && n.text===next;});},'time_mismatch');
}
function dial() {
  mark('time');
  expect(byId('date_picker_sheet'),'picker_not_found');
  var day=target.month+'월 '+target.day+'일 ('+target.label+')';
  var period=target.pm?'오후':'오전';
  for(var i=0;i<24;i++) {
    var w=readWheels(), h=+w[1].text, min=+w[2].text;
    if(!/^\d+월 \d+일 \([일월화수목금토]\)$/.test(w[0].text) || !(h>=1&&h<=12) ||
        !(min>=0&&min<60&&min%5===0) || !/^(오전|오후)$/.test(w[3].text)) fail('time_mismatch');
    if(actions>=27) {
      var continuation=result('continue_time');
      continuation.at=Date.now();
      return continuation;
    }
    if(w[0].text!==day) stepWheel(w[0],1);
    else if(min!==target.minute) stepWheel(w[2],(target.minute-min+60)%60<=30?1:-1);
    else if(h!==target.hour) stepWheel(w[1],(target.hour-h+12)%12<=6?1:-1);
    else if(w[3].text!==period) stepWheel(w[3],target.pm?1:-1);
    else return finish();
  }
  fail('time_unreachable');
}
function finish() {
  var done=one(byId('bb_primary_action_container'),'picker_not_found');
  if(!has(done,'완료')) fail('time_mismatch');
  tap(done);
  mark('readback');
  var wd='Sun Mon Tue Wed Thu Fri Sat'.split(' ')[new Date(target.utc).getUTCDay()];
  var stamp=wd+', '+target.date+', '+target.clock+' GMT+09:00';
  until(function(){return !rows(byId('date_picker_sheet')).length &&
    rows(byId('toggle')).some(function(n){return n.checked===true && has(n,stamp);});},'time_mismatch');
  if(rows(function(n){return n.checked===true && !has(n,stamp);}).length) fail('sharing_enabled');
  back();
  expect(byId('share_footer_button'),'schedule_button_missing');
  checkDraft();
  var btn=one(byId('share_footer_button'),'schedule_button_missing');
  if(!has(btn,'예약') || (btn.text && btn.text!=='예약') || (btn.desc && btn.desc!=='예약')) fail('schedule_button_missing');
  mark('ready');
  if(dry) return result('dry_run');
  budget();
  click(btn.node_id,FAST);
  sent=true;
  return confirm();
}
function confirm() {
  if(actions>15) { var next=result('check_list'); next.at=Date.now(); return next; }
  var confirmed=scanSchedule(), out=result(confirmed?'scheduled':'unconfirmed');
  out.confirmed=confirmed;
  return out;
}
function main() {
  if(!UI.verified) return result('recipe_unverified');
  validate();
  if (args._step===undefined) return start();
  if (args._step==='compose') { orderPhotos(); edit(); writeCaption(); return dial(); }
  if (!(Date.now()-args._at>=0 && Date.now()-args._at<10000)) fail('invalid_match');
  if (args._step==='time') return dial();
  if (args._step==='check' && !dry) { sent=true; return confirm(); }
  fail('invalid_args');
}
try {return main();}
catch(e){
  if(e.outcome==='unknown') throw e;
  if(sent) return {status:'unconfirmed',sent:true,confirmed:false,stage:stage};
  return result(e.reason || 'input_failed');
}
