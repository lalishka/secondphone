package main

// mcpInstructions is sent once at initialize; keep it within 150 words.
const mcpInstructions = "SecondPhone " + serverVersion + " controls a real Android phone. " +
	"Inputs report `sent` (once), `not_sent` (fix the error first) or `unknown` (check phone_status.last_actions before retrying). " +
	"Use the latest node_id only (stale_node otherwise). Inputs return a settled tree unless return_tree is false. " +
	"When you know the next steps, send them all in one phone_script call (steps, and expect): your own turns are what takes time. " +
	"Use phone_wait, phone_read_list, and phone_reply_notification with a unique operation_id. Call phone_release when done. " +
	"Use phone_recipes and phone_recipe_run for approved recipes. Check mock_only before use. With cached tools, check phone_scripts list or phone_status before phone_run_script. Respect Pause, protected apps and approvals. " +
	"See the `secondphone` skill, droidpod://guide and droidpod://script-api."

type toolSpec struct {
	action   string
	mutating bool
	screen   screenUse
	// local tools run in tsfunnel (the script tools) instead of being one
	// phone action. Their steps are checked one by one, so only generic script tools can be
	// offered to read-only tokens. Named recipes always require control.
	local bool
	// grant tools manage the phone rather than use it: they need a recorded
	// phone:control, here and on a phone behind the hub (hasControlGrant).
	grant bool
}

var toolActions = map[string]toolSpec{
	"phone_recipes":            {"", false, screenNone, true, false},
	"phone_recipe_run":         {"", true, screenControl, true, false},
	"phone_status":             {"status", false, screenNone, false, false},
	"phone_resume":             {"resume", true, screenNone, false, true},
	"phone_get_tree":           {"get_tree", false, screenRead, false, false},
	"phone_screenshot":         {"screenshot", false, screenRead, false, false},
	"phone_wait":               {"wait", false, screenRead, false, false},
	"phone_list_apps":          {"list_apps", false, screenNone, false, false},
	"phone_notifications":      {"get_notifications", false, screenNone, false, false},
	"phone_click":              {"click", true, screenControl, false, false},
	"phone_clipboard":          {"clipboard", true, screenControl, false, false},
	"phone_type":               {"type", true, screenControl, false, false},
	"phone_scroll":             {"scroll", true, screenControl, false, false},
	"phone_drag":               {"drag", true, screenControl, false, false},
	"phone_pinch":              {"pinch", true, screenControl, false, false},
	"phone_key":                {"key", true, screenControl, false, false},
	"phone_global_action":      {"global_action", true, screenControl, false, false},
	"phone_open_app":           {"open_app", true, screenControl, false, false},
	"phone_open_url":           {"open_url", true, screenControl, false, false},
	"phone_intent":             {"intent", true, screenControl, false, false},
	"kakao_share_send":         {"", true, screenControl, true, false},
	"phone_release":            {"release", false, screenNone, false, false},
	"phone_reply_notification": {"reply_notification", true, screenNone, false, false},
	"phone_read_list":          {"read_list", true, screenControl, false, false},
	// Touches no screen itself, but ends with a restart: whoever is using the
	// phone holds the lease and keeps others from pulling it away.
	"phone_update": {"update", true, screenControl, false, false},
	// Works while the accessibility service, and so the screen, is off.
	"phone_restore_access": {"restore_access", true, screenNone, false, false},
	"phone_script":         {"", false, screenControl, true, false},
	"phone_run_script":     {"", false, screenControl, true, false},
	"phone_scripts":        {"", false, screenNone, true, false},
	// Who may use the phone, answered here (connections.go). Read-only tokens
	// do not get it.
	"phone_connections": {"", true, screenNone, true, true},
	// SecondPhone's own settings (settings.go), not Android's.
	"phone_settings": {"", true, screenNone, true, true},
	// Two phones tied together (hub_join.go).
	"phone_hub": {"", true, screenNone, true, true},
	// Moves a file to or from the phone (files.go). Only get and save take the screen.
	"phone_file": {"", true, screenNone, true, true},
	// Answered by the hub itself (hub.go).
	"phone_list": {"", false, screenNone, true, false},
}

// readOnlyTools is the tool list for a token without the control scope.
func readOnlyTools() []map[string]any {
	var out []map[string]any
	for _, tool := range mcpTools {
		name, _ := tool["name"].(string)
		if spec, ok := toolActions[name]; ok && !spec.mutating {
			out = append(out, tool)
		}
	}
	return out
}

