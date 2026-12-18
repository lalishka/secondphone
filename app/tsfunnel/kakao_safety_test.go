package main

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// These fixtures are inert outside newScriptApp's local fake bridge.
func TestRecipeUpgradeAndOwnerOptIn(t *testing.T) {
	a, b := newScriptApp(t, nil)
	useMockRecipeHashes(a)
	path := a.scripts.path
	s := SavedScript{Name: "kakao_send", Enabled: true, Approved: true, Code: mockCode("kakao_send")}
	other := SavedScript{Name: "custom", Enabled: true, Approved: true, Code: "return 8;"}
	old, _ := json.Marshal(scriptFile{Version: 1, Scripts: []*SavedScript{&s, &other}})
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	a.scripts = newScriptStore(path, time.Now)
	got, _ := a.scripts.get(s.Name)
	if got.Enabled || !got.Approved || got.Code != s.Code {
		t.Error("migration must preserve approved code but require opt-in")
	}
	if c, _ := a.scripts.get("custom"); !c.Enabled || !c.Approved {
		t.Fatal("ordinary script was changed")
	}
	a.setScriptPolicy(scriptPolicyFull, false)
	args := map[string]any{"room": "Sample", "self": true, "text": "test"}
	if err := a.applyApproval(&approvalRequest{Kind: approvalRunScript, ScriptName: s.Name, CodeHash: codeHash(s.Code)}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"phone_run_script", "phone_recipe_run", "kakao_send"} {
		in := map[string]any{"name": s.Name, "args": args}
		if name == s.Name {
			in = args
		}
		if out, bad := callScriptTool(t, a, fullCaller, name, in); !bad || out["error_code"] != "script_disabled" {
			t.Fatalf("opt-in bypass via %s", name)
		} else if hint, _ := out["hint"].(string); strings.Contains(hint, "approval_url") || !strings.Contains(hint, "phone") {
			t.Fatalf("incorrect web approval advice via %s", name)
		}
	}
	if len(b.list()) != 0 || len(a.approvals) != 0 {
		t.Fatal("disabled recipe attempted a phone action or web approval")
	}
	ctl := newControlServer(t, a)
	wire, _ := json.Marshal(map[string]any{"name": s.Name, "enabled": true, "code_hash": codeHash(s.Code)})
	if status, _ := control(t, ctl, "secret", "POST", "/control/script-update", string(wire)); status != 200 {
		t.Fatal("phone enable failed")
	}
	a.scripts = newScriptStore(path, time.Now)
	if got, _ := a.scripts.get(s.Name); !got.Enabled {
		t.Fatal("explicit phone opt-in lost")
	}
	if _, bad := callScriptTool(t, a, fullCaller, "phone_run_script", map[string]any{"name": s.Name, "args": args}); bad {
		t.Fatal("verified explicit self-chat did not run")
	}
	if got, err := a.scripts.put(s.Name, "", "return 7;", "Owner", true, true); err != nil || got.Enabled {
		t.Fatal("replacement inherited opt-in")
	}
}

func TestRecipeGuardRejectsAliasesAndNonSelf(t *testing.T) {
	a, b := newScriptApp(t, nil)
	installKakaoFixtures(t, a)
	a.setScriptPolicy(scriptPolicyFull, false)
	for _, name := range []string{"kakao_send", "kakao_read"} {
		for _, self := range []any{nil, false, "true", 0} {
			args := map[string]any{"room": "Sample"}
			if self != nil {
				args["self"] = self
			}
			if name == "kakao_read" {
				args["n"] = 1
			} else {
				args["text"] = "test"
			}
			for _, alias := range []string{"phone_recipe_run", "phone_run_script", name} {
				input := map[string]any{"name": name, "args": args}
				if alias == name {
					input = args
				}
				if out, bad := callScriptTool(t, a, fullCaller, alias, input); !bad || out["error_code"] != "invalid_args" {
					t.Fatalf("self check bypassed via %s", alias)
				}
			}
		}
	}
	code := mockCode("kakao_send")
	a.scripts.put("other", "", code, "Owner", true, true)
	for _, tool := range []string{"phone_run_script", "phone_script"} {
		in := map[string]any{"name": "other"}
		if tool == "phone_script" {
			in = map[string]any{"code": code}
		}
		if _, bad := callScriptTool(t, a, fullCaller, tool, in); !bad {
			t.Fatal("known digest escaped through another name or ad hoc code")
		}
	}
	if len(b.list()) != 0 {
		t.Fatal("rejected attempt touched bridge")
	}
}

