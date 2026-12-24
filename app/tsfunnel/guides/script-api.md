# SecondPhone `phone_script` API Reference

`phone_script` (and saved `phone_run_script`) runs synchronous JavaScript (ES5.1 and most of ES6, no `async`/`await`, no network/file/timer access) in one call. Top-level `return` sets `result`.

For steps in a row without loops or branches, give `steps` instead of `code`: see [Steps](#steps).

Limits: code <= 32 KiB, timeout 30s default (1s–60s), 30 delivered inputs (120 attempted), 200 log lines (16 KiB), 100 outputs (256 KiB total), `sleep` <= 5000 ms per call.

## Globals

| Function / Global | Signature | Defaults & Notes |
| --- | --- | --- |
| `status()` | `status()` | Same as `phone_status` (includes `screen_lease`, `scripts`, `resources`). |
| `read(opts)` | `read({format?, only_interactive?, max_nodes?, settle?})` | Calls `get_tree` defaulting to `format:"json"` and returns the **unwrapped** `screen` object with `nodes[].node_id` (row labels folded as `"a \| b"`). Pass `{format:"compact"}` for line-per-node `tree`. |
| `find(sel, opts)` | `find("text" \| selector, {within?, index?, max?, settle?})` | Read-only `{package, count, matches:[{node_id, text, desc, hint, res_id, class, bounds, clickable, editable, enabled, checked?, password?}]}`. Reports each node's **own** unfolded text/desc. `max`: 1–200 (default 50). On an unchanged screen, earlier `node_id`s stay valid. Does not accept a numeric `node_id`. |
| `readField(sel, opts)` | `readField(sel, {take?, regex?, flags?, index?})` | Reads `take` (`text`, `desc`, `hint`, `res_id`, `class`; default `text \|\| desc`) from match `index` (default 0). With `regex`, returns capture group 1 or group 0 (or `null` if regex fails). Throws `no_match` when no node matches; `invalid_args` on unknown options or invalid `take`. |
| `click(target, opts)` | `click("text" \| nodeId \| selector \| coords, opts)` | One targeting mode only (`node_id` OR selector OR `{x, y}`). Accepts `long_click` or `double_click` (not both), `coord_space`, `screenshot_id`, `return_tree` (default `true`), `settle` (`"normal"\|"fast"\|"none"`). `return_screenshot` is rejected inside scripts. |
| `type(text\|opts, opts)` | `type("text", opts)` or `type({text?, node_id?, target?, append?, ime_fallback?, submit?, return_tree?, settle?})` | Put selector keys inside `target: {...}`, never at top level. Do not combine `node_id` and `target`. Replaces text unless `append:true`. |
| `scroll(dir\|opts, opts)` | `scroll("down" \| opts, opts)` | Directional (`direction`, `node_id`, `until_text`, `exact`, `max_scrolls`) OR coordinate swipe (`x1, y1, x2, y2`, `duration_ms`, `coord_space`, `screenshot_id`). Supports `return_tree`, `settle`. Do not mix modes. |
| `drag(opts)` | `drag({from_node_id\|from\|x1/y1, to_node_id\|to\|x2/y2, hold_ms?, duration_ms?, coord_space?, screenshot_id?, return_tree?, settle?})` | Default `hold_ms:500` (long-press drag); `0` for immediate drags. `return_screenshot` is rejected inside scripts. |
| `pinch(scale\|opts, opts)` | `pinch(2.0, {node_id\|center_x/center_y?, duration_ms?, coord_space?, screenshot_id?, return_tree?, settle?})` | `scale` 0.1–10.0 (`!= 1.0`). `return_screenshot` is rejected inside scripts. |
| `key(name, opts)` | `key("backspace", {repeat?, return_tree?, settle?})` | Android 13+ special keys (`repeat` 1–20; `select_all` cannot repeat). |
| `wait(text\|sel, opts)` | `wait("text" \| selector, {timeout_ms?, exact?, text_gone?, package?, return_tree?, settle?})` | Defaults to `return_tree: false` (unlike MCP `phone_wait`'s `true`). **Throws `wait_timeout`** if the condition does not hold within `timeout_ms` (default 5000, max 10000). |
| `waitStill(opts)` | `waitStill({timeout_ms?, quiet_ms?, tolerance?, region?: {x, y, width, height}})` | Waits until the picture itself stops changing, for games and canvases without nodes; use it instead of `sleep`. Still means at most `tolerance` percent of the area changed (default 0.2, 0-100) for `quiet_ms` (default 800, 300-5000). `region` is in fractions of the screen (0-1). Returns `{settled, waited_ms, frames, changed_percent}`; after `timeout_ms` (default 5000, max 10000) `settled` is `false` and nothing is thrown. |
| `globalAction(name, opts)` | `globalAction("back"\|"home"\|"recents"\|"notifications"\|"quick_settings"\|"dismiss_notifications"\|"wake"\|"lock", {return_tree?, settle?})` | Same as `phone_global_action`. |
| `openApp(app, opts)` | `openApp("Chrome", {timeout_ms?, return_tree?, settle?})` | Same as `phone_open_app`: waits for the app (`timeout_ms` default 8000, max 10000) and reports `launched`. |
| `intent(params)` | `intent({action, package?, component?, type?, data?, text?, subject?, extras?, timeout_ms?, return_tree?, settle?})` | Same as `phone_intent`. |
| `openUrl(url, opts)` | `openUrl("https://...", {wait_package?, timeout_ms?, return_tree?, settle?})` | Same as `phone_open_url`. With `wait_package`, waits for the app the link ends in and reports `launched`. Refuses SecondPhone's own host (`protected_ui`). Any link opens except `javascript:`, `file:`, `content:`, `intent:`, `android-app:` and `data:` (`blocked_scheme`) and apps on the protected list. |
| `apps(query)` | `apps("maps")` or `apps({query:"maps"})` | Same as `phone_list_apps`. |
| `notifications(opts)` | `notifications({package_filter?, limit?, only_replyable?})` | Same as `phone_notifications`. `opts` must be an object when passed. |
| `replyNotification(opts)` | `replyNotification({reply_key, message, operation_id?, allow_duplicate?})` | Same as `phone_reply_notification`. |
| `readList(opts)` | `readList({direction?, max_scrolls?, max_items?, within?, item_res_id?, stop_on_text?, exact?, stop_regex?, group_selector?, return_tree?, settle?})` | Same as `phone_read_list` (`return_tree` defaults to `false`). |
| `sleep(ms)` | `sleep(500)` | Sleeps up to 5000 ms; interrupted immediately by timeout/pause/revoke. |
| `log(...)` / `console.log(...)` | `log("msg", obj)` | Appends formatted lines to `logs`. |
| `output(key, value)` | `output("total", 12000)` | Stores JSON value in `outputs[key]`; preserved even if a later step fails. |
| `args` | `args.query` | Deeply frozen copy of the call's `args` object. |

## Selectors & Validation

- Selector object: `{text, desc, hint, text_regex, res_id, class, within, index}`.
- `within` is a string (`"Row label"` or `"#res_id"`) or `{text, desc, hint, text_regex, res_id, class}`.
- Unknown keys, non-object options, or conflicting modes throw `invalid_args` (`not_sent`) before reaching the phone.
- Screenshots cannot be taken inside a script; take them with `phone_screenshot` or `return_screenshot:true` on `phone_click`/`phone_drag`/`phone_pinch` outside, then pass `coord_space:"screenshot"` and `screenshot_id` to `click()`/`scroll()`/`drag()`/`pinch()`.

## Errors: Catchable vs Fatal

- **Catchable (`try`/`catch`):** `no_match`, `ambiguous_selector`, `wait_timeout`, `invalid_args`, `invalid_regex`, `stale_node`, `not_editable`, `not_scrollable`, `node_disabled`, `no_focused_field`, `reached_end`, `obscured`, `out_of_bounds`, `stale_screenshot`, `notification_changed`, `notification_gone`, `duplicate_suspected`, `app_not_found`, `ambiguous_app`.
  - Thrown `Error` properties: `e.code`, `e.call`, `e.outcome` (for inputs), `e.hint`, `e.result`.
- **Fatal (aborts immediately; cannot be caught):** `script_timeout`, `script_action_limit`, `script_memory_limit`, `request_cancelled`, `paused`, `server_paused`, `revoked`, `insufficient_scope`, `blocked_app`, `protected_ui`, `device_locked`, and any step with `outcome: "unknown"`.

## Result Shape

```json
{
  "ok": true,
  "outcome": "sent | not_sent | unknown",
  "result": "...",
  "outputs": {},
  "logs": [],
  "calls": 4,
  "mutating_calls": 2,
  "duration_ms": 1420,
  "error_code": "optional",
  "error": "optional",
  "failed_call": "optional",
  "screen_summary": "optional compact tree on uncaught step/script error"
}
```

- `outcome` reflects **inputs only**: a successful read-only script returns `ok: true, outcome: "not_sent"`.
- On `outcome: "unknown"`, inspect the screen or `phone_status.last_actions` before re-running.
- A saved script the owner switched off answers `script_disabled`; only the owner switches it on again, in the SecondPhone app.

## Steps

`phone_script({steps, expect?, timeout_ms?})` runs 1 to 30 steps in order. `steps` and `code` exclude each other; `args` goes with `code`.

| Step | Options | Fails with |
| --- | --- | --- |
| `{open: "app"}` | | `launch_failed`, `app_not_found`, `ambiguous_app` |
| `{url: "https://…"}` | | `blocked_scheme`, `invalid_url` |
| `{tap: text \| selector}` | | `wait_timeout` (4 s), `picture_only`, `ambiguous_selector`, `obscured`, `still_moving`, `app_changed`, `no_effect`, `unconfirmed` |
| `{x, y}` | `screenshot_id` | `out_of_bounds`, `stale_screenshot`, `obscured` |
| `{type: "text"}` | `into: label \| selector`, `enter: true` | `no_match`, `ambiguous_selector`, `no_focused_field`, `app_changed`, `value_mismatch`, `value_unconfirmed`, `submit_not_sent` |
| `{scroll: "up"\|"down"\|"left"\|"right"}` | `until: "text"` | `reached_end`, `no_match` |
| `{key: "back"\|"home"\|"recents"\|phone_key key}` | | |
| `{wait: text \| selector}`, `{gone: "text"}` | `ms` (default 8000, max 10000) | `wait_timeout`; `picture_only` for `wait` |
| `{still: true}` | `ms` (default 4000, max 10000) | `not_still` |

The answer is the verdict, then the screen now, as a tool result shows it:

```json
{"outcome": "sent", "error_code": "wait_timeout", "error": "…", "hint": "Go on from step 3; …", "done": 2, "of": 4, "ok": false, "step_sent": false, "stopped_at": 3}
```

- `ok` is about the steps. `expect: false` with `ok: true` means all steps were done and the text was not found; `expect: null` with `expect_error`, that nobody could look. `screen_error` says why there is no screen.
- `step_sent` says whether step `stopped_at` had sent its input when the run ended. If so, look at the screen before doing it again. It is `null` with `outcome: "unknown"`.
- `type` goes on only when the field it typed into shows the text; if the app takes that field away, it ends with `value_unconfirmed`. A number that the field only sets out differently (`010-1234-5678`, `12,000`, `5000원`) counts as the same; capitals or a cut-off text do not. A password field is compared by length, and when it showed just as many signs before, nobody can tell (`value_unconfirmed`).
- `tap` and `type` stay in the app and window where the step first found its target. If another one comes to the front meanwhile, nothing is sent (`app_changed`). The next step looks afresh, so steps can go from one app to another.
- On a page that has just come up, a field can refuse a text or change its number. As long as the phone says nothing was sent, `type` with `into` looks for the same field again and goes on only if it is seen to be that one; other inputs are not repeated.
- A check box or switch whose window closes on the tap is `unconfirmed`; a radio button or an entry of a single-choice list counts as chosen.
- `timeout_ms` counts from when the call arrives, the look at the steps beforehand included. No tap or text begins after it.
- `wait` takes no `index`. Patterns, links, sizes and coordinates that can never work are refused before the first step.
- Candidates of `ambiguous_selector` have a `target` to use in `tap` or `into`; those of `no_focused_field` go in `into`.
- With `outcome: "unknown"`, step `stopped_at` may have gone through. No step is ever sent twice by itself; do not send the same `steps` again before you have looked at the screen and `phone_status.last_actions`.
- `picture_only` answers, and runs that end on a screen that is a picture, bring a screenshot and its `screenshot_id`, or `screenshot_error`.
- Pause, protected apps, the approved scope and the time limit apply to each step as in `code`. After a stop by Pause, a protected app or a missing scope there is no screen; after the time limit there is, when it can still be read.
- A phone older than 0.4.14 behind a hub refuses `steps` before doing anything; use `code` or single tools there.

## Example

```js
openApp("Shop");
wait({text: "Cart"});
try { click("Dismiss", {return_tree: false}); } catch (e) {}
type({text: args.coupon, target: {hint: "Coupon code"}, submit: true});
var total = readField({res_id: "total"}, {regex: "([0-9,]+) won"});
output("total", total);
var items = readList({item_res_id: "row", max_scrolls: 5}).items;
return {total: total, count: items.length, screen: read({max_nodes: 40})};
```
