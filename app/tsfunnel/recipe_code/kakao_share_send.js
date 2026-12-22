// SecondPhone recipe: kakao_share_send
// Shares one text through KakaoTalk's own share screen to one exactly named friend or chat, or to yourself.
// args: {"to": "exact name as the share list shows it, or 나에게 for yourself", "text": "message"}
// Result: {status, sent, to?}. status "unknown" (sent null) when the share screen was not seen to close;
// "share_screen_not_fresh" when the share screen is not known to be new (it could hold an older text).
// The send button is tapped at most once and never again.
// If the result is unclear, do not send again: look at the chat first.

var UI = {
  // Selectors read on a real phone (KakaoTalk 26.11.0, Android 17) before the first send.
  verified: true,
  pkg: 'com.kakao.talk',
  share: 'com.kakao.talk.activity.RecentExcludeIntentFilterActivity',
  sheet: {res_id: 'handle_container'},
  search: {res_id: 'edit_text'},
  submit: {res_id: 'submit_button'},
  sendLabel: '1 보내기',
  self: '나에게',
  selfButton: {desc: '나에게', res_id: 'container'},
  row: 'chat_room_list_item',
  chip: '삭제 | '
};
var NOW = {return_tree: false, settle: 'none'};

function stop(status, extra) {
  var out = {status: status, sent: false};
  if (extra) for (var k in extra) out[k] = extra[k];
  return out;
}

function checkpoint(stage, category) {
  if (recipeCheckpoint(stage, category) !== true) throw new Error('recipe audit unavailable');
}

function trimmed(s) { return s === s.replace(/^\s+|\s+$/g, ''); }

// Close the share screen, then go Home. Left open, it would greet the next person to open KakaoTalk with
// this run's search and text. Back is pressed only while the sheet itself is seen, and only on a task known
// to be new, where nothing but KakaoTalk's main screen lies under it: otherwise Back could land in a chat.
// SecondPhone does the same itself when a run is cut off (closeKakaoShare in kakao.go).
function sheetOpen() {
  var f = find(UI.sheet, {settle: 'none'});
  return f['package'] === UI.pkg && f.count > 0;
}
function leave(fresh) {
  try { for (var i = 0; fresh && i < 5 && sheetOpen(); i++) { globalAction('back', NOW); sleep(400); } } catch (e) {}
  try { globalAction('home', NOW); } catch (e) {}
}

// The name a one-to-one chat row stands for: the first field of its description, after any selection
// state. A row with a member count (a group, team or open chat) stands for no one person: null.
function chatName(desc) {
  var fields = String(desc || '').replace(/^(선택안함|선택됨|선택), /, '').split(', ');
  for (var i = 1; i < fields.length; i++) if (/(^|\s)\d+명$/.test(fields[i])) return null;
  return fields[0];
}

// A row's label is its folded text, "a | b | c"; the name counts when it is one of the parts.
function hasLabel(text, name) {
  var parts = String(text || '').split(' | ');
  for (var i = 0; i < parts.length; i++) if (parts[i] === name) return true;
  return false;
}

function nodes() { return read({max_nodes: 200}).nodes; }

function hasChip() {
  var all = nodes();
  for (var i = 0; i < all.length; i++) if (String(all[i].text || '').indexOf(UI.chip) === 0) return true;
  return false;
}

// One recipient, exactly: one tappable friend row showing the name, or else one one-to-one chat of that name.
// A row that shows the name next to a status counts too, so two people of one name always stop here.
function recipientRow(to) {
  var all = nodes(), friends = [], chats = [];
  for (var i = 0; i < all.length; i++) {
    var n = all[i];
    if (!n.clickable) continue;
    if (n.res_id === UI.row) { if (chatName(n.desc) === to) chats.push(n); }
    else if (n.res_id !== 'edit_text' && String(n.text || '').indexOf(UI.chip) !== 0 && hasLabel(n.text, to)) friends.push(n);
  }
  if (friends.length > 1) return {count: friends.length};
  if (friends.length === 1) return {row: friends[0]};
  if (chats.length === 1) return {row: chats[0]};
  return {count: chats.length};
}

// After the tap: exactly one chosen recipient, the asked-for one, and the button says it sends to one.
function selectionIs(to) {
  var all = nodes(), chips = [], submit = null;
  for (var i = 0; i < all.length; i++) {
    var t = String(all[i].text || '');
    if (t.indexOf(UI.chip) === 0) chips.push(t.substring(UI.chip.length));
    if (all[i].res_id === UI.submit.res_id) submit = all[i];
  }
  return chips.length === 1 && chips[0] === to && submit && submit.text === UI.sendLabel ? submit : null;
}

