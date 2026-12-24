package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// scriptBridge records the actions a script sends and answers each with
// answer(action, params).
type scriptBridge struct {
	mu      sync.Mutex
	actions []string
	params  []map[string]any
}

func (b *scriptBridge) record(req bridgeRequest) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.actions = append(b.actions, req.Action)
	b.params = append(b.params, req.Params)
}

func (b *scriptBridge) list() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.actions...)
}

func (b *scriptBridge) count(action string) int {
	n := 0
	for _, a := range b.list() {
		if a == action {
			n++
		}
	}
	return n
}

func newScriptApp(t *testing.T, answer func(req bridgeRequest) any) (*App, *scriptBridge) {
	t.Helper()
	b := &scriptBridge{}
	app := newBridgeApp(t, func(req bridgeRequest) any {
		b.record(req)
		if answer != nil {
			if out := answer(req); out != nil {
				return out
			}
		}
		switch req.Action {
		case "click", "type", "scroll", "global_action", "open_app", "open_url", "reply_notification", "read_list":
			return map[string]any{"outcome": outcomeSent}
		case "find":
			return map[string]any{"package": "com.example", "count": 1, "matches": []any{
				map[string]any{"node_id": 1001, "text": "Total: 12,300 won", "desc": "", "class": "TextView"},
			}}
		case "wait":
			return map[string]any{"matched": true}
		}
		return map[string]any{"screen_on": true}
	})
	return app, b
}

var (
	fullCaller = rpcCaller{ClientID: "client_full", ClientName: "Driver", Scope: scopeFull}
	readCaller = rpcCaller{ClientID: "client_read", ClientName: "Reader", Scope: scopeRead}
)

func runTestScript(t *testing.T, app *App, caller rpcCaller, code string, args map[string]any) map[string]any {
	t.Helper()
	text, _ := callTool(t, app, withCaller(context.Background(), caller), "phone_script",
		map[string]any{"code": code, "args": args, "timeout_ms": 5000})
	return decode(t, text)
}

func TestScriptRunsStepsAndReturns(t *testing.T) {
	app, b := newScriptApp(t, nil)
	out := runTestScript(t, app, fullCaller, `
		var st = status();
		log("screen", st.screen_on, {a: 1});
		console.log("second");
		click("OK");
		output("name", args.who);
		try { args.who = "x"; } catch (e) {}
		output("frozen", args.who);
		try { args.list.push(4); } catch (e) {}
		try { args.deep.k = "x"; } catch (e) {}
		output("deep", args.list.length + ":" + args.deep.k + ":" + Object.isFrozen(args.deep));
		return {done: true, n: 2};
	`, map[string]any{"who": "kim", "list": []any{1, 2, 3}, "deep": map[string]any{"k": "v"}})
	if out["ok"] != true || out["outcome"] != outcomeSent {
		t.Fatalf("script = %v", out)
	}
	if res, _ := out["result"].(map[string]any); res["done"] != true {
		t.Errorf("result = %v", out["result"])
	}
	if out["calls"] != float64(2) || out["mutating_calls"] != float64(1) {
		t.Errorf("calls = %v / %v, want 2 / 1", out["calls"], out["mutating_calls"])
	}
	outputs := out["outputs"].(map[string]any)
	if outputs["name"] != "kim" || outputs["frozen"] != "kim" || outputs["deep"] != "3:v:true" {
		t.Errorf("outputs = %v; args must be readable and frozen", outputs)
	}
	logs := out["logs"].([]any)
	if len(logs) != 2 || logs[0] != `screen true {"a":1}` || logs[1] != "second" {
		t.Errorf("logs = %v", logs)
	}
	if got := strings.Join(b.list(), ","); got != "status,click" {
		t.Errorf("bridge actions = %s", got)
	}
	if b.params[1]["text"] != "OK" {
		t.Errorf("click params = %v", b.params[1])
	}
}

func TestScriptFatalCodesCannotBeCaught(t *testing.T) {
	for _, code := range []string{"blocked_app", "protected_ui", "paused", "device_locked"} {
		t.Run(code, func(t *testing.T) {
			app, b := newScriptApp(t, func(req bridgeRequest) any {
				if req.Action == "click" {
					return map[string]any{"outcome": outcomeNotSent, "error_code": code, "error": "refused"}
				}
				return nil
			})
			out := runTestScript(t, app, fullCaller, `
				try { click("A"); } catch (e) { output("caught", true); }
				click("B");
				return "kept going";
			`, nil)
			if out["ok"] != false || out["error_code"] != code || out["failed_call"] != "click" {
				t.Fatalf("script = %v", out)
			}
			if len(out["outputs"].(map[string]any)) != 0 {
				t.Errorf("a try/catch caught %s: %v", code, out["outputs"])
			}
			if n := b.count("click"); n != 1 {
				t.Errorf("%d clicks reached the phone, want 1", n)
			}
		})
	}
}

