package main

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// stepScreen is a fake screen: the texts on it, and what stands in for them when it has none.
type stepScreen struct {
	texts   []string
	picture string // the class of the one thing that fills a screen without texts
	from    time.Time
	then    []string // the texts from then on
}

func (s *stepScreen) has(t any) bool {
	texts := s.texts
	if s.then != nil && time.Now().After(s.from) {
		texts = s.then
	}
	for _, x := range texts {
		if x == t {
			return true
		}
	}
	return false
}

func (s *stepScreen) nodes() []any {
	full := []any{0, 200, 1080, 2400}
	if s.picture != "" && (s.then == nil || time.Now().Before(s.from)) {
		return []any{
			map[string]any{"class": "FrameLayout", "bounds": []any{0, 0, 1080, 2400}},
			map[string]any{"class": "WebView", "bounds": full},
			map[string]any{"class": s.picture, "bounds": full},
			map[string]any{"class": "Button", "text": "Address bar", "bounds": []any{0, 0, 1080, 200}},
		}
	}
	return []any{
		map[string]any{"class": "FrameLayout", "bounds": full},
		map[string]any{"class": "Button", "text": "A", "bounds": []any{0, 300, 1080, 400}},
	}
}

// answer is a phone showing s; over, when set, answers first.
func (s *stepScreen) answer(over func(bridgeRequest) any) func(bridgeRequest) any {
	return func(req bridgeRequest) any {
		if over != nil {
			if out := over(req); out != nil {
				return out
			}
		}
		text := req.Params["text"]
		switch req.Action {
		case "wait":
			ms, _ := req.Params["timeout_ms"].(float64)
			for end := time.Now().Add(time.Duration(ms) * time.Millisecond); ; time.Sleep(10 * time.Millisecond) {
				if s.has(text) {
					return map[string]any{"matched": true}
				}
				if time.Now().After(end) {
					return map[string]any{"matched": false}
				}
			}
		case "find":
			if !s.has(text) {
				return map[string]any{"count": 0, "matches": []any{}}
			}
			return map[string]any{"count": 1, "matches": []any{map[string]any{"node_id": 1, "text": text, "class": "Button", "bounds": []any{0, 300, 1080, 400}}}}
		case "get_tree":
			if req.Params["format"] == "json" {
				return map[string]any{"screen": map[string]any{"format": "json", "package": "com.example", "nodes": s.nodes()}}
			}
			return map[string]any{"screen": map[string]any{"package": "com.example", "tree": "[1] Button \"END SCREEN\""}}
		case "screenshot":
			return map[string]any{"base64": "aGk=", "mime_type": "image/jpeg", "screenshot_id": "s1"}
		case "type":
			return step("outcome", "sent", "value", text, "value_matches", true)
		case "wait_still":
			return step("settled", true)
		case "check":
			return step("ok", true)
		}
		return nil
	}
}

// runSteps calls phone_script with steps and returns the verdict, all of the text, whether a
// picture came along, and whether it is a tool error.
func runSteps(t *testing.T, app *App, caller rpcCaller, args map[string]any) (out map[string]any, text string, picture, isError bool) {
	t.Helper()
	resp := app.handleRPC(withCaller(context.Background(), caller), map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "phone_script", "arguments": args}})
	res := resp["result"].(map[string]any)
	isError, _ = res["isError"].(bool)
	for _, c := range res["content"].([]map[string]any) {
		if c["type"] == "image" {
			picture = true
		} else {
			text = c["text"].(string)
		}
	}
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&out); err != nil {
		t.Fatalf("no verdict in %s", text)
	}
	return out, text, picture, isError
}

