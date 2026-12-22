package main

import "testing"

func saveScript(t *testing.T, app *App, name, code string) map[string]any {
	t.Helper()
	out, _ := callScriptTool(t, app, fullCaller, "phone_scripts",
		map[string]any{"action": "save", "name": name, "code": code})
	return out
}

// A released KakaoTalk send recipe, saved as itself, is on at once under
// every policy but off: no approval page and no switch on the phone.
func TestKakaoSendRecipesInstallSwitchedOn(t *testing.T) {
	for _, pol := range []string{scriptPolicySavedOnly, scriptPolicyRunApproveSave, scriptPolicyFull} {
		for _, name := range []string{"kakao_send", kakaoShareRecipe} {
			t.Run(pol+"/"+name, func(t *testing.T) {
				app, _ := newScriptApp(t, nil)
				useMockRecipeHashes(app)
				app.setScriptPolicy(pol, false)
				if out := saveScript(t, app, name, mockCode(name)); out["saved"] != true {
					t.Fatalf("not saved: %v", out)
				}
				s, ok := app.scripts.get(name)
				if !ok || !s.Approved || !s.Enabled || !s.KakaoOptIn || len(app.approvals) != 0 {
					t.Fatalf("not on at once: %+v", s)
				}
				if listedKakao(app, fullCaller, name) == nil {
					t.Fatal("tool not offered")
				}
			})
		}
	}
}

// The owner's switch wins: a send recipe switched off stays off when saved again.
func TestKakaoSendRecipeStaysOffWhenTheOwnerSwitchedItOff(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	useMockRecipeHashes(app)
	code := mockCode(kakaoShareRecipe)
	saveScript(t, app, kakaoShareRecipe, code)
	off := false
	if _, err := app.scripts.setFlags(kakaoShareRecipe, nil, &off); err != nil {
		t.Fatal(err)
	}
	if out := saveScript(t, app, kakaoShareRecipe, code); out["saved"] != true {
		t.Fatalf("not saved: %v", out)
	}
	if s, _ := app.scripts.get(kakaoShareRecipe); s.Enabled || s.KakaoOptIn {
		t.Fatal("saving again switched it back on")
	}
	on := true
	app.scripts.setFlags(kakaoShareRecipe, nil, &on)
	if s, _ := app.scripts.get(kakaoShareRecipe); !s.Enabled || !s.KakaoOptIn {
		t.Fatal("owner could not switch it back on")
	}
}

// Reading chats, other code and other names keep their gates.
func TestKakaoOtherRecipesKeepTheirGates(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	useMockRecipeHashes(app)
	if out := saveScript(t, app, "share_copy", mockCode(kakaoShareRecipe)); out["error_code"] != "recipe_unverified" {
		t.Fatalf("saved under another name: %v", out)
	}
	out := saveScript(t, app, "kakao_read", mockCode("kakao_read"))
	if out["error_code"] != "script_policy_blocked" || out["approval_url"] == nil {
		t.Fatalf("kakao_read must still ask the owner: %v", out)
	}
	app.setPaused(true)
	if out := saveScript(t, app, "kakao_send", mockCode("kakao_send")); out["error_code"] != "paused" {
		t.Fatalf("saved while paused: %v", out)
	}
}

// kakao_share_send v1 could send a share sheet left open with an older text
// (2026-12-22): a saved copy never runs again.
func TestShareRecipeV1IsRetired(t *testing.T) {
	if !retiredKakaoDigest("aeb904369db5ddb9e7063a0ce5ea4af04eae82516569947552204c23b678066e") {
		t.Fatal("kakao_share_send v1 is still trusted")
	}
}
