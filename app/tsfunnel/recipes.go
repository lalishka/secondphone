package main

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
)

// Only reviewed metadata and digests ship in the APK. Installation and
// approval are separate owner decisions. No executable code comes from here.
//
//go:embed recipe_catalog.json
var recipeCatalogJSON []byte

type recipeSpec struct {
	Name             string         `json:"name"`
	Description      string         `json:"description"`
	Args             map[string]any `json:"args"`
	Verified         bool           `json:"verified"`
	MockOnly         bool           `json:"mock_only"`
	Version          int            `json:"version"`
	DefaultEnabled   bool           `json:"default_enabled"`
	VerificationNote string         `json:"verification_note"`
	SHA256           string         `json:"sha256"`
}

func loadRecipeCatalog() []recipeSpec {
	var specs []recipeSpec
	if err := json.Unmarshal(recipeCatalogJSON, &specs); err != nil || len(specs) > 16 {
		return nil
	}
	for _, spec := range specs {
		if validateScriptName(spec.Name) != nil || len(spec.SHA256) != 64 || len(spec.Description) > 512 || spec.Version < 1 || len(spec.VerificationNote) > 512 {
			return nil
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

func (spec recipeSpec) matches(s *SavedScript) bool {
	return spec.Verified && !retiredKakaoDigest(spec.SHA256) && s != nil && spec.Name == s.Name && spec.SHA256 == codeHash(s.Code)
}

func (a *App) canRunRecipes(caller rpcCaller, hasCaller bool) bool {
	return hasCaller && scopeAllowsControl(caller.Scope) && !a.isPaused() && !a.callerRevoked(caller) && a.scriptPolicy().EffectivePolicy != scriptPolicyOff
}

// Never copy a user-supplied script name, description, argument or result into
// discovery, server instructions or status. Versions follow the manifest.
// Only the complete digest can authorize execution.
func (a *App) recipeList(caller rpcCaller, hasCaller, compact bool) []map[string]any {
	out := []map[string]any{}
	permitted := a.canRunRecipes(caller, hasCaller)
	for _, spec := range a.recipes {
		saved, _ := a.scripts.get(spec.Name)
		matched := spec.matches(saved)
		available := permitted && matched && saved.Enabled && saved.Approved && (!isKakaoRecipe(spec.Name) || saved.KakaoOptIn)
		if compact && !available {
			continue
		}
		item := map[string]any{"name": spec.Name, "version": spec.Version, "revision": spec.SHA256[:12]}
		item["mock_only"] = spec.MockOnly
		if !compact {
			item["description"] = spec.Description
			if spec.VerificationNote != "" {
				item["verification_note"] = spec.VerificationNote
			}
			item["default_enabled"] = spec.DefaultEnabled
			item["installed_match"] = saved != nil && codeHash(saved.Code) == spec.SHA256
			item["args"] = spec.Args
			item["verified"] = spec.Verified && !retiredKakaoDigest(spec.SHA256)
			item["available"] = available
			item["requires_control"] = true
			item["read_only"] = spec.Name == "notification_summary"
		}
		out = append(out, item)
	}
	return out
}

func (a *App) instructions(caller rpcCaller, hasCaller bool) string {
	summary := []string{}
	for _, item := range a.recipeList(caller, hasCaller, true) {
		label := item["name"].(string) + "@" + strconv.Itoa(item["version"].(int))
		if item["mock_only"] == true {
			label += " (mock-only)"
		}
		summary = append(summary, label)
	}
	if len(summary) == 0 {
		return mcpInstructions
	}
	return mcpInstructions + " Available recipes " + strings.Join(summary, ", ") + "."
}

func validateRecipeInput(name string, args map[string]any) string {
	switch name {
	case "kakao_read", "kakao_send", kakaoShareRecipe:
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