var to = args.to, text = args.text;
if (!UI.verified) return stop('recipe_unverified');
if (typeof to !== 'string' || !to || to.length > 100 || !trimmed(to) || /[,\n\r\t]/.test(to)) return stop('invalid_args');
if (typeof text !== 'string' || !text || !text.replace(/\s/g, '') || text.length > 2000) return stop('invalid_args');
if (typeof recipeCheckpoint !== 'function' || typeof intent !== 'function') return stop('recipe_requires_update');

var opened = null;
function share() {
  // KakaoTalk keeps a share sheet left open, with its old text, and a new share only brings it back.
  // SecondPhone 0.4.5 and later clear KakaoTalk's task first and say so (fresh_task); without that, stop.
  opened = intent({action: 'android.intent.action.SEND', package: UI.pkg, component: UI.share, type: 'text/plain', text: text,
    return_tree: false});
  if (!opened || opened.fresh_task !== true) return stop('share_screen_not_fresh');
  try { wait(UI.search, {timeout_ms: 5000}); } catch (e) { return stop('share_screen_not_found'); }
  // A new sheet has nothing chosen yet: no chip and no send button.
  if (find(UI.submit, {settle: 'none'}).count !== 0 || hasChip()) return stop('share_screen_not_fresh');
  checkpoint('app_open', 'open');

  var button;
  if (to === UI.self) {
    // find matches a description by substring too: keep only the button whose description is exactly 나에게.
    var mine = find(UI.selfButton, {settle: 'none'}), exact = [];
    for (var m = 0; m < (mine.matches || []).length; m++) if (mine.matches[m].desc === UI.self) exact.push(mine.matches[m]);
    if (mine['package'] !== UI.pkg || mine.count !== 1 || exact.length !== 1) { checkpoint('self_row_missing', 'unknown'); return stop('recipient_not_found'); }
    checkpoint('self_row_found', 'self');
    button = exact[0];
  } else {
    type({text: to, target: UI.search, return_tree: false});
    try { wait({text: to}, {timeout_ms: 4000, exact: true}); } catch (e) {}
    var hit = recipientRow(to);
    if (!hit.row) {
      checkpoint('self_row_missing', 'unknown');
      return hit.count > 1 ? stop('recipient_not_unique', {count: hit.count}) : stop('recipient_not_found');
    }
    checkpoint('self_row_found', 'general');
    click(hit.row.node_id, NOW);
    try { wait(UI.submit, {timeout_ms: 3000}); } catch (e) {}
    button = selectionIs(to);
    if (!button) return stop('selection_mismatch');
    checkpoint('room_entered', 'general');
  }

  // The one tap that can send. From here the message may be on its way; it is never sent again.
  try { click(button.node_id, NOW); }
  catch (e) { if (e.code === 'stale_node' || e.code === 'no_match') return stop('send_button_not_found'); checkpoint('send_unconfirmed', 'unknown'); throw e; }
  checkpoint('send_tapped', to === UI.self ? 'self' : 'general');

  // "나에게" may only pick yourself: then the share screen asks for the same "1 보내기" once more.
  if (to === UI.self) {
    var picked = null;
    try { wait(UI.submit, {timeout_ms: 2000}); picked = selectionIs(UI.self); } catch (e) {}
    if (picked) {
      try { click(picked.node_id, NOW); } catch (e) { checkpoint('send_unconfirmed', 'self'); return {status: 'unknown', sent: false, to: to}; }
    }
  }

  // Sent when the share screen has closed: no send button and no search field left.
  var confirmed = false;
  for (var i = 0; i < 10 && !confirmed; i++) {
    sleep(500);
    var gone = find(UI.submit, {settle: 'none'});
    confirmed = gone.count === 0 && find(UI.search, {settle: 'none'}).count === 0;
  }
  checkpoint(confirmed ? 'send_confirmed' : 'send_unconfirmed', to === UI.self ? 'self' : 'general');
  return confirmed ? {status: 'sent', sent: true, to: to} : {status: 'unknown', sent: null, to: to};
}

// However it ends, by an error too, the share screen does not stay open.
try { return share(); } finally { leave(opened && opened.fresh_task === true); }
