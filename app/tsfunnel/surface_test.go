package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The pages an owner approves on: never cached, never framed, client text escaped,
// and a request for read-only access offers nothing wider.
func TestApprovalPagesAreProtected(t *testing.T) {
	for name, data := range map[string]consentData{
		"consent": {ClientName: "<unsafe>", Scope: scopeFull, ReadOnly: true, Error: "Try again"},
		"device":  {ClientName: "<unsafe>", UserCode: "XXXX-XXXX-XXXX", Scope: scopeRead},
	} {
		w := httptest.NewRecorder()
		renderConsent(w, 200, catalogs["en"], data)
		body := w.Body.String()
		if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Frame-Options") != "DENY" || strings.Contains(body, "<unsafe>") {
			t.Errorf("%s lost page protections", name)
		}
		if strings.Contains(body, `name="remember_owner" value="1" checked`) {
			t.Errorf("%s: remember must be opt-in", name)
		}
		if name == "device" && strings.Contains(body, `name="grant_scope"`) {
			t.Error("read-only request gained a scope picker")
		}
	}
}