func step(kv ...any) map[string]any {
	m := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

func TestSteps(t *testing.T) {
	abc := []any{step("tap", "A"), step("tap", "B"), step("tap", "C")}
	refuse := func(outcome, code string) func(bridgeRequest) any {
		return func(req bridgeRequest) any {
			if req.Action == "click" && req.Params["text"] == "B" {
				return map[string]any{"outcome": outcome, "error_code": code, "error": "x"}
			}
			return nil
		}
	}
	box := func(check string) func(bridgeRequest) any { // a check box, and what became of its state
		return func(req bridgeRequest) any {
			if req.Action == "click" && req.Params["careful"] == true && req.Params["text"] == "B" {
				return step("outcome", "sent", "check", check)
			}
			return nil
		}
	}
	for _, c := range []struct {
		name    string
		screen  stepScreen
		over    func(bridgeRequest) any
		caller  rpcCaller
		args    map[string]any
		want    map[string]any // keys of the verdict; nil means the key is absent
		clicks  int
		picture bool
		screenT bool // the screen comes along
	}{
		{name: "all done", screen: stepScreen{texts: []string{"A", "B", "C", "Done"}}, args: step("steps", abc, "expect", "Done"), clicks: 3, screenT: true,
			want: step("ok", true, "done", 3.0, "of", 3.0, "expect", true, "outcome", "sent", "stopped_at", nil, "error_code", nil)},
		{name: "the expected text is missing: the steps were still done", screen: stepScreen{texts: []string{"A", "B", "C"}}, args: step("steps", abc, "expect", "Done"), clicks: 3, screenT: true,
			want: step("ok", true, "done", 3.0, "expect", false, "error_code", nil)},
		{name: "a target that never comes", screen: stepScreen{texts: []string{"A", "C"}}, args: step("steps", abc, "expect", "Done"), clicks: 1, screenT: true,
			want: step("ok", false, "done", 1.0, "of", 3.0, "stopped_at", 2.0, "error_code", "wait_timeout", "outcome", "sent", "expect", nil)},
		{name: "an input nobody knows the fate of is not sent again", screen: stepScreen{texts: []string{"A", "B", "C"}}, over: refuse(outcomeUnknown, "action_timeout"), args: step("steps", abc), clicks: 2, screenT: true,
			want: step("ok", false, "done", 1.0, "stopped_at", 2.0, "error_code", "action_timeout", "outcome", "unknown", "step_sent", nil)},
		{name: "a tap without effect is not sent again", screen: stepScreen{texts: []string{"A", "B", "C"}}, over: box("same"), args: step("steps", abc), clicks: 2, screenT: true,
			want: step("ok", false, "done", 1.0, "stopped_at", 2.0, "error_code", "no_effect", "outcome", "sent")},
		{name: "a protected app ends it and shows nothing", screen: stepScreen{texts: []string{"A", "B", "C"}}, over: refuse(outcomeNotSent, "blocked_app"), args: step("steps", abc), clicks: 2,
			want: step("ok", false, "done", 1.0, "stopped_at", 2.0, "error_code", "blocked_app")},
		{name: "a read-only caller sends nothing", screen: stepScreen{texts: []string{"A", "B", "C"}}, caller: readCaller, args: step("steps", abc),
			want: step("ok", false, "done", 0.0, "stopped_at", 1.0, "error_code", "insufficient_scope", "outcome", "not_sent")},
		{name: "a picture has no names", screen: stepScreen{texts: []string{"Address bar"}, picture: "TextView"}, args: step("steps", []any{step("open", "Game"), step("tap", "A")}), picture: true, screenT: true,
			want: step("ok", false, "done", 1.0, "stopped_at", 2.0, "error_code", "picture_only")},
		{name: "taps on a picture by place", screen: stepScreen{texts: []string{}, picture: "View"}, args: step("steps", []any{step("x", 5, "y", 6, "screenshot_id", "s0"), step("still", true)}), clicks: 1, picture: true, screenT: true,
			want: step("ok", true, "done", 2.0, "error_code", nil)},
		{name: "a page that is still loading is no picture", screen: stepScreen{texts: []string{}, picture: "WebView", from: time.Now().Add(1800 * time.Millisecond), then: []string{"A", "B", "C"}}, args: step("steps", abc), clicks: 3, screenT: true,
			want: step("ok", true, "done", 3.0)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.caller.ClientID == "" {
				c.caller = fullCaller
			}
			app, b := newScriptApp(t, c.screen.answer(c.over))
			start := time.Now()
			out, text, picture, isError := runSteps(t, app, c.caller, c.args)
			for k, v := range c.want {
				if out[k] != v {
					t.Errorf("%s = %v, want %v", k, out[k], v)
				}
			}
			if isError != (c.want["ok"] == false) || picture != c.picture || strings.Contains(text, "END SCREEN") != c.screenT || b.count("click") != c.clicks {
				t.Errorf("isError %v, picture %v, %d clicks (want %d)\n%s", isError, picture, b.count("click"), c.clicks, text)
			}
			if out["error_code"] == "picture_only" && time.Since(start) > 2500*time.Millisecond {
				t.Errorf("gave the picture up only after %s", time.Since(start))
			}
			if t.Failed() {
				t.Log(text)
			}
		})
	}
}

