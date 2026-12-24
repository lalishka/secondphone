// Runs the steps of phone_script {steps, expect} (steps.go) with the functions every script has, so
// Pause, protected apps, the caller's scope and the time limit act on each step as they do in any
// script. An input whose delivery is unknown ends the run from outside: nothing here can go on after
// it. No input is ever sent a second time, except one the phone answered not_sent.
//
// A step that is not known to have done its work ends the run too: what comes after it relies on it.
//
// Returns {done, of, stopped_at?, error_code?, error?, hint?, candidates?, expect?, expect_error?, picture?}.
var S = args.steps, FAST = {return_tree: false, settle: "fast"}, i = 0, typed = false;
var app = "", base = {};           // the app last seen, and the app and window this step's target was first seen in
var typedIn = "";                  // the app that was typed in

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
  var r = find(sel(t), {settle: "none"}), now = r["package"], win = r.window;
  app = now || app;
  if (base.app && now && now !== base.app || base.win !== undefined && win !== undefined && win !== base.win) {
    fail("app_changed", "another app or window came to the front");
  }
  if (r.matches && r.matches.length) base = {app: base.app || now, win: base.win === undefined ? win : base.win};
  return r.matches || [];
}
// Tells the phone to send an input only there.
function inPlace() {
  var o = {}, a = base.app || app;
  if (a) o.in_package = a;
  if (base.win !== undefined) o.in_window = base.win;
  return o;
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
        !page(n) && !/Layout|ViewGroup|ImageView|^View$/.test(n["class"]) && N.some(function (p) {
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

// known is the app the step is about, when that was seen before. If another one is in front by now,
// not even back is pressed.
function closeKeyboard(known) {
  typed = false;
  var sc = read({max_nodes: 10, settle: "fast"}), now = sc["package"];
  if (known && now && now !== known) fail("app_changed", "another app came to the front");
  if (!sc.ime_visible) return false;
  base.app = known || now || app;
  globalAction("back", FAST);
  return true;
}

// The one field a label, hint, description or id names, as {to: its target, id: its node_id, was: the
// text in it, when that can be seen, looks: what it is known by}. A field called just that goes before those that only contain it; between several
// of a kind nothing is chosen.
function field(t) {
  var byName = typeof t === "string", ways = byName ? ["hint", "desc", "text", "res_id"] : [""];
  function found(to, f, more) {
    var m = f.m;
    return {to: to, id: m.node_id, was: m.password || typeof m.text !== "string" ? undefined : m.text,
      looks: JSON.stringify([f.way, !!f.exact, m.hint, m.desc, m.res_id, m["class"], more])};
  }
  function same(a) { return String(a || "").trim().toLowerCase() === t.trim().toLowerCase(); }
  for (var n = 0; n < 9; n++) {
    var any = [], seen = {}, reads = {};
    ways.forEach(function (way) {
      var q = {};
      if (byName) q[way] = t; else q = anyOf(t);
      matches(q).filter(function (m) { return m.editable; }).forEach(function (m, at) {
        var id = m.node_id === undefined ? way + at : m.node_id;
        if (!seen[id]) {
          seen[id] = {m: m, way: way, target: merge(q, {index: at})};
          any.push(seen[id]);
          if (m.node_id !== undefined) reads[Math.floor(m.node_id / 1000)] = true;
        }
        if (byName && (same(m[way]) || way === "res_id" && same(String(m.res_id).replace(/^.*\//, "")))) seen[id].exact = true;
      });
    });
    // The phone read the screen anew in between: the same field has two numbers now. Look again.
    if (Object.keys(reads).length > 1 && n < 8) { sleep(100); continue; }
    if (!byName && any.length) {
      var one = any[t.index === undefined ? 0 : t.index];
      return one && (any.length === 1 || t.index !== undefined) ? found({target: t}, one, any.length) : {to: {target: t}};
    }
    var exact = any.filter(function (f) { return f.exact; });
    if (exact.length) any = exact;
    if (any.length === 1) return found({node_id: any[0].m.node_id}, any[0]);
    if (any.length > 1) {
      fail("ambiguous_selector", any.length + " fields match", any.slice(0, 8).map(function (f) { return merge(f.m, {target: f.target}); }));
    }
    if (n >= 3 && typed) closeKeyboard(base.app || typedIn);   // it may be under the keyboard
    sleep(250);
  }
  fail(picture() ? "picture_only" : "no_match", "no such field on the screen");
}

// Whether what the field shows is the number that was typed, only set out: 12,000, 5000원,
// 010-1234-5678, and for something as long as a phone number also (02) 1234-5678 and +82 10-1234-5678.
function setOut(number, shown) {
  if (!/^\d+$/.test(number) || shown.replace(/\D/g, "") !== number) return false;
  var s = shown.replace(/\u00a0/g, " ").trim();
  var amount = s.replace(/^[₩$€£¥]\s?/, "").replace(/\s?[원₩$€£¥]$/, "");
  return /^\d+$/.test(amount) || /^\d{1,3}(,\d{3})+$/.test(amount) || /^\d+([ -]\d+)*$/.test(s) ||
      number.length >= 9 && /^(\(\d{2,4}\)|\+\d{1,3}) ?\d+([ -]\d+)*$/.test(s);
}

// Goes on only when the field that was typed into is known to hold the text.
function entered(text, r) {
  if (r.value_matches === true) return;
  if (typeof r.value !== "string") fail("value_unconfirmed", "the text was typed, but the field does not show whether it is in");
  if (!setOut(text, r.value)) fail("value_mismatch", "the field shows another text than the one typed");
}

// Types into the field t names. A page that has just come up gives its fields new numbers, or does not
// take a text yet: the phone says not_sent, and the same field is looked for again where it was. If
// what is there now is not seen to be that field, the first answer stands. After a refusal by the field
// itself this happens only once, and only if it is seen to hold what it held before.
function typeInto(t, what) {
  var f = field(t), looks = f.looks, to = f.to, first, refused = false, was;
  for (var n = 0; ; n++) {
    try { return type(merge(merge(merge(what, to), FAST), inPlace())); }
    catch (e) {
      if (e.outcome !== "not_sent" || n >= 4 || e.code !== "stale_node" && (e.code !== "set_text_failed" || refused)) throw e;
      first = first || e;
      if (e.code === "set_text_failed") { refused = true; was = f.was; }
    }
    sleep(250);
    try { f = field(t); } catch (e) { throw e.code === "app_changed" ? e : first; }
    if (!looks || f.looks !== looks || f.id === undefined || refused && (was === undefined || f.was !== was)) throw first;
    to = {node_id: f.id};
  }
}

function tap(t) {
  if (typed) closeKeyboard(typedIn);
  there(t, 4000);
  matches(t);                      // where it is; the phone lets the target come to rest
  var r;
  function go() { return click(sel(t), merge(FAST, inPlace())); }
  try { r = go(); }
  catch (e) {                      // not sent: something was in the way, and the keyboard can go
    if (e.code !== "obscured" || e.outcome !== "not_sent" || !closeKeyboard(base.app || app)) throw e;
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
    var what = {text: s.type, submit: !!s.enter};
    r = s.into === undefined ? type(merge(what, FAST)) : typeInto(s.into, what);
    entered(s.type, r);
    typed = !s.enter;
    typedIn = base.app || app;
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
  // These are there to leave the app, and a tap at a place may do so too: what was typed before says
  // nothing about the app the next step is in. An editing key and Enter are not.
  if (s.open !== undefined || s.url !== undefined || /^(back|home|recents)$/.test(s.key)) typed = false;
  if (!typed || s.x !== undefined) typedIn = "";
}

// Candidates as the answer can use them: their node_ids belong to a screen that is read again after this.
// One that nothing tells apart from another is left out.
function usable(list, t) {
  function named(c) {
    var q;
    ["hint", "desc", "res_id", "text"].forEach(function (k) { if (!q && c[k]) { q = {}; q[k] = c[k]; } });
    return q;
  }
  function placed(q, c) {
    var at = [];
    try {
      find(q, {settle: "none"}).matches.filter(function (m) { return m.editable; }).forEach(function (m, n) {
        if (String(m.bounds) === String(c.bounds)) at.push(n);
      });
    } catch (e) {}
    return at.length === 1 ? merge(q, {index: at[0]}) : null;
  }
  return list.map(function (c, at) {
    if (c.node_id === undefined && t === undefined) return c;   // apps
    var target = c.target || (t === undefined ? named(c) : merge(sel(t), {index: at}));
    if (t === undefined && target && list.filter(function (o) { return JSON.stringify(named(o)) === JSON.stringify(target); }).length > 1) {
      target = placed(target, c);
    }
    if (!target) return null;
    c = merge(c, {target: target});
    delete c.node_id;
    return c;
  }).filter(Boolean);
}

var out = {done: 0, of: S.length};
output("done", 0);
try {
  for (; i < S.length; i++) {
    app = "";
    base = {};
    run(S[i]);
    out.done = i + 1;
    output("done", i + 1);
  }
} catch (e) {
  output("failed", String(e.code || "script_error").slice(0, 60));
  out.stopped_at = i + 1;
  out.error_code = e.code || "script_error";
  out.error = String(e.message).slice(0, 600);
  if (e.hint && e.code !== "no_focused_field") out.hint = e.hint;   // that one speaks of node_ids
  if (e.result && e.result.candidates) {
    out.candidates = usable(e.result.candidates, S[i].tap === undefined ? S[i].into : S[i].tap);
    if (!out.candidates.length) delete out.candidates;
  }
}
base = {};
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
