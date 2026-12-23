package main

import (
	"context"
	"maps"
	"strings"
	"testing"
)

// TestSchemaMatchesValidator guarantees that every MCP tool's declared
// inputSchema.properties (including nested object keys and enums) and the
// runtime validator stay in sync.
func TestSchemaMatchesValidator(t *testing.T) {
	checkKeys := func(ctx string, props map[string]any, allowed map[string]bool) {
		for k := range props {
			if !allowed[k] {
				t.Errorf("%s schema declares %q, but validator does not allow it", ctx, k)
			}
		}
		for k := range allowed {
			if _, ok := props[k]; !ok {
				t.Errorf("%s validator allows %q, but schema does not declare it", ctx, k)
			}
		}
	}
	for _, tool := range append(append([]map[string]any{}, mcpTools...), kakaoTools...) {
		name := tool["name"].(string)
		spec := toolActions[name]
		var allowed map[string]bool
		if spec.local {
			allowed = localToolAllowedKeys[name]
		} else {
			allowed = actionAllowedKeys[spec.action]
		}
		if allowed == nil {
			t.Fatalf("validator missing allowed keys for tool %s", name)
		}
		props := maps.Clone(tool["inputSchema"].(map[string]any)["properties"].(map[string]any))
		// device picks the phone and is taken out before validation (hub.go).
		delete(props, "device")
		checkKeys("tool "+name, props, allowed)
		if crop, ok := props["crop"].(map[string]any); ok {
			checkKeys("tool "+name+".crop", crop["properties"].(map[string]any), screenshotCropKeys)
		}
		if target, ok := props["target"].(map[string]any); ok {
			checkKeys("tool "+name+".target", target["properties"].(map[string]any), selectorKeys)
		}
		for _, selField := range []string{"from", "to"} {
			if sel, ok := props[selField].(map[string]any); ok && sel["properties"] != nil {
				checkKeys("tool "+name+"."+selField, sel["properties"].(map[string]any), selectorKeys)
			}
		}
		// Every declared enum property must reject an out-of-range value.
		for k, rawProp := range props {
			pm, ok := rawProp.(map[string]any)
			if !ok {
				continue
			}
			if _, hasEnum := pm["enum"]; !hasEnum {
				continue
			}
			args := map[string]any{k: "__invalid_enum_value__"}
			if pe := validateToolArgs(name, args); pe == nil || pe.Code != "invalid_args" {
				t.Errorf("tool %s.%s enum did not reject invalid value: %v", name, k, pe)
			}
		}
	}
}

func TestPhoneTypeRejectsTopLevelSelectorsAndConflicts(t *testing.T) {
	called := 0
	app := newBridgeApp(t, func(req bridgeRequest) any {
		called++
		return map[string]any{"outcome": outcomeSent}
	})

	cases := []struct {
		name    string
		args    map[string]any
		wantSub string
	}{
		{"top-level res_id", map[string]any{"text": "Hello", "res_id": "second"}, "target"},
		{"top-level hint", map[string]any{"text": "Hello", "hint": "Email"}, "target"},
		{"top-level within", map[string]any{"text": "Hello", "within": "#form"}, "target"},
		{"unknown key", map[string]any{"text": "Hello", "bogus": true}, "bogus"},
		{"node_id and target", map[string]any{"text": "Hello", "node_id": 1001, "target": map[string]any{"res_id": "q"}}, "not both"},
		{"unknown key inside target", map[string]any{"text": "Hello", "target": map[string]any{"text": "Email", "resId": "email"}}, "resId"},
		{"empty target", map[string]any{"text": "Hello", "target": map[string]any{}}, "target needs a key"},
		{"non-int node_id", map[string]any{"text": "Hello", "node_id": "1001"}, "node_id must be an integer"},
		{"null node_id", map[string]any{"text": "Hello", "node_id": nil, "submit": true}, "node_id must be an integer"},
		{"null target", map[string]any{"text": "Hello", "target": nil}, "target must be a selector object"},
		{"null text with submit", map[string]any{"text": nil, "submit": true}, "text must be a string"},
		{"non-string text", map[string]any{"text": 1234}, "text must be a string"},
		{"neither text nor submit", map[string]any{"node_id": 1001}, "text is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, isErr := callTool(t, app, context.Background(), "phone_type", tc.args)
			m := decode(t, text)
			if !isErr || m["outcome"] != outcomeNotSent || m["error_code"] != "invalid_args" {
				t.Fatalf("got isErr=%v %s", isErr, text)
			}
			if !strings.Contains(m["error"].(string), tc.wantSub) {
				t.Errorf("error = %q, want substring %q", m["error"], tc.wantSub)
			}
		})
	}
	if called != 0 {
		t.Fatalf("%d invalid phone_type calls reached bridge", called)
	}
}