// Nothing goes out after a step that is not known to have done its work.
func TestStepsStopAtWhatIsNotConfirmed(t *testing.T) {
	typed := func(kv ...any) func(bridgeRequest) any {
		return on("type", step(append([]any{"outcome", "sent"}, kv...)...))
	}
	send := func(first ...any) []any { return []any{step(first...), step("tap", "Send")} }
	find := func(ms ...any) func(bridgeRequest) any { return on("find", step("count", len(ms), "matches", ms)) }
	name := func(key string, at int) any {
		return step(key, "Name", "class", "EditText", "editable", true, "node_id", at, "bounds", []any{0, at, 9, at + 9})
	}
	for _, c := range []struct {
		name  string
		steps []any
		over  func(bridgeRequest) any
		code  any // nil: it goes on to the tap
		sent  any // step_sent
	}{
		{"another text", send("type", "abc"), typed("value", "abcd", "value_matches", false), "value_mismatch", true},
		{"another text, with enter", send("type", "abc", "enter", true), typed("value", "abcd", "value_matches", false, "submit_sent", false, "submit_reason", "value_mismatch"), "value_mismatch", true},
		{"a password of another length", send("type", "abc"), typed("value_masked", true, "value_matches", false), "value_unconfirmed", true},
		{"a password that fits", send("type", "abc"), typed("value_masked", true, "value_matches", true), nil, nil},
		{"the field went away", send("type", "abc"), typed("value_matches", nil, "field_gone", true), "value_unconfirmed", true},
		{"a phone number gets its dashes", send("type", "01012345678"), typed("value", "010-1234-5678", "value_matches", false), nil, nil},
		{"the field went away and another one held that text all along", send("type", "abc"), func(req bridgeRequest) any {
			if req.Action == "type" {
				return step("outcome", "sent", "value_matches", nil, "field_gone", true)
			}
			if req.Action == "find" && req.Params["text"] == "abc" {
				return step("count", 1, "matches", []any{step("node_id", 7, "text", "abc", "editable", true)})
			}
			return nil
		}, "value_unconfirmed", true},
		{"a number that became a fraction", send("type", "12"), typed("value", "1/2", "value_matches", false), "value_mismatch", true},
		{"an amount in brackets", send("type", "12000"), typed("value", "(12000)", "value_matches", false), "value_mismatch", true},
		{"a short number with a plus", send("type", "12"), typed("value", "+12", "value_matches", false), "value_mismatch", true},
		{"a phone number with its area in brackets", send("type", "0212345678"), typed("value", "(02) 1234-5678", "value_matches", false), nil, nil},
		{"a phone number with its country", send("type", "821012345678"), typed("value", "+82 10-1234-5678", "value_matches", false), nil, nil},
		{"two fields of one name in one place", send("type", "abc", "into", "Name"), func(req bridgeRequest) any {
			if req.Params["hint"] != "Name" {
				return nil
			}
			a, b := name("hint", 11).(map[string]any), name("hint", 11).(map[string]any)
			b["node_id"] = 12
			return find(a, b)(req)
		}, "ambiguous_selector", false},
		{"no field has the focus", send("type", "abc"), on("type", step("outcome", outcomeNotSent, "error_code", "no_focused_field", "error", "x", "hint", "Use a candidate's node_id",
			"candidates", []any{step("node_id", 5, "hint", "Name", "class", "EditText"), step("node_id", 6, "res_id", "app:id/q", "class", "EditText")})), "no_focused_field", false},
		{"two fields with the same hint, none with the focus", send("type", "abc"), func(req bridgeRequest) any {
			if req.Action == "type" {
				return step("outcome", outcomeNotSent, "error_code", "no_focused_field", "error", "x", "candidates", []any{name("hint", 11), name("hint", 22)})
			}
			if req.Params["hint"] == "Name" {
				return find(name("hint", 11), name("hint", 22))(req)
			}
			return nil
		}, "no_focused_field", false},
		{"two fields with the same hint in one place", send("type", "abc"), func(req bridgeRequest) any {
			a, b := name("hint", 11), name("hint", 11)
			if req.Action == "type" {
				return step("outcome", outcomeNotSent, "error_code", "no_focused_field", "error", "x", "candidates", []any{a, b})
			}
			if req.Params["hint"] == "Name" {
				return find(a, b)(req)
			}
			return nil
		}, "no_focused_field", false},
		{"an amount gets its commas", send("type", "12000"), typed("value", "₩12,000", "value_matches", false), nil, nil},
		{"an amount of another size", send("type", "1000"), typed("value", "10.00", "value_matches", false), "value_mismatch", true},
		{"an amount with a comma for the point", send("type", "1000"), typed("value", "10,00", "value_matches", false), "value_mismatch", true},
		{"the screen never holds still", send("still", true, "ms", 1), on("wait_still", step("settled", false)), "not_still", false},
		{"a control that is no longer one", send("tap", "A"), on("click", step("outcome", "sent", "check", "gone")), "unconfirmed", true},
		{"a dialog that closes on the choice", send("tap", "A"), func(req bridgeRequest) any {
			if req.Action == "click" && req.Params["text"] == "A" {
				return step("outcome", "sent", "check", "window_gone")
			}
			return nil
		}, nil, nil},
		{"two fields of one name", send("type", "abc", "into", "Name"), func(req bridgeRequest) any {
			if req.Params["hint"] == "Name" {
				return find(name("hint", 11))(req)
			}
			if req.Params["desc"] == "Name" {
				return find(name("desc", 22))(req)
			}
			return nil
		}, "ambiguous_selector", false},
		{"a field with that very name beside one that contains it", send("type", "abc", "into", "Name"), func(req bridgeRequest) any {
			if req.Params["hint"] == "Name" {
				return find(name("hint", 11))(req)
			}
			if req.Params["desc"] == "Name" {
				m := name("desc", 22).(map[string]any)
				m["desc"] = "Company name"
				return find(m)(req)
			}
			return nil
		}, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := stepScreen{texts: []string{"A", "Send"}}
			app, b := newScriptApp(t, s.answer(c.over))
			out, text, _, _ := runSteps(t, app, fullCaller, step("steps", c.steps))
			if out["error_code"] != c.code || out["step_sent"] != c.sent {
				t.Errorf("error_code %v, step_sent %v, want %v, %v\n%s", out["error_code"], out["step_sent"], c.code, c.sent, text)
			}
			sends := 0
			b.mu.Lock()
			defer b.mu.Unlock()
			for i, a := range b.actions {
				if a == "click" && b.params[i]["text"] == "Send" {
					sends++
				}
			}
			if want := map[bool]int{true: 1, false: 0}[c.code == nil]; sends != want {
				t.Errorf("Send tapped %d times, want %d\n%s", sends, want, text)
			}
			hint, _ := out["hint"].(string)
			if c.sent == true && (!strings.Contains(hint, "input went out") || strings.Contains(hint, "Go on from step") || c.steps[0].(map[string]any)["type"] != nil && strings.Contains(hint, "Tap the screen's own")) {
				t.Errorf("hint: %s", hint)
			}
			targets := map[string]bool{}
			for _, x := range list(out["candidates"]) {
				target, _ := json.Marshal(x.(map[string]any)["target"])
				if targets[string(target)] {
					t.Errorf("two candidates with the target %s", target)
				}
				targets[string(target)] = true
				if _, stale := x.(map[string]any)["node_id"]; stale || x.(map[string]any)["target"] == nil {
					t.Errorf("a candidate the answer's screen does not know: %v", x)
				}
			}
			if strings.Contains(hint, "node_id") {
				t.Errorf("hint: %s", hint)
			}
			want := 2
			if strings.HasSuffix(c.name, "the same hint in one place") {
				want = 0 // nothing tells them apart
			}
			if (c.code == "ambiguous_selector" || c.code == "no_focused_field") && len(list(out["candidates"])) != want {
				t.Errorf("candidates: %v", out["candidates"])
			}
		})
	}
}

func list(v any) []any { l, _ := v.([]any); return l }

