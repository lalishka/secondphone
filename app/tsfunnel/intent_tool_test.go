package main

import (
	"context"
	"strings"
	"testing"
)

const intentScript = `intent({action: "android.intent.action.SEND", package: "com.example.notes",
	type: "text/plain", text: "hi", return_tree: false}); return 1;`

func intentCalls(b *scriptBridge) []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	for i, a := range b.actions {
		if a == "intent" {
			out = append(out, b.params[i])
		}
	}
	return out
}

// A script can never claim to be a recipe: only the runner that admitted a
// hash-matched, opted-in KakaoTalk recipe names it on the call to the phone.
func TestScriptIntentNeverCarriesACallerRecipe(t *testing.T) {
	app, b := newScriptApp(t, nil)
	out := runTestScript(t, app, fullCaller, intentScript, nil)
	if out["ok"] != true {
		t.Fatalf("script failed: %v", out)
	}
	calls := intentCalls(b)
	if len(calls) != 1 {
		t.Fatalf("got %d intent calls, want 1", len(calls))
	}
	if _, has := calls[0]["recipe"]; has {
		t.Fatalf("a plain script passed recipe to the phone: %v", calls[0])
	}
	if calls[0]["action"] != "android.intent.action.SEND" || calls[0]["package"] != "com.example.notes" {
		t.Fatalf("intent call = %v", calls[0])
	}
}

func TestScriptIntentRecipeComesFromTheRunner(t *testing.T) {
	app, b := newScriptApp(t, nil)
	res := app.runScript(context.Background(), scriptOptions{Recipe: "kakao_share_send",
		Code: `intent({action: "android.intent.action.SEND", package: "com.kakao.talk", type: "text/plain",
			text: "hi", return_tree: false}); return 1;`,
		Caller: fullCaller, Control: true})
	if res["ok"] != true {
		t.Fatalf("script failed: %v", res)
	}
	calls := intentCalls(b)
	if len(calls) != 1 || calls[0]["recipe"] != "kakao_share_send" {
		t.Fatalf("recipe not set by the runner: %v", calls)
	}

	app2, b2 := newScriptApp(t, nil)
	res = app2.runScript(context.Background(), scriptOptions{Recipe: "kakao_send", Code: intentScript,
		Caller: fullCaller, Control: true})
	if res["ok"] != true {
		t.Fatalf("script failed: %v", res)
	}
	// Another Kakao recipe is named too; the phone takes a share only from kakao_share_send.
	if calls := intentCalls(b2); len(calls) != 1 || calls[0]["recipe"] != "kakao_send" {
		t.Fatalf("the runner's recipe is not named: %v", calls)
	}
}

func TestScriptIntentNeedsControl(t *testing.T) {
	app, b := newScriptApp(t, nil)
	out := runTestScript(t, app, readCaller, intentScript, nil)
	if out["ok"] == true || len(intentCalls(b)) != 0 {
		t.Fatalf("a read-only caller started an intent: %v", out)
	}
}

func TestKakaoShareSendIsAKakaoRecipe(t *testing.T) {
	if !isKakaoRecipe("kakao_share_send") {
		t.Fatal("kakao_share_send must share the KakaoTalk opt-in and approval gate")
	}
}

func TestValidateKakaoShareArgs(t *testing.T) {
	good := map[string]any{"to": "Kim", "text": "[test] hello"}
	if msg := validateKakaoArgs("kakao_share_send", good); msg != "" {
		t.Fatalf("good args refused: %s", msg)
	}
	long := make([]rune, 2001)
	for i := range long {
		long[i] = 'a'
	}
	bad := []map[string]any{
		{"text": "hi"},
		{"to": "", "text": "hi"},
		{"to": " Kim", "text": "hi"},
		{"to": "Kim", "text": "  "},
		{"to": "Kim"},
		{"to": "Kim", "text": string(long)},
		{"to": 3, "text": "hi"},
		{"to": "Kim,Lee", "text": "hi"},
	}
	for _, args := range bad {
		if validateKakaoArgs("kakao_share_send", args) == "" {
			t.Errorf("bad args accepted: %v", args)
		}
	}
}

