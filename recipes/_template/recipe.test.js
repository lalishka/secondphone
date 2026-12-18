// Example test for a recipe. Copy it next to your recipe and adapt the fake screen.
// Run with: node --test recipes/<your-folder>/
import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';

const code = readFileSync(new URL('./recipe.js', import.meta.url), 'utf8');

/** Run the script against a fake screen made of labels. @param {object} args @param {string[]} labels @param {boolean} [verified] */
function run(args, labels, verified = true) {
  const calls = [];
  const globals = {
    args: Object.freeze({...args}),
    openApp: pkg => { calls.push('openApp:' + pkg); },
    find: sel => ({matches: labels.map((text, i) => ({node_id: i, text})).filter(m => m.text.toLowerCase().includes(sel.text.toLowerCase()))}),
    click: id => { calls.push('click:' + id); },
  };
  const source = verified ? code.replace('verified: false', 'verified: true') : code;
  const result = new Function(...Object.keys(globals), source)(...Object.values(globals));
  return {result, calls};
}

test('does nothing while unverified', () => {
  const r = run({target: 'Pay'}, ['Pay'], false);
  assert.equal(r.result.status, 'recipe_unverified');
  assert.deepEqual(r.calls, []);
});

test('acts once on the single exact match', () => {
  const r = run({target: 'Pay'}, ['Pay later', 'Pay']);
  assert.deepEqual(r.result, {status: 'done', sent: true});
  assert.deepEqual(r.calls.filter(c => c.startsWith('click')), ['click:1']);
});

test('refuses when the label is missing or not unique', () => {
  assert.equal(run({target: 'Pay'}, ['Pay later']).result.status, 'not_found');
  const twice = run({target: 'Pay'}, ['Pay', 'Pay']);
  assert.equal(twice.result.status, 'ambiguous');
  assert.equal(twice.calls.some(c => c.startsWith('click')), false);
});
