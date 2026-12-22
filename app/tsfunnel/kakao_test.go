package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

// Only a synthetic bridge and per-test digests, never KakaoTalk itself.
func mockCode(name string) string { return "click(\"A\"); return args; // " + name + "\n" }

// useMockRecipeHashes: the KakaoTalk recipes run mock code, as if shipped.
func useMockRecipeHashes(a *App) {
	for i, s := range a.recipes {
		if strings.HasPrefix(s.Name, "kakao_") {
			a.recipes[i].SHA256 = codeHash(mockCode(s.Name))
		}
	}
	a.recipeCode = func(name string) string {
		if strings.HasPrefix(name, "kakao_") {
			return mockCode(name)
		}
		return shippedRecipeCode(name)
	}
}

// installKakaoFixtures: the KakaoTalk recipe runs mock code, switched on.
func installKakaoFixtures(t *testing.T, a *App) {
	t.Helper()
	useMockRecipeHashes(a)
	if err := a.scripts.setRecipeSwitch(kakaoShareRecipe, true); err != nil {
		t.Fatal(err)
	}
}

func listedKakao(a *App, c rpcCaller, name string) map[string]any {
	out := a.handleRPC(withCaller(context.Background(), c), map[string]any{"id": 1, "method": "tools/list", "jsonrpc": "2.0"})
	for _, item := range out["result"].(map[string]any)["tools"].([]map[string]any) {
		if item["name"] == name {
			return item
		}
	}
	return nil
}

func TestKakaoDiscoveryAndAdmission(t *testing.T) {
	for _, name := range []string{kakaoShareRecipe} {
		t.Run(name, func(t *testing.T) {
			app, b := newScriptApp(t, nil)
			args := map[string]any{"to": "Sample", "text": "test message"}
			deny := func(c rpcCaller, code string) {
				t.Helper()
				if listedKakao(app, c, name) != nil {
					t.Fatalf("still listed while %s", code)
				}
				out, failed := callScriptTool(t, app, c, name, args)
				if !failed || out["error_code"] != code || out["outcome"] != outcomeNotSent {
					t.Fatalf("wanted %s, got %v", code, out["error_code"])
				}
				if len(b.list()) != 0 {
					t.Fatal("refusal must never call the phone")
				}
			}
			useMockRecipeHashes(app)
			_ = app.scripts.setRecipeSwitch(name, false)
			// The owner's switch is the only gate: off, nothing runs and nothing is asked.
			deny(fullCaller, "script_disabled")
			_ = app.scripts.setRecipeSwitch(name, true)
			deny(readCaller, "insufficient_scope")
			app.setPaused(true)
			deny(fullCaller, "paused")
			app.setPaused(false)
			req := httptest.NewRequest("POST", "/mcp", nil)
			req.Header.Set("Authorization", "Bearer "+tokenFor(app, "client_driver"))
			revoked, ok := app.authenticateBearer(req)
			if !ok || listedKakao(app, revoked, name) == nil {
				t.Fatal("fresh grant did not discover tool")
			}
			app.revokeClient(revoked.ClientID)
			deny(revoked, "revoked")
			tool := listedKakao(app, fullCaller, name)
			if tool == nil {
				t.Fatal("approved tool missing from refreshed list")
			}
			ann := tool["annotations"].(map[string]any)
			if ann["readOnlyHint"] != false || ann["idempotentHint"] != false || ann["openWorldHint"] != true || ann["destructiveHint"] != true {
				t.Fatal("missing side effect disclosure")
			}
			schema := tool["inputSchema"].(map[string]any)
			if schema["additionalProperties"] != false || len(schema["required"].([]string)) != 2 {
				t.Fatal("arguments must be closed and required")
			}
			out, failed := callScriptTool(t, app, fullCaller, name, args)
			if failed || out["ok"] != true || out["name"] != name || b.count("click") != 1 || out["outcome"] != outcomeSent {
				t.Fatal("approved script did not run once")
			}
			result := out["result"].(map[string]any)
			if len(result) != len(args) {
				t.Fatal("unexpected forwarded arguments")
			}
			for k, v := range args {
				if result[k] != v {
					t.Errorf("did not pass %s through", k)
				}
			}
		})
	}
}

func TestKakaoStrictArguments(t *testing.T) {
	app, b := newScriptApp(t, nil)
	installKakaoFixtures(t, app)
	name := kakaoShareRecipe
	reject := func(args map[string]any) {
		t.Helper()
		out, failed := callScriptTool(t, app, fullCaller, name, args)
		if !failed || out["error_code"] != "invalid_args" {
			t.Errorf("%s accepted invalid arguments %v", name, args)
		}
	}
	reject(map[string]any{"to": "Sample"})
	reject(map[string]any{"text": "hello"})
	for _, bad := range []any{nil, 0, false, "", "  ", strings.Repeat("a", 2001), strings.Repeat("😀", 1001)} {
		reject(map[string]any{"to": "Sample", "text": bad})
	}
	for _, bad := range []any{"", " x", "x ", nil, false, strings.Repeat("a", 101), "a,b", "a\nb"} {
		reject(map[string]any{"to": bad, "text": "hello"})
	}
	for _, key := range []string{"name", "code", "args", "self", "timeout_ms", "extra"} {
		reject(map[string]any{"to": "Sample", "text": "hello", key: "bad"})
	}
	if len(b.list()) != 0 {
		t.Fatal("invalid input touched phone")
	}
}

