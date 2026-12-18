// SecondPhone recipe: kakao_send
// Sends one KakaoTalk message to the one chat room whose name is exactly args.room.
// args: {"room": "exact chat room name", "text": "message"}
// Result: {status, sent, confirmed?, room?, candidates?}. Nothing is typed unless exactly one room has that
// name and the opened room shows that same name. The send button is tapped at most once and never retried.

// --- shared: open one exact room ---
var UI = {
  // Stays false until every selector below was checked on a real phone. While false the script does nothing.
  verified: false,
  pkg: 'com.kakao.talk',
  chatsTab: ['채팅', 'Chats'],
  roomTitle: {res_id: 'VERIFY_ON_DEVICE'},
  input: {class: 'EditText'},
  send: ['전송', 'Send'],
  maxScrolls: 10
};

function stop(status, extra) {
  var result = {status: status, sent: false};
  for (var key in extra || {}) result[key] = extra[key];
  return result;
}

// Click the first label that exists. Anything other than "no such node" is passed on, so a tap is never repeated.
function clickFirst(labels) {
  for (var i = 0; i < labels.length; i++) {
    try { click({desc: labels[i]}, {return_tree: false, settle: 'fast'}); return true; }
    catch (e) { if (e.code !== 'no_match') throw e; }
  }
  return false;
}

function exactOnScreen(label) {
  var matches = find({text: label}, {max: 50}).matches, exact = [];
  for (var i = 0; i < matches.length; i++) if (matches[i].text === label) exact.push(matches[i]);
  return exact;
}

// Opens the chat room named exactly `room`. Returns null when that room is open, or a result that explains why not.
function openRoom(room) {
  if (!UI.verified) return stop('recipe_unverified');
  if (typeof room !== 'string' || !room || room.length > 100 || room.indexOf(' | ') >= 0 || room !== room.replace(/^\s+|\s+$/g, '')) return stop('invalid_args');
  openApp(UI.pkg, {return_tree: false, settle: 'fast'});
  if (!clickFirst(UI.chatsTab)) {
    globalAction('back', {return_tree: false, settle: 'fast'});
    if (!clickFirst(UI.chatsTab)) return stop('chat_list_not_found');
  }
  // Uniqueness is judged over the whole chat list, not only the rows on screen.
  var list = readList({max_scrolls: UI.maxScrolls, max_items: 500});
  if (!list.reached_end) return stop('chat_list_not_fully_read');
  var candidates = [];
  for (var i = 0; i < list.items.length; i++) {
    if (String(list.items[i].text || '').split(' | ')[0] === room) candidates.push({room: room, position: i + 1});
  }
  if (candidates.length === 0) return stop('room_not_found');
  if (candidates.length > 1) return stop('ambiguous_room', {candidates: candidates});
  var rows = exactOnScreen(room);
  if (rows.length === 0) {
    scroll({direction: 'up', until_text: room, exact: true, max_scrolls: UI.maxScrolls, return_tree: false});
    rows = exactOnScreen(room);
  }
  if (rows.length === 0) return stop('room_not_found');
  if (rows.length > 1) return stop('ambiguous_on_screen');
  click(rows[0].node_id, {return_tree: false, settle: 'fast'});
  try { wait(UI.input, {timeout_ms: 5000}); } catch (e) { return stop('room_did_not_open'); }
  var title = null;
  try { title = readField(UI.roomTitle); } catch (e) {}
  if (title !== room) {
    globalAction('back', {return_tree: false, settle: 'fast'});
    return stop('wrong_room');
  }
  return null;
}
// --- end shared ---

function countMessages(text) { return exactOnScreen(text).length; }

if (typeof args.text !== 'string' || !args.text || args.text.length > 2000) return stop('invalid_args');
var blocked = openRoom(args.room);
if (blocked) return blocked;

var before = countMessages(args.text);
type({text: args.text, target: UI.input, return_tree: false});
if (readField(UI.input, {take: 'text'}) !== args.text) return stop('draft_mismatch');
if (!clickFirst(UI.send)) return stop('send_button_not_found');
// From here the message may be on its way. Whatever happens next, it is not sent again.
var confirmed = false;
try {
  wait({text: args.text}, {timeout_ms: 2000, exact: true});
  confirmed = countMessages(args.text) > before;
} catch (e) {}
return {status: 'sent', sent: true, confirmed: confirmed, room: args.room};
