// Runs the steps of phone_script {steps, expect} (steps.go) with the functions every script has, so
// Pause, protected apps, the caller's scope and the time limit act on each step as they do in any
// script. An input whose delivery is unknown ends the run from outside: nothing here can go on after
// it. No input is ever sent a second time, except one the phone answered not_sent.
//
// Returns {done, of, stopped_at?, error_code?, error?, hint?, candidates?, expect?, picture?}.
var S = args.steps, FAST = {return_tree: false, settle: "fast"}, i = 0, typed = false;

function fail(code, msg) { var e = new Error(msg); e.code = code; throw e; }
function sel(t) { return typeof t === "string" ? {text: t} : t; }
function merge(o, more) { var r = {}, k; for (k in o) r[k] = o[k]; for (k in more) r[k] = more[k]; return r; }
function first(t) { return find(sel(t), {settle: "none"}).matches[0] || null; }

// A screen that is one picture: something with nothing in it covers half of what is on screen, as a
// game, a map or a canvas does. "slow" when it could also be a screen that is still loading.
function picture() {
  var sc = read({only_interactive: false, max_nodes: 80, settle: "none"}), w = 0, h = 0, found = "";
  if (sc.error || sc.truncated) return "";
  var N = (sc.nodes || []).filter(function (n) { return n.bounds && n.bounds.length === 4; });
  N.forEach(function (n) { w = Math.max(w, n.bounds[2]); h = Math.max(h, n.bounds[3]); });
  function holds(a, b) {           // equal boxes do not count: a canvas fills the page it is in
    return String(a) !== String(b) && a[0] <= b[0] && a[1] <= b[1] && a[2] >= b[2] && a[3] >= b[3];
  }
  N.forEach(function (n) {
    var b = n.bounds;
    if ((b[2] - b[0]) * (b[3] - b[1]) <= w * h / 2) return;
    if (N.some(function (k) { return holds(b, k.bounds); })) return;
    if (!/WebView|GeckoView|Layout|ViewGroup|ComposeView|ImageView/.test(n["class"])) found = "quick";
    else if (!found) found = "slow";
  });
  return found;
}

// Waits for a target. Names never come up on a picture, so it does not wait the whole time there:
// it looks twice, and longer where the screen may only be loading.
function there(t, ms) {
  var want = {}, s = sel(t), left = ms, k;
  for (k in s) if (k !== "index") want[k] = s[k];
  function seen(part) {
    part = Math.min(part, left);
    left -= part;
    try { wait(want, {timeout_ms: part}); return true; }
    catch (e) { if (e.code !== "wait_timeout") throw e; return false; }
  }
  if (seen(700)) return;
  var kind = picture();
  if (kind) {
    if (seen(kind === "quick" ? 500 : 1800)) return;
    if (picture()) fail("picture_only", "this screen is a picture: nothing in it has a name");
  }
  if (left > 0 && seen(left)) return;
  fail("wait_timeout", "not on the screen after " + ms + " ms");
}

function closeKeyboard() {
  typed = false;
  if (!read({max_nodes: 10, settle: "fast"}).ime_visible) return false;
  globalAction("back", FAST);
  return true;
}

// The one field a label, hint, description or id names.
function field(t) {
  if (typeof t !== "string") return {target: t};
  var ways = ["hint", "desc", "text", "res_id"];
  for (var n = 0; n < 9; n++) {
    for (var k = 0; k < ways.length; k++) {
      var q = {};
      q[ways[k]] = t;
      var m = find(q).matches.filter(function (x) { return x.editable; });
      if (m.length === 1) return {node_id: m[0].node_id};
      if (m.length > 1) fail("ambiguous_selector", m.length + " fields match");
    }
    if (n === 3 && typed) closeKeyboard();   // it may be under the keyboard
    sleep(250);
  }
  fail(picture() ? "picture_only" : "no_match", "no such field on the screen");
}

// Lets a target come to rest: a closing keyboard or a scroll that runs out moves it.
function calm(t) {
  for (var n = 0, last = ""; n < 15; n++) {
    var m = first(t), b = m ? String(m.bounds) : "";
    if (b && b === last) return m;
    last = b;
    sleep(120);
  }
  return first(t);
}

function tap(t) {
  if (typed) closeKeyboard();
  there(t, 4000);
  var m = calm(t), was = m && typeof m.checked === "boolean" ? m.checked : null;
  try { click(sel(t), FAST); }
  catch (e) {                      // not sent: something was in the way, and the keyboard can go
    if (e.code !== "obscured" || e.outcome !== "not_sent" || !closeKeyboard()) throw e;
    calm(t);
    click(sel(t), FAST);
  }
  if (was === null || (was && /Radio/.test(m["class"]))) return;
  for (var n = 0; n < 7; n++) {    // a check box, radio or switch shows whether the tap took
    var now = first(t);
    if (!now || now.checked !== was) return;
    sleep(150);
  }
  fail("no_effect", "tapped once, but it is still " + (was ? "on" : "off"));
}

function run(s) {
  var r;
  if (s.open !== undefined) {
    if (openApp(s.open, FAST).launched === false) fail("launch_failed", "the app did not come to the front");
  } else if (s.url !== undefined) {
    openUrl(s.url, FAST);
  } else if (s.tap !== undefined) {
    tap(s.tap);
  } else if (s.x !== undefined) {
    click(merge({x: s.x, y: s.y}, merge(s.screenshot_id ? {coord_space: "screenshot", screenshot_id: s.screenshot_id} : {}, FAST)));
  } else if (s.type !== undefined) {
    var into = s.into === undefined ? {} : field(s.into);
    r = type(merge(merge({text: s.type, submit: !!s.enter}, into), FAST));
    typed = !s.enter;
    if (s.enter && r.submit_sent === false) fail("submit_not_sent", "the text is in, but the field took no Enter");
  } else if (s.scroll !== undefined) {
    r = scroll(merge(merge({direction: s.scroll}, s.until ? {until_text: s.until} : {}), FAST));
    if (s.until && r.found === false) fail("no_match", "scrolled, but the text did not come up");
  } else if (s.key !== undefined) {
    if (/^(back|home|recents)$/.test(s.key)) globalAction(s.key, FAST);
    else key(s.key, FAST);
  } else if (s.wait !== undefined) {
    there(s.wait, s.ms || 8000);
  } else if (s.gone !== undefined) {
    wait({text_gone: s.gone}, {timeout_ms: s.ms || 8000});
  } else {
    waitStill({timeout_ms: s.ms || 4000});
  }
}

var out = {done: 0, of: S.length};
output("done", 0);
try {
  for (; i < S.length; i++) {
    run(S[i]);
    out.done = i + 1;
    output("done", i + 1);
  }
} catch (e) {
  out.stopped_at = i + 1;
  out.error_code = e.code || "script_error";
  out.error = e.message;
  if (e.hint) out.hint = e.hint;
  if (e.result && e.result.candidates) out.candidates = e.result.candidates;
}
var kind = out.error_code === "picture_only" ? "quick" : look();
if (!out.error_code && args.expect !== undefined) {
  out.expect = false;              // find() also sees what is in fields, wait() does not
  for (var n = 0; n < (kind === "quick" ? 1 : 9) && !out.expect; n++) {
    if (n) sleep(250);
    out.expect = first(args.expect) !== null;
  }
  if (kind === "slow") kind = look();
}
out.picture = kind !== "";
return out;

function look() { try { return picture(); } catch (e) { return ""; } }
