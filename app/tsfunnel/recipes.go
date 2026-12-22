package main

import (
	"embed"
	"encoding/json"
	"log"
	"strconv"
	"strings"
)

// Recipes are built in (owner decision 2026-12-22): the APK ships each one's
// code, and phone_recipe_run runs it. Nothing is saved, approved or matched
// on the phone; the owner's one switch per recipe decides.
//
//go:embed recipe_catalog.json
var recipeCatalogJSON []byte

// The code of each catalog recipe, copied from recipes/ by
// RECIPE_CATALOG_UPDATE. It runs only when it hashes to the catalog digest.
//
//go:embed recipe_code
var recipeCodeFS embed.FS

func shippedRecipeCode(name string) string {
	raw, err := recipeCodeFS.ReadFile("recipe_code/" + name + ".js")
	if err != nil {
		return ""
	}
	return string(raw)
}

type recipeSpec struct {
	Name           string         `json:"name"`
	Description    string         `json:"description"`
	Args           map[string]any `json:"args"`
	Version        int            `json:"version"`
	DefaultEnabled bool           `json:"default_enabled"`
	SHA256         string         `json:"sha256"`
	// Replaces: digests of earlier official versions. A saved copy of one is
	// cleared away at start, like a saved copy of the current code.
	Replaces []string `json:"replaces,omitempty"`
}

func loadRecipeCatalog() []recipeSpec {
	var specs []recipeSpec
	if err := json.Unmarshal(recipeCatalogJSON, &specs); err != nil || len(specs) > 16 {
		return nil
	}
	for _, spec := range specs {
		if validateScriptName(spec.Name) != nil || len(spec.SHA256) != 64 || len(spec.Description) > 512 || spec.Version < 1 || len(spec.Replaces) > 16 {
			return nil
		}
		for _, h := range spec.Replaces {
			if len(h) != 64 {
				return nil
			}
		}
	}
	return specs
}

func (a *App) recipe(name string) (recipeSpec, bool) {
	for _, spec := range a.recipes {
		if spec.Name == name {
			return spec, true
		}
	}
	return recipeSpec{}, false
}

// recipeSource is the code a recipe runs: the shipped code, and only when it
// is exactly the catalog's digest.
func (a *App) recipeSource(spec recipeSpec) (string, bool) {
	code := a.recipeCode(spec.Name)
	return code, code != "" && codeHash(code) == spec.SHA256
}

// recipeOn: the owner's switch, or the recipe's default until they use it.
func (a *App) recipeOn(name string) bool {
	spec, ok := a.recipe(name)
	return ok && a.scripts.recipeSwitch(name, spec.DefaultEnabled)
}

// withdrawnRecipes: every committed version of kakao_send and kakao_read,
// withdrawn in 0.4.6 once agents could use KakaoTalk directly. A saved copy is
// cleared away at start like any other official copy.
var withdrawnRecipes = map[string]bool{
	"0604c8d59d5d4f97b320dcc8da77498d7ff2b3a3dcd7667d5510e5efa71214a2": true,
	"1b08e0330519ad04449a4ced54f93b813cb1ed3d527ab917f2543993a1e8ebae": true,
	"39b00ec7cec976d20ecc4b89e68c1359eea60ae9c024ae096dc5e2d7a53bba4d": true,
	"466e2af79aea0b56b130fa8087c88f3dc81c8048514a6c1c7c4b7114021273fd": true,
	"59d47e039c5d9ed95d64bc21507cb27a15310b3ca4b9c4031ffd4791451d78ce": true,
	"6104e930b9405e4d53df74b5384c38db51c5b01bf292451c8b794c73710bd734": true,
	"7b4c5b3f0961bfb645d47a9b99f8eeaeeaf46ea8b09033be0098aa15f7a77599": true,
	"8a0faea855fc7a134dd8bb8ea76439ebb6d1e55ca9e784e48d5166fb23ee3f3b": true,
	"8e79f2da2a7f72b7bdefd0400de8a824661a14c02265f9fd3f18712ab3a53a77": true,
	"9d365f6746a0e8646bf7c17abe48635e1d5ce578f56c73de36198c38d092cbdc": true,
	"a95b5f5247644ec864fa7f0f5e8255b5aada26592786390c2a513a3706d1b8bb": true,
}

