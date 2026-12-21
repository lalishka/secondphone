package main

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

// Only a synthetic bridge and per-test digests, never KakaoTalk itself.
func mockCode(name string) string { return "click(\"A\"); return args; // " + name + "\n" }
func useMockRecipeHashes(a *App) {
	for i, s := range a.recipes {
		if strings.HasPrefix(s.Name, "kakao_") {
			a.recipes[i].SHA256 = codeHash(mockCode(s.Name))
			a.recipes[i].Verified = true
		}
	}
}

func installKakaoFixtures(t *testing.T, a *App) {
	useMockRecipeHashes(a)
	t.Helper()
	for _, name := range []string{"kakao_send", "kakao_read", "kakao_share_send"} {
		if _, err := a.scripts.put(name, "", mockCode(name), "Owner", true, true); err != nil {
			t.Fatal(err)
		}
		on := true
		if _, err := a.scripts.setFlags(name, nil, &on); err != nil {
			t.Fatal(err)
		}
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
	for _, name := range []string{"kakao_send", "kakao_read"} {
		t.Run(name, func(t *testing.T) {
			app, b := newScriptApp(t, nil)
			args := map[string]any{"room": "Sample", "self": true}
			if name == "kakao_send" {
				args["text"] = "test message"
			} else {
				args["n"] = float64(4)
			}
			deny := func(c rpcCaller, code string) {
				t.Helper()
				if listedKakao(app, c, name) != nil {
					t.Fatalf("still listed while %s", code)
				}
				out, failed := callScriptTool(t, app, c, name, args)
				if !failed || out["error_code"] != code || out["outcome"] != outcomeNotSent {
					t.Fatalf("wanted %s, got %v", code, out["error_code"])
				}
				if len(b.list()) != 0 || len(app.approvals) != 0 {
					t.Fatal("refusal must never call the phone or open an approval")
				}
			}
			deny(fullCaller, "script_not_found")
			useMockRecipeHashes(app)
			if _, err := app.scripts.put(name, "", mockCode(name), "Owner", false, true); err != nil {
				t.Fatal(err)
			}
			app.setScriptPolicy(scriptPolicyFull, false)
			on, off := true, false
			app.scripts.setFlags(name, nil, &on)
			deny(fullCaller, "script_not_approved")
			app.scripts.setFlags(name, &on, &off)
			deny(fullCaller, "script_disabled")
			app.scripts.setFlags(name, nil, &on)
			app.setScriptPolicy(scriptPolicyOff, true)
			deny(fullCaller, "script_policy_blocked")
			app.setScriptPolicy(scriptPolicySavedOnly, true)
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
			for _, other := range []string{"kakao_send", "kakao_read"} {
				if other != name && listedKakao(app, fullCaller, other) != nil {
					t.Fatal("uninstalled sibling was listed")
				}
			}
			ann := tool["annotations"].(map[string]any)
			if ann["readOnlyHint"] != false || ann["idempotentHint"] != false || ann["openWorldHint"] != true || ann["destructiveHint"] != true {
				t.Fatal("missing side effect disclosure")
			}
			if name == "kakao_read" && !strings.Contains(tool["description"].(string), "marks") {
				t.Fatal("must disclose read receipt")
			}
			schema := tool["inputSchema"].(map[string]any)
			if schema["additionalProperties"] != false || len(schema["required"].([]string)) != 3 {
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
			saved, _ := app.scripts.get(name)
			if saved.RunCount != 1 {
				t.Fatal("run history missing")
			}
		})
	}
}

func TestKakaoRechecksApprovalAtLeaseAdmission(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	installKakaoFixtures(t, app)
	saved, _ := app.scripts.get("kakao_send")
	off := false
	app.scripts.setFlags(saved.Name, nil, &off)
	if app.scripts.recordApprovedRun(saved) == nil {
		t.Fatal("admitted disabled code")
	}
	if _, err := app.scripts.put(saved.Name, "", "return 2;", "Owner", true, true); err != nil {
		t.Fatal(err)
	}
	if app.scripts.recordApprovedRun(saved) == nil {
		t.Fatal("admitted stale code")
	}
	now, _ := app.scripts.get(saved.Name)
	if now.RunCount != 0 {
		t.Fatal("counted an unadmitted run")
	}
}

func TestKakaoStrictArguments(t *testing.T) {
	app, b := newScriptApp(t, nil)
	installKakaoFixtures(t, app)
	for _, name := range []string{"kakao_send", "kakao_read"} {
		value := "text"
		var valid any = "hello"
		invalid := []any{nil, 0, false, "", "  ", strings.Repeat("a", 2001), strings.Repeat("😀", 1001)}
		if name == "kakao_read" {
			value = "n"
			valid = 1
			invalid = []any{nil, "5", true, 0, -1, 51, 1.5}
		}
		reject := func(args map[string]any) {
			t.Helper()
			out, failed := callScriptTool(t, app, fullCaller, name, args)
			if !failed || out["error_code"] != "invalid_args" {
				t.Errorf("%s accepted invalid arguments", name)
			}
		}
		reject(map[string]any{"room": "Sample"})
		reject(map[string]any{value: valid})
		for _, bad := range invalid {
			reject(map[string]any{"room": "Sample", value: bad, "self": true})
		}
		for _, bad := range []any{"", " x", "x ", nil, false, strings.Repeat("a", 101)} {
			reject(map[string]any{"room": bad, value: valid, "self": true})
		}
		for _, bad := range []any{"true", nil, 0} {
			reject(map[string]any{"room": "Sample", value: valid, "self": bad})
		}
		for _, key := range []string{"name", "code", "args", "approval_id", "timeout_ms", "extra"} {
			reject(map[string]any{"room": "Sample", value: valid, key: "bad", "self": true})
		}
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
	args := map[string]any{"room": "Sample", "n": 1, "self": true}
	out, failed := callScriptTool(t, app, fullCaller, "kakao_read", args)
	release()
	if !failed || out["error_code"] != "busy" || len(b.list()) != 0 {
		t.Fatal("lease bypassed")
	}
	out, failed = callScriptTool(t, app, other, "kakao_read", args)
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
	callScriptTool(t, app, caller, "kakao_send", map[string]any{"room": "private-room-value", "text": "private-text-value", "self": true})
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
