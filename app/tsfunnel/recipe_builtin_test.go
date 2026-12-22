package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Built-in recipes (owner decision 2026-12-22): the app runs the recipe code
// it ships. Nothing is saved, approved or matched on the phone; the owner's
// one switch per recipe is all there is.

func TestBuiltinRecipeRunsWithNothingSaved(t *testing.T) {
	app, b := newScriptApp(t, nil)
	if app.scripts.count() != 0 {
		t.Fatal("fixture")
	}
	out, bad := callScriptTool(t, app, fullCaller, "phone_recipe_run", map[string]any{"name": "notification_summary", "args": map[string]any{}})
	if bad || out["ok"] != true || len(b.list()) == 0 {
		t.Fatalf("built-in recipe did not run: %v", out)
	}
	if app.scripts.count() != 0 {
		t.Fatal("running a recipe saved a copy")
	}
}

func TestRecipeSwitchIsTheOwnersOnlyGate(t *testing.T) {
	app, b := newScriptApp(t, nil)
	useMockRecipeHashes(app)
	args := map[string]any{"to": "나에게", "text": "x"}
	// Sending recipes are on until the owner switches them off.
	if listedKakao(app, fullCaller, kakaoShareRecipe) == nil {
		t.Fatal("send recipe not offered by default")
	}
	ctl := newControlServer(t, app)
	off, _ := json.Marshal(map[string]any{"name": kakaoShareRecipe, "enabled": false, "code_hash": codeHash(mockCode(kakaoShareRecipe))})
	if status, _ := control(t, ctl, "secret", "POST", "/control/script-update", string(off)); status != 200 {
		t.Fatal("owner could not switch the recipe off")
	}
	if listedKakao(app, fullCaller, kakaoShareRecipe) != nil {
		t.Fatal("switched-off recipe still offered")
	}
	out, bad := callScriptTool(t, app, fullCaller, kakaoShareRecipe, args)
	if !bad || out["error_code"] != "script_disabled" || out["outcome"] != outcomeNotSent || len(b.list()) != 0 {
		t.Fatalf("switched-off recipe ran or asked for approval: %v", out)
	}
	// The switch survives a restart, like the app update that restarts it.
	again := newApp(filepath.Dir(app.statePath), "http://127.0.0.1:1/rpc", "secret")
	if again.recipeOn(kakaoShareRecipe) {
		t.Fatal("owner's off lost on restart")
	}
}

func TestRecipeListIsJustWhatToCall(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	out, _ := callScriptTool(t, app, fullCaller, "phone_recipes", map[string]any{})
	raw, _ := json.Marshal(out["recipes"])
	for _, gone := range []string{"mock_only", "installed_match", "verified", "revision", "verification_note", "default_enabled"} {
		if strings.Contains(string(raw), `"`+gone+`"`) {
			t.Fatalf("listing still has %s", gone)
		}
	}
	if !strings.Contains(string(raw), `"enabled"`) {
		t.Fatal("listing does not say whether a recipe is on")
	}
}

// Official code never runs as an ordinary script: that would pass the switch
// and the KakaoTalk limits by.
func TestOfficialCodeIsNotASavedScript(t *testing.T) {
	app, _ := newScriptApp(t, nil)
	useMockRecipeHashes(app)
	for _, in := range []map[string]any{
		{"action": "save", "name": "copy", "code": mockCode(kakaoShareRecipe)},
		{"action": "save", "name": kakaoShareRecipe, "code": "return 1;"},
	} {
		if out, _ := callScriptTool(t, app, fullCaller, "phone_scripts", in); out["saved"] == true {
			t.Fatalf("saved %v", in["name"])
		}
	}
	if out, _ := callScriptTool(t, app, fullCaller, "phone_script", map[string]any{"code": mockCode(kakaoShareRecipe)}); out["ok"] == true {
		t.Fatal("official code ran ad hoc")
	}
}

// At start, saved copies of official code (current or earlier) are cleared
// away; the owner's off carries over; anything else is kept.
func TestStartClearsSavedRecipeCopies(t *testing.T) {
	v1, err := os.ReadFile("testdata/kakao_share_send_v1.js")
	if err != nil || codeHash(string(v1)) != "aeb904369db5ddb9e7063a0ce5ea4af04eae82516569947552204c23b678066e" {
		t.Fatal("v1 fixture")
	}
	summary := shippedRecipeCode("notification_summary")
	dir := t.TempDir()
	before := newApp(dir, "http://127.0.0.1:1/rpc", "secret")
	put := func(name, code string, enabled bool) {
		if _, err := before.scripts.put(name, "", code, "Owner", true, enabled); err != nil {
			t.Fatal(err)
		}
	}
	put(kakaoShareRecipe, string(v1), false)
	before.scripts.mu.Lock()
	before.scripts.scripts[kakaoShareRecipe].OwnerOff = true
	before.scripts.mu.Unlock()
	put("summary-copy", summary, true)
	put("notification_summary", "return 'mine';", true)
	put("my-job", "return 2;", true)

	after := newApp(dir, "http://127.0.0.1:1/rpc", "secret")
	names := map[string]string{}
	for _, s := range after.scripts.list() {
		got, _ := after.scripts.get(s.Name)
		names[s.Name] = got.Code
	}
	if len(names) != 2 || names["my-job"] != "return 2;" || names["notification_summary-mine"] != "return 'mine';" {
		t.Fatalf("wrong scripts left: %v", names)
	}
	if after.recipeOn(kakaoShareRecipe) || !after.recipeOn("notification_summary") {
		t.Fatal("switches not carried over")
	}
}

// Every catalog recipe ships its own code, exactly the digest it names.
func TestShippedRecipeCodeMatchesTheCatalog(t *testing.T) {
	for _, spec := range loadRecipeCatalog() {
		if code := shippedRecipeCode(spec.Name); codeHash(code) != spec.SHA256 {
			t.Fatalf("%s: shipped code differs from the catalog", spec.Name)
		}
	}
}