func schema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, desc string) map[string]any {
	p := map[string]any{"type": typ}
	if desc != "" {
		p["description"] = desc
	}
	return p
}

func enumProp(desc string, values ...string) map[string]any {
	p := prop("string", desc)
	p["enum"] = values
	return p
}

var screenshotIDProp = prop("string", "JPEG id (requires coord_space:\"screenshot\").")
var returnTreeProp = prop("boolean", "Default true.")
var settleProp = enumProp("Settle wait: normal (default), fast, or none.", "normal", "fast", "none")
var returnScreenshotProp = prop("boolean", "Attach full-screen JPEG after sent action (Android 11+). Never repeat action on screenshot_error.")

// withinProp limits a selector to the inside of a container.
var withinProp = map[string]any{
	"description": "Container: text/\"#res_id\" (row label works) or {text,desc,hint,text_regex,res_id,class}.",
	"type":        []string{"string", "object"},
}

func selectorProp(desc string) map[string]any {
	return map[string]any{
		"type":        "object",
		"description": desc,
		"properties": map[string]any{
			"text":       prop("string", ""),
			"desc":       prop("string", ""),
			"hint":       prop("string", ""),
			"text_regex": prop("string", ""),
			"res_id":     prop("string", ""),
			"class":      prop("string", ""),
			"within":     withinProp,
			"index":      prop("integer", ""),
		},
	}
}

var scriptArgsProp = map[string]any{"type": "object", "description": "Frozen global `args`."}

