package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPickCatalog(t *testing.T) {
	en := &catalog{Lang: "en"}
	ko := &catalog{Lang: "ko"}
	es := &catalog{Lang: "es"}
	zhCN := &catalog{Lang: "zh-cn"}
	zhTW := &catalog{Lang: "zh-tw"}
	avail := map[string]*catalog{
		"en":    en,
		"ko":    ko,
		"es":    es,
		"zh-cn": zhCN,
		"zh-tw": zhTW,
	}

	cases := []struct {
		header string
		want   string
	}{
		{"", "en"},
		{"en-US,en;q=0.9", "en"},
		{"ko-KR,ko;q=0.9,en-US;q=0.8", "ko"},
		{"zz-ZZ,ko;q=0.7,en;q=0.8", "en"},
		{"zz-ZZ,ko;q=0.9,en;q=0.8", "ko"},
		{"ko;q=0,en;q=0.5", "en"},
		{"zz-ZZ,qx-QX;q=0.9", "en"},
		{"*", "en"},
		{"ko_KR", "ko"},
		{"es-419,en;q=0.5", "es"},
		{"zh-CN,en;q=0.5", "zh-cn"},
		{"zh-Hans-CN,en;q=0.5", "zh-cn"},
		{"zh-Hant-TW,en;q=0.5", "zh-tw"},
		// Malformed or out-of-range q values are ignored rather than treated as 1.0.
		{"ko;q=invalid,en;q=0.9", "en"},
		{"ko;q=2,en;q=0.5", "en"},
		{"ko;q=NaN,en;q=0.5", "en"},
		{"ko;q=Inf,en;q=0.5", "en"},
		{"ko;q=-0.5,en;q=0.5", "en"},
		// Pathological input with thousands of subtags is bounded and falls back safely.
		{strings.Repeat("a-", 2000) + "b,ko;q=0.5", "en"},
		{strings.Repeat("a-", 20) + "b,ko;q=0.5", "ko"},
	}
	for _, tc := range cases {
		if got := pickCatalogFrom(tc.header, avail, en).Lang; got != tc.want {
			t.Errorf("pickCatalogFrom(%q) = %q, want %q", tc.header, got, tc.want)
		}
	}
}

func TestCatalogFallbackAndEscaping(t *testing.T) {
	partial := &catalog{
		Lang: "xx",
		strings: map[string]string{
			"consent_intro_full": "<script>alert(1)</script> %s ok",
		},
	}
	if got, want := partial.T("btn_approve"), defaultCatalog.T("btn_approve"); got != want {
		t.Fatalf("missing key fallback = %q, want %q", got, want)
	}
	intro := consentIntroHTML(partial, "<b>Client</b>", scopeFull)
	if strings.Contains(intro, "<script>") || strings.Contains(intro, "<b>") {
		t.Fatalf("expected HTML to be escaped in %q", intro)
	}
	if !strings.Contains(intro, "<strong>&lt;b&gt;Client&lt;/b&gt;</strong>") {
		t.Fatalf("expected escaped client name wrapped in <strong>, got %q", intro)
	}
}

func TestConsentPageLocalizedKorean(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.mu.Lock()
	app.state.Clients["c1"] = OAuthClient{
		ClientID:     "c1",
		ClientName:   "Test Agent",
		RedirectURIs: []string{"http://localhost:9999/cb"},
	}
	app.mu.Unlock()

	q := url.Values{
		"client_id":             {"c1"},
		"redirect_uri":          {"http://localhost:9999/cb"},
		"code_challenge":        {sha256B64("verifier-1234567890-1234567890-1234567890")},
		"code_challenge_method": {"S256"},
		"scope":                 {"phone:read"},
	}
	req := httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	req.Header.Set("Accept-Language", "ko-KR,ko;q=0.9,en;q=0.8")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Vary"); got != "Accept-Language" {
		t.Errorf("Vary = %q, want Accept-Language", got)
	}
	body := rec.Body.String()
	for _, want := range []string{`<html lang="ko">`, "세컨폰에 연결", "승인하고 연결", "<strong>Test Agent</strong>"} {
		if !strings.Contains(body, want) {
			t.Errorf("expected %q in localized consent page", want)
		}
	}
}