func TestPhoneClickAndScrollRejectConflictsAndUnknownArgs(t *testing.T) {
	called := 0
	app := newBridgeApp(t, func(req bridgeRequest) any {
		called++
		return map[string]any{"outcome": outcomeSent}
	})

	clickBad := []map[string]any{
		{},
		{"unknown_key": 1},
		{"node_id": 1001, "text": "OK"},
		{"node_id": 1001, "x": 10, "y": 20},
		{"text": "OK", "x": 10, "y": 20},
		{"x": 10},
		{"within": "#list"},
		{"index": 0},
		{"text": "OK", "coord_space": "screenshot"},
		{"text": "OK", "screenshot_id": "abc"},
		{"x": 10, "y": 20, "screenshot_id": "abc"},
		{"text": "OK", "within": map[string]any{"text": "Row", "bogus": 1}},
		{"text": "OK", "within": nil},
		{"node_id": 1001.5},
	}
	for i, args := range clickBad {
		text, isErr := callTool(t, app, context.Background(), "phone_click", args)
		m := decode(t, text)
		if !isErr || m["outcome"] != outcomeNotSent || m["error_code"] != "invalid_args" {
			t.Errorf("click case %d (%v): got isErr=%v %s", i, args, isErr, text)
		}
	}

	scrollBad := []map[string]any{
		{"unknown": true},
		{"direction": "sideways"},
		{"x1": 10, "y1": 20, "x2": 30, "y2": 40, "direction": "down"},
		{"x1": 10, "y1": 20, "x2": 30, "y2": 40, "node_id": 1001},
		{"x1": 10, "y1": 20, "x2": 30, "y2": 40, "until_text": "End"},
		{"x1": 10, "y1": 20, "x2": 30},
		{"direction": "down", "duration_ms": 500},
		{"direction": "down", "coord_space": "screenshot"},
		{"x1": 10, "y1": 20, "x2": 30, "y2": 40, "screenshot_id": "s1"},
	}
	for i, args := range scrollBad {
		text, isErr := callTool(t, app, context.Background(), "phone_scroll", args)
		m := decode(t, text)
		if !isErr || m["outcome"] != outcomeNotSent || m["error_code"] != "invalid_args" {
			t.Errorf("scroll case %d (%v): got isErr=%v %s", i, args, isErr, text)
		}
	}

	// Non-object arguments in tools/call are rejected cleanly.
	resp := app.handleRPC(context.Background(), map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "phone_click", "arguments": "not-an-object"},
	})
	res := resp["result"].(map[string]any)
	if res["isError"] != true {
		t.Fatalf("non-object arguments should error: %v", resp)
	}

	if called != 0 {
		t.Fatalf("%d invalid calls reached bridge", called)
	}
}

