package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The APK must ship the exact reviewed catalog, independent of the local
// filesystem. Regenerate intentionally, then review the JSON diff.
func TestRecipeCatalogParity(t *testing.T) {
	type arg struct {
		Type        string
		Description string
		Required    bool
	}
	type manifest struct {
		Recipes []struct {
			Name, File, Description string
			Args                    map[string]arg
			Verified                bool
			MockOnly                bool `json:"mock_only"`
			Version                 int
			DefaultEnabled          bool   `json:"default_enabled"`
			VerificationNote        string `json:"verification_note"`
		}
	}
	var published []map[string]any
	for _, dir := range []string{"kakaotalk", "system"} {
		base := filepath.Join("..", "..", "recipes", dir)
		raw, err := os.ReadFile(filepath.Join(base, "manifest.json"))
		if err != nil {
			t.Fatal(err)
		}
		var m manifest
		if err = json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		for _, r := range m.Recipes {
			if r.Name != "kakao_send" && r.Name != "kakao_read" && r.Name != kakaoShareRecipe && r.Name != "notification_summary" {
				continue
			}
			if r.File != filepath.Base(r.File) || !strings.HasSuffix(r.File, ".js") {
				t.Fatal("invalid recipe path")
			}
			body, err := os.ReadFile(filepath.Join(base, r.File))
			if err != nil {
				t.Fatal(err)
			}
			props := map[string]any{}
			var required []string
			for _, k := range []string{"to", "room", "text", "n", "self", "package", "limit"} {
				p, ok := r.Args[k]
				if !ok {
					continue
				}
				spec := prop(p.Type, p.Description)
				switch k {
				case "n", "limit":
					spec["minimum"] = 1
					spec["maximum"] = 50
				case "room", "to":
					spec["minLength"] = 1
					spec["maxLength"] = 100
				case "text":
					spec["minLength"] = 1
					spec["maxLength"] = 2000
				case "package":
					spec["minLength"] = 1
					spec["maxLength"] = 255
				}
				if k == "self" {
					spec["const"] = true
					if !p.Required {
						t.Fatal("self must be required in the published schema")
					}
				}
				if p.Required {
					required = append(required, k)
				}
				props[k] = spec
			}
			if len(props) != len(r.Args) {
				t.Fatal("review and validate newly added arguments")
			}
			args := schema(required, props)
			args["additionalProperties"] = false
			if r.Version < 1 || (isKakaoRecipe(r.Name) && (!r.MockOnly || r.DefaultEnabled != kakaoSends(r.Name) || r.VerificationNote == "")) {
				t.Fatal("missing version or safety evidence")
			}
			entry := map[string]any{"name": r.Name, "description": r.Description, "verified": r.Verified, "args": args, "sha256": codeHash(string(body)), "version": r.Version, "default_enabled": r.DefaultEnabled, "mock_only": r.MockOnly}
			if r.VerificationNote != "" {
				entry["verification_note"] = r.VerificationNote
			}
			published = append(published, entry)
		}
	}
	if len(published) != 4 {
		t.Fatal("missing catalog entry")
	}
	want, err := json.MarshalIndent(published, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, '\n')
	const path = "recipe_catalog.json"
	if os.Getenv("RECIPE_CATALOG_UPDATE") == "1" {
		if err := os.WriteFile(path, want, 0644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(want) {
		t.Fatal("catalog differs from published manifests or source. Review, then RECIPE_CATALOG_UPDATE=1 go test -run '^TestRecipeCatalogParity$'")
	}
}

func installSummaryFixture(t *testing.T, app *App) {
	t.Helper()
	raw, err := os.ReadFile("../../recipes/system/notification_summary.js")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.scripts.put("notification_summary", "UNTRUSTED_METADATA", string(raw), "Owner", true, true); err != nil {
		t.Fatal(err)
	}
}

func TestVerifiedRecipeAPI(t *testing.T) {
	app, b := newScriptApp(t, nil)
	const name = "notification_summary"
	installSummaryFixture(t, app)
	init := func(c rpcCaller) string {
		msg := map[string]any{"id": 1, "jsonrpc": "2.0", "method": "initialize"}
		return app.handleRPC(withCaller(context.Background(), c), msg)["result"].(map[string]any)["instructions"].(string)
	}
	if !strings.Contains(init(fullCaller), name+"@") || strings.Contains(init(readCaller), name+"@") || len(strings.Fields(init(fullCaller))) > 150 {
		t.Error("instructions must give a bounded, scope-specific summary")
	}
	if listedKakao(app, readCaller, "phone_recipe_run") != nil || listedKakao(app, fullCaller, "phone_recipe_run") == nil || listedKakao(app, readCaller, "phone_recipes") == nil {
		t.Fatal("stable discovery or control scope is wrong")
	}
	for _, tool := range []string{"phone_recipes", "phone_scripts", "phone_status"} {
		args := map[string]any{}
		if tool == "phone_scripts" {
			args["action"] = "list"
		}
		out, bad := callScriptTool(t, app, fullCaller, tool, args)
		if bad {
			t.Fatalf("%s failed", tool)
		}
		raw, _ := json.Marshal(out["recipes"])
		if !strings.Contains(string(raw), name) || !strings.Contains(string(raw), "version") || strings.Contains(string(raw), "UNTRUSTED_METADATA") {
			t.Fatalf("missing or unsafe metadata via %s", tool)
		}
		if tool != "phone_status" {
			var found bool
			for _, item := range out["recipes"].([]any) {
				r := item.(map[string]any)
				if r["name"] == name {
					found = r["available"] == true && r["verified"] == true && r["args"].(map[string]any)["additionalProperties"] == false
				}
			}
			if !found {
				t.Fatal("trusted recipe schema missing")
			}
		}
	}
	args := map[string]any{"name": name, "args": map[string]any{"limit": 3}}
	out, bad := callScriptTool(t, app, fullCaller, "phone_recipe_run", args)
	if bad || out["ok"] != true || b.count("get_notifications") != 1 {
		t.Fatal("saved recipe not executed through script bridge")
	}
	if _, err := app.scripts.put(name, "UNTRUSTED_METADATA", "return 9;", "Owner", true, true); err != nil {
		t.Fatal(err)
	}
	out, bad = callScriptTool(t, app, fullCaller, "phone_recipe_run", args)
	if !bad || out["error_code"] != "recipe_unverified" || strings.Contains(init(fullCaller), name+"@") {
		t.Fatal("replacement inherited catalog trust")
	}
	out, bad = callScriptTool(t, app, fullCaller, "phone_run_script", args)
	if bad || out["result"] != float64(9) {
		t.Fatal("ordinary owner-approved saved script changed")
	}
}

func TestRecipeVersionsAndEvidence(t *testing.T) {
	a, _ := newScriptApp(t, nil)
	installKakaoFixtures(t, a)
	for _, entry := range a.recipeList(fullCaller, true, false) {
		name := entry["name"].(string)
		if name == "notification_summary" || name == kakaoShareRecipe {
			want := 1
			if name == kakaoShareRecipe {
				want = 2 // sends only from a new share screen (2026-12-22)
			}
			if entry["version"] != want || (name == kakaoShareRecipe && (entry["default_enabled"] != true || entry["installed_match"] != true)) {
				t.Error("missing published version")
			}
			continue
		}
		note, _ := entry["verification_note"].(string)
		if entry["version"] != 2 || entry["default_enabled"] != kakaoSends(name) || entry["mock_only"] != true || !strings.Contains(note, "mock") || entry["installed_match"] != true {
			t.Error("restricted revisions must distinguish the published version, exact match and mock-only evidence")
		}
	}
	instructions := a.instructions(fullCaller, true)
	if !strings.Contains(instructions, "kakao_read@2") || !strings.Contains(instructions, "mock-only") || len(strings.Fields(instructions)) > 150 {
		t.Error("incomplete summary of restricted versions")
	}
	a.scripts.put("kakao_send", "", "return 9;", "Owner", true, true)
	for _, item := range a.recipeList(fullCaller, true, false) {
		if item["name"] == "kakao_send" && (item["installed_match"] != false || item["available"] != false) {
			t.Error("mismatched revision claimed available")
		}
	}
}

func TestRecipeGuideSafety(t *testing.T) {
	for _, s := range []string{"phone_recipes", "phone_recipe_run", "self: true", "mock_only", "listChanged", "the owner switches them off on the phone", "`kakao_read` starts disabled"} {
		if !strings.Contains(guideResourceText, s) {
			t.Errorf("guide omits %s", s)
		}
	}
	for _, s := range []string{"Open Chat", "60 seconds", "cause is unknown"} {
		if strings.Contains(guideResourceText, s) {
			t.Errorf("guide still carries the removed restriction note: %s", s)
		}
	}
	if strings.Contains(guideResourceText, "self?") {
		t.Error("self must never be optional")
	}
}

func TestRecipeActivityCodes(t *testing.T) {
	for _, code := range []string{"recipe_unverified"} {
		if !activityCodes[code] {
			t.Errorf("owner cannot identify refusal %s", code)
		}
	}
}

func TestRecipeRefusals(t *testing.T) {
	a, b := newScriptApp(t, nil)
	installSummaryFixture(t, a)
	name := "notification_summary"
	args := map[string]any{"name": name, "args": map[string]any{}}
	reject := func(c rpcCaller, input map[string]any, code string) {
		t.Helper()
		out, bad := callScriptTool(t, a, c, "phone_recipe_run", input)
		if !bad || out["error_code"] != code || out["outcome"] != outcomeNotSent {
			t.Fatalf("want %s got %v", code, out["error_code"])
		}
	}
	for _, invalid := range []map[string]any{nil, {"name": " " + name, "args": map[string]any{}}, {"name": name}, {"name": name, "args": nil}, {"name": name, "args": []any{}}, {"name": name, "args": map[string]any{}, "code": "return 2;"}, {"name": "unknown", "args": map[string]any{}}} {
		reject(fullCaller, invalid, "invalid_args")
	}
	for _, invalid := range []map[string]any{{"limit": nil}, {"limit": 1.2}, {"limit": 51}, {"limit": "1"}, {"package": nil}, {"package": false}, {"package": ""}, {"extra": true}} {
		reject(fullCaller, map[string]any{"name": name, "args": invalid}, "invalid_args")
	}
	reject(readCaller, args, "insufficient_scope")
	a.setPaused(true)
	reject(fullCaller, args, "paused")
	a.setPaused(false)
	revoked := fullCaller
	revoked.TokenHash = "unregistered"
	reject(revoked, args, "revoked")
	a.setScriptPolicy(scriptPolicyOff, true)
	reject(fullCaller, args, "script_policy_blocked")
	a.setScriptPolicy(scriptPolicyFull, true)
	on, off := true, false
	a.scripts.setFlags(name, &off, nil)
	reject(fullCaller, args, "script_not_approved")
	a.scripts.setFlags(name, &on, &off)
	reject(fullCaller, args, "script_disabled")
	if len(b.list()) != 0 || len(a.approvals) != 0 {
		t.Fatal("refusal contacted phone or created approval")
	}
}

func TestRecipeAliasesRejectArbitraryScripts(t *testing.T) {
	a, b := newScriptApp(t, nil)
	if _, err := a.scripts.put("kakao_read", "", "return 9;", "Owner", true, true); err != nil {
		t.Fatal(err)
	}
	if listedKakao(a, fullCaller, "kakao_read") != nil {
		t.Fatal("unverified alias listed")
	}
	for _, name := range []string{"kakao_read", "phone_recipe_run", "phone_run_script"} {
		args := map[string]any{"room": "Sample", "n": 1, "self": true}
		if name != "kakao_read" {
			args = map[string]any{"name": "kakao_read", "args": args}
		}
		if out, bad := callScriptTool(t, a, fullCaller, name, args); !bad || out["outcome"] != outcomeNotSent || out["error_code"] != "recipe_unverified" {
			t.Fatal("unverified code ran")
		}
	}
	if len(b.list()) != 0 {
		t.Fatal("unexpected phone access")
	}
}