func TestScriptStopsOnUnknownOutcome(t *testing.T) {
	app, b := newScriptApp(t, func(req bridgeRequest) any {
		if req.Action == "click" {
			return map[string]any{"outcome": outcomeUnknown, "error_code": "action_timeout", "error": "slow"}
		}
		return nil
	})
	out := runTestScript(t, app, fullCaller, `try { click("Send"); } catch (e) {} click("Send"); return 1;`, nil)
	if out["ok"] != false || out["outcome"] != outcomeUnknown || out["error_code"] != "action_timeout" {
		t.Fatalf("script = %v", out)
	}
	if b.count("click") != 1 {
		t.Errorf("the script went on after an unknown outcome")
	}
}

func TestScriptTimeoutInterruptsLoopsAndSleep(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	for _, code := range []string{`while (true) {}`, `try { while (true) {} } catch (e) { return "caught"; }`, `sleep(5000); sleep(5000); return 1;`} {
		start := time.Now()
		text, isError := callTool(t, app, withCaller(context.Background(), fullCaller), "phone_script",
			map[string]any{"code": code, "timeout_ms": 1000})
		out := decode(t, text)
		if !isError || out["error_code"] != "script_timeout" {
			t.Errorf("%s: %v", code, out)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("%s: stopped after %s, want about 1s", code, took)
		}
	}
}

func TestScriptStopsWhenPaused(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	go func() {
		time.Sleep(200 * time.Millisecond)
		app.setPaused(true)
	}()
	out := runTestScript(t, app, fullCaller, `while (true) {}`, nil)
	if out["error_code"] != "paused" {
		t.Fatalf("script = %v", out)
	}
	// While paused nothing starts at all.
	out = runTestScript(t, app, fullCaller, `return status();`, nil)
	if out["ok"] != false || out["error_code"] != "paused" {
		t.Errorf("script while paused = %v", out)
	}
}

// The owner presses Pause and then Cancel. What ran is over all the same, however short that was: the owner may
// have touched the screen, and the next step was meant for the one before.
func TestPauseEndsARunEvenIfResumedAtOnce(t *testing.T) {
	press := func(app *App) func(bridgeRequest) any {
		return func(req bridgeRequest) any {
			if req.Action == "click" {
				app.setPaused(true)
				app.setPaused(false)
			}
			return nil
		}
	}
	var app *App
	app, b := newScriptApp(t, func(req bridgeRequest) any { return press(app)(req) })
	out := runTestScript(t, app, fullCaller, `try { click("a"); } catch (e) {} try { click("b"); } catch (e) {} return 1;`, nil)
	if out["error_code"] != "paused" || b.count("click") != 1 {
		t.Fatalf("%d clicks, script = %v", b.count("click"), out)
	}
	// The next call is as good as any.
	if out = runTestScript(t, app, fullCaller, `return 1;`, nil); out["ok"] != true {
		t.Errorf("after Cancel: %v", out)
	}
}

func TestScriptCapsInputs(t *testing.T) {
	app, b := newScriptApp(t, nil)
	out := runTestScript(t, app, fullCaller, `for (;;) { try { click("a"); } catch (e) {} }`, nil)
	if out["error_code"] != "script_action_limit" || out["mutating_calls"] != float64(defaultScriptMutating) {
		t.Fatalf("script = %v", out)
	}
	if n := b.count("click"); n != defaultScriptMutating {
		t.Errorf("%d clicks reached the phone, want %d", n, defaultScriptMutating)
	}
}

func TestScriptReadOnlyScopeCannotSendInputs(t *testing.T) {
	app, b := newScriptApp(t, nil)
	out := runTestScript(t, app, readCaller, `
		var st = status();
		output("read", st.screen_on);
		try { click("OK"); } catch (e) { output("caught", true); }
		return 1;
	`, nil)
	if out["ok"] != false || out["error_code"] != "insufficient_scope" || out["outcome"] != outcomeNotSent {
		t.Fatalf("script = %v", out)
	}
	if o := out["outputs"].(map[string]any); o["read"] != true || o["caught"] != nil {
		t.Errorf("outputs = %v", o)
	}
	if b.count("click") != 0 {
		t.Error("a read-only script reached the phone with an input")
	}
	for _, fn := range []string{`type("x")`, `scroll("down")`, `globalAction("home")`, `openApp("Chrome")`,
		`openUrl("https://example.com")`, `replyNotification({reply_key: "k", message: "m"})`, `readList()`} {
		out := runTestScript(t, app, readCaller, fn+"; return 1;", nil)
		if out["error_code"] != "insufficient_scope" {
			t.Errorf("%s with phone:read: %v", fn, out)
		}
	}
	if n := len(b.list()); n != 1 {
		t.Errorf("bridge saw %v, want only the status read", b.list())
	}
}

