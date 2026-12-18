// SecondPhone recipe: kakao_send
// Sends one KakaoTalk message to the one chat room whose name is exactly args.room.
// args: {"room": "exact chat room name", "text": "message", "self": true (optional: only the chat with yourself)}
// Result: {status, sent, confirmed?, room?, self_chat?, candidates?}. Nothing is typed unless exactly one room
// has that name and the opened room shows that same name. The send button is tapped at most once, never retried.

// --- shared: open one exact room ---
var UI = {
  // False means the selectors below were not checked on a real phone; the script then does nothing.
  // manifest.json carries the same flag together with the app version and device it was checked on.
  verified: false,
  pkg: 'com.kakao.talk',
  mainTitle: {res_id: 'toolbar_main_title_text'},
  search: '검색',
  hiddenField: 'input_focus',
  roomsTab: '채팅방',
  roomsTabReady: {'class': 'ToggleButton'},
  selfPrefix: '나와의 채팅 ',
  chatsTitle: '채팅',
  selfListPrefix: '나, ',
  roomTitle: {res_id: 'toolbar_default_title_text'},
  input: {res_id: 'message_edit_text'},
  send: {res_id: 'send_button_layout'},
  bubble: 'bubble'
};
var FAST = {return_tree: false, settle: 'fast'};
var NOW = {return_tree: false, settle: 'none'};

function stop(status, extra) {
  var result = {status: status, sent: false};
  for (var key in extra || {}) result[key] = extra[key];
  return result;
}

// Back out to KakaoTalk's main screen. If KakaoTalk is no longer in front, stop at once: no more back presses.
function toMain() {
  for (var i = 0; i < 5; i++) {
    var at = find(UI.mainTitle);
    if (at['package'] !== UI.pkg) return false;
    if (at.count > 0) return true;
    if (i < 4) globalAction('back', FAST);
  }
  return false;
}

// Message texts on screen, oldest first. A bubble's text is only present in the folded tree, not in find().
function bubbles() {
  var nodes = read({max_nodes: 200}).nodes, texts = [];
  for (var i = 0; i < nodes.length; i++) if (nodes[i].res_id === UI.bubble) texts.push(String(nodes[i].text || ''));
  return texts;
}

// The room title sits in the node's description. find() without a settle wait is enough: the room is already open.
function title() {
  var hit = find(UI.roomTitle, {settle: 'none'}).matches[0];
  return hit ? hit.desc : null;
}

function searchBox() {
  var fields = find({'class': 'EditText'}, {settle: 'fast'}).matches;
  for (var i = 0; i < fields.length; i++) if (fields[i].res_id !== UI.hiddenField) return fields[i];
  return null;
}

// Search the chat rooms for `room` and keep the rows whose text starts with that name.
// A row reads "<name> <last message> <time>", so a longer name that starts the same way is still in the list:
// the room title is read back after opening to tell them apart.
function searchRows(room, selfOnly) {
  click({desc: UI.search}, FAST); // skipping this settle saved 0.5 s on the phone but made the search unreliable
  // The search screen has two text fields: a hidden helper (UI.hiddenField, first in reading order) and the
  // visible search box. The box is not focused on its own, focus can lag the tap (the keystroke is then refused
  // and was not delivered), and text that reaches the helper searches nothing. So the box is tapped by its own
  // node, read back after typing, and anything that went astray is cleared before the next try.
  var typed = false;
  for (var attempt = 0; attempt < 3 && !typed; attempt++) {
    // The box can be drawn a moment after the tap that opens search (seen on the phone).
    var box = searchBox();
    for (var late = 0; !box && late < 8; late++) { sleep(150); box = searchBox(); }
    if (!box) return null;
    click(box.node_id, FAST);
    try { type({text: room, ime_fallback: true, return_tree: false}); }
    catch (e) { if (e.code !== 'no_focused_field') throw e; continue; }
    box = searchBox();
    typed = Boolean(box) && box.text === room;
    var stray = find({res_id: UI.hiddenField}, {settle: 'none'}).matches[0];
    if (stray && stray.text) type({text: '', target: {res_id: UI.hiddenField}, return_tree: false});
  }
  if (!typed) return null;
  try { wait({text: UI.roomsTab}, {timeout_ms: 4000}); } catch (e) { return null; }
  click({text: UI.roomsTab, within: {'class': 'ListView'}}, NOW);
  // The filter chips exist only on the chat rooms tab, so they mark the moment its list is showing.
  try { wait(UI.roomsTabReady, {timeout_ms: 3000}); } catch (e) { return null; }
  // A name is unique only if every result was seen. Results that need scrolling are refused, not guessed.
  // The chat with yourself is one of a kind, so its marked row and exact title are enough.
  // Checked on the phone: results that fit on screen are not a scrolling list (readList answers no_list);
  // once they overflow, the list scrolls and readList can move it.
  if (!selfOnly) {
    try { readList({max_scrolls: 1, max_items: 60}); return 'incomplete'; }
    catch (e) { if (e.code !== 'no_list') throw e; }
  }
  var found = find({text: room, 'class': 'Button'}, {max: 30, settle: 'fast'}).matches, rows = [];
  for (var i = 0; i < found.length; i++) {
    var text = String(found[i].text || '');
    var self = text.indexOf(UI.selfPrefix + room + ' ') === 0;
    if (self || (!selfOnly && text.indexOf(room + ' ') === 0)) rows.push({node_id: found[i].node_id, self: self});
  }
  return rows;
}