// officialCode: code is a recipe's current or an earlier official version.
func (a *App) officialCode(code string) bool {
	hash := codeHash(code)
	if withdrawnRecipes[hash] {
		return true
	}
	for _, spec := range a.recipes {
		if spec.SHA256 == hash {
			return true
		}
		for _, h := range spec.Replaces {
			if h == hash {
				return true
			}
		}
	}
	return false
}

func (a *App) canRunRecipes(caller rpcCaller, hasCaller bool) bool {
	return hasCaller && scopeAllowsControl(caller.Scope) && !a.isPaused() && !a.callerRevoked(caller)
}

// Never copy a user-supplied script name, description, argument or result into
// discovery, server instructions or status.
func (a *App) recipeList(caller rpcCaller, hasCaller, compact bool) []map[string]any {
	out := []map[string]any{}
	permitted := a.canRunRecipes(caller, hasCaller)
	for _, spec := range a.recipes {
		on := a.recipeOn(spec.Name)
		available := permitted && on
		if compact && !available {
			continue
		}
		item := map[string]any{"name": spec.Name, "version": spec.Version}
		if !compact {
			item["description"] = spec.Description
			item["args"] = spec.Args
			item["enabled"] = on
			item["available"] = available
			item["read_only"] = spec.Name == "notification_summary"
		}
		out = append(out, item)
	}
	return out
}

func (a *App) instructions(caller rpcCaller, hasCaller bool) string {
	summary := []string{}
	for _, item := range a.recipeList(caller, hasCaller, true) {
		summary = append(summary, item["name"].(string)+"@"+strconv.Itoa(item["version"].(int)))
	}
	if len(summary) == 0 {
		return mcpInstructions
	}
	return mcpInstructions + " Available recipes " + strings.Join(summary, ", ") + "."
}

func validateRecipeInput(name string, args map[string]any) string {
	switch name {
	case kakaoShareRecipe:
		return validateLocalToolArgs(name, args)
	case "notification_summary":
		if msg := rejectUnknownKeys(name, args, keySet("package", "limit"), nil); msg != "" {
			return msg
		}
		if value, has := args["package"]; has {
			pkg, ok := value.(string)
			if !ok || pkg == "" || strings.TrimSpace(pkg) != pkg || len(pkg) > 255 {
				return "package must be a nonempty app package of at most 255 bytes."
			}
		}
		if value, has := args["limit"]; has {
			n, ok := asInt64(value)
			if !ok || n < 1 || n > 50 {
				return "limit must be an integer from 1 to 50."
			}
		}
		return ""
	default:
		return "Unknown recipe. Check phone_recipes for supported names."
	}
}

// clearSavedRecipes runs at start, so after every update. A saved script
// whose code is a recipe's current or an earlier official version is a
// leftover copy: it goes, and an owner's off on the copy under the recipe's
// own name becomes the recipe's switch. Other code saved under a recipe's
// name is the user's: it is kept under <name>-mine.
func (a *App) clearSavedRecipes() {
	st := a.scripts
	st.mu.Lock()
	defer st.mu.Unlock()
	changed := false
	for name, s := range st.scripts {
		spec, isRecipe := a.recipe(name)
		switch {
		case a.officialCode(s.Code):
			if isRecipe && (s.OwnerOff || (!isKakaoRecipe(name) && !s.Enabled)) {
				st.switches[name] = false
			}
			delete(st.scripts, name)
			changed = true
		case isRecipe:
			keep := spec.Name + "-mine"
			for n := 2; st.scripts[keep] != nil; n++ {
				keep = spec.Name + "-mine" + strconv.Itoa(n)
			}
			delete(st.scripts, name)
			s.Name = keep
			st.scripts[keep] = s
			changed = true
		}
	}
	if changed {
		if err := st.saveLocked(); err != nil {
			log.Printf("[Scripts] could not save after clearing recipe copies")
		}
	}
}
