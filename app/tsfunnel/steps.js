// Runs the steps of phone_script {steps, expect} (steps.go) with the functions every script has, so
// Pause, protected apps, the caller's scope and the time limit act on each step as they do in any
// script. An input whose delivery is unknown ends the run from outside: nothing here can go on after
// it. No input is ever sent a second time, except one the phone answered not_sent.
//
// A step that is not known to have done its work ends the run too: what comes after it relies on it.
//
// Returns {done, of, stopped_at?, error_code?, error?, hint?, candidates?, expect?, expect_error?, picture?}.
var S = args.steps, FAST = {return_tree: false, settle: "fast"}, i = 0, typed = false;
var app = "", home = "";           // the app last seen, and the one a keyboard was closed in

function fail(code, msg, candidates) {
  var e = new Error(msg);
  e.code = code;
  if (candidates) e.result = {candidates: candidates};
  throw e;
}
function sel(t) { return typeof t === "string" ? {text: t} : t; }
function merge(o, more) { var r = {}, k; for (k in o) r[k] = o[k]; for (k in more) r[k] = more[k]; return r; }
function anyOf(t) { var s = merge(sel(t), {}); delete s.index; return s; }
function matches(t) {
  var r = find(sel(t), {settle: "none"});
  app = r["package"] || app;
  if (home && app !== home) fail("app_changed", "closing the keyboard left the app this step is about");
  return r.matches;
}

// A screen that is one picture: something with nothing in it covers half of what is on screen, as a
// game, a map or a canvas does. "quick" is certain, a drawing that is all there is in its page;
// "slow" could also be a screen that is still loading.
function picture() {
  var sc = read({only_interactive: false, max_nodes: 80, settle: "none"}), w = 0, h = 0, found = "";
  if (sc.error || sc.truncated) return "";
  var N = (sc.nodes || []).filter(function (n) { return n.bounds && n.bounds.length === 4; });
  N.forEach(function (n) { w = Math.max(w, n.bounds[2]); h = Math.max(h, n.bounds[3]); });
  function inside(a, b) { return a[0] <= b[0] && a[1] <= b[1] && a[2] >= b[2] && a[3] >= b[3]; }
  function page(n) { return /WebView|GeckoView/.test(n["class"]); }
  function says(n) { return !page(n) && (n.text || n.desc || n.hint); }
  N.forEach(function (n) {
    var b = n.bounds;
    if ((b[2] - b[0]) * (b[3] - b[1]) <= w * h / 2 || says(n)) return;
    // Equal boxes do not count: a canvas fills the page it is in.
    if (N.some(function (k) { return String(k.bounds) !== String(b) && inside(b, k.bounds); })) return;
    var drawn = /SurfaceView|TextureView/.test(n["class"]) ||
        !page(n) && !/Layout|ViewGroup|ImageView/.test(n["class"]) && N.some(function (p) {
          return page(p) && inside(p.bounds, b) && !N.some(function (k) { return says(k) && inside(p.bounds, k.bounds); });
        });
    if (drawn) found = "quick";
    else if (!found) found = "slow";
  });
  return found;
}

// Waits for a target. Names never come up on a picture, so it does not wait the whole time there.
function there(t, ms) {
  var left = ms;
  function seen(part) {
    part = Math.min(part, left);
    left -= part;
    try { wait(anyOf(t), {timeout_ms: part}); return true; }
    catch (e) { if (e.code !== "wait_timeout") throw e; return false; }
  }
  function none() { fail("picture_only", "this screen is a picture: nothing in it has a name"); }
  if (seen(700)) return;
  if (left > 0 && picture() === "quick") {
    if (seen(500)) return;
    if (picture() === "quick") none();
  }
  if (left > 0 && seen(left)) return;
  if (picture()) none();
  fail("wait_timeout", "not on the screen after " + ms + " ms");
}

function closeKeyboard() {
  typed = false;
  var sc = read({max_nodes: 10, settle: "fast"});
  if (!sc.ime_visible) return false;
  home = sc["package"] || app;
  globalAction("back", FAST);
  return true;
}