// on answers one action with out.
func on(action string, out map[string]any) func(bridgeRequest) any {
	return func(req bridgeRequest) any {
		if req.Action == action {
			return out
		}
		return nil
	}
}

// The bytes of the text count, not what they become in JSON.
func TestStepsTakeTextWithManySigns(t *testing.T) {
	long := strings.Repeat("&", 11000)
	s := stepScreen{texts: []string{"A"}}
	app, _ := newScriptApp(t, s.answer(nil))
	if out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("type", long)})); out["ok"] != true {
		t.Errorf("%.300s", text)
	}
}

// Going back to close the keyboard can leave the app; what has the same name there is not the target.
func TestStepsDoNotTapInAnotherApp(t *testing.T) {
	s := stepScreen{texts: []string{"A"}}
	var left atomic.Bool
	app, b := newScriptApp(t, s.answer(func(req bridgeRequest) any {
		pkg := "app.one"
		if left.Load() {
			pkg = "app.two"
		}
		switch {
		case req.Action == "click":
			return step("outcome", outcomeNotSent, "error_code", "obscured", "error", "under the keyboard")
		case req.Action == "global_action":
			left.Store(true)
		case req.Action == "find":
			return step("package", pkg, "count", 1, "matches", []any{step("node_id", 1, "text", "A", "class", "Button")})
		case req.Action == "get_tree" && req.Params["max_nodes"] == 10.0:
			return step("screen", step("package", pkg, "ime_visible", true))
		}
		return nil
	}))
	out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("tap", "A")}))
	if out["error_code"] != "app_changed" || out["step_sent"] != false || b.count("click") != 1 {
		t.Errorf("%v: %s", b.list(), text)
	}
	if b.params[slices.Index(b.actions, "click")]["in_package"] != "app.one" {
		t.Error("the phone was not told which app the target is in")
	}
}

// The other app can be there before the keyboard is even looked at: then not even back is pressed.
func TestStepsDoNotPressBackInAnotherApp(t *testing.T) {
	s := stepScreen{texts: []string{"A"}}
	var refused atomic.Bool
	app, b := newScriptApp(t, s.answer(func(req bridgeRequest) any {
		pkg := "app.one"
		if refused.Load() {
			pkg = "app.two"
		}
		switch {
		case req.Action == "click" && !refused.Swap(true):
			return step("outcome", outcomeNotSent, "error_code", "obscured", "error", "under the keyboard")
		case req.Action == "find":
			return step("package", pkg, "count", 1, "matches", []any{step("node_id", 1, "text", "A", "class", "Button")})
		case req.Action == "get_tree" && req.Params["max_nodes"] == 10.0:
			return step("screen", step("package", pkg, "ime_visible", true))
		}
		return nil
	}))
	out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("tap", "A"), step("x", 1, "y", 1)}))
	if out["error_code"] != "app_changed" || out["outcome"] != outcomeNotSent || b.count("click") != 1 || b.count("global_action") != 0 {
		t.Errorf("%v: %s", b.list(), text)
	}
}

// While a field is looked for, another app or window with a field of that name can come up.
func TestStepsDoNotTypeInAnotherAppOrWindow(t *testing.T) {
	for name, later := range map[string]map[string]any{
		"app":    step("package", "app.two", "window", 5),
		"window": step("package", "app.one", "window", 6),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var finds atomic.Int32
			s := stepScreen{texts: []string{"A"}}
			app, b := newScriptApp(t, s.answer(func(req bridgeRequest) any {
				if req.Action != "find" {
					return nil
				}
				out, id := step("package", "app.one", "window", 5), 1001
				if finds.Add(1) > 1 {
					out, id = step("package", later["package"], "window", later["window"]), 2001
				}
				out["count"], out["matches"] = 1, []any{step("node_id", id, "hint", "Name", "class", "EditText", "editable", true, "bounds", []any{0, 0, 9, 9})}
				return out
			}))
			out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("type", "demo", "into", "Name")}))
			if out["error_code"] != "app_changed" || out["step_sent"] != false || b.count("type") != 0 {
				t.Errorf("%v: %s", b.list(), text)
			}
		})
	}
}

// Another app that a step itself brought up is no surprise, and what the phone needs to know about a
// step's own input goes with it.
func TestStepsGoOnInTheAppAStepOpened(t *testing.T) {
	for name, leave := range map[string]map[string]any{
		"open": step("open", "Two"), "url": step("url", "https://example.com"), "home": step("key", "home"),
		"back": step("key", "back"), "recents": step("key", "recents"), "a place": step("x", 1, "y", 1),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var left atomic.Bool
			where := func() map[string]any {
				if left.Load() {
					return step("package", "app.two", "window", 6)
				}
				return step("package", "app.one", "window", 5)
			}
			s := stepScreen{texts: []string{"A"}}
			app, b := newScriptApp(t, s.answer(func(req bridgeRequest) any {
				switch req.Action {
				case "open_app", "open_url", "global_action", "click":
					if req.Params["text"] == nil {
						left.Store(true)
					}
				case "find":
					out := where()
					out["count"], out["matches"] = 1, []any{step("node_id", 1, "hint", "Name", "text", "A", "class", "EditText", "editable", true, "bounds", []any{0, 0, 9, 9})}
					return out
				case "get_tree":
					return step("screen", where())
				}
				return nil
			}))
			out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("type", "demo", "into", "Name"), leave, step("tap", "A")}))
			if out["ok"] != true {
				t.Fatalf("%v: %s", b.list(), text)
			}
			b.mu.Lock()
			defer b.mu.Unlock()
			for i, a := range b.actions {
				p := b.params[i]
				if want := map[string]float64{"type": 5, "click": 6}[a]; want != 0 && p["x"] == nil && (p["careful"] != true || p["in_window"] != want) {
					t.Errorf("%s went out with %v", a, p)
				}
			}
		})
	}
}

