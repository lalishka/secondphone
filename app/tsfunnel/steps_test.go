package main

import (
	"context"
	"encoding/json"
	"strings"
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
	box := func(req bridgeRequest) any { // a check box that a tap does not change
		if req.Action == "find" && req.Params["text"] == "B" {
			return map[string]any{"count": 1, "matches": []any{map[string]any{"node_id": 2, "class": "CheckBox", "checked": false, "bounds": []any{0, 0, 9, 9}}}}
		}
		return nil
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
			want: step("ok", false, "done", 1.0, "stopped_at", 2.0, "error_code", "action_timeout", "outcome", "unknown")},
		{name: "a tap without effect is not sent again", screen: stepScreen{texts: []string{"A", "B", "C"}}, over: box, args: step("steps", abc), clicks: 2, screenT: true,
			want: step("ok", false, "done", 1.0, "stopped_at", 2.0, "error_code", "no_effect", "outcome", "sent")},
		{name: "a protected app ends it and shows nothing", screen: stepScreen{texts: []string{"A", "B", "C"}}, over: refuse(outcomeNotSent, "blocked_app"), args: step("steps", abc), clicks: 2,
			want: step("ok", false, "done", 1.0, "stopped_at", 2.0, "error_code", "blocked_app")},
		{name: "a read-only caller sends nothing", screen: stepScreen{texts: []string{"A", "B", "C"}}, caller: readCaller, args: step("steps", abc),
			want: step("ok", false, "done", 0.0, "stopped_at", 1.0, "error_code", "insufficient_scope", "outcome", "not_sent")},
		{name: "a picture has no names", screen: stepScreen{texts: []string{"Address bar"}, picture: "View"}, args: step("steps", []any{step("open", "Game"), step("tap", "A")}), picture: true, screenT: true,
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
	const other = `{"outcome":"not_sent","error_code":"invalid_args","error":"steps is empty."}`
	b := old(other)
	oldPhoneSteps(b, "sp2")
	if b["result"].(map[string]any)["content"].([]map[string]any)[0]["text"] != other {
		t.Error("another refusal was changed")
	}
}