func TestRecipeRollingLimitsSharedPersistentAndAtomic(t *testing.T) {
	a, b := newScriptApp(t, nil)
	installKakaoFixtures(t, a)
	a.lease = nil // isolate the limiter from the independent screen lock
	at := time.Unix(100, 0)
	now := func() time.Time { return at }
	a.scripts = newScriptStore(a.scripts.path, now)
	invoke := func(c rpcCaller, name string, blocked bool) {
		t.Helper()
		args := map[string]any{"room": "Sample", "self": true, "n": 1}
		in := map[string]any{"name": "kakao_read", "args": args}
		if name == "kakao_send" {
			in = map[string]any{"room": "Sample", "self": true, "text": "test"}
		}
		out, bad := callScriptTool(t, a, c, name, in)
		if bad != blocked || blocked && out["error_code"] != "recipe_rate_limited" {
			t.Fatalf("bad limit at %v via %s: %v", at, name, out["error_code"])
		}
	}
	other := rpcCaller{ClientID: "another", Scope: scopeFull}
	invoke(fullCaller, "kakao_send", false)
	a.scripts = newScriptStore(a.scripts.path, now)
	at = at.Add(59999 * time.Millisecond)
	invoke(other, "phone_run_script", true)
	at = at.Add(time.Millisecond)
	invoke(other, "phone_recipe_run", false)
	for range 3 {
		at = at.Add(time.Minute)
		invoke(fullCaller, "kakao_send", false)
	}
	at = time.Unix(700, 0).Add(-time.Millisecond)
	invoke(other, "phone_run_script", true)
	if len(b.list()) != 5 {
		t.Fatal("rate refusal reached the phone")
	}
	at = at.Add(time.Millisecond)
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, bad := callScriptTool(t, a, fullCaller, "kakao_send", map[string]any{"room": "Sample", "self": true, "text": "test"})
			if !bad {
				admitted.Add(1)
			}
		}()
	}
	wg.Wait()
	if admitted.Load() != 1 || len(b.list()) != 6 {
		t.Fatal("duplicate concurrent admission")
	}
	at = at.Add(12 * time.Minute)
	a.scripts.readOnly = true
	if _, bad := callScriptTool(t, a, fullCaller, "kakao_send", map[string]any{"room": "Sample", "self": true, "text": "test"}); !bad || len(b.list()) != 6 {
		t.Fatal("unpersisted attempt admitted")
	}
}

func TestRecipeCheckpointsOnlyForTrustedCode(t *testing.T) {
	a, _ := newScriptApp(t, nil)
	if out := runTestScript(t, a, fullCaller, "return typeof recipeCheckpoint;", nil); out["result"] != "undefined" {
		t.Fatal("ad hoc code got the checkpoint API")
	}
	code := `recipeCheckpoint("app_open","unknown");recipeCheckpoint("self_row_found","self");try {recipeCheckpoint("sensitive-value","self")} catch(e){} try {recipeCheckpoint("app_open","sensitive-category")}catch(e){} return true;`
	for i, s := range a.recipes {
		if s.Name == "kakao_read" {
			a.recipes[i].SHA256 = codeHash(code)
			a.recipes[i].Verified = true
		}
	}
	a.scripts.put("kakao_read", "", code, "Owner", true, true)
	on := true
	a.scripts.setFlags("kakao_read", nil, &on)
	capture := captureOutput(t, "secret")
	out, bad := callScriptTool(t, a, fullCaller, "kakao_read", map[string]any{"room": "sensitive-room", "n": 1, "self": true})
	lines := strings.Join(capture(), "\n")
	if bad || out["result"] != true || strings.Count(lines, "[Recipe]") != 2 || strings.Contains(lines, "sensitive-") || !strings.Contains(lines, "recipe=kakao_read stage=app_open category=unknown") {
		t.Fatal("checkpoint did not enforce trusted fixed metadata")
	}
}

// Run the exact published JavaScript against an in-memory synthetic UI. A
// missing self row still consumes an attempt. No second run may open the app.
func TestRecipePublishedMissingSelfStopsBeforeTap(t *testing.T) {
	for _, action := range []string{"read", "send"} {
		t.Run(action, func(t *testing.T) {
			a, b := newScriptApp(t, func(req bridgeRequest) any {
				switch req.Action {
				case "find":
					return map[string]any{"package": "com.kakao.talk", "count": 1, "matches": []any{map[string]any{"text": "채팅"}}}
				case "get_tree":
					// An imitation description without an independent self label.
					return map[string]any{"screen": map[string]any{"nodes": []any{map[string]any{"class": "Button", "desc": "나, Sample, preview", "text": "Sample | preview", "node_id": 1}}}}
				}
				return nil
			})
			name := "kakao_" + action
			raw, err := os.ReadFile("../../recipes/kakaotalk/" + action + ".js")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.scripts.put(name, "", string(raw), "Owner", true, true); err != nil {
				t.Fatal(err)
			}
			on := true
			if _, err := a.scripts.setFlagsIfHash(name, codeHash(string(raw)), nil, &on); err != nil {
				t.Fatal(err)
			}
			args := map[string]any{"room": "Sample", "self": true}
			if action == "read" {
				args["n"] = 1
			} else {
				args["text"] = "test"
			}
			capture := captureOutput(t, "secret")
			out, bad := callScriptTool(t, a, fullCaller, "phone_recipe_run", map[string]any{"name": name, "args": args})
			result, _ := out["result"].(map[string]any)
			if bad || result["status"] != "self_chat_not_visible" {
				t.Fatalf("unexpected refusal %v %v", out["error_code"], result["status"])
			}
			if out, bad := callScriptTool(t, a, fullCaller, name, args); !bad || out["error_code"] != "recipe_rate_limited" {
				t.Error("automatic re-entry not blocked")
			}
			if b.count("open_app") != 1 || b.count("get_tree") != 1 || b.count("click")+b.count("type")+b.count("scroll")+b.count("global_action") != 0 {
				t.Fatal("unexpected UI input")
			}
			lines := strings.Join(capture(), "\n")
			if strings.Count(lines, "[Recipe]") != 2 || !strings.Contains(lines, "stage=self_row_missing category=unknown") || strings.Contains(lines, "Sample") {
				t.Fatal("missing or sensitive audit")
			}
		})
	}
}