func TestScriptErgonomicsAndValidationParity(t *testing.T) {
	app, b := newScriptApp(t, func(req bridgeRequest) any {
		switch req.Action {
		case "get_tree":
			return map[string]any{"screen": map[string]any{
				"format": "json", "package": "com.example", "node_count": 1, "truncated": false,
				"nodes": []any{map[string]any{"node_id": 2001, "class": "Button", "text": "Go"}},
			}}
		case "find":
			if req.Params["text"] == "Missing" {
				return map[string]any{"package": "com.example", "count": 0, "matches": []any{}}
			}
		case "wait":
			if req.Params["text"] == "Never" {
				return map[string]any{"matched": false, "budget_exhausted": true, "waited_ms": 10}
			}
		}
		return nil
	})

	// 1. Object-form type() works instead of stringifying "[object Object]".
	out := runTestScript(t, app, fullCaller, `
		type({text: "hello", target: {res_id: "search"}, submit: true});
		type({node_id: 2001, submit: true});
		globalAction("back", {return_tree: false});
		var f = find("Total", {within: "#summary", max: 10});
		var sc = read();
		var st = status();
		return {node_id: sc.nodes[0].node_id, has_format: ("format" in sc), has_scripts: !!st.scripts, found: f.count};
	`, nil)
	if out["ok"] != true {
		t.Fatalf("ergonomic script failed: %v", out)
	}
	res := out["result"].(map[string]any)
	if res["node_id"] != float64(2001) || res["has_format"] != false || res["has_scripts"] != true || res["found"] != float64(1) {
		t.Fatalf("unexpected result: %v", res)
	}
	b.mu.Lock()
	params := append([]map[string]any(nil), b.params...)
	actions := append([]string(nil), b.actions...)
	b.mu.Unlock()
	if strings.Join(actions, ",") != "type,type,global_action,find,get_tree,status" {
		t.Fatalf("actions = %v", actions)
	}
	if params[0]["text"] != "hello" || params[0]["submit"] != true {
		t.Errorf("type(opts) sent %v", params[0])
	}
	if params[1]["node_id"] != float64(2001) || params[1]["text"] != nil {
		t.Errorf("type({node_id, submit}) sent %v", params[1])
	}
	if params[2]["action"] != "back" || params[2]["return_tree"] != false {
		t.Errorf("globalAction(name, opts) sent %v", params[2])
	}
	if params[3]["text"] != "Total" || params[3]["within"] != "#summary" || params[3]["max"] != float64(10) {
		t.Errorf("find(sel, opts) sent %v", params[3])
	}

	// 2. Misplaced selector keys in script type() and non-object opts are caught as invalid_args.
	beforeCalls := len(b.list())
	out = runTestScript(t, app, fullCaller, `
		var errs = {};
		function cap(k, fn) { try { fn(); errs[k] = "ok"; } catch (e) { errs[k] = e.code + ":" + e.message; } }
		cap("type_res_id", function() { type("Hello", {res_id: "second"}); });
		cap("type_both_text", function() { type("a", {text: "b"}); });
		cap("type_dup_objs", function() { type({text: "A", node_id: 1001}, {text: "B", node_id: 1002}); });
		cap("type_obj_conflict", function() { type({text: "A", node_id: 1001}, {target: {text: "Search"}}); });
		cap("type_number", function() { type(123); });
		cap("type_bool", function() { type(false); });
		cap("type_undef_node_id", function() { type("Alice", {node_id: undefined, submit: true}); });
		cap("type_undef_text", function() { type({text: undefined, submit: true}); });
		cap("type_undef_nested", function() { type("Alice", {target: {text: "To", within: undefined}}); });
		cap("scroll_undef_coord", function() { scroll({x1: undefined, y1: 0, x2: 10, y2: 10}); });
		cap("click_conflict", function() { click(2001, {text: "Go"}); });
		cap("click_dup_text", function() { click("A", {text: "B"}); });
		cap("click_dup_node_id", function() { click({node_id: 2001}, {node_id: 2002}); });
		cap("find_number", function() { find(2001); });
		cap("read_non_obj", function() { read("json"); });
		cap("notif_non_obj", function() { notifications("com.whatsapp"); });
		cap("readfield_unknown_opt", function() { readField("Total", {field: "text"}); });
		cap("readfield_proto_opt", function() { readField("Total", {constructor: 1}); });
		return errs;
	`, nil)
	if out["ok"] != true {
		t.Fatalf("validation script failed: %v", out)
	}
	errs := out["result"].(map[string]any)
	for k, v := range errs {
		s, _ := v.(string)
		if !strings.HasPrefix(s, "invalid_args:") {
			t.Errorf("%s = %q, want invalid_args", k, s)
		}
	}
	if !strings.Contains(errs["type_res_id"].(string), "target") {
		t.Errorf("type_res_id should hint target: %q", errs["type_res_id"])
	}
	if len(b.list()) != beforeCalls {
		t.Errorf("invalid script calls reached phone bridge: %v", b.list()[beforeCalls:])
	}

	// 3. readField throws no_match (unified with other tools), and wait_timeout carries a hint.
	out = runTestScript(t, app, fullCaller, `
		var codes = {};
		try { readField("Missing"); } catch (e) { codes.rf = e.code; }
		try { wait("Never", {timeout_ms: 10}); } catch (e) { codes.wait = e.code; codes.waitHint = !!e.hint; }
		return codes;
	`, nil)
	if out["ok"] != true {
		t.Fatalf("codes script failed: %v", out)
	}
	codes := out["result"].(map[string]any)
	if codes["rf"] != "no_match" || codes["wait"] != "wait_timeout" || codes["waitHint"] != true {
		t.Errorf("unexpected error conventions: %v", codes)
	}
}