// L1: no tool call names a recipe, whether it comes straight or through a hub;
// the phone is never asked.
func TestToolCallsNeverCarryARecipe(t *testing.T) {
	asked := 0
	app := newBridgeApp(t, func(req bridgeRequest) any { asked++; return map[string]any{"outcome": "sent"} })
	calls := map[string]map[string]any{
		"phone_intent":   {"action": "android.intent.action.SEND", "package": "com.kakao.talk", "type": "text/plain", "text": "hi", "recipe": "kakao_share_send"},
		"phone_open_app": {"app": "com.kakao.talk", "recipe": "kakao_send"},
		"phone_open_url": {"url": "kakaotalk://main", "allow_deep_link": true, "recipe": "kakao_read"},
	}
	callers := []rpcCaller{
		{ClientID: "c1", Scope: scopeFull},
		{ClientID: "hub-1-client", HubID: "hub-1", Scope: scopeControl},
	}
	for _, caller := range callers {
		for name, args := range calls {
			text, isErr := callTool(t, app, withCaller(context.Background(), caller), name, args)
			if !isErr || !strings.Contains(text, "recipe") {
				t.Errorf("%s via hub=%v took a recipe: %s", name, caller.viaHub(), text)
			}
		}
	}
	if asked != 0 {
		t.Fatalf("the phone was asked %d times", asked)
	}
}

func TestScriptOpenAppAndUrlCarryOnlyTheRunnersRecipe(t *testing.T) {
	code := `openApp("com.kakao.talk", {return_tree: false});
		openUrl("https://example.com/", {return_tree: false}); return 1;`
	app, b := newScriptApp(t, nil)
	if out := runTestScript(t, app, fullCaller, code, nil); out["ok"] != true {
		t.Fatalf("script failed: %v", out)
	}
	b.mu.Lock()
	for i, a := range b.actions {
		if (a == "open_app" || a == "open_url") && b.params[i]["recipe"] != nil {
			t.Errorf("a plain script passed recipe on %s: %v", a, b.params[i])
		}
	}
	b.mu.Unlock()

	app2, b2 := newScriptApp(t, nil)
	res := app2.runScript(context.Background(), scriptOptions{Recipe: "kakao_read", Code: code, Caller: fullCaller, Control: true})
	if res["ok"] != true {
		t.Fatalf("script failed: %v", res)
	}
	b2.mu.Lock()
	defer b2.mu.Unlock()
	n := 0
	for i, a := range b2.actions {
		if a == "open_app" || a == "open_url" {
			n++
			if b2.params[i]["recipe"] != "kakao_read" {
				t.Errorf("%s did not name the runner's recipe: %v", a, b2.params[i])
			}
		}
	}
	if n != 2 {
		t.Fatalf("got %d opens, want 2", n)
	}
}

// F-05/F8: phone_intent's VIEW data is checked for the phone's own pages the
// way open_url is, before the phone is asked.
func TestIntentToOwnHostIsRefused(t *testing.T) {
	app, b := newScriptApp(t, nil)
	app.publicBase = "https://phone.example.ts.net"
	for _, u := range []string{
		"https://phone.example.ts.net/manage",
		"https:\\\\phone.example.ts.net\\manage",
		"https://phone.example.ts.net\\@example.com/approve",
	} {
		out, isError := callScriptTool(t, app, fullCaller, "phone_intent", map[string]any{
			"action": "android.intent.action.VIEW", "package": "com.android.chrome", "data": u})
		if !isError || out["error_code"] != "protected_ui" || out["outcome"] != outcomeNotSent {
			t.Errorf("intent %q = %v", u, out)
		}
	}
	if n := b.count("intent"); n != 0 {
		t.Fatalf("the phone was asked to open its own pages %d times", n)
	}
	if out, isError := callScriptTool(t, app, fullCaller, "phone_intent", map[string]any{
		"action": "android.intent.action.VIEW", "package": "com.android.chrome", "data": "https://example.com/"}); isError {
		t.Errorf("intent example.com = %v", out)
	}
}

// A script that claims a recipe on any open or intent step is stopped before the phone is asked.
func TestScriptCannotClaimARecipe(t *testing.T) {
	for _, code := range []string{
		`openApp("com.kakao.talk", {recipe: "kakao_send", return_tree: false}); return 1;`,
		`openUrl("kakaotalk://main", {allow_deep_link: true, recipe: "kakao_send", return_tree: false}); return 1;`,
		`intent({action: "android.intent.action.SEND", package: "com.kakao.talk", type: "text/plain", text: "hi", recipe: "kakao_share_send"}); return 1;`,
	} {
		app, b := newScriptApp(t, nil)
		res := app.runScript(context.Background(), scriptOptions{Recipe: "kakao_share_send", Code: code, Caller: fullCaller, Control: true})
		if res["ok"] == true || b.count("open_app")+b.count("open_url")+b.count("intent") != 0 {
			t.Errorf("script claiming a recipe ran: %s -> %v (%v)", code, res, b.actions)
		}
	}
}
