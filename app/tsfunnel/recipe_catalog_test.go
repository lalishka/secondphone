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
			Version                 int
			DefaultEnabled          bool `json:"default_enabled"`
			Replaces                []string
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
			if r.Name != kakaoShareRecipe && r.Name != "notification_summary" {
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
			if r.Version < 1 {
				t.Fatal("missing version")
			}
			entry := map[string]any{"name": r.Name, "description": r.Description, "args": args, "sha256": codeHash(string(body)), "version": r.Version, "default_enabled": r.DefaultEnabled}
			if len(r.Replaces) > 0 {
				entry["replaces"] = r.Replaces
			}
			published = append(published, entry)
			shipped := filepath.Join("recipe_code", r.Name+".js")
			if os.Getenv("RECIPE_CATALOG_UPDATE") == "1" {
				if err := os.WriteFile(shipped, body, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := os.ReadFile(shipped); err != nil || string(got) != string(body) {
				t.Fatal("shipped recipe code differs from recipes/. Review, then RECIPE_CATALOG_UPDATE=1 go test -run '^TestRecipeCatalogParity$'")
			}
		}
	}
	if len(published) != 2 {
		t.Fatal("missing catalog entry")
	}
	if files, _ := os.ReadDir("recipe_code"); len(files) != len(published) {
		t.Fatal("recipe_code holds a file that is not a catalog recipe")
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

func TestRecipeAPI(t *testing.T) {
	app, b := newScriptApp(t, nil)
	const name = "notification_summary"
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
		if !strings.Contains(string(raw), name) || !strings.Contains(string(raw), "version") {
			t.Fatalf("missing metadata via %s", tool)
		}
		if tool != "phone_status" {
			var found bool
			for _, item := range out["recipes"].([]any) {
				r := item.(map[string]any)
				if r["name"] == name {
					found = r["available"] == true && r["args"].(map[string]any)["additionalProperties"] == false
				}
			}
			if !found {
				t.Fatal("recipe schema missing")
			}
		}
	}
	args := map[string]any{"name": name, "args": map[string]any{"limit": 3}}
	out, bad := callScriptTool(t, app, fullCaller, "phone_recipe_run", args)
	if bad || out["ok"] != true || b.count("get_notifications") != 1 {
		t.Fatal("built-in recipe not executed through script bridge")
	}
}

func TestRecipeVersions(t *testing.T) {
	a, _ := newScriptApp(t, nil)
	want := map[string]int{kakaoShareRecipe: 3, "notification_summary": 1}
	for _, entry := range a.recipeList(fullCaller, true, false) {
		if entry["version"] != want[entry["name"].(string)] {
			t.Errorf("%v: version %v", entry["name"], entry["version"])
		}
	}
	instructions := a.instructions(fullCaller, true)
	if !strings.Contains(instructions, "kakao_share_send@3") || strings.Contains(instructions, "kakao_send@") || len(strings.Fields(instructions)) > 150 {
		t.Errorf("instructions list the wrong recipes: %s", instructions)
	}
}

func TestRecipeGuideSafety(t *testing.T) {
	for _, s := range []string{"phone_recipes", "phone_recipe_run", "listChanged", "open KakaoTalk"} {
		if !strings.Contains(guideResourceText, s) {
			t.Errorf("guide omits %s", s)
		}
	}
	for _, s := range []string{"Open Chat", "60 seconds", "cause is unknown", "mock_only", "installed_match", "kakao_read", "kakao_send`", "approval_url", "script policy"} {
		if strings.Contains(guideResourceText, s) {
			t.Errorf("guide still carries a removed note: %s", s)
		}
	}
}

func TestRecipeActivityCodes(t *testing.T) {
	for _, code := range []string{"built_in_recipe", "recipe_unavailable"} {
		if !activityCodes[code] {
			t.Errorf("owner cannot identify refusal %s", code)
		}
	}
}

func TestRecipeRefusals(t *testing.T) {
	a, b := newScriptApp(t, nil)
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
	if err := a.scripts.setRecipeSwitch(name, false); err != nil {
		t.Fatal(err)
	}
	reject(fullCaller, args, "script_disabled")
	a.recipeCode = func(string) string { return "return 'tampered';" }
	if err := a.scripts.setRecipeSwitch(name, true); err != nil {
		t.Fatal(err)
	}
	reject(fullCaller, args, "recipe_unavailable")
	if len(b.list()) != 0 {
		t.Fatal("refusal contacted the phone")
	}
}