func TestKakaoLeaseAndGuard(t *testing.T) {
	app, b := newScriptApp(t, func(req bridgeRequest) any {
		if req.Action == "click" {
			return map[string]any{"outcome": outcomeNotSent, "error_code": "blocked_app", "error": "refused"}
		}
		return nil
	})
	installKakaoFixtures(t, app)
	other := rpcCaller{ClientID: "client_other", Scope: scopeFull}
	release, _, conflict := app.lease.acquire(other, "phone_click", screenControl)
	if conflict != nil {
		t.Fatal("lease setup failed")
	}
	args := map[string]any{"to": "Sample", "text": "hello"}
	out, failed := callScriptTool(t, app, fullCaller, kakaoShareRecipe, args)
	release()
	if !failed || out["error_code"] != "busy" || len(b.list()) != 0 {
		t.Fatal("lease bypassed")
	}
	out, failed = callScriptTool(t, app, other, kakaoShareRecipe, args)
	if !failed || out["error_code"] != "blocked_app" || b.count("click") != 1 {
		t.Fatal("protected-app refusal lost")
	}
}

func TestMethodInstrumentationIsAllowlisted(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	installKakaoFixtures(t, app)
	caller := rpcCaller{ClientID: "private-caller-value", Scope: scopeFull}
	done := captureOutput(t, "secret")
	for _, method := range []string{"initialize", "tools/list", "untrusted-method-value"} {
		app.handleRPC(withCaller(context.Background(), caller), map[string]any{"jsonrpc": "2.0", "id": "private-request-value", "method": method, "params": map[string]any{"x": "private-param-value"}})
	}
	callScriptTool(t, app, caller, kakaoShareRecipe, map[string]any{"to": "private-room-value", "text": "private-text-value"})
	log := strings.Join(done(), "\n")
	for _, method := range []string{"initialize", "tools/list", "tools/call"} {
		if strings.Count(log, "[MCP] method="+method) != 1 {
			t.Errorf("missing or duplicate method %s", method)
		}
	}
	if strings.Contains(log, "private-") || strings.Contains(log, "untrusted-method") {
		t.Fatal("unsafe logging")
	}
}

// When the share list has no such recipient, the result tells the agent it may
// open KakaoTalk itself and search (owner decision 2026-12-22).
func TestKakaoShareNotFoundSuggestsOpeningKakaoTalk(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	installKakaoFixtures(t, app)
	app.recipeCode = func(name string) string {
		return "return {status: 'recipient_not_found', sent: false}; // " + name + "\n"
	}
	for i, s := range app.recipes {
		if s.Name == kakaoShareRecipe {
			app.recipes[i].SHA256 = codeHash(app.recipeCode(s.Name))
		}
	}
	out, _ := callScriptTool(t, app, fullCaller, kakaoShareRecipe, map[string]any{"to": "Nobody", "text": "hi"})
	result, _ := out["result"].(map[string]any)
	if hint, _ := result["hint"].(string); !strings.Contains(hint, "open KakaoTalk") {
		t.Fatalf("no hint to open KakaoTalk: %v", out)
	}
}

// A stop the recipe cannot catch (time limit, cancelled request, unknown
// outcome) leaves KakaoTalk's share screen open: the app closes it.
func TestKakaoShareScreenIsClosedAfterAnAbort(t *testing.T) {
	run := func(t *testing.T, code string, sheets int, during func(app *App)) (map[string]any, *scriptBridge) {
		var app *App
		left := sheets
		app, b := newScriptApp(t, func(req bridgeRequest) any {
			switch req.Action {
			case "find":
				n := 0
				if left > 0 {
					n = 1
				}
				return map[string]any{"package": "com.kakao.talk", "count": n, "matches": []any{}}
			case "global_action":
				left--
			case "click":
				if during != nil {
					during(app)
				}
				return map[string]any{"outcome": outcomeUnknown, "error_code": "action_timeout", "error": "?"}
			}
			return nil
		})
		installKakaoFixtures(t, app)
		app.recipeCode = func(string) string { return code }
		for i, s := range app.recipes {
			if s.Name == kakaoShareRecipe {
				app.recipes[i].SHA256 = codeHash(code)
			}
		}
		out, _ := callScriptTool(t, app, fullCaller, kakaoShareRecipe, map[string]any{"to": "Sample", "text": "hi"})
		return out, b
	}
	out, b := run(t, `click("A"); return 1;`, 2, nil)
	if out["error_code"] != "action_timeout" || out["outcome"] != outcomeUnknown {
		t.Fatalf("the recipe's own end must be reported: %v", out)
	}
	if n := b.count("global_action"); n != 3 { // two Backs close it, then Home
		t.Fatalf("%d global actions, want Back, Back, Home", n)
	}
	if b.count("click") != 1 {
		t.Fatal("closing must never tap")
	}
	// The owner's Pause and Revoke stop every input, this one too.
	for name, during := range map[string]func(*App){
		"paused":  func(a *App) { a.setPaused(true) },
		"revoked": func(a *App) { a.cancelRuns("") },
	} {
		if _, b := run(t, `click("A"); return 1;`, 2, during); b.count("global_action") != 0 {
			t.Errorf("%s: the phone was still operated", name)
		}
	}
	// A run that ended by itself, or never reached the phone, is left alone.
	for _, code := range []string{`return {status: "sent"};`, `throw new Error("x");`} {
		if _, b := run(t, code, 1, nil); b.count("global_action") != 0 {
			t.Errorf("%s: closed again", code)
		}
	}
}