// An editing key, or Enter, is no way to another app: what was typed still says which app comes next.
func TestStepsKeepTheirAppAcrossEditingKeys(t *testing.T) {
	for _, k := range []string{"backspace", "dpad_left", "select_all", "enter"} {
		t.Run(k, func(t *testing.T) {
			t.Parallel()
			for _, leaves := range []bool{true, false} {
				var left atomic.Bool
				where := func() map[string]any {
					if left.Load() {
						return step("package", "app.two", "window", 6, "ime_visible", true)
					}
					return step("package", "app.one", "window", 5, "ime_visible", true)
				}
				s := stepScreen{texts: []string{"A"}}
				app, b := newScriptApp(t, s.answer(func(req bridgeRequest) any {
					switch req.Action {
					case "key":
						left.Store(leaves)
					case "find":
						out := where()
						out["count"], out["matches"] = 1, []any{step("node_id", 1, "hint", "Name", "text", "A", "class", "EditText", "editable", true, "bounds", []any{0, 0, 9, 9})}
						return out
					case "get_tree":
						return step("screen", where())
					}
					return nil
				}))
				out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("type", "demo", "into", "Name"), step("key", k), step("tap", "A")}))
				if !leaves && out["ok"] != true || leaves && (out["error_code"] != "app_changed" || b.count("click")+b.count("global_action") != 0) {
					t.Errorf("leaves %v, %v: %s", leaves, b.list(), text)
				}
			}
		})
	}
}

// A page that has just come up gives its fields new numbers, or does not take a text yet. Nothing went in
// then, and the field is looked for once more, in the same app and window.
func TestStepsTypeOnAPageThatJustCameUp(t *testing.T) {
	for _, c := range []struct {
		name  string
		codes []string // what the first attempts are told
		after string   // the field's text after them
		win   int      // its window after them
		pw    bool
		code  any
		types int
	}{
		{"old numbers", []string{"stale_node", "stale_node"}, "old", 5, false, nil, 3},
		{"another window by then", []string{"stale_node"}, "old", 6, false, "app_changed", 1},
		{"it never ends", []string{"stale_node", "stale_node", "stale_node", "stale_node", "stale_node", "stale_node", "stale_node", "stale_node"}, "old", 5, false, "stale_node", 5},
		{"not taken once", []string{"set_text_failed"}, "old", 5, false, nil, 2},
		{"not taken twice", []string{"set_text_failed", "set_text_failed"}, "old", 5, false, "set_text_failed", 2},
		{"not taken, but another text by now", []string{"set_text_failed"}, "olddemo", 5, false, "set_text_failed", 1},
		{"not taken, and nobody can see the text", []string{"set_text_failed"}, "old", 5, true, "set_text_failed", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var types atomic.Int32
			s := stepScreen{texts: []string{"A"}}
			app, b := newScriptApp(t, s.answer(func(req bridgeRequest) any {
				n := int(types.Load())
				switch {
				case req.Action == "type":
					types.Add(1)
					if n < len(c.codes) {
						return step("outcome", outcomeNotSent, "error_code", c.codes[n], "error", "x")
					}
				case req.Action == "find" && req.Params["hint"] == "Name":
					text, win := "old", 5
					if n > 0 {
						text, win = c.after, c.win
					}
					m := step("node_id", 1001+n*1000, "hint", "Name", "text", text, "class", "EditText", "editable", true, "bounds", []any{0, 0, 9, 9})
					if c.pw {
						m["password"] = true
					}
					return step("package", "app.one", "window", win, "count", 1, "matches", []any{m})
				}
				return nil
			}))
			out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("type", "demo", "into", "Name")}))
			if out["error_code"] != c.code || int(types.Load()) != c.types {
				t.Errorf("%d attempts, %v: %s", types.Load(), b.list(), text)
			}
		})
	}
}