func TestReviewRegressions(t *testing.T) {
	// H1: Legacy saved script reading read().nodes[].id must fail with invalid_args
	// instead of silently typing into the currently focused field.
	app, b := newScriptApp(t, func(req bridgeRequest) any {
		if req.Action == "get_tree" {
			return map[string]any{"screen": map[string]any{
				"format": "json", "package": "com.example", "node_count": 1, "truncated": false,
				"nodes": []any{map[string]any{"node_id": 3001, "class": "EditText", "res_id": "recipient"}},
			}}
		}
		return nil
	})
	out := runTestScript(t, app, fullCaller, `
		var field = read().nodes.filter(function (n) { return n.res_id === "recipient"; })[0];
		type("Alice", {node_id: field.id, submit: true});
	`, nil)
	if out["ok"] != false || out["outcome"] != outcomeNotSent || out["error_code"] != "invalid_args" {
		t.Fatalf("legacy field.id script should fail not_sent/invalid_args, got %v", out)
	}
	if !strings.Contains(out["error"].(string), "node_id") {
		t.Errorf("expected node_id guidance, got %q", out["error"])
	}
	for _, act := range b.list() {
		if act == "type" {
			t.Fatalf("legacy field.id script must never send type RPC; actions=%v", b.list())
		}
	}

	// Optional non-target options with undefined (e.g. args.limit / args.timeout)
	// remain allowed and fall back to defaults.
	optOut := runTestScript(t, app, fullCaller, `
		var sc = read({max_nodes: args.limit, settle: args.settle});
		var w = wait("Done", {timeout_ms: args.timeout});
		return {nodes: sc.nodes.length, matched: w.matched};
	`, nil)
	if optOut["ok"] != true {
		t.Fatalf("optional undefined args should be allowed, got %v", optOut)
	}

	// H2: A script that already sent an input before failing with invalid_args
	// must NOT tell the agent "Nothing was sent."
	text, isErr := callTool(t, app, withCaller(context.Background(), fullCaller), "phone_script", map[string]any{
		"code": `click("Send"); read("json");`,
	})
	m := decode(t, text)
	if !isErr || m["outcome"] != outcomeSent || m["error_code"] != "invalid_args" || m["failed_call"] != "read" {
		t.Fatalf("partial script failure got isErr=%v %s", isErr, text)
	}
	hint, _ := m["hint"].(string)
	if strings.Contains(hint, "Nothing was sent") || !strings.Contains(hint, "Earlier inputs") {
		t.Errorf("partial script failure hint must warn about earlier inputs, got %q", hint)
	}
	// addHint also rewrites any "Nothing was sent." prefix when outcome is sent.
	m2 := map[string]any{"outcome": outcomeSent, "error_code": "bridge_unreachable"}
	addHint(m2, "bridge_unreachable")
	if h2, _ := m2["hint"].(string); strings.Contains(h2, "Nothing was sent") || !strings.Contains(h2, "Earlier inputs") {
		t.Errorf("addHint on outcome=sent got %q", h2)
	}

	// M1: status().screen_lease uses JSON field names both inside JS and when returned.
	leaseOut := runTestScript(t, app, fullCaller, `
		var sl = status().screen_lease;
		return {mine: sl.mine, in_flight: sl.in_flight, tool: sl.active_tool, raw: sl};
	`, nil)
	if leaseOut["ok"] != true {
		t.Fatalf("status().screen_lease script failed: %v", leaseOut)
	}
	lr := leaseOut["result"].(map[string]any)
	raw, _ := lr["raw"].(map[string]any)
	if lr["mine"] != true || lr["in_flight"] != true || lr["tool"] != "phone_script" ||
		raw["mine"] != true || raw["in_flight"] != true || raw["active_tool"] != "phone_script" {
		t.Fatalf("status().screen_lease mismatch: %v", lr)
	}

	// L1: Read-only token calling mutating phone_scripts with invalid args gets
	// insufficient_scope before invalid_args.
	for _, args := range []map[string]any{
		{"action": "save", "code": 123},
		{"action": "delete", "extra": 1},
	} {
		respText, respErr := callTool(t, app, withCaller(context.Background(), readCaller), "phone_scripts", args)
		rm := decode(t, respText)
		if !respErr || rm["error_code"] != "insufficient_scope" {
			t.Errorf("read-only phone_scripts %v got isErr=%v %s, want insufficient_scope", args, respErr, respText)
		}
	}
}
