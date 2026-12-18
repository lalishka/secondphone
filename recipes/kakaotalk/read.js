// SecondPhone recipe: kakao_read
// Reads the last messages on screen in the one KakaoTalk chat room whose name is exactly args.room.
// args: {"room": "exact chat room name", "n": 1-50}
// Result: {status, room, messages, count, pending_notifications} or {status, sent:false, candidates?}.
// It types nothing and taps no send button. Opening a room marks its messages as read in KakaoTalk.
// Only the requested room's content is returned; other rooms are neither opened nor quoted.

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

if (typeof args.n !== 'number' || args.n % 1 !== 0 || args.n < 1 || args.n > 50) return stop('invalid_args');

// Counted before the room is opened, from notifications the phone already holds (read-only).
var pending = 0;
if (UI.verified && typeof args.room === 'string') {
  var held = notifications({package_filter: UI.pkg, limit: 50});
  var entries = held.notifications || held.items || [];
  for (var i = 0; i < entries.length; i++) if (entries[i].title === args.room) pending++;
}
var blocked = openRoom(args.room);
if (blocked) return blocked;

var rows = readList({max_scrolls: 0, max_items: 200}).items, messages = [];
for (var j = Math.max(0, rows.length - args.n); j < rows.length; j++) messages.push(rows[j].text);
return {status: 'read', room: args.room, messages: messages, count: messages.length, pending_notifications: pending};