// The field that is looked for again must be seen to be the one that was chosen first.
func TestStepsTypeAgainOnlyIntoTheSameField(t *testing.T) {
	field := func(more ...any) map[string]any {
		f := step("class", "EditText", "editable", true, "text", "", "hint", "Name", "desc", "", "res_id", "a:id/n", "bounds", []any{0, 0, 9, 9})
		for i := 0; i < len(more); i += 2 {
			f[more[i].(string)] = more[i+1]
		}
		return f
	}
	company := field("hint", "Company Name")
	for _, c := range []struct {
		name          string
		into          any
		before, after []map[string]any
		types         int
	}{
		{"the same one", "Name", []map[string]any{field()}, []map[string]any{field()}, 2},
		{"the same one, elsewhere by now", "Name", []map[string]any{field()}, []map[string]any{field("bounds", []any{0, 50, 9, 59})}, 2},
		{"one that only contains the name", "Name", []map[string]any{field(), company}, []map[string]any{company}, 1},
		{"the name is its description now", "Name", []map[string]any{field()}, []map[string]any{field("hint", "", "desc", "Name")}, 1},
		{"another id", "Name", []map[string]any{field()}, []map[string]any{field("res_id", "a:id/other")}, 1},
		{"another description", "Name", []map[string]any{field()}, []map[string]any{field("desc", "of the company")}, 1},
		{"another class", "Name", []map[string]any{field()}, []map[string]any{field("class", "AutoCompleteTextView")}, 1},
		{"two by now", "Name", []map[string]any{field()}, []map[string]any{field(), field("res_id", "a:id/other")}, 1},
		{"a selector, the same one", step("hint", "Name"), []map[string]any{field()}, []map[string]any{field()}, 2},
		{"a selector, another one", step("hint", "Name"), []map[string]any{field()}, []map[string]any{company}, 1},
		{"an index, the same one", step("hint", "Name", "index", 1), []map[string]any{field("res_id", "a:id/1"), field()}, []map[string]any{field("res_id", "a:id/1"), field()}, 2},
		{"an index, one is gone", step("hint", "Name", "index", 1), []map[string]any{field("res_id", "a:id/1"), field()}, []map[string]any{field()}, 1},
		{"an index, another order", step("hint", "Name", "index", 0), []map[string]any{field("res_id", "a:id/1"), field()}, []map[string]any{field(), field("res_id", "a:id/1")}, 1},
		{"an index, one of three", step("hint", "Name", "index", 0), []map[string]any{field(), field()}, []map[string]any{field(), field(), field()}, 1},
	} {
		for _, code := range []string{"stale_node", "set_text_failed"} {
			t.Run(c.name+", "+code, func(t *testing.T) {
				t.Parallel()
				var types atomic.Int32
				s := stepScreen{texts: []string{"A"}}
				app, b := newScriptApp(t, s.answer(func(req bridgeRequest) any {
					switch req.Action {
					case "type":
						if types.Add(1) == 1 {
							return step("outcome", outcomeNotSent, "error_code", code, "error", "x")
						}
					case "find":
						now := c.before
						if types.Load() > 0 {
							now = c.after
						}
						ms := []any{}
						for at, f := range now {
							for _, k := range []string{"hint", "desc", "text", "res_id"} {
								if q, _ := req.Params[k].(string); q != "" && strings.Contains(f[k].(string), q) {
									m := maps.Clone(f)
									m["node_id"] = 1001 + int(types.Load())*1000 + at
									ms = append(ms, m)
								}
							}
						}
						return step("package", "app.one", "window", 5, "count", len(ms), "matches", ms)
					}
					return nil
				}))
				out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("type", "demo", "into", c.into)}))
				var want any
				if c.types == 1 {
					want = code
				}
				if out["error_code"] != want || int(types.Load()) != c.types {
					t.Errorf("%d attempts, want %d, %v: %s", types.Load(), c.types, b.list(), text)
				}
			})
		}
	}
}

// The time limit runs from the request, whatever the look at the steps beforehand takes, and only a
// clear yes lets them start.
func TestStepsStartOnlyInTimeAndAfterAClearYes(t *testing.T) {
	s := stepScreen{texts: []string{"A"}}
	args := func() map[string]any {
		return step("steps", []any{step("x", 1, "y", 1)}, "expect", step("text", "A"), "timeout_ms", 1000)
	}
	for name, check := range map[string]func(bridgeRequest) any{
		"late": func(req bridgeRequest) any {
			if req.Action == "check" {
				time.Sleep(1100 * time.Millisecond)
			}
			return nil
		},
		"no":      on("check", step("ok", false)),
		"unclear": on("check", step("screen_on", true)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			app, b := newScriptApp(t, s.answer(check))
			out, text, _, isError := runSteps(t, app, fullCaller, args())
			if !isError || out["outcome"] != outcomeNotSent || b.count("click") != 0 {
				t.Errorf("%v: %s", b.list(), text)
			}
		})
	}
}

// Whatever goes wrong once every step is done does not make the steps failed ones.
func TestStepsThatAreDoneStayDone(t *testing.T) {
	s := stepScreen{texts: []string{"A"}}
	for _, c := range []struct {
		name   string
		over   func(bridgeRequest) any
		expect any
		code   any
		screen string // screen_error
	}{
		{"the time runs out while it looks", nil, "Done", "script_timeout", ""},
		{"a protected app comes up", on("find", step("error_code", "blocked_app", "error", "x")), "Done", "blocked_app", "blocked_app"},
		{"the look fails", on("find", step("error_code", "no_active_window", "error", "x")), "Done", "no_active_window", ""},
		{"the screen cannot be read", on("get_tree", step("error_code", "no_active_window", "error", "x")), nil, nil, "no_active_window"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			app, b := newScriptApp(t, s.answer(c.over))
			args := step("steps", []any{step("x", 1, "y", 1)}, "timeout_ms", 1000)
			if c.expect != nil {
				args["expect"] = c.expect
			}
			out, text, _, isError := runSteps(t, app, fullCaller, args)
			screen, _ := out["screen_error"].(string)
			if out["ok"] != true || isError || out["done"] != 1.0 || out["error_code"] != nil || out["expect_error"] != c.code || screen != c.screen || b.count("click") != 1 {
				t.Errorf("%s", text)
			}
			if v, has := out["expect"]; has != (c.expect != nil) || v != nil {
				t.Errorf("expect = %v (%v), want null: nobody saw", v, has)
			}
		})
	}
}

// An answer too big to keep in full still says that it failed, where, and why.
func TestStepsFailureSurvivesALongMessage(t *testing.T) {
	long := strings.Repeat("a", 60000)
	app, _ := newScriptApp(t, on("open_app", step("outcome", outcomeNotSent, "error_code", "app_not_found", "error", long)))
	out, text, _, isError := runSteps(t, app, fullCaller, step("steps", []any{step("x", 1, "y", 1), step("open", long)}))
	if !isError || out["ok"] != false || out["error_code"] != "app_not_found" || out["done"] != 1.0 || out["stopped_at"] != 2.0 {
		t.Errorf("%.600s", text)
	}
}

