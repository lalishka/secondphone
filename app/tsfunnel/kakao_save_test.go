package main

import "testing"

// A KakaoTalk recipe can be saved, but only as itself and only with the
// owner's approval: never under another name, never as retired code, and
// never by the full scripting policy alone.
func TestKakaoRecipeSavesOnlyAsItselfWithTheOwner(t *testing.T) {
	for _, pol := range []string{scriptPolicyRunApproveSave, scriptPolicyFull} {
		t.Run(pol, func(t *testing.T) {
			app, _ := newScriptApp(t, nil)
			useMockRecipeHashes(app)
			app.setScriptPolicy(pol, false)
			code := mockCode(kakaoShareRecipe)
			save := func(name, code string) map[string]any {
				out, _ := callScriptTool(t, app, fullCaller, "phone_scripts",
					map[string]any{"action": "save", "name": name, "code": code})
				return out
			}
			if out := save("share_copy", code); out["error_code"] != "recipe_unverified" {
				t.Fatalf("saved under another name: %v", out)
			}
			out := save(kakaoShareRecipe, code)
			if out["error_code"] != "script_policy_blocked" || out["approval_url"] == nil {
				t.Fatalf("wanted the owner's approval, got %v", out)
			}
			if _, ok := app.scripts.get(kakaoShareRecipe); ok {
				t.Fatal("saved without the owner")
			}
		})
	}
}