var mcpTools = []map[string]any{
	{
		"name":        "phone_recipes",
		"description": "List the built-in recipe catalog with version, verification, mock_only status, argument schema, and availability for this connection. Installs nothing.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		"annotations": map[string]any{"readOnlyHint": true, "openWorldHint": false},
	},
	{
		"name":        "phone_recipe_run",
		"description": "Run a matching catalog recipe already installed, enabled and approved by the owner. Requires control. Check phone_recipes for arguments and effects. May open apps, mark messages read or send a message.",
		"inputSchema": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"name", "args"}, "properties": map[string]any{"name": prop("string", "Recipe name from phone_recipes."), "args": prop("object", "Exact arguments from the recipe schema.")}},
		"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": false, "destructiveHint": true, "openWorldHint": true},
	},
	{
		"name":        "phone_status",
		"description": "While paused, returns only paused and a recovery hint. Otherwise, phone & service state (screen/lock/IME/foreground/windows/issues/guard/lease/scripts/available recipes/last_actions). Check last_actions after `unknown` before retrying.",
		"inputSchema": schema(nil, map[string]any{}),
	},
	{
		"name":        "phone_resume",
		"description": "Resume a paused SecondPhone, only at the owner's request. Listed only when the owner turned on Resume by an AI on the phone (off by default). Requires phone:control and a direct connection. Notifies the phone on a change. Does not restore revoked connections or change protected apps.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": true, "destructiveHint": false, "openWorldHint": false},
	},
	{
		"name":        "phone_get_tree",
		"description": "Current screen tree (passwords hidden; JSON returns nodes[].node_id). Rarely needed right after an input tool.",
		"inputSchema": schema(nil, map[string]any{
			"format":           enumProp("Default compact.", "compact", "json"),
			"only_interactive": prop("boolean", "Default true."),
			"max_nodes":        prop("integer", "Default 120 (10-300)."),
			"settle":           settleProp,
		}),
	},
	{
		"name":        "phone_screenshot",
		"description": "Visual fallback JPEG (canvas/WebView). Optional grid, centered zoom (center_x/center_y/zoom), or crop (not both). Reuse screenshot_id with coord_space:\"screenshot\" (invalidated on size/orientation/app/window change). After an input on a game or canvas, pass wait_still instead of sleeping: it captures once the picture stops changing.",
		"inputSchema": schema(nil, map[string]any{
			"max_width":     prop("integer", "Default 720 (240-1080)."),
			"quality":       prop("integer", "30-95 (default 75)."),
			"grid":          prop("boolean", "Image-pixel grid."),
			"grid_step":     map[string]any{"type": "integer", "minimum": 10, "maximum": 200},
			"center_x":      prop("integer", "Zoom center X."),
			"center_y":      prop("integer", "Zoom center Y."),
			"zoom":          map[string]any{"type": "number", "minimum": 1, "maximum": 16},
			"coord_space":   enumProp("Default screen.", "screen", "screenshot"),
			"screenshot_id": screenshotIDProp,
			"wait_still": map[string]any{
				"type":        "object",
				"description": "First wait until the picture stops changing; {} uses the defaults. Out of time still returns the picture, with settled:false. Also returns waited_ms and changed_percent.",
				"properties": map[string]any{
					"timeout_ms": prop("integer", "Longest wait. Default 5000 (max 10000)."),
					"quiet_ms":   prop("integer", "How long it must hold still. Default 800 (300-5000)."),
					"tolerance":  map[string]any{"type": "number", "minimum": 0, "maximum": 100, "description": "Percent of the area that may change. Default 0.2; raise it for a moving background."},
					"region": map[string]any{
						"type":        "object",
						"description": "Compare only this part, as fractions of the screen (0-1). Default all.",
						"required":    []string{"x", "y", "width", "height"},
						"properties": map[string]any{
							"x": prop("number", ""), "y": prop("number", ""), "width": prop("number", ""), "height": prop("number", ""),
						},
					},
				},
			},
			"crop": map[string]any{
				"type":     "object",
				"required": []string{"x", "y", "width", "height"},
				"properties": map[string]any{
					"x":             map[string]any{"type": "integer", "minimum": 0},
					"y":             map[string]any{"type": "integer", "minimum": 0},
					"width":         map[string]any{"type": "integer", "minimum": 1},
					"height":        map[string]any{"type": "integer", "minimum": 1},
					"coord_space":   enumProp("Default screen.", "screen", "screenshot"),
					"screenshot_id": screenshotIDProp,
				},
			},
		}),
	},
	{
		"name":        "phone_click",
		"description": "Click once by one mode only: node_id (preferred), selector (text/desc/hint/text_regex/res_id/class + within/index), or x/y. Multiple matches without index return ambiguous_selector with candidates[].node_id.",
		"inputSchema": schema(nil, map[string]any{
			"node_id":           prop("integer", ""),
			"text":              prop("string", ""),
			"desc":              prop("string", ""),
			"hint":              prop("string", ""),
			"text_regex":        prop("string", ""),
			"res_id":            prop("string", ""),
			"class":             prop("string", ""),
			"within":            withinProp,
			"index":             prop("integer", "0-based reading order."),
			"x":                 prop("integer", ""),
			"y":                 prop("integer", ""),
			"coord_space":       enumProp("Default screen.", "screen", "screenshot"),
			"screenshot_id":     screenshotIDProp,
			"long_click":        prop("boolean", "Do not combine with double_click."),
			"double_click":      prop("boolean", "Do not combine with long_click."),
			"return_screenshot": returnScreenshotProp,
			"return_tree":       returnTreeProp,
			"settle":            settleProp,
		}),
	},
	{
		"name":        "phone_clipboard",
		"description": "Read or replace the phone's clipboard text only when requested. Read briefly takes focus on Android 10+ and refuses sensitive clips. Write overwrites the clipboard and may remain in keyboard history. It does not paste.",
		"inputSchema": schema([]string{"action"}, map[string]any{
			"action": enumProp("", "read", "write"),
			"text":   prop("string", "Required for write only."),
		}),
	},
	{
		"name":        "phone_type",
		"description": "Type Unicode text into focused field, node_id, or target selector (put selector keys inside target, never top-level). Replaces unless append:true. Check value_matches; never resend if submit_sent:true; on no_ime_action click Send.",
		"inputSchema": schema(nil, map[string]any{
			"text":         prop("string", "Optional only for node-based submit:true."),
			"node_id":      prop("integer", "Do not combine with target."),
			"target":       selectorProp("Input field selector."),
			"append":       prop("boolean", ""),
			"ime_fallback": prop("boolean", "Android 13+ direct IME fallback when no editable node exists (omit node_id/target; non-password)."),
			"submit":       prop("boolean", "Trigger IME action."),
			"return_tree":  returnTreeProp,
			"settle":       settleProp,
		}),
	},
	{
		"name":        "phone_scroll",
		"description": "Scroll by direction (optionally node_id or until_text -> found/match.node_id) OR swipe by x1,y1,x2,y2 — do not mix modes.",
		"inputSchema": schema(nil, map[string]any{
			"direction":     enumProp("Default down.", "down", "up", "left", "right"),
			"node_id":       prop("integer", "Scrollable node_id."),
			"until_text":    prop("string", "Scroll until visible (ignores input fields)."),
			"exact":         prop("boolean", ""),
			"max_scrolls":   prop("integer", "Default 8 (max 25)."),
			"x1":            prop("integer", ""),
			"y1":            prop("integer", ""),
			"x2":            prop("integer", ""),
			"y2":            prop("integer", ""),
			"duration_ms":   prop("integer", "Default 300 (max 3000)."),
			"coord_space":   enumProp("Default screen.", "screen", "screenshot"),
			"screenshot_id": screenshotIDProp,
			"return_tree":   returnTreeProp,
			"settle":        settleProp,
		}),
	},
	{
		"name":        "phone_drag",
		"description": "Drag from one start (from_node_id, from selector, or x1/y1) to one end (to_node_id, to selector, or x2/y2). Default hold_ms:500 for long-press drags; hold_ms:0 for sliders/canvases.",
		"inputSchema": schema(nil, map[string]any{
			"from_node_id":      prop("integer", ""),
			"from":              selectorProp("Start node selector."),
			"x1":                prop("integer", ""),
			"y1":                prop("integer", ""),
			"to_node_id":        prop("integer", ""),
			"to":                selectorProp("End node selector."),
			"x2":                prop("integer", ""),
			"y2":                prop("integer", ""),
			"coord_space":       enumProp("Default screen.", "screen", "screenshot"),
			"screenshot_id":     screenshotIDProp,
			"hold_ms":           prop("integer", "Default 500 (0-3000)."),
			"duration_ms":       prop("integer", "Default 500 (50-5000)."),
			"return_screenshot": returnScreenshotProp,
			"return_tree":       returnTreeProp,
			"settle":            settleProp,
		}),
	},
	{
		"name":        "phone_pinch",
		"description": "Two-finger pinch zoom (>1 zooms in, <1 zooms out; cannot be 1.0). Centers on node_id, center_x/center_y, or usable screen center.",
		"inputSchema": schema([]string{"scale"}, map[string]any{
			"scale":             map[string]any{"type": "number", "minimum": 0.1, "maximum": 10, "description": ">1 zoom in, <1 zoom out (!= 1.0)."},
			"node_id":           prop("integer", "Do not combine with center_x/center_y."),
			"center_x":          prop("integer", ""),
			"center_y":          prop("integer", ""),
			"coord_space":       enumProp("Default screen.", "screen", "screenshot"),
			"screenshot_id":     screenshotIDProp,
			"duration_ms":       prop("integer", "Default 400 (100-2000)."),
			"return_screenshot": returnScreenshotProp,
			"return_tree":       returnTreeProp,
			"settle":            settleProp,
		}),
	},
	{
		"name":        "phone_key",
		"description": "Send special key (Android 13+): editor keys need an active non-password editor; dpad_* navigates editor or app focus. Refused on passwords/guards.",
		"inputSchema": schema([]string{"key"}, map[string]any{
			"key":         enumProp("", "enter", "backspace", "delete", "tab", "escape", "move_home", "move_end", "page_up", "page_down", "select_all", "dpad_up", "dpad_down", "dpad_left", "dpad_right", "dpad_center"),
			"repeat":      map[string]any{"type": "integer", "minimum": 1, "maximum": 20, "description": "Default 1 (1-20; select_all cannot repeat)."},
			"return_tree": returnTreeProp,
			"settle":      settleProp,
		}),
	},
	{
		"name":        "phone_wait",
		"description": "Wait up to timeout_ms until all conditions hold (text, text_gone, package, or selector keys). Plain text ignores input fields unless hint/res_id/class is given. Timeout returns matched:false.",
		"inputSchema": schema(nil, map[string]any{
			"text":        prop("string", ""),
			"text_gone":   prop("string", ""),
			"exact":       prop("boolean", ""),
			"package":     prop("string", ""),
			"desc":        prop("string", ""),
			"hint":        prop("string", ""),
			"text_regex":  prop("string", ""),
			"res_id":      prop("string", ""),
			"class":       prop("string", ""),
			"within":      withinProp,
			"timeout_ms":  prop("integer", "Default 5000 (max 10000)."),
			"return_tree": returnTreeProp,
			"settle":      settleProp,
		}),
	},
	{
		"name":        "phone_global_action",
		"description": "System action (back, home, recents, notifications, quick_settings, dismiss_notifications, wake, lock). wake also opens a lock screen that needs no PIN; if credential_required, the user must unlock. lock (Android 9+) turns the screen off and locks, and you may be unable to undo it: only when the user asks.",
		"inputSchema": schema([]string{"action"}, map[string]any{
			"action":      enumProp("", "back", "home", "recents", "notifications", "quick_settings", "dismiss_notifications", "wake", "lock"),
			"return_tree": returnTreeProp,
			"settle":      settleProp,
		}),
	},
	{
		"name":        "phone_list_apps",
		"description": "List launchable apps (name, package), optionally filtered by query.",
		"inputSchema": schema(nil, map[string]any{
			"query": prop("string", ""),
		}),
	},
	{
		"name":        "phone_open_app",
		"description": "Launch app by package or display name, wait until it is in front (launched) and return its settled tree, so no phone_wait or phone_get_tree is needed after it. Refuses device_locked, ambiguous_app, blocked_app.",
		"inputSchema": schema([]string{"app"}, map[string]any{
			"app":         prop("string", ""),
			"timeout_ms":  prop("integer", "Longest wait for the app. Default 8000 (max 10000)."),
			"return_tree": returnTreeProp,
			"settle":      settleProp,
		}),
	},
	{
		"name":        "phone_open_url",
		"description": "Open a URL and return the settled tree: https:, or an app link (kakaotalk:, tel:, sms:, geo:, market:, …). If the link ends in an app, pass wait_package: it may pass through a browser first, and the call then waits for that app (launched), so no phone_wait or phone_get_tree is needed after it. javascript:, file:, content:, intent: and data: URLs, SecondPhone's own host and apps on the protected app list are refused.",
		"inputSchema": schema([]string{"url"}, map[string]any{
			"url":          prop("string", ""),
			"wait_package": prop("string", "Package of the app the link should end in."),
			"timeout_ms":   prop("integer", "Longest wait for wait_package. Default 8000 (max 10000)."),
			"return_tree":  returnTreeProp,
			"settle":       settleProp,
		}),
	},
	{
		"name":        "phone_intent",
		"description": "Start any intent and return the settled tree: any action (SEND, VIEW, DIAL, CALL, SET_ALARM, INSERT, …), with data, type, extras, and optionally the package or component. Only apps on the owner's protected app list, SecondPhone itself and javascript:, file:, content:, intent: and data: URLs are refused. Without package, Android picks the app; pass component when the answer is ambiguous_target.",
		"inputSchema": func() map[string]any {
			s := schema([]string{"action"}, map[string]any{
				"action":      prop("string", "Intent action, such as android.intent.action.VIEW or android.intent.action.SET_ALARM."),
				"package":     prop("string", "Package of the app to start. Optional."),
				"component":   prop("string", "Activity in that package, from the candidates of ambiguous_target."),
				"type":        prop("string", "MIME type, such as text/plain for SEND."),
				"data":        prop("string", "URI: https:, tel:, sms:, geo:, market:, an app's own scheme, …"),
				"text":        prop("string", "android.intent.extra.TEXT (SEND)."),
				"subject":     prop("string", "android.intent.extra.SUBJECT (SEND)."),
				"extras":      map[string]any{"type": "object", "description": "Extras by key: string, integer or boolean values (integers past 32 bits go as long). Example for SET_ALARM: {\"android.intent.extra.alarm.HOUR\": 7, \"android.intent.extra.alarm.MINUTES\": 30}."},
				"timeout_ms":  prop("integer", "Longest wait for the app. Default 8000 (max 10000)."),
				"return_tree": returnTreeProp,
				"settle":      settleProp,
			})
			s["additionalProperties"] = false
			return s
		}(),
	},
	{
		"name":        "phone_release",
		"description": "Give up the phone screen when the task is done, so another connected client can use it at once instead of after 30 s without a call. Not needed between steps.",
		"inputSchema": schema(nil, map[string]any{}),
	},
	{
		"name":        "phone_notifications",
		"description": "Recent notifications (works screen-off; omits Sensitive App Guard apps). Replyable items carry reply_key.",
		"inputSchema": schema(nil, map[string]any{
			"package_filter": prop("string", ""),
			"limit":          prop("integer", "Default 30 (max 100)."),
			"only_replyable": prop("boolean", ""),
		}),
	},
	{
		"name":        "phone_reply_notification",
		"description": "Inline reply via reply_key without opening the app. Pass a unique operation_id for idempotent retries (reusing for another message -> operation_id_conflict). Refuses notification_changed, notification_gone, duplicate_suspected.",
		"inputSchema": schema([]string{"reply_key", "message"}, map[string]any{
			"reply_key":       prop("string", ""),
			"message":         prop("string", ""),
			"operation_id":    prop("string", "Idempotency key."),
			"allow_duplicate": prop("boolean", ""),
		}),
	},
	{
		"name":        "phone_read_list",
		"description": "Scroll and merge a list in one call -> items[], count, scrolls, reached_end, stopped_by, truncated. Stops on app_changed, guards, limits, or stop conditions.",
		"inputSchema": schema(nil, map[string]any{
			"direction":      enumProp("Default down.", "down", "up"),
			"max_scrolls":    prop("integer", "Default 10 (0-30)."),
			"max_items":      prop("integer", "Default 100 (1-500)."),
			"within":         withinProp,
			"item_res_id":    prop("string", ""),
			"stop_on_text":   prop("string", ""),
			"exact":          prop("boolean", ""),
			"stop_regex":     prop("string", ""),
			"group_selector": map[string]any{"type": []string{"string", "object"}, "description": "Section header selector."},
			"return_tree":    prop("boolean", "Default false."),
			"settle":         settleProp,
		}),
	},
	{
		"name":        "phone_update",
		"description": "Update the SecondPhone app itself to its latest official release. Returns sent with from/to once the download starts, or up_to_date. SecondPhone then installs it and restarts: the connection drops for about a minute, and phone_status.update shows the new version or an error_code. Call it between tasks, never during one. state waiting_for_confirmation: Android asks on the phone screen first.",
		"inputSchema": schema(nil, map[string]any{}),
	},
	{
		"name":        "phone_restore_access",
		"description": "Turn SecondPhone's own accessibility service on again after Android turned it off, and reconnect its notification listener. Use it on accessibility_disabled or notification_listener_unbound. Takes no arguments and changes no other setting. Refused when the owner turned the service off or stopped SecondPhone (accessibility_off_by_owner), when that cannot be told (accessibility_off_unknown), and on a phone never set up over USB with 0.4.12 or newer (restore_permission_missing). Cannot allow notification access itself.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": true, "destructiveHint": false, "openWorldHint": false},
	},
	{
		"name": "phone_script",
		"description": "Do several things in one call, on the phone, without coming back in between. Give steps, or code when you need loops or branches. " +
			"steps: {open:app} {url} {tap:text or selector} {type:text, into:field label, enter:true} {scroll:up|down, until:text} {key:back|home|enter} {wait:text} {gone:text} {still:true} {x,y,screenshot_id}. tap waits for its target. The first step not known to have worked ends the run: the answer has done, stopped_at, step_sent (its input went out: look before doing it again), the reason and the screen, with a picture where the screen has no names. Never repeat done steps, nor resend steps whose outcome is unknown. " +
			"code: sync JS (ES5.1+, no async); `return` sets result. Globals: status, read (unwrapped JSON nodes[].node_id), find, readField, click, type (selector in target), scroll, drag, pinch, key, wait (return_tree:false; throws wait_timeout), waitStill (until the picture stops changing; use it instead of sleep on games), globalAction, openApp, openUrl, apps, notifications, replyNotification, readList, sleep, log/console.log, output, args. Pass settle:\"fast\"|\"none\" for faster steps. Non-fatal errors throw catchable Error; timeout, pause, unknown outcome, action cap, and guards abort immediately. `outcome` tracks inputs only (not_sent on read-only success). Read droidpod://script-api (or droidpod skill) for full signatures and patterns.",
		"inputSchema": schema(nil, map[string]any{
			"steps":      map[string]any{"type": "array", "description": "1 to 30 steps, in order.", "items": map[string]any{"type": "object"}},
			"expect":     map[string]any{"description": "With steps: text or selector that shows it worked."},
			"code":       prop("string", "JS body (<= 32 KiB)."),
			"args":       scriptArgsProp,
			"timeout_ms": prop("integer", "Default 30000 (max 60000)."),
		}),
	},
	{
		"name":        "phone_run_script",
		"description": "Run a saved script by name (same API/result as phone_script). Never retry automatically.",
		"inputSchema": schema([]string{"name"}, map[string]any{
			"name":       prop("string", ""),
			"args":       scriptArgsProp,
			"timeout_ms": prop("integer", "Default 30000 (max 60000)."),
		}),
	},
	{
		"name":        "phone_scripts",
		"description": "Manage saved scripts (list, get, save, delete). list also shows the built-in recipes. save/delete need phone:control. Name: ^[a-z0-9][a-z0-9_-]{0,63}$.",
		"inputSchema": schema([]string{"action"}, map[string]any{
			"action":      enumProp("", "list", "get", "save", "delete"),
			"name":        prop("string", ""),
			"description": prop("string", "<= 500 chars."),
			"code":        prop("string", "For save."),
		}),
	},
}
