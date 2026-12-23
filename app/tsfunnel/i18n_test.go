package main

import (
	"strings"
	"testing"
)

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