func TestScriptSandboxHasNoHostAccess(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	out := runTestScript(t, app, fullCaller, `
		return [typeof require, typeof process, typeof setTimeout, typeof setInterval, typeof fetch,
			typeof XMLHttpRequest, typeof Deno, typeof module, typeof __argsJSON].join(",");
	`, nil)
	if out["result"] != "undefined,undefined,undefined,undefined,undefined,undefined,undefined,undefined,undefined" {
		t.Errorf("globals = %v", out)
	}
	out = runTestScript(t, app, fullCaller, `function f(){ return f(); } return f();`, nil)
	if out["ok"] != false {
		t.Errorf("unbounded recursion = %v", out)
	}
}

func TestScriptHoldsTheScreenLease(t *testing.T) {
	inClick := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	app, _ := newScriptApp(t, func(req bridgeRequest) any {
		if req.Action == "click" && req.CallerID == fullCaller.ClientID {
			once.Do(func() { close(inClick) })
			<-release
		}
		return nil
	})
	done := make(chan map[string]any)
	go func() {
		done <- runTestScript(t, app, fullCaller, `click("a"); sleep(50); click("b"); return 1;`, nil)
	}()
	<-inClick
	other := rpcCaller{ClientID: "client_other", ClientName: "Other", Scope: scopeFull}
	text, isError := callTool(t, app, withCaller(context.Background(), other), "phone_click", map[string]any{"text": "x"})
	if out := decode(t, text); !isError || out["error_code"] != "busy" {
		t.Errorf("another client during a script = %v", out)
	}
	close(release)
	if out := <-done; out["ok"] != true {
		t.Errorf("script = %v", out)
	}
}

func compactScreen(tree string) map[string]any {
	return map[string]any{"format": "compact", "package": "com.example", "screen_on": true, "is_locked": false,
		"ime_visible": false, "truncated": false, "node_count": 1, "tree": tree}
}

// Every stop hides a screen the failing step already brought, not only the
// pause: the cached summary is shown only when nothing ended the access.
func TestScriptCachedFailureScreenObeysEveryStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(app *App, s *scriptRun)
		want string
	}{
		{"nothing stopped it", func(*App, *scriptRun) {}, "cached"},
		{"paused", func(app *App, _ *scriptRun) { app.setPaused(true) }, ""},
		{"token revoked", func(_ *App, s *scriptRun) { s.opts.Caller = rpcCaller{ClientID: "gone", TokenHash: "gone"} }, ""},
		{"request revoked", func(_ *App, s *scriptRun) {
			ctx, cancel := context.WithCancelCause(context.Background())
			cancel(errAccessRevoked)
			s.ctx = ctx
		}, ""},
		{"script stopped", func(_ *App, s *scriptRun) { s.abort = &scriptAbort{Code: "revoked"} }, ""},
	} {
		app, _ := newScriptApp(t, nil)
		s := &scriptRun{a: app, ctx: context.Background(), opts: scriptOptions{Caller: fullCaller}}
		tc.stop(app, s)
		if got := s.failureScreen(&scriptAbort{Thrown: true, failure: &scriptFailure{summary: "cached"}}); got != tc.want {
			t.Errorf("%s: failureScreen = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Pausing while the post-failure get_tree RPC is in flight must suppress
// screen_summary even if the response arrives before the watch ticker runs.
func TestScriptFailureReadPausedMidFlightIsHidden(t *testing.T) {
	var app *App
	app, _ = newScriptApp(t, func(req bridgeRequest) any {
		if req.Action == "get_tree" {
			app.setPaused(true)
			return map[string]any{"screen": compactScreen(`[1] TextView "Secret after pause"`)}
		}
		return nil
	})
	out := runTestScript(t, app, fullCaller, `throw new Error("boom");`, nil)
	if out["screen_summary"] != nil {
		t.Errorf("screen_summary leaked after mid-flight pause: %v", out["screen_summary"])
	}
}

func TestScriptImeFallbackStopsOnUnverifiedEdit(t *testing.T) {
	app, b := newScriptApp(t, func(req bridgeRequest) any {
		if req.Action != "type" || req.Params["ime_fallback"] != true {
			t.Errorf("unexpected call: %v", req)
		}
		return map[string]any{"outcome": outcomeUnknown, "error_code": "ime_unverified", "method": "ime_direct", "value_matches": nil, "submit_sent": false, "value": "secret"}
	})
	out := runTestScript(t, app, fullCaller, `try { type("你好",{ime_fallback:true,submit:true}); } catch(e) {} click("Send");`, nil)
	if out["outcome"] != outcomeUnknown || b.count("click") != 0 || b.count("type") != 1 {
		t.Fatal(out)
	}
	if v, ok := out["value_matches"]; !ok || v != nil || out["submit_sent"] != false || out["value"] != nil {
		t.Fatal(out)
	}
	addHint(out, "ime_unverified")
	if !strings.Contains(out["hint"].(string), "phone_screenshot") {
		t.Fatal(out)
	}
}
