package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestCleanClientName(t *testing.T) {
	for in, want := range map[string]string{
		"Claude Code (secondphone)":           "Claude Code (secondphone)",
		"클로드 코드":                              "클로드 코드",
		"  Claude\t Code ":                    "Claude Code",
		"one\ntwo: x\r\nthree":                "one two: x three",
		"a\u2028b\u2029c\u0085d":              "a b c d",
		"a\u202eb\u2066c\u2069d\u200ee\u061c": "abcde",
		"a\u200bb\ufeffc\u00add\U000e0041":    "abcd",
		"a\x00b\x1b[31mc\x7f":                 "ab[31mc",
		"\u3164\u2800\u115f\uffa0":            "",
		"\n\u202e ":                           "",
		"a\xffb":                              "ab",
		"\ufe0f":                              "",
		"\u034f\u17b4 \U000e0100":             "",
		strings.Repeat("\u0301", 63):          "",
		"\U0001d159":                          "",
		"❤\ufe0f":                             "❤\ufe0f",
		"e\u0301":                             "e\u0301",
		strings.Repeat("가", 200):              strings.Repeat("가", maxClientNameRunes-1) + "…",
	} {
		if got := cleanClientName(in); got != want {
			t.Errorf("cleanClientName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A name anyone can register reaches the phone and the browser as one short
// line, whatever it was sent as.
func TestRegisteredNameIsOneShortLine(t *testing.T) {
	app, _, srv := newTestApp(t)
	for in, want := range map[string]string{
		"one\ntwo: x\u202e" + strings.Repeat("\n", 400): "one two: x",
		"\n\u202e": "MCP Client",
	} {
		body, _ := json.Marshal(map[string]any{"client_name": in, "redirect_uris": []string{testRedirect}})
		resp, err := http.Post(srv.URL+"/oauth/register", "application/json", strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			ClientID   string `json:"client_id"`
			ClientName string `json:"client_name"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated || out.ClientName != want || app.state.Clients[out.ClientID].ClientName != want {
			t.Errorf("registered %q: status %d, answered %q, kept %q, want %q", in, resp.StatusCode, out.ClientName, app.state.Clients[out.ClientID].ClientName, want)
		}
	}
}

// The return address shows its scheme unless it is https, and plain characters only.
func TestReturnAddressShownOnThePhone(t *testing.T) {
	for in, want := range map[string]string{
		"https://claude.ai/api/callback":  "claude.ai",
		"https://client.example:8443/cb":  "client.example:8443",
		"app://client.example/cb":         "app://client.example",
		"http://localhost:51234/callback": "http://localhost:51234",
		"https://a\u202eb.example/cb":     "a%E2%80%AEb.example",
	} {
		if got := returnAddress(in); got != want {
			t.Errorf("returnAddress(%q) = %q, want %q", in, got, want)
		}
	}
	if validRedirectURI("https://" + strings.Repeat("a.", 130) + "example/cb") {
		t.Error("a host longer than DNS allows was accepted")
	}
}

func TestPhoneApprovalKeepsNameAndAddressApart(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	id := registerClient(t, srv, testRedirect, "cursor://client.example/cb")
	form := askPhoneForm(id)
	form.Set("redirect_uri", "cursor://client.example/cb")
	resp, err := noRedirect.PostForm(srv.URL+"/oauth/authorize", form)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if p := pendingOnPhone(t, ctl); p == nil || p["returns_to"] != "cursor://client.example" || p["client_name"] != "Test Client" {
		t.Fatalf("pending on the phone: %v", p)
	}
}