// The one field a label, hint, description or id names. A field called just that goes before those
// that only contain it; between several of a kind nothing is chosen.
function field(t) {
  var byName = typeof t === "string", ways = byName ? ["hint", "desc", "text", "res_id"] : [""];
  function same(a) { return String(a || "").trim().toLowerCase() === t.trim().toLowerCase(); }
  for (var n = 0; n < 9; n++) {
    var all = {}, k;
    ways.forEach(function (way) {
      var q = {};
      if (byName) q[way] = t;
      matches(byName ? q : anyOf(t)).filter(function (m) { return m.editable; }).forEach(function (m, at) {
        var id = m.bounds ? m.bounds + m["class"] : "#" + m.node_id;
        all[id] = all[id] || {m: m, target: merge(byName ? q : anyOf(t), {index: at})};
        if (byName && (same(m[way]) || way === "res_id" && same(String(m.res_id).replace(/^.*\//, "")))) all[id].exact = true;
      });
    });
    var any = [], exact = [];
    for (k in all) { any.push(all[k]); if (all[k].exact) exact.push(all[k]); }
    if (!byName && any.length) return {target: t};
    if (exact.length) any = exact;
    if (any.length === 1) return {node_id: any[0].m.node_id};
    if (any.length > 1) {
      fail("ambiguous_selector", any.length + " fields match", any.slice(0, 8).map(function (f) { return merge(f.m, {target: f.target}); }));
    }
    if (n === 3 && typed) closeKeyboard();   // it may be under the keyboard
    sleep(250);
  }
  fail(picture() ? "picture_only" : "no_match", "no such field on the screen");
}

// Whether what the field shows is the number that was typed, only set out: 010-1234-5678, 12,000.
function setOut(number, shown) {
  if (!/^\d+$/.test(number)) return false;
  var s = shown.replace(/\u00a0/g, " ").trim().replace(/^[₩$€£¥]\s?/, "").replace(/\s?[원₩$€£¥]$/, "");
  if (s.charAt(0) === "-" || s.replace(/[\s()+\/,-]/g, "") !== number) return false;
  return s.indexOf(",") < 0 || /^\d{1,3}(,\d{3})+$/.test(s);
}

// Goes on only when the text is known to be in.
function entered(text, r) {
  if (r.value_matches === true) return;
  if (r.field_gone && text.trim() && text.length <= 500) {   // the app put another field in its place
    for (var n = 0; n < 5; n++) {
      var there = matches(text).filter(function (m) { return m.editable && m.text === text; });
      if (there.length === 1) return;
      sleep(200);
    }
  }
  if (typeof r.value !== "string") fail("value_unconfirmed", "the text was typed, but the field does not show whether it is in");
  if (!setOut(text, r.value)) fail("value_mismatch", "the field shows another text than the one typed");
}

function tap(t) {
  if (typed) closeKeyboard();
  there(t, 4000);
  matches(t);                      // which app it is in; the phone lets the target come to rest
  var r;
  function go() { return click(sel(t), merge(FAST, home || app ? {in_package: home || app} : {})); }
  try { r = go(); }
  catch (e) {                      // not sent: something was in the way, and the keyboard can go
    if (e.code !== "obscured" || e.outcome !== "not_sent" || !closeKeyboard()) throw e;
    matches(t);
    r = go();
  }
  if (r.check === "same") fail("no_effect", "tapped once, but its state did not change");
  if (r.check === "gone") fail("unconfirmed", "tapped once, but what was tapped no longer shows a state");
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
    entered(s.type, r);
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
    if (waitStill({timeout_ms: s.ms || 4000}).settled !== true) fail("not_still", "the screen kept moving");
  }
}

// Candidates as the answer can use them: their node_ids belong to a screen that is read again after this.
function usable(list, t) {
  return list.map(function (c, at) {
    if (t === undefined) return c;
    c = merge(c, {target: c.target || merge(sel(t), {index: at})});
    delete c.node_id;
    return c;
  });
}

var out = {done: 0, of: S.length};
output("done", 0);
try {
  for (; i < S.length; i++) {
    app = home = "";
    run(S[i]);
    out.done = i + 1;
    output("done", i + 1);
  }
} catch (e) {
  output("failed", String(e.code || "script_error").slice(0, 60));
  out.stopped_at = i + 1;
  out.error_code = e.code || "script_error";
  out.error = String(e.message).slice(0, 600);
  if (e.hint) out.hint = e.hint;
  if (e.result && e.result.candidates) out.candidates = usable(e.result.candidates, S[i].tap === undefined ? S[i].into : S[i].tap);
}
home = "";
if (!out.error_code && args.expect !== undefined) {
  out.expect = false;              // find() also sees what is in fields, wait() does not
  try {
    for (var n = 0; n < 9 && !out.expect; n++) {
      if (n) sleep(250);
      out.expect = matches(args.expect).length > 0;
      if (n === 3 && !out.expect && look() === "quick") break;
    }
    if (out.expect) output("expect", true);
  } catch (e) {
    out.expect = null;             // nobody saw, which is not the same as not there
    out.expect_error = e.code || "script_error";
  }
}
out.picture = out.error_code === "picture_only" || look() !== "";
return out;

function look() { try { return picture(); } catch (e) { return ""; } }
