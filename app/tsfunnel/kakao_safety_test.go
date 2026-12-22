package main

import (
	"strings"
	"testing"
)

// The recipe's code runs only as the recipe: not saved under another name,
// not as ad hoc code.
func TestRecipeCodeRunsOnlyAsTheRecipe(t *testing.T) {
	a, b := newScriptApp(t, nil)
	installKakaoFixtures(t, a)
	code := mockCode(kakaoShareRecipe)
	a.scripts.put("other", "", code, "Owner", true, true)
	for _, tool := range []string{"phone_run_script", "phone_script"} {
		in := map[string]any{"name": "other"}
		if tool == "phone_script" {
			in = map[string]any{"code": code}
		}
		if out, bad := callScriptTool(t, a, fullCaller, tool, in); !bad || out["error_code"] != "built_in_recipe" {
			t.Fatalf("recipe code escaped through %s: %v", tool, out)
		}
	}
	if len(b.list()) != 0 {
		t.Fatal("rejected attempt touched bridge")
	}
}

func TestRecipeCheckpointsOnlyForTrustedCode(t *testing.T) {
	a, _ := newScriptApp(t, nil)
	if out := runTestScript(t, a, fullCaller, "return typeof recipeCheckpoint;", nil); out["result"] != "undefined" {
		t.Fatal("ad hoc code got the checkpoint API")
	}
	code := `recipeCheckpoint("app_open","unknown");recipeCheckpoint("self_row_found","self");try {recipeCheckpoint("sensitive-value","self")} catch(e){} try {recipeCheckpoint("app_open","sensitive-category")}catch(e){} return true;`
	for i, s := range a.recipes {
		if s.Name == kakaoShareRecipe {
			a.recipes[i].SHA256 = codeHash(code)
		}
	}
	a.recipeCode = func(string) string { return code }
	if err := a.scripts.setRecipeSwitch(kakaoShareRecipe, true); err != nil {
		t.Fatal(err)
	}
	capture := captureOutput(t, "secret")
	out, bad := callScriptTool(t, a, fullCaller, kakaoShareRecipe, map[string]any{"to": "sensitive-room", "text": "sensitive-text"})
	lines := strings.Join(capture(), "\n")
	if bad || out["result"] != true || strings.Count(lines, "[Recipe]") != 2 || strings.Contains(lines, "sensitive-") || !strings.Contains(lines, "recipe=kakao_share_send stage=app_open category=unknown") {
		t.Fatal("checkpoint did not enforce trusted fixed metadata")
	}
}