// Text on the screen, or a page that takes long, is not taken for a picture.
func TestStepsWaitWhereNamesMayStillCome(t *testing.T) {
	for _, class := range []string{"TextView", "WebView", "View", "View in a page"} {
		t.Run(class, func(t *testing.T) {
			t.Parallel()
			s := stepScreen{texts: []string{}, picture: strings.TrimSuffix(class, " in a page"), then: []string{"A"}, from: time.Now().Add(3200 * time.Millisecond)}
			app, b := newScriptApp(t, s.answer(func(req bridgeRequest) any {
				if (class == "TextView" || class == "View") && req.Action == "get_tree" && req.Params["format"] == "json" && time.Now().Before(s.from) {
					n := step("class", class, "bounds", []any{0, 0, 1080, 2400})
					if class == "TextView" {
						n["text"] = "Loading"
					}
					return step("screen", step("format", "json", "nodes", []any{n}))
				}
				return nil
			}))
			out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("tap", "A")}))
			if out["ok"] != true || b.count("click") != 1 {
				t.Error(text)
			}
		})
	}
}

// Pause on the hub reaches what the hub has already sent on.
func TestHubPauseStopsAForwardedCall(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"code":  step("code", "click(1); sleep(1500); click(2); return 1"),
		"steps": step("steps", []any{step("x", 1, "y", 1), step("wait", "Later"), step("wait", "Later"), step("x", 2, "y", 2)}),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newHubFixture(t, true)
			f.onTarget = func(req bridgeRequest) any {
				if req.Action == "wait" {
					time.Sleep(700 * time.Millisecond)
					return step("matched", true)
				}
				return nil
			}
			clicks := func() (n int) {
				_, tgt := f.calls()
				for _, c := range tgt {
					if c.Action == "click" {
						n++
					}
				}
				return n
			}
			go func() {
				for i := 0; i < 200 && clicks() == 0; i++ {
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(100 * time.Millisecond)
				f.hub.setPaused(true)
			}()
			args["device"] = "mp1"
			start := time.Now()
			text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_script", args)
			if m := decode(t, text); !isErr || m["error_code"] != "paused" || m["outcome"] != outcomeUnknown || name == "steps" && (!strings.Contains(text, "Do not send these steps again") || !strings.Contains(text, `"step_sent":null`)) || time.Since(start) > 1300*time.Millisecond {
				t.Errorf("after %s: %s", time.Since(start), text)
			}
			time.Sleep(1800 * time.Millisecond)
			if n := clicks(); n != 1 {
				t.Errorf("%d inputs reached the phone, want 1", n)
			}
		})
	}
}

// A keyboard over the target: the refused tap reached nothing, so closing the keyboard and tapping
// is the first tap, not a second one.
func TestStepsCloseTheKeyboardOverATarget(t *testing.T) {
	open := true
	s := stepScreen{texts: []string{"A"}}
	app, b := newScriptApp(t, s.answer(func(req bridgeRequest) any {
		switch {
		case req.Action == "click" && open:
			return map[string]any{"outcome": outcomeNotSent, "error_code": "obscured", "error": "under the keyboard"}
		case req.Action == "global_action":
			open = false
		case req.Action == "get_tree" && req.Params["max_nodes"] == 10.0:
			return map[string]any{"screen": map[string]any{"ime_visible": open}}
		}
		return nil
	}))
	out, text, _, _ := runSteps(t, app, fullCaller, step("steps", []any{step("tap", "A")}))
	if out["ok"] != true || b.count("click") != 2 || b.count("global_action") != 1 {
		t.Errorf("%v: %s", b.list(), text)
	}
}

func TestStepsAreCheckedBeforeAnyRuns(t *testing.T) {
	app, b := newScriptApp(t, nil)
	good := step("tap", "A")
	for _, c := range []struct {
		args map[string]any
		say  string
	}{
		{step(), "Give steps"},
		{step("steps", []any{good}, "code", "return 1"), "not both"},
		{step("steps", []any{}), "empty"},
		{step("steps", "tap A"), "must be a list"},
		{step("code", "return 1", "expect", "A"), "expect goes with steps"},
		{step("steps", []any{good}, "expect", ""), "expect is blank"},
		{step("steps", []any{good, step("press", "B")}), "Step 2: has no known action"},
		{step("steps", []any{good, "B"}), "Step 2: must be an object"},
		{step("steps", []any{good, step("tap", "B", "type", "x")}), "Step 2: does two things"},
		{step("steps", []any{good, step("tap", "B", "long", true)}), "unknown argument for tap: long"},
		{step("steps", []any{good, step("tap", step("txt", "B"))}), "txt"},
		{step("steps", []any{good, step("tap", 7)}), "tap must be"},
		{step("steps", []any{good, step("x", 3)}), "x needs y"},
		{step("steps", []any{good, step("scroll", "sideways")}), "scroll"},
		{step("steps", []any{good, step("key", "power")}), "key must be"},
		{step("steps", []any{good, step("wait", "B", "ms", 99999)}), "ms must be"},
		{step("steps", make([]any, maxSteps+1)), "at most 30"},
		{step("steps", []any{good, step("scroll", nil)}), "Step 2: scroll must not be null"},
		{step("steps", []any{good, step("x", -1, "y", 5)}), "Step 2: x and y must be 0 or more"},
		{step("steps", []any{good, step("type", strings.Repeat("a", 65537))}), "Step 2: type is too long"},
		{step("steps", []any{good, step("wait", step("text", "B", "index", 1))}), "Step 2: wait takes no index"},
		{step("steps", []any{good}, "expect", strings.Repeat("a", 65537)), "expect is too long"},
	} {
		out, text, _, isError := runSteps(t, app, fullCaller, c.args)
		if !isError || out["outcome"] != outcomeNotSent || out["error_code"] != "invalid_args" || !strings.Contains(text, c.say) {
			t.Errorf("%v: %s", c.args, text)
		}
	}
	if n := len(b.list()); n != 0 {
		t.Errorf("%d calls reached the phone", n)
	}
}

