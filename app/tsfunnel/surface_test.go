package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPhonePagesFollowSystemTheme(t *testing.T) {
	for _, lang := range []string{"en", "ko"} {
		cat := catalogs[lang]
		for _, surface := range []string{"consent", "device"} {
			w := httptest.NewRecorder()
			switch surface {
			case "consent":
				renderConsent(w, 200, cat, consentData{ClientName: "<unsafe>", Scope: scopeFull, ReadOnly: true, Error: "Try again"})
			case "device":
				renderConsent(w, 200, cat, consentData{UserCode: "XXXX-XXXX-XXXX", Scope: scopeRead})
			}
			body := w.Body.String()
			check := func(fragment string) {
				if !strings.Contains(body, fragment) {
					t.Errorf("%s/%s missing %s", lang, surface, fragment)
				}
			}
			check(`name="color-scheme" content="light dark"`)
			check("prefers-color-scheme: dark")
			check(`class="mark" src="/logo.png"`)
			check("prefers-reduced-motion")
			check(":focus-visible")
			if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Frame-Options") != "DENY" || strings.Contains(body, "<unsafe>") {
				t.Errorf("%s/%s lost page protections", lang, surface)
			}
			switch surface {
			case "consent":
				check(`role="alert"`)
				check(`id="pairing-error"`)
				check(`aria-describedby="pairing-error pairing-hint"`)
				if strings.Index(body, `id="pairing-error"`) < strings.Index(body, "</fieldset>") {
					t.Error("error must stay near the focused field")
				}
				check(`name="grant_scope" value="` + scopeRead + `" checked`)
				check(`name="remember_owner" value="1"`)
				if strings.Contains(body, `name="remember_owner" value="1" checked`) {
					t.Error("remember must be opt-in")
				}
				for _, key := range []string{"client_id", "redirect_uri", "state", "code_challenge", "code_challenge_method", "scope"} {
					check(`type="hidden" name="` + key + `"`)
				}
			case "device":
				check(`name="user_code"`)
				check(`aria-describedby="pairing-hint"`)
				check(`name="deny" value="1" formnovalidate`)
				if strings.Contains(body, `name="grant_scope"`) {
					t.Error("read-only request gained a scope picker")
				}
			}
		}
	}
}
