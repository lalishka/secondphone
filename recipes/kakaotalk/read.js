// SecondPhone recipe: kakao_read
// Reads recent visible messages in the uniquely marked self-chat with the exact title args.room.
// args: {"room": "exact chat room name", "n": 1-50, "self": true (required)}
// Result: {status, room, self_chat, messages, count, pending_notifications} or {status, sent:false}.
// It types nothing in a chat and taps no send button. Opening a room marks its messages as read in KakaoTalk.
// No search, scrolling or look-alike room is opened.

// --- shared: open one exact room ---
var UI = {
  // The marked self-chat path was exercised on one phone; the later restrictions are mock-tested only.
  verified: true,
  pkg: 'com.kakao.talk',
  mainTitle: {res_id: 'toolbar_main_title_text'},
  chatsTitle: '채팅',
  selfListPrefix: '나, ',
  selfTextPrefix: '나와의 채팅 | ',
  roomTitle: {res_id: 'toolbar_default_title_text'},
  input: {res_id: 'message_edit_text'},
  send: {res_id: 'send_button_layout'},
  bubble: 'bubble'
};
var FAST = {return_tree: false, settle: 'fast'};
var NOW = {return_tree: false, settle: 'none'};

function stop(status) { return {status: status, sent: false}; }

// Refuse before reading notifications or touching the phone unless the app supplies its trusted guard.
function validateRoom(room, selfOnly) {
  if (!UI.verified) return stop('recipe_unverified');
  if (typeof room !== 'string' || !room || room.length > 100 || room !== room.replace(/^\s+|\s+$/g, '')) return stop('invalid_args');
  if (selfOnly !== undefined && typeof selfOnly !== 'boolean') return stop('invalid_args');
  if (selfOnly !== true) return stop('self_chat_required');
  if (typeof recipeCheckpoint !== 'function') return stop('recipe_requires_update');
  return null;
}

function checkpoint(stage, category) {
  if (recipeCheckpoint(stage, category) !== true) throw new Error('recipe audit unavailable');
}

// Return to KakaoTalk's main screen, and never press Back once another app is in front.
function toMain() {
  for (var i = 0; i < 5; i++) {
    var at = find(UI.mainTitle);
    if (at['package'] !== UI.pkg) return false;
    if (at.count > 0) return true;
    if (i < 4) globalAction('back', FAST);
  }
  return false;
}

function bubbles() {
  var nodes = read({max_nodes: 200}).nodes, texts = [];
  for (var i = 0; i < nodes.length; i++) if (nodes[i].res_id === UI.bubble) texts.push(String(nodes[i].text || ''));
  return texts;
}

function title() {
  var hit = find(UI.roomTitle, {settle: 'none'}).matches[0];
  return hit ? hit.desc : null;
}

// The chat row must expose a separate self-chat label in its folded text and the self prefix in its description.
// A description alone could be mimicked by another room's name and message preview; never open a look-alike.
// If KakaoTalk changes the structure or the marked row is not visible, stop. No search, scrolling, or other room.
function selfRowOnList(room) {
  var at = find(UI.mainTitle, {settle: 'none'});
  var tab = at.matches[0];
  if (at['package'] !== UI.pkg || !tab || tab.text !== UI.chatsTitle) return null;
  var nodes = read({max_nodes: 200}).nodes, rows = [];
  for (var i = 0; i < nodes.length; i++) {
    var node = nodes[i];
    if (node['class'] === 'Button' && String(node.desc || '').indexOf(UI.selfListPrefix + room + ', ') === 0 &&
        String(node.text || '').indexOf(UI.selfTextPrefix + room + ' | ') === 0) rows.push(node);
  }
  return rows.length === 1 ? rows[0] : null;
}

function openRoom(room) {
  openApp(UI.pkg, FAST);
  checkpoint('app_open', 'unknown');
  if (!toMain()) return stop('chat_list_not_found');
  var marked = selfRowOnList(room);
  if (!marked) {
    checkpoint('self_row_missing', 'unknown');
    return stop('self_chat_not_visible');
  }
  checkpoint('self_row_found', 'self');
  click(marked.node_id, NOW);
  try { wait(UI.input, {timeout_ms: 5000}); } catch (e) { toMain(); return stop('room_did_not_open'); }
  if (title() !== room) { toMain(); return stop('room_not_found'); }
  checkpoint('room_entered', 'self');
  return {self: true};
}
// --- end shared ---

if (UI.verified && (typeof args.n !== 'number' || args.n % 1 !== 0 || args.n < 1 || args.n > 50)) return stop('invalid_args');
var invalid = validateRoom(args.room, args.self);
if (invalid) return invalid;

// Counted before the room is opened, from notifications the phone already holds (read-only).
var pending = 0;
if (UI.verified && typeof args.room === 'string') {
  var held = notifications({package_filter: UI.pkg, limit: 50}).notifications || [];
  for (var i = 0; i < held.length; i++) if (held[i].title === args.room) pending++;
}
var room = openRoom(args.room);
if (room.status) return room;

var shown = bubbles(), messages = [];
for (var j = Math.max(0, shown.length - args.n); j < shown.length; j++) messages.push(shown[j]);
checkpoint('read_done', 'self');
return {status: 'read', room: args.room, self_chat: room.self, messages: messages, count: messages.length, pending_notifications: pending};
