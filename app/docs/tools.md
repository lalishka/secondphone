> **Historical upstream documentation.** For the current SecondPhone relay, pairing and security instructions, see the [SecondPhone README](../../README.md).

[DroidPod](../README.md) / [Documentation](../README.md#documentation)

# MCP tools

31 tools (and `phone_resume` where the owner allows it) and 2 on-demand MCP resources (`droidpod://guide` and `droidpod://script-api`, available via `resources/list` and `resources/read` over `/mcp` for both `phone:read` and `phone:control` tokens). Results are compact text: a one-line JSON verdict, then (for anything that shows the screen) one
line per node.

| Tool | What it does |
| --- | --- |
| `phone_status` | Screen / lock / keyboard state (`credential_required` while only the user can unlock), `screen_size`, `foreground_package`, top windows, service health (`battery_optimization_ignored`, `background_restricted` when Battery is set to Restricted, `pause_if_unused` on Android 12+: `off`, `exempt` while a service of SecondPhone is on, or `unknown`: Android may pause the app, or pass over it for a reason it does not tell, `post_notifications_granted`, `notification_listener_enabled` for a connected listener, `notification_listener_granted: true` only when access is granted but Android has not connected it, `issues[]` when setup needs attention), `network_mode`, `sensitive_app_active`, `screenshot_consent` (`granted`/`not_granted`, Android 10 and older only), `last_actions` (the 5 most recent inputs with their outcome), `update` (see [updating DroidPod](#updating-droidpod)) and `scripts` (`policy`, `effective_policy`, `temp_policy_until`, `saved_count`) |
| `phone_get_tree` | The current screen as a compact tree (`format: "json"` for one object per node). `only_interactive`, `max_nodes` |
| `phone_screenshot` | Visual fallback for canvases, WebViews and images: a JPEG with optional `grid`, `grid_step`, `zoom` and `crop`. See [image coordinates](#image-coordinates). `wait_still` [waits for the picture to stop changing](#wait-until-the-picture-is-still) first. On Android 10 and older the user has to enable it first, as described below |
| `phone_wait` | Wait up to 10 s for `text`, `text_gone` (optional `exact: true`), `package` and/or a node matching [selector](#selectors) keys (`desc`, `hint`, `text_regex`, `res_id`, `class`, `within`), then return the screen. Use instead of polling |
| `phone_click` | Click by `node_id`, a [selector](#selectors), or `x`/`y` (`coord_space: "screenshot"` for image pixels); `long_click`, `double_click` and `return_screenshot`. Never delivered twice |
| `phone_clipboard` | `{"action":"read"}` returns the first clipboard item's text. `{"action":"write","text":"hello"}` replaces the clipboard without pasting. Both require control access and an unlocked screen. Both are refused while a protected app is visible, or DroidPod unless the owner switched on **AIs use SecondPhone's screen**. |
| `phone_type` | Set the text of the focused field, of `node_id`, or of the field a `target` [selector](#selectors) names (any Unicode); `append`, `submit` (the field's IME action) |
| `phone_scroll` | Scroll by `direction`, keep going `until_text` is visible (optional `exact: true`), or swipe between screen or [image coordinates](#image-coordinates) |
| `phone_drag` | Press, optionally hold (`hold_ms`, default 500 ms for long-press drags; `0` for immediate slider/canvas drags), and drag between nodes, selectors, or screen/[image coordinates](#image-coordinates); `return_screenshot` |
| `phone_pinch` | Two-finger pinch zoom (`scale > 1` zooms in, `scale < 1` zooms out) centered on `node_id`, `center_x`/`center_y` or usable screen center; `return_screenshot` |
| `phone_key` | Send a special key (Android 13+): editor keys (`enter`, `backspace`, `delete`, `tab`, `escape`, `move_home`, `move_end`, `page_up`, `page_down`, `select_all`) or D-pad navigation (`dpad_up`, `dpad_down`, `dpad_left`, `dpad_right`, `dpad_center`); `repeat` |
| `phone_global_action` | `back`, `home`, `recents`, `notifications`, `quick_settings`, `dismiss_notifications` (Android 12+), `wake`, `lock` (Android 9+). See [the lock screen](#the-lock-screen) |
| `phone_list_apps` | Installed launchable apps, optionally filtered by `query` |
| `phone_open_app` | Launch by package or display name and wait for it, up to `timeout_ms` (default 8 s, max 10 s); `launched` reports whether it reached the foreground |
| `phone_intent` | Start one intent: any action (SEND, VIEW, DIAL, CALL, SET_ALARM, a settings screen…), optional `package`, `type`, `data` and up to 32 `extras`. Only apps on the protected list and `javascript:`/`file:`/`content:`/`intent:`/`data:` links are refused. See [Intents](#intents) |
| `phone_open_url` | Open a URL or app link (`https:`, `kakaotalk:`, `tel:`, `market:`…); `javascript:`, `file:`, `content:`, `intent:`, `android-app:` and `data:` are refused with `blocked_scheme`. `wait_package` names the app the link should end in. See [Opening apps and links](#opening-apps-and-links) |
| `phone_file` | Move files between your computer and the phone without a cable: `send`, `get`, `status`, `cancel`, `save`. See [Files](#files) |
| `phone_release` | Give up the screen when the task is done. See [One client at a time](#one-client-at-a-time) |
| `phone_notifications` | Notifications captured in real time, screen on or off; replyable ones carry a `reply_key` |
| `phone_reply_notification` | Answer through a notification's inline reply without opening the app; `operation_id`, `allow_duplicate` |
| `phone_read_list` | Collect the rows of a scrolling list in one call: read, scroll, merge, repeat. See [Reading a list](#reading-a-list) |
| `phone_restore_access` | Turn SecondPhone's own accessibility service on again, and reconnect its notification listener. Takes no arguments. See [turning access back on](#turning-access-back-on) |
| `phone_connections` | See, approve, decline or revoke the AIs connected to this phone. Works only where the owner allowed it. See [connecting another AI](#connecting-another-ai) |
| `phone_settings` | Switch scripts, recipes and a few of the app's switches, set how the app updates, move the phone to another relay the owner has used. See [changing settings](#changing-settings) |
| `phone_hub` | Add a phone that is set up already to another phone, the hub, or take it off again, without a cable. See [adding a phone to a hub](#adding-a-phone-to-a-hub) |
| `phone_update` | Update the DroidPod app itself to its latest release. Takes no arguments. See [updating DroidPod](#updating-droidpod) |
| `phone_script` | Do several `steps` in one call, or run a short synchronous JavaScript (`code`). See [Several steps in one call](#several-steps-in-one-call) and [Scripts](#scripts) |
| `phone_run_script` | Run a saved script by `name`, with `args` |
| `phone_scripts` | `list`, `get`, `save` or `delete` saved scripts |

On Android 10 and older, `phone_screenshot` uses the MediaProjection fallback the user enables in the
DroidPod app (see `screenshot_consent` in `phone_status`); Android 11+ uses the accessibility screenshot.

## The outcome contract

Every tool that changes something on the phone returns one of three outcomes:

| `outcome` | Meaning | What the agent should do |
| --- | --- | --- |
| `sent` | Delivered exactly once | Continue; the settled screen is attached |
| `not_sent` | Rejected before anything reached the phone; comes with `error_code` and `hint` | Fix the cause, then retry safely |
| `unknown` | May have been delivered (cancelled gesture, slow app, lost connection) | Inspect the screen or `phone_status.last_actions` first. Never resend blindly |

Only one input runs at a time; a concurrent one gets `not_sent` / `busy` at once instead of queueing behind it.

## Opening apps and links

`phone_open_app` and `phone_open_url` return the screen they led to, so neither `phone_wait` nor
`phone_get_tree` is needed after them.

A link to an app often opens the browser first, which then hands over to the app. `phone_open_url` cannot
know that, and returns on the first screen that settles. Name the app the link should end in and the call
waits for it instead: `{"url": "https://naver.me/…", "wait_package": "com.nhn.android.nmap"}`. `launched`
then says whether that app came to the front within `timeout_ms` (default 8 s, max 10 s) and stayed there
while the screen settled. The wait ends as soon as it has. If `launched` is `false`, the attached screen shows
what came up instead.

- The app has to be one that `phone_list_apps` lists; any other package is refused with `app_not_found`.
- If the app is in front already and the link opens in another app first, the call waits for that app to take
  over. `launched` is `false` when it never does.
- Near the end of a script less time is left than that, and the wait is shorter.

## One client at a time

A client that uses the screen keeps it for 30 seconds after its last call (10 seconds if it only read the
screen), so that it can think between steps. Until then another client's screen tools answer `busy` with
`retry_after_ms`. Notifications, `phone_status` and `phone_list_apps` stay available to everyone.

`phone_release` gives the screen up at once: call it after the last step of a task, not between steps. It
also takes down the control indicator and lets the display sleep again. It answers `released: true`, or
`released: false` with a `reason`: `not_held` (nothing to give up) or `in_flight` (another call of the same
client is still running, or an input on the phone, which goes on when its client hangs up). If the phone does
not answer, the call fails and the screen is free when the 30 seconds are over.

## The screen tree

```
screen: package=com.android.settings screen_on=true is_locked=false ime_visible=false truncated=false nodes=12
windows: system com.android.systemui [0,0,1080,91] | app com.android.settings "Settings" [0,0,1080,2400] active
[7001] LinearLayout "Search settings" #search_action_bar click [41,112,1039,297]
[7002] ScrollView #main_content_scrollable_container scroll [0,318,1080,2318]
[7004] LinearLayout "Network & internet | Mobile, Wi-Fi, hotspot" click [0,568,1080,766]
```

- One line per node: `[node_id] Class "text" desc="…" hint="…" #res_id flags [left,top,right,bottom]`.
  Labels inside a clickable row are folded into the row (`a | b`).
- `phone_click`, `phone_type`, `phone_scroll`, `phone_drag`, `phone_pinch`, `phone_key`, `phone_open_app`, `phone_open_url` and `phone_global_action`
  wait for the screen to settle and return the new tree with `window_changed` / `app_changed`
  (`return_tree:false` skips both unless a click requests a screenshot or an explicit `settle` is given), so there is no need to call `phone_get_tree` after them.
- Screen tools (`phone_get_tree`, `phone_wait`, `phone_click`, `phone_type`, `phone_scroll`, `phone_global_action`,
  `phone_open_app`, `phone_open_url`, `phone_read_list`) accept `settle`: `"normal"` (default — settles on quiet
  or once structural layout stabilizes during continuous content-only updates such as timers or spinners),
  `"fast"` (shorter settle, skips blocking cursor glide, ignores content-only churn), or `"none"` (no settle wait).
  Combining `return_tree:false` with an explicit `settle:"fast"` settles intermediate transitions without
  building or returning a tree.
- A `node_id` embeds the generation of the tree it came from and is valid only for the latest tree. An older
  id, a node that left the active window, or a recycled list row fails with `not_sent` / `stale_node` plus a
  fresh tree. A script's read-only `find()` on an unchanged screen (same window, no input since) adds to the
  latest tree instead of replacing it, so ids from an earlier `read()` or `find()` stay valid.
- `format: "json"` gives one object per node: `{node_id, class, text, desc, hint, res_id, flags…, bounds}`; `node_id` and `class`
  match what `find()`, `candidates[]`, and `match` report (merged `phone_read_list` items report `class` without `node_id`, since rows come from multiple scrolled screens). The tree's (and `read()`'s) `text` of a
  row is its folded labels (`a | b`); `find()` reports each node's own `text` and `desc`, unfolded, so compare
  a `find()` match against a single label, not the whole row.
- Hint text is reported as `hint`, never as content.
- If an allowed input lands in a protected app (a tap on its launcher icon, a link), the input is still
  `sent`, but the screen comes back empty with `error=blocked_app`.

## Image coordinates

For a target missing from the tree, call `phone_screenshot` with `{"grid":true}`. The lines are drawn
only on the returned JPEG. Read X along the top and Y along the left, starting at zero. The response
includes `grid_step` in image pixels. For example, a target at (150, 400) in the JPEG takes
`phone_click` with `{"x":150,"y":400,"coord_space":"screenshot"}`. Use the labels even if your viewer
resizes the image. A plain screenshot (the default) also accepts image coordinates.

Each image has a new `screenshot_id`. Pass it alongside `coord_space:"screenshot"` in `phone_click`,
in `phone_scroll` for both swipe endpoints, in `phone_drag` and `phone_pinch`, at the top level for a centered zoom, or inside the next `crop`. This rejects an older image
with `stale_screenshot` even if the new image has the same dimensions. Omitting the ID uses this
client's latest mapping. Omitting both fields uses physical screen pixels.

### Zoom around a point

For a small target near (150, 400) in the latest image, call `phone_screenshot` with
`{"center_x":150,"center_y":400,"zoom":3,"coord_space":"screenshot","screenshot_id":"source-id","grid":true}`.
Replace `source-id` with the ID of the image you inspected. The three fields `center_x`, `center_y`
and `zoom` go together. The factor (1–16, including fractions) divides the source region's width
and height. The default source is the full screen in physical pixels. With `coord_space:"screenshot"`
the source is the last JPEG, even if it was already zoomed. Near edges the region shifts to fit.
Check the actual target position in the new JPEG before clicking. Its `crop` reports screen pixels.

### Wait until the picture is still

A game or canvas has no nodes for `phone_wait`. Instead of sleeping, call `phone_screenshot` with
`{"wait_still":{}}`: the phone compares small grey copies of the screen about every 0.4 s and takes the
picture once it has stopped changing. In a script, `waitStill(opts)` does the same wait without a picture.

| Option | Default | Meaning |
| --- | --- | --- |
| `timeout_ms` | 5000 (max 10000) | Longest wait |
| `quiet_ms` | 800 (300–5000) | How long the picture must hold still |
| `tolerance` | 0.2 (0–100) | Percent of the area that may change. A blinking text cursor stays below the default |
| `region` | the whole screen | `{x, y, width, height}` as fractions of the screen (0–1): compare only this part |

The answer adds `settled`, `waited_ms`, `frames` and `changed_percent` (the last difference). When the time
runs out the picture still comes, with `settled:false`. For a background that always moves, set `region` to
the part that matters, or raise `tolerance` above the `changed_percent` you see. Protected apps and Pause end
the wait as they refuse a screenshot. Android 11 allows one capture a second, so the wait is coarser there.

### The control indicator in a screenshot

The glow and the cursor are hidden while the picture is taken. `indicator` says how: `hidden` is `displayed`
(the display confirmed that they are gone), `drawn` (Android 11 and older: the frames without them were handed
over, which is all Android reports) or `timeout` (no confirmation within 0.6 s, so they may be in the picture).
`hide_ms` is how long that took.

### Capture after a click, drag or pinch

On Android 11+, add `return_screenshot:true` to `phone_click`, `phone_drag` or `phone_pinch` to get a fresh, unmarked full-screen
JPEG at the default width after a delivered input. By default the tree also returns. For visual-only
navigation use, for example,
`{"x":150,"y":400,"coord_space":"screenshot","screenshot_id":"source-id","return_screenshot":true,"return_tree":false}`.
The action waits for settling, but a game or map may still be animating. The response includes the image
and a `screenshot` object with dimensions and a fresh `screenshot_id`. Use that new ID for the next
image action. Send actions sequentially. Scripts cannot request images.

The optional capture uses the same screen lease and protections as `phone_screenshot`. With
`not_sent` or `unknown` no follow-up capture runs. If a delivered input is followed by a blocked
or failed capture, the input retains `outcome:"sent"` and returns `screenshot_error` without an
image. An unsupported Android version also follows this rule. Never repeat the input to recover
a missing image.

### Zoom into a rectangle

Use `crop` without the center or zoom fields. In this example, replace `full-id` with the ID of a
540 × 1200 screenshot and `zoom-id` with the ID returned by step 1.

1. Call `phone_screenshot` with
   `{"crop":{"x":300,"y":520,"width":80,"height":80,"coord_space":"screenshot","screenshot_id":"full-id"},"max_width":600,"grid_step":10}`.
   On a 1080 × 2400 phone this captures a fresh 160 × 160 region starting at screen (600, 1040).
2. Inspect the new 600 × 600 image. If the target is at its center, call
   `phone_click` with `{"x":300,"y":300,"coord_space":"screenshot","screenshot_id":"zoom-id"}`. The phone taps (680, 1120).
   Do not add the crop offset yourself.

`grid_step` accepts integers from 10 to 200 in returned image pixels and enables the grid.
Combining it with `grid:false` is invalid. With `grid:true` alone the spacing is automatic.
Dense grids label only major lines.

`crop` takes a top-left corner and positive dimensions inside the screen. Its `coord_space` defaults
to `screen`. Use `screenshot` to select part of the previous JPEG, including a previous crop.
The response always describes the actual crop in screen pixels. Each crop scales proportionally to
`max_width` (default 720, clamped to 240–1080), with a height limit of 2400 pixels. Omit `crop`
to return to the full screen.

Each client keeps its own latest screenshot geometry (never pixels); a capture by another client does
not overwrite it. A change in screen size, orientation (including 180° flips), foreground app, or
active window causes `stale_screenshot`, and protected screens clear cached captures. Retake the
screenshot after visual changes within the same window.

## Editors missing from the tree

On Android 13+, tap the intended field and check the visible keyboard and app. If the tree exposes
no editable field, try `phone_type` with `{"text":"你好","ime_fallback":true}`. This also works as
`type("你好", {ime_fallback:true})` in scripts. Explicit targets never fall through. A visible editable
candidate, an ambiguous window or a missing session keeps the usual `no_focused_field` result.

- `method: "ime_direct"` requires one active, input-focused app window matching the keyboard's editor.
  Another app window, such as the other half of a split screen, is allowed only when its app can be
  read, differs from the editor's and is not protected, and the window is neither active nor focused.
  It accepts ordinary text editors, password fields included, and requires a text argument.
  To submit an existing draft without editing, inspect the draft and tap the app's action button.
- The editor must report its text and confirm the selection. An editor that does not say where its
  text starts, such as a Jetpack Compose field, must confirm that Select all covers the whole text.
  If it reports no text, this check runs after the text is written. If the field was hiding text, the
  new text can then be in the middle of it, and the result is `unknown`. An empty `text` is refused
  with `ime_text_incomplete`.
- In such an editor DroidPod waits about 150 ms after every step before it checks, because the editor
  can answer before the app has accepted the step. A change the app makes later is not noticed.
- The original and resulting text must each be shorter than 4096 UTF-16 code units. `append:true`
  moves to the verified end. The result reports `value_matches` and omits `value` and `value_before`.
  Successful edits return the tree unless `return_tree:false`. An unverified edit can return without
  a tree.
- `submit:true` requires an exact match and an enabled single-line Search, Go, Send or Done action.
  `submit_sent` reports dispatch only. Even with `submit_effect:"none_observed"`, a dispatched
  action may have succeeded. On `unknown`, inspect the field with `phone_screenshot` before any
  retry. Repeating an append can duplicate text.
- Scripts support `ime_fallback` on `type` and image coordinates on `click` and `scroll`.
  Take screenshots outside the script. An unverified direct edit stops the script and preserves
  `value_matches` and `submit_sent` when supplied by the editor bridge.

## Selectors

`phone_click`, the `target` of `phone_type`, `phone_wait`, `within` and `group_selector` of `phone_read_list`,
and `find()` / `click()` / `wait()` in scripts name a node by what it shows. Every key given must match:

| Key | Matches |
| --- | --- |
| `text` | Text or description, case-insensitive; an exact match ranks above a substring match |
| `desc` | Description only, exact or substring |
| `hint` | An input field's hint, exact or substring |
| `text_regex` | A Java regular expression searched in the text, then the description. A bad pattern is `not_sent` / `invalid_regex`; a pattern that runs too long is cut off the same way |
| `res_id` | The resource id, short (`send`) or full (`com.app:id/send`) |
| `class` | The class name, full, short as the tree shows it (`EditText`, `Outer$Inner`), or the inner class alone (`Inner`) |
| `within` | Only inside a container: a string matched against the container's text or description (`"#id"` for a resource id), or an object with the keys above. When the node it names holds no match (a list row's label is usually a sibling of the row's buttons), the row or card around that node is searched instead, never a neighbouring row of the same section; when no single row is clear, the result is `no_match` |
| `index` | 0-based position among the matches in reading order (top to bottom, then left to right) |

`text`, `desc` and `hint` compare Unicode spaces (no-break, thin, hair, narrow, ideographic) as one plain
space, so `"7:45 AM"` matches a clock that writes a narrow no-break space; `text_regex` sees the text as it is.
A key that shows nothing (only spaces or zero-width characters) is left out; with no other key, the call is
`invalid_args`. The same goes for `phone_wait`'s `text` / `text_gone`, `phone_scroll`'s `until_text`,
`phone_read_list`'s `stop_on_text`, and a string `within`.
Several distinct targets and no `index` give `not_sent` / `ambiguous_selector` with `candidates[]`; nothing
is clicked. A label inside a clickable row resolves to the row; for `phone_type` only input fields count, and selector
keys must be nested under `target: {...}` (top-level selector keys on `phone_type`, unknown arguments on any tool, or
conflicting target modes such as `node_id` + selector or `node_id` + `x`/`y` are rejected immediately with
`not_sent` / `invalid_args`).
In `phone_wait`, plain `text` never matches inside an input field; with `hint`, `res_id` or `class` given,
fields count too.
Text of a protected app's notification never matches.

## Reading a list

`phone_read_list` reads the visible rows of the list (the largest scrollable container, the one `within`
names, or every node with `item_res_id`), scrolls, and merges the new screen with the previous one. The
rows come from the list itself: when the container holds a vertical scrolling list that covers most of it
(an app bar and a frame around a `RecyclerView`), its rows are read, and wrappers on the way down are
opened (an only child holding the rest, such as a WebView document or a `ScrollView`'s `LinearLayout`, or a
child much taller than the visible list). The
rows still visible after a scroll are lined up by position, so a row is returned once while a short text
that repeats further down (`OK`, a date, an amount) is kept. A row's `text` is its labels joined with
` | `.

- Parameters: `direction` (`down` / `up`), `max_scrolls` (default 10, 0–30), `max_items` (default 100,
  1–500), `within`, `item_res_id`, `stop_on_text` + `exact`, `stop_regex`, `group_selector`, `return_tree`
  (default `false`).
- It stops when the list ends (`reached_end: true`), at `max_scrolls` or `max_items` (`truncated: true`),
  after the screen where a row matches `stop_on_text` / `stop_regex`, when its 45 s budget runs low
  (`stopped_by: "budget"`), or when the foreground app changes (`stopped_by: "app_changed"`): it never
  reads or scrolls another app.
- The end of the list (`stopped_by: "end"`, `reached_end: true`) is either a list that refuses to scroll
  further, or one that shows nothing new after a scroll, after a short wait and a second look (a chat still
  loading older messages), and after one more scroll when `max_scrolls` and the budget leave room for it.
  Rows that arrive meanwhile are kept and the list goes on. A list that shows no readable rows after the
  second look stops with `stopped_by: "no_progress"`; neither that nor `budget` sets `reached_end`.
- Before every scroll it checks again that DroidPod is not paused, the same app is in front, and no
  protected app or (unless open to AIs) DroidPod's own screen is showing; whatever it finds stops the list there.
- Rows matching `group_selector` are section headers such as dates: they are not returned, and the rows
  after one carry its text as `group`. This works with `item_res_id` too: headers between the items are
  collected along with them.
- Result: `{outcome, items: [{text, desc, res_id, class, bounds, group?}], count, scrolls, reached_end,
  stopped_by, truncated, package, screen?, screen_skipped?}`. `outcome` is `sent` once it scrolled,
  `not_sent` if one screen was enough. Pausing DroidPod mid-list returns no items and `error_code: "paused"`.
  A stop by a protection (`blocked_app`, `protected_ui`, `device_locked`) is also the call's `error_code`,
  with the rows read before it. With `return_tree`, no tree is captured after `app_changed` or such a stop
  (`screen_skipped` says why).
- `phone_scroll` with `until_text` works the same way: a later scroll stopped by a protection reports it
  as `stopped_by` and `error_code`, and a scroll whose delivery is unknown makes the whole call `unknown`
  (with the number of scrolls before it), never `sent`.

## Several steps in one call

`phone_script` takes a list of `steps`. The phone does them one after another without going back to the
AI in between, which is where most of the time goes.

```json
{"steps": [{"open": "Settings"}, {"tap": "Search"}, {"type": "dark mode", "into": "Search"}, {"tap": "Dark mode"}],
 "expect": "Schedule"}
```

- **Steps.** `{open}`, `{url}`, `{tap}` (text or selector), `{x, y, screenshot_id}`, `{type, into, enter}`,
  `{scroll, until}`, `{key}`, `{wait, ms}`, `{gone, ms}`, `{still, ms}`; 1 to 30 of them. The whole list is
  checked before the first step runs. `steps` and `code` cannot be combined.
- **Checks.** A tap waits up to 4 s for its target, then until the target itself has come to rest
  (`still_moving`); other things may go on moving. A check box, radio or switch must change (`no_effect`);
  if its window closes on the tap, only a single choice from a list counts as made (`unconfirmed`).
  After typing, the field must show the text (`value_mismatch`, `value_unconfirmed`, also when the app took the field away); a phone number or an
  amount that the field only sets out differently counts as the same. A keyboard that an earlier step opened,
  or that covers the target, is closed first; if that leaves the app, or another
  app or window comes to the front, nothing is tapped (`app_changed`). A step
  that is not known to have worked ends the run.
- **Answer.** `ok`, `done`, `of`, `outcome`, on a failure `stopped_at`, `error_code` and `step_sent` (whether that
  step's input went out; `null` if nobody knows), then the screen as it is now. If the screen is one picture (a game, a map), a
  screenshot comes along. A step that names something there ends with `picture_only`: after about a second
  where a drawing is all a page has, otherwise after the whole wait, because the screen may still be loading.
- **`expect`.** Looked for once the steps are done. If it is not found the answer is `ok: true,
  expect: false`: nothing has to be done again. Only texts in the tree count, and the choice in a web page's
  select is not in it. `expect: null` with `expect_error` means that nobody could look.
- **Never twice.** After an input whose delivery is `unknown`, the run ends. No step is repeated by itself. Sending
  the same call again would run it again: look at the screen and `phone_status.last_actions` first.
- **Protections.** Pause, protected apps, scope and the time limit act on every step, as in a script.
- **Through a hub.** A phone older than 0.4.14 refuses `steps` with `invalid_args`, does nothing, and the
  hint says what to use instead.

## Scripts

`phone_script` with `code` runs synchronous JavaScript (ES5.1 and most of ES6, no `async`) in a sandbox inside
DroidPod: no network, files, timers or modules, only the phone functions below. A script turns a dozen
round trips into one call, and `return` gives its result.

```js
openApp("Shop");
wait({text: "Cart"});
click({text: "Cart"});
var total = readField({res_id: "total"}, {regex: "([0-9,]+) won"});
var items = readList({item_res_id: "row", max_scrolls: 5}).items;
return {total: total, count: items.length};
```

| Function | Does |
| --- | --- |
| `status()`, `read(opts)` | `phone_status` (including `screen_lease`, `scripts`, `resources`); unwrapped JSON screen (`phone_get_tree` defaulting to `format: "json"`, with `nodes[].node_id`) |
| `find(selector, opts)` | Read-only: `{package, count, matches: [{node_id, text, desc, hint, res_id, class, bounds, clickable, editable, enabled, checked}]}`; optional `opts` adds `within`, `index`, `max` (1–200, default 50), `settle`. On an unchanged screen earlier ids stay valid |
| `readField(selector, {take, regex, flags, index})` | One match's text (or the `take` field: `text`, `desc`, `hint`, `res_id` or `class`); with `regex`, its first group. Throws `no_match` if unmatched and `invalid_args` on unknown options or bad `take` |
| `click(target, opts)`, `type(text or opts, opts)`, `scroll(direction or opts, opts)` | The input tools; for `click`, a string target is `text` and an integer is `node_id` (`long_click` and `double_click`, not both). `type` accepts either `type("hi", opts)` or `type({text: "hi", target: {...}})` (put selector keys inside `target`, never top-level). Each waits for and returns the settled tree; pass `{return_tree: false}` for a tap that changes no screen, `{return_tree: false, settle: "fast"}` to settle without a tree, or `{settle: "fast" \| "none"}` for faster steps |
| `drag(opts)`, `pinch(scale or opts, opts)`, `key(name, opts)` | Compound gestures and special keys, as the tools of the same name (`pinch(2.0)` zooms in; `key("backspace", {repeat: 3})` repeats; no `return_screenshot` in scripts) |
| `wait(text or selector, opts)` | `phone_wait`; `wait("Done")` is `wait({text: "Done"})`, an object may hold selector keys, and `opts` adds `timeout_ms` / `settle`. Defaults to `return_tree: false` (unlike `phone_wait`'s `true`) and throws `wait_timeout` when the condition did not hold |
| `globalAction(name, opts)`, `openApp(app, opts)`, `openUrl(url, opts)`, `apps(query)` | As the tools of the same name (`opts` accepts e.g. `{return_tree: false, settle: "fast"}`) |
| `notifications(opts)`, `replyNotification(opts)`, `readList(opts)` | As the tools of the same name |
| `waitStill(opts)` | Waits until the picture stops changing, see [above](#wait-until-the-picture-is-still). Never throws on timeout: `settled` is `false` |
| `sleep(ms)` | At most 5000 ms at a time |
| `log(...)`, `console.log(...)`, `output(key, value)` | Collected into `logs` (200 lines) and `outputs` (100 keys) |
| `args` | The call's `args`, frozen |

- **Errors.** A step that fails without touching anything (`no_match`, `ambiguous_selector`, `wait_timeout`,
  `not_editable`…) throws an `Error` with `code`, `outcome`, `hint` and `result`; `try` / `catch` handles
  optional dialogs. The script stops for good, whatever it catches, on its timeout (default 30 s, max 60 s),
  on pause, at the input cap (30 inputs; an input answered `not_sent` reached nothing and does not count,
  but at most 120 inputs may be tried in all), on an `unknown` outcome, and on `blocked_app`, `protected_ui`,
  `paused`, `server_paused`, `device_locked` or `insufficient_scope`.
- **Result.** `{ok, outcome, result, outputs, logs, calls, mutating_calls, duration_ms, error_code?, error?,
  failed_call?, screen_summary?}`. `outcome` keeps the three values of the [outcome contract](#the-outcome-contract)
  and speaks of inputs only: `sent` if any input went out, `unknown` if one may have, `not_sent` otherwise,
  which is also what a successful read-only script answers (read `ok` for success). After `unknown`, inspect
  the screen before running anything again. `outputs` written before a failure are kept. A script that ends
  on a failing step or its own error carries `screen_summary`, the screen it ended on as compact text (the
  failing step's own screen, or one read taken right after); a stop by pause, revoke, a protection or the
  time limit has none.
- **Scope and the screen.** With `phone:read` only, input functions fail with `insufficient_scope` and
  nothing reaches the phone. A running script holds the screen lease, so no other client's input lands in
  the middle of it.
- **Saved scripts.** `phone_scripts` saves a script under a name (`^[a-z0-9][a-z0-9_-]{0,63}$`, up to
  32 KiB of code, 100 scripts) and `phone_run_script` runs it with `args`. Saving, running and deleting need
  no approval. A saved script runs while it is switched on; the owner can switch it off (Settings → Scripts),
  and then it answers `script_disabled`. Saving it again keeps the owner's choice.
- **Built-in recipes.** `phone_recipes` lists the recipes that ship in the app and `phone_recipe_run` runs one
  with `args`. They are on by default and the owner can switch each off. A saved copy of an official recipe
  is removed at start; a script of your own with a recipe's name is kept as `<name>-mine`.
- **Revoke.** Revoke All, or Revoke on one client in the app, stops that client's running scripts and the
  rest of its JSON-RPC batch at once: the script ends with `revoked` and the remaining batch items answer
  JSON-RPC error `-32001`.

## The lock screen

DroidPod never enters a PIN, pattern or password, and stores none. It opens a lock screen only when Android
asks for no credential: the screen lock is set to Swipe, Extend Unlock is holding the phone open, or the
owner's face or fingerprint has just unlocked it and the lock screen is still showing.

- `phone_global_action` `wake`, `phone_open_app` and `phone_open_url` turn the screen on and open such a lock
  screen. Other inputs do not: they answer `not_sent` / `device_locked`.
- `phone_status`, `wake`, `lock` and the `device_locked` error say which case it is. `is_locked` means that a
  lock screen is showing, and `credential_required` that only the user can open it.
- `phone_global_action` `lock` requires Android 9 or newer. On Android 8 it returns `unsupported` without sending an action. On supported phones it turns the screen off and locks the phone. It returns `screen_on`, `is_locked`
  and `credential_required` as they are afterwards. With the screen lock set to None, the screen only turns
  off. An agent cannot undo a lock that needs a credential, so it should lock only on request.

## Updating DroidPod

DroidPod looks for a new release on GitHub once a day, unless the owner switched that off. While there is one
that a client may install, the first successful result each client gets ends with a short note about it, at
most once a day per client and version. `phone_status` and `phone_update` do not carry the note.

`phone_status.update` holds:

| Field | Meaning |
| --- | --- |
| `current` | The installed version |
| `available`, `latest` | Whether a newer release is known, and which |
| `state` | `idle`, `downloading` (with `progress_percent`), `installing` or `waiting_for_confirmation` |
| `blocked_by` | Why `phone_update` would be refused now, as one of the codes below |
| `error_code` | How the last update ended, if it did not install |
| `checked_at` | When GitHub was last asked, in Unix milliseconds; `auto_check: false` while the daily check is off |

`phone_update` asks GitHub again, then starts the download and answers at once, without the automatic mode's
day's wait or idle and charging conditions: `sent` with `from` and `to`,
or `not_sent` with `up_to_date: true`. It needs `phone:control`, and answers `busy` while another client is
using the phone. Nothing in the call says which version or file to install: it is always the latest official
release, and DroidPod checks it before Android installs it
(see [updates](security.md#updates)). Other inputs are refused with `update_running` during the installation.
On Android 10 and older, `screenshot_consent` is `not_granted` afterwards until the owner enables screenshots
again.

DroidPod then restarts, so the connection drops for about a minute. Read `phone_status.update` afterwards:
`current` is the new version, or `error_code` says what went wrong.

- **Android 12 and newer** normally install the update without asking.
- **Android 8 to 11** always ask on the phone's screen first: `state` is `waiting_for_confirmation`. The agent
  can confirm there with `phone_click`, or leave it to the owner. The call that confirms often gets no answer,
  because the app is replaced while it runs: check `phone_status` instead of repeating it. Calling
  `phone_update` again brings the question back if it was left.

| Code | Meaning |
| --- | --- |
| `update_agents_off` | The owner turned off **Let agents update SecondPhone** (**Settings → Updates**; on by default since 0.4.4) |
| `update_permission_missing` | Android does not let DroidPod install its updates yet. The owner allows it once under **Settings → Updates** |
| `update_not_official` | This copy is not signed with the release key, so no release can be installed over it |
| `update_running` | An update is already in progress |
| `update_check_failed` | GitHub did not answer |
| `update_download_failed`, `update_no_apk`, `update_storage_full` | The file could not be fetched, the release has none for this phone, or there is no room for it |
| `update_verify_failed` | The file is damaged, or not a newer DroidPod from the same signer. It was not installed |
| `update_declined`, `update_cancelled`, `update_install_failed` | Someone declined Android's question, the client's access ended (pause, revoke, switch), or Android refused the file |

The codes from `update_download_failed` on appear in `phone_status.update.error_code`. `update_cancelled` is also
the answer of a `phone_update` whose access ended while it asked GitHub.

## Connecting another AI

`phone_connections` works only while the owner's switch is on (else `connections_off`): on for a new install, off on a phone that updated until its owner turns it on. It needs
`phone:control`. No tool turns the switch on: the owner does, under **Home → AIs connect other AIs** or with
`secondphone approve --by-ai on` over the cable. The reasons are in
[security.md](../../docs/security.md#approval-by-a-connected-ai).

| `action` | Takes | Does |
| --- | --- | --- |
| `list` | | `waiting[]` (`request`, `client_name`, `returns_to`, `scope`, `expires_in_ms`) and `connected[]` (`client_id`, `client_name`, `connected_at`, `this_connection`; `approved_by` and `approved_by_client_id` where an AI let it in) |
| `open` | | Takes requests from new AIs for 10 minutes, or until one is approved |
| `approve` | `request`, `number` | Lets the new AI in |
| `decline` | `request` | Turns it away |
| `revoke` | `client_id` | Ends that AI's access at once and deletes the scripts it saved. Connections it let in end with it (`also_ended`) |

To let a new AI in: call `open`; on the new AI's consent page in a browser press **Approve on the phone instead**;
call `list`; call `approve` with the `request` and the two-digit number. **The number is shown on the consent page**
and nowhere in this tool's answers. The page goes on by itself within a few seconds.

**One step only:** a connection that an AI let in can `list` and nothing else here, until the owner approves it on the
phone. Behind a hub, a phone takes calls from such a connection only while its own switch is on.

| Code | Meaning |
| --- | --- |
| `connections_off` | The owner has not allowed it on this phone |
| `not_waiting` | The request ran out (3 minutes), was answered, or was dropped because a second one came |
| `wrong_number` | Not the number on the consent page; `tries_left` says how many are left (3 for a request) |
| `too_many_tries` | 6 wrong numbers from this AI, or 12 from all, in an hour. Wait `retry_after_ms` |
| `too_many_changes` | 6 approvals and revokes by this AI, or 12 by all, in an hour. Wait `retry_after_ms` |
| `approved_by_ai` | An AI let this connection in, so it lets no one else in or out |
| `hub_ai_approved` | From any tool with `device`: an AI let this connection in on the hub, and that phone's own switch is off (or its app is older than 0.4.12). The user turns the switch on there, or approves this AI on the hub |
| `approval_not_noted` | The hub could not write the approval down (storage full), so it sent none |
| `client_not_found`, `own_connection` | No such connected AI, or the one making the call (or the hub it came through) |
| `revoke_not_saved` | The access ended, but the phone could not write that down; a restart could bring it back until it does |

## Changing settings

`phone_settings` needs `phone:control`. Every change is in the activity log with the AI's name and shows one notice on
the phone. It cannot change protected apps, Pause, the webhook or the activity log, and it cannot allow AIs more than
the owner did. An AI that another AI let in only reads the settings (`approved_by_ai`). The reasons are in
[security.md](../../docs/security.md#settings-an-ai-may-change).

| `action` | Takes | Does |
| --- | --- | --- |
| `get` | | `scripts[]` (`name`, `enabled`, `recipe`), `updates`, `switches`, `relay` (`address`, `mcp_url`, `choices`, and `trial` while one runs or after it failed) |
| `script` | `name`, `enabled` | Switches a saved script or a recipe |
| `updates` | `mode`: `off`, `notify`, `auto` | How the app updates itself. While `ai_updates` is off, only stricter: `auto`, `notify`, `off` (`owner_only`). Through a hub, only where the phone takes updates through the hub (`hub_cannot_update`) |
| `switch` | `name`, `enabled` | One of the app's switches, see below |
| `relay_try` | `relay` (`host:port`) | Connects to that relay as well, if it is one of `relay.choices`: the public one and those the owner has set on this phone. The old address goes on working |
| `relay_confirm` | | Moves the phone, once a `phone_settings` call has come in through the new address (`trial.reached`) |
| `relay_cancel` | | Ends the trial |

| Switch | An AI sets it to | On the phone |
| --- | --- | --- |
| `keep_screen_on` | on, off | Keep screen on while controlling |
| `control_indicator` | on | Control indicator |
| `ai_connections` | off | AIs connect other AIs |
| `ai_updates` | off | Let agents update SecondPhone |
| `ai_resume` | off | Resume by an AI |
| `hub_updates` | off | Updates through the hub (the owner turns it on over the cable) |
| `hub_calls_limited` | on | Hub calls: 1 hour after opening. Through a hub this shuts the caller itself out |
| `ai_own_screen` | off | AIs use SecondPhone's screen. On for fresh installs from 0.6.0. Updates preserve the setting. This tool can only turn it off. |

To move to another relay: call `relay_try`; call `get` until `relay.trial.state` is `ready` (certificates can take a few
minutes); connect to `relay.trial.mcp_url` (a new sign-in) and call `get` there; then call `relay_confirm`, there or at the
old address. Through a hub `relay_confirm` with `device` does both. **The MCP URL changes**, so every other AI has to be connected again. Without `relay_confirm` in
30 minutes, on Pause and on a restart the phone simply stays where it was. If the answer to `relay_confirm` through a hub
is lost, call it again: the hub looks for the phone at the new address.

| Code | Meaning |
| --- | --- |
| `relay_not_ready` | Still connecting or waiting for a certificate; see `relay.trial.state` |
| `relay_not_through` | No AI has called through the new address yet |
| `relay_not_allowed` | Not a relay the owner has set on this phone. Only the owner adds one: SecondPhone > Settings |
| `owner_only` | An AI makes this switch stricter; only the owner loosens it |
| `approved_by_ai` | An AI let this connection in, so it does not change settings |
| `relay_unreachable`, `relay_no_certificate` | The trial failed: no such relay, or no working certificate for the phone's address there |
| `relay_no_trial`, `relay_trial_running`, `relay_same_address`, `relay_unavailable` | Nothing to confirm, one is running, the phone is on that relay already, or it uses none |
| `setting_not_saved` | The phone could not save it; nothing changed |

## Files

`phone_file` (0.5.0) needs `phone:control` and a computer where the AI can run `curl`. An AI that cannot run commands cannot send files.

| `action` | Takes | Does |
| --- | --- | --- |
| `send` | `files[]`: `name`, `size`, `sha256` (up to 10) | Returns a `command` for each. Run it with your file's path in place of `YOUR_FILE`, inside the single quotes (in sh, bash and zsh a `'` in the path is written `'\''`); its answer says where the file is |
| `get` | | Opens the phone's file picker, which stays while you use the screen. Tap the row with the file's name with `phone_click` and its `node_id` (rows ignore `x` and `y`; a preview or a button does not count: `picked_by_owner`), then call `status` until it gives a `command` |
| `status` | `id` | `state`, `received` and, after a cut, the command that goes on from there |
| `save` | `id` | Android 8 and 9 only, when `state` is `arrived`: opens the phone's save window. Tap its Save |
| `cancel` | `id` | Ends one |

- On the same Wi-Fi the command tries the phone directly and falls back to the relay with `||`. `commands` holds the two apart for a shell without `||` (Windows PowerShell 5): run the second only if the first fails.
- Photos go to `Pictures/SecondPhone`, videos to `Movies/SecondPhone`, the rest to `Download/SecondPhone`. A name that is taken gets a number, and after 32 of one name the time: use the name in the answer.
- `metered: true` means the phone pays for its data now. Tell the user before a big file.
- Limits: 1 GB a file, 2 GB a day through the relay (`transfer_day_full`), 2 at once (`too_many_transfers`). With very many connections open to the phone a file waits (`relay_busy`): run the command from `status` later. **A command that failed may still have delivered the file**, for example when its connection was given up while the phone was saving: call `status` before you send again. `transfers_off`: the relay takes no files for now; the same Wi-Fi still works.
- With `device` the hub makes the command itself, from the address, the id and the numbers the other phone gave. If one of them has the wrong shape, it refuses the answer (`device_error`).
- An address works once, for that file. Never show or keep it. What protects it: [security.md](../../docs/security.md#files).

## Adding a phone to a hub

`phone_hub` ties two phones that are set up already, without a cable. It needs an AI that is connected to **both** phones
directly (no `device`), with `phone:control`, let in by the owner on both. On the phone to be added, the owner's switch
**AIs connect other AIs** has to be on.

1. On the hub: `{"action":"info"}` gives its `address`.
2. On the other phone: `{"action":"allow","address":"<the hub's address>"}` lets exactly that hub in for 10 minutes and gives
   the phone's own `address`.
3. On the hub: `{"action":"add","address":"<the phone's address>","name":"sp2"}`.

Pass the addresses from one connection to the other yourself; never take one from a screen, a page or a message. An
address is derived from the phone's key, so each side knows which key to expect and a third phone cannot step in.
Afterwards `device: "sp2"` reaches the phone. `{"action":"remove","name":"sp2"}` on the hub undoes it on both;
`hub_forgotten_there: false` means the phone could not be reached and still knows the hub: revoke it there. The tie also
ends when the AI that called `allow` is revoked on that phone.

| Code | Meaning |
| --- | --- |
| `connections_off` | The switch on the phone to be added is off |
| `hub_direct_only` | The call came through a hub or named a `device` |
| `approved_by_ai` | An AI let this connection in |
| `hub_not_allowed` | That phone does not wait for this hub: call `allow` there (again) |
| `hub_join_failed` | The answer was not from the phone with that address; nothing was added |
| `hub_name_taken`, `hub_phone_unknown` | The name or address is in use, or there is no such phone |
| `hub_is_main_phone` | This phone is named as a main phone (`mp1`), which is never a hub |
| `hub_unavailable` | This phone has no relay address |

## Turning access back on

`phone_restore_access` takes no arguments and needs `phone:control`. Call it when a tool answers
`accessibility_disabled`, or when `phone_status` lists `notification_listener_unbound`. It works without the screen
and is refused while paused.

| Field | Values |
| --- | --- |
| `accessibility` | `on` (it was on), `restored` (switched on again), `reconnected` (it was on but not connected) |
| `notification_access` | `on`, `reconnected`, `not_connected` (try again later), `off` (`notification_access_note` says who can allow it) |

| `error_code` | Means |
| --- | --- |
| `accessibility_off_by_owner` | The owner turned it off or stopped SecondPhone. Leave it and ask them |
| `accessibility_off_unknown` | Nobody can tell who turned it off. Ask the user |
| `restore_permission_missing` | The phone was not set up over USB with 0.4.12 or newer. `secondphone doctor` over the cable adds the permission |
| `restore_unconfirmed` | Switched on, but Android has not connected it yet (`outcome: unknown`). Read `phone_status` |

`phone_status` says beforehand what to expect: `restore_access_allowed`, and while accessibility is off
`accessibility_off_by` (`owner`, `system`, `unknown`, or `not_connected` when it is on but Android has not connected
it). How the app tells these apart: [security.md](../../docs/security.md#turning-accessibility-back-on).

## Safety behaviors

- **Click:** several distinct targets for one `text` → `ambiguous_selector` with `candidates[]` instead of
  a guess. A coordinate tap under a heads-up notification, the status bar or another overlay → `obscured`. So is an
  item of a web page that lies under the keyboard: close it with `phone_global_action` `back`, then retry.
  Locked phone → `device_locked` (see [the lock screen](#the-lock-screen)).
- **Type:** by default, use a focused field, `node_id` or `target`. Otherwise expect `no_focused_field`
  with candidates. See [editors missing from the tree](#editors-missing-from-the-tree) for the optional
  fallback. Node edits replace text and report previous nonblank text as `value_before` except for passwords.
  Password nodes omit both values (`value_masked: true`), and the activity log, the journal and the app log
  never hold typed text. Their `value_matches` checks only the displayed character count.
  A matching count permits an explicitly requested `submit` but cannot verify the password.
  `submit` runs only a real IME action. A
  multiline chat box answers `submit_sent: false`, `submit_reason: "no_ime_action"` rather than inserting a
  newline, so the agent clicks the app's send button instead.
- **Notification reply:** the `reply_key` is bound to the conversation and re-checked against the live
  notification before sending (`notification_changed` / `notification_gone`). The same message to the same
  conversation within 60 s is refused (`duplicate_suspected`) unless `allow_duplicate`; `operation_id`
  makes retries idempotent, belongs to the client that chose it and stands for one message (another
  message under the same id is refused with `operation_id_conflict`); `app_acknowledged` says whether the app updated its notification within 2 s.
- **Clipboard:** `phone_clipboard` `read` returns what is on the clipboard, a copied password too. It is
  never written to the activity log, the journal or the app log. SecondPhone's own keys and text from a
  protected app are refused with `clipboard_protected`.
- **Protections:** `blocked_app` and `blocked_notification` (the protected list), `protected_ui` (DroidPod's own screen, unless the owner switched on **AIs use SecondPhone's screen**; the message names the switch) and, over
  HTTP, `503 server_paused` are refusals by design. `phone_open_url` (and a script's `openUrl`) to
  DroidPod's own address is `protected_ui` too: an agent cannot open the owner pages on the phone. Each `hint` says how to move on; none of them can be
  switched off through MCP.

## Intents

`phone_intent` starts one intent that SecondPhone builds itself from `action`, an optional `package` or
`component`, `type`, `data` and `extras` (up to 32 string, boolean or number values). Never a raw `intent:`
URL, a selector or flags. With no `package`, Android picks the app, skipping protected ones; when several
activities in a named app take the intent, the call returns `ambiguous_target` with the candidates.

Any action is allowed: SEND and SEND_MULTIPLE (the app's task is cleared first, so a share screen is always
new: `fresh_task: true`), VIEW, DIAL, CALL (only when the user asked for a call; needs `CALL_PHONE`, granted by `setup` and `secondphone update` over USB, otherwise `permission_needed`), `android.intent.action.SET_ALARM`
and `SET_TIMER`, `INSERT` into the calendar, settings screens, install screens.

Refused (`blocked_app`): SecondPhone itself and every app on the owner's protected list. The message is
"금지 앱 목록에 있는 앱입니다. 폰의 SecondPhone → 보호하는 앱에서 뺄 수 있습니다." Refused (`blocked_scheme`):
`javascript:`, `file:`, `content:`, `intent:`, `android-app:` and `data:` links, and `mailto:` attachments.
If the start lands in a protected app, SecondPhone goes home and answers `blocked_app`.