// On the chats tab the row of the chat with yourself reads "나, <name>, <last message>, <time>".
// Returns that row when exactly one row on screen reads like it, otherwise null. The caller still checks the title.
function selfRowOnList(room) {
  var tab = find(UI.mainTitle, {settle: 'none'}).matches[0];
  if (!tab || tab.text !== UI.chatsTitle) return null;
  var found = find({text: room, 'class': 'Button'}, {max: 20, settle: 'none'}).matches, rows = [];
  for (var i = 0; i < found.length; i++) if (String(found[i].desc || '').indexOf(UI.selfListPrefix + room + ', ') === 0) rows.push(found[i]);
  return rows.length === 1 ? rows[0] : null;
}

// Opens the chat room named exactly `room`. Returns {self: bool} when that room is open, or a stop() result.
function openRoom(room, selfOnly) {
  if (!UI.verified) return stop('recipe_unverified');
  if (typeof room !== 'string' || !room || room.length > 100 || room !== room.replace(/^\s+|\s+$/g, '')) return stop('invalid_args');
  if (selfOnly !== undefined && typeof selfOnly !== 'boolean') return stop('invalid_args');
  openApp(UI.pkg, FAST);
  if (!toMain()) return stop('chat_list_not_found');
  if (selfOnly === true) {
    // Shortcut for the chat with yourself: its marked row on the chat list, confirmed by the exact title.
    var marked = selfRowOnList(room);
    if (marked) {
      click(marked.node_id, NOW);
      var opened = true;
      try { wait(UI.input, {timeout_ms: 5000}); } catch (e) { opened = false; }
      if (opened && title() === room) return {self: true};
      if (!toMain()) return stop('chat_list_not_found');
    }
  }
  var rows = searchRows(room, selfOnly);
  if (!rows) { toMain(); return stop('search_unavailable'); }
  if (rows === 'incomplete') { toMain(); return stop('search_results_incomplete'); }
  if (rows.length === 0) { toMain(); return stop('room_not_found'); }
  if (rows.length > 1) {
    // Rows read "name last-message time" with no separator, so several rows cannot be told apart without opening
    // them, and opening a room marks it as read. Stop here and let the caller choose a more exact name.
    var candidates = [];
    for (var c = 0; c < rows.length; c++) candidates.push({position: c + 1, self_chat: rows[c].self});
    toMain();
    return stop('ambiguous_room', {candidates: candidates});
  }
  click(rows[0].node_id, NOW);
  try { wait(UI.input, {timeout_ms: 5000}); } catch (e) { toMain(); return stop('room_did_not_open'); }
  if (title() === room) return {self: rows[0].self};
  toMain();
  return stop('room_not_found'); // the one row only starts with the name
}
// --- end shared ---

function countBubbles(text) {
  var texts = bubbles(), n = 0;
  for (var i = 0; i < texts.length; i++) if (texts[i] === text) n++;
  return n;
}

if (UI.verified && (typeof args.text !== 'string' || !args.text || args.text.length > 2000)) return stop('invalid_args');
var room = openRoom(args.room, args.self);
if (room.status) return room;

var before = countBubbles(args.text);
type({text: args.text, target: UI.input, return_tree: false});
var field = find(UI.input, {settle: 'none'}).matches[0];
if (!field || field.text !== args.text) return stop('draft_mismatch');
// Last check right before the tap: still the requested room.
if (title() !== args.room) return stop('wrong_room');
try { click(UI.send, {return_tree: false}); }
catch (e) { if (e.code === 'no_match') return stop('send_button_not_found'); throw e; }
// From here the message may be on its way. Whatever happens next, it is not sent again.
var confirmed = false;
try {
  wait({text: args.text}, {timeout_ms: 2000});
  confirmed = countBubbles(args.text) > before;
} catch (e) {}
return {status: 'sent', sent: true, confirmed: confirmed, room: args.room, self_chat: room.self};