// Steps whose answer was lost may have run: the AI is told not to send them again, and shown the screen.
func TestHubStepsWithoutAnAnswerAreNotToBeResent(t *testing.T) {
	f := newHubFixture(t, true)
	var drop atomic.Bool
	drop.Store(true)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !drop.Swap(false) {
			f.target.ServeHTTP(w, r)
			return
		}
		f.target.ServeHTTP(httptest.NewRecorder(), r)
		panic(http.ErrAbortHandler)
	}))
	defer front.Close()
	f.hub.hubURL = func(string) string { return front.URL }
	f.onTarget = on("get_tree", step("screen", step("package", "com.example", "tree", "[1] Button \"END SCREEN\"")))
	resp := f.hub.handleRPC(asCaller(fullCaller), map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": "phone_script", "arguments": step("device", "mp1", "steps", []any{step("x", 1, "y", 1)})}})
	b, _ := json.Marshal(resp)
	if !strings.Contains(string(b), "Do not send these steps again") || !strings.Contains(string(b), "END SCREEN") || !strings.Contains(string(b), `\"outcome\":\"unknown\"`) || !strings.Contains(string(b), `\"step_sent\":null`) {
		t.Errorf("%s", b)
	}
	_, tgt := f.calls()
	if n := len(slices.DeleteFunc(tgt, func(c bridgeRequest) bool { return c.Action != "click" })); n != 1 {
		t.Errorf("%d taps reached the target, want 1", n)
	}
}

// Pause on the hub also reaches the recipe that is closing KakaoTalk's share screen on the other phone.
func TestHubPauseStopsTheKakaoCleanUp(t *testing.T) {
	f := newHubFixture(t, true)
	installKakaoFixtures(t, f.target)
	var finds atomic.Int32
	f.onTarget = func(req bridgeRequest) any {
		switch req.Action {
		case "click":
			return step("outcome", "unknown", "error_code", "action_timeout", "error", "?")
		case "find":
			if finds.Add(1) == 1 {
				f.hub.setPaused(true)
				time.Sleep(200 * time.Millisecond)
			}
			return step("package", "com.kakao.talk", "count", 1, "matches", []any{})
		}
		return nil
	}
	callTool(t, f.hub, asCaller(fullCaller), kakaoShareRecipe, step("device", "mp1", "to", "Sample", "text", "demo"))
	time.Sleep(900 * time.Millisecond)
	_, tgt := f.calls()
	for _, c := range tgt {
		if c.Action == "global_action" {
			t.Errorf("%v went out after the pause", c.Params["action"])
		}
	}
	if finds.Load() == 0 {
		t.Error("the clean-up never began")
	}
}

// What only the phone can judge is asked of it before the first step.
func TestStepsAskThePhoneAboutPatternsAndLinksFirst(t *testing.T) {
	s := stepScreen{texts: []string{"A"}}
	for _, c := range []struct {
		list string
		args map[string]any
		say  string
	}{
		{"selectors", step("steps", []any{step("tap", "A"), step("tap", step("text", "A")), step("tap", step("text_regex", "["))}), "Step 3: "},
		{"urls", step("steps", []any{step("tap", "A"), step("url", "tel:1"), step("url", "nonsense")}), "Step 3: "},
		{"selectors", step("steps", []any{step("tap", step("text", "A"))}, "expect", step("text_regex", "[")), "expect: "},
	} {
		app, b := newScriptApp(t, s.answer(on("check", step("error_code", "invalid_regex", "error", "bad", "list", c.list, "at", 1))))
		out, text, _, isError := runSteps(t, app, fullCaller, c.args)
		if !isError || out["outcome"] != outcomeNotSent || out["error_code"] != "invalid_regex" || !strings.HasPrefix(out["error"].(string), c.say) || len(b.list()) != 1 {
			t.Errorf("%v: %s", b.list(), text)
		}
	}
}

// A phone behind the hub that is older than steps refuses them; the answer must say what to do.
func TestHubSaysWhyAnOldPhoneTakesNoSteps(t *testing.T) {
	old := func(msg string) map[string]any {
		return map[string]any{"result": map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": msg}}}}
	}
	a := old(`{"outcome":"not_sent","error_code":"invalid_args","error":"unknown argument for phone_script: steps.","hint":"read the guide"}`)
	oldPhoneSteps(a, "sp2")
	text := a["result"].(map[string]any)["content"].([]map[string]any)[0]["text"].(string)
	if m := decode(t, text); m["outcome"] != outcomeNotSent || !strings.Contains(m["hint"].(string), "sp2 has a SecondPhone older than 0.4.14") {
		t.Error(text)
	}
	c := old(`{"outcome":"not_sent","error_code":"invalid_args","error":"unknown arguments for phone_script: expect, steps."}`)
	oldPhoneSteps(c, "sp2")
	if text := c["result"].(map[string]any)["content"].([]map[string]any)[0]["text"].(string); !strings.Contains(text, "older than 0.4.14") {
		t.Error(text)
	}
	const other = `{"outcome":"not_sent","error_code":"invalid_args","error":"steps is empty."}`
	b := old(other)
	oldPhoneSteps(b, "sp2")
	if b["result"].(map[string]any)["content"].([]map[string]any)[0]["text"] != other {
		t.Error("another refusal was changed")
	}
}
