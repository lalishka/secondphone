// SecondPhone recipe: my_recipe
// One or two lines: what it does, and what it refuses to do.
// args: {"target": "exact label"}
// Result: {status, sent, ...}
//
// Rules of the script runtime: synchronous ES5 (var, function; no let, const, arrow functions or template
// strings), at most 32 KiB, a top-level return sets the result. See app/tsfunnel/guides/script-api.md.

var UI = {
  // Keep false until every selector below was checked on a real phone. While false the script does nothing.
  // Set it to true together with "verified", "tested_with" and "timing_ms" in manifest.json.
  verified: false,
  pkg: 'com.example.app',
  confirm: ['Confirm']
};

function stop(status, extra) {
  var result = {status: status, sent: false};
  for (var key in extra || {}) result[key] = extra[key];
  return result;
}

if (!UI.verified) return stop('recipe_unverified');
if (typeof args.target !== 'string' || !args.target) return stop('invalid_args');

openApp(UI.pkg, {return_tree: false, settle: 'fast'});

// Act only on exactly one exact match. Never pick the first of several.
var matches = find({text: args.target}, {max: 50}).matches, exact = [];
for (var i = 0; i < matches.length; i++) if (matches[i].text === args.target) exact.push(matches[i]);
if (exact.length === 0) return stop('not_found');
if (exact.length > 1) return stop('ambiguous', {count: exact.length});

// One tap, never repeated. If its outcome is unknown the runtime stops the script; do not catch and retry.
click(exact[0].node_id, {return_tree: false});
return {status: 'done', sent: true};
