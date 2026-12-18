package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPauseEnvironmentAcceptsBothVersions(t *testing.T) {
	for _, tc := range []struct {
		current, old string
		want         bool
	}{
		{"", "", false}, {"1", "", true}, {"", "1", true}, {"0", "1", true},
	} {
		t.Setenv("SECONDPHONE_PAUSED", tc.current)
		t.Setenv("DROIDPOD_PAUSED", tc.old)
		if pausedAtLaunch() != tc.want {
			t.Fatal("lost persisted pause state at launch")
		}
	}
}

func TestPendingRegistrationSurvivesCapacityAndCanStillPair(t *testing.T) {
	app, clock, s := newTestApp(t)
	first := registerClient(t, s, testRedirect)
	for range maxUnlinkedClients - 1 {
		registerClient(t, s, testRedirect)
	}
	resp, err := http.Post(s.URL+"/oauth/register", "application/json", strings.NewReader(`{"redirect_uris":["https://client.example/cb"]}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 429 || !hasClient(app, first) {
		t.Fatal("a live enrollment was displaced at capacity")
	}
	approve(t, s, first)
	registerClient(t, s, testRedirect)
	clock.t = clock.t.Add(10 * time.Minute)
	registerClient(t, s, testRedirect)
}

func TestDeviceCapacityIsSharedByDifferentClients(t *testing.T) {
	_, _, s := newTestApp(t)
	first := deviceClient(t, s, "none")
	other := deviceClient(t, s, "none")
	f := url.Values{"client_id": {first.ClientID}}
	_, pending := deviceRequest(t, s, f, 200)
	for range 3 {
		deviceRequest(t, s, f, 200)
	}
	deviceRequest(t, s, f, 429)
	deviceRequest(t, s, url.Values{"client_id": {other.ClientID}}, 200)
	pending.Set("pairing_code", testCode)
	verifyDevice(t, s, pending, true, 200)
}

func TestDeviceGlobalCapacityDoesNotEvictPendingGrants(t *testing.T) {
	_, clock, s := newTestApp(t)
	var first url.Values
	for i := 0; i < maxDeviceGrants; {
		c := deviceClient(t, s, "none")
		for j := 0; j < maxDeviceGrantsPerClient && i < maxDeviceGrants; j++ {
			_, grant := deviceRequest(t, s, url.Values{"client_id": {c.ClientID}}, 200)
			if i == 0 {
				first = grant
			}
			i++
		}
	}
	c := deviceClient(t, s, "none")
	deviceRequest(t, s, url.Values{"client_id": {c.ClientID}}, 429)
	first.Set("pairing_code", testCode)
	verifyDevice(t, s, first, true, 200)
	clock.t = clock.t.Add(deviceTTL)
	deviceRequest(t, s, url.Values{"client_id": {c.ClientID}}, 200)
}

func TestOwnerCookieTransitionKeepsAnExistingSession(t *testing.T) {
	app, _, _ := newTestApp(t)
	w := httptest.NewRecorder()
	app.issueOwnerSession(w, httptest.NewRequest("POST", "https://example.org/approve", nil), "test")
	c := ownerCookie(w.Result())
	if c == nil || c.Name != "secondphone_owner" {
		t.Fatal("new sessions need the SecondPhone cookie")
	}
	c.Name = "droidpod_owner"
	req := httptest.NewRequest("GET", "https://example.org/approve", nil)
	req.AddCookie(c)
	app.pairingCode = func() (string, error) { return "", nil }
	if app.ownerSession(req) == "" {
		t.Fatal("old session lost with window closed")
	}
	app.revokeAll()
	if app.ownerSession(req) != "" {
		t.Fatal("old session bypassed revocation")
	}
	w = httptest.NewRecorder()
	app.clearOwnerCookie(w, req)
	if len(w.Result().Cookies()) != 2 {
		t.Fatal("both cookie names must be cleared")
	}
}

func TestPairingRequiresOwnerResetAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	a := newApp(dir, "http://127.0.0.1:1/rpc", "secret")
	now := time.Now()
	a.now = func() time.Time { return now }
	a.pairingCode = func() (string, error) { return "", nil }
	wrong := strings.Repeat("0", 6)
	for range 12 {
		if status, _ := a.checkPairingCode(wrong); status != pairingUnavailable {
			t.Fatal("a closed window should not consume attempts")
		}
	}
	a.pairingCode = func() (string, error) { return testCode, nil }
	for range 9 {
		a.checkPairingCode(wrong)
		now = now.Add(2 * time.Hour)
	}
	if a.pairFailures != 9 {
		t.Fatalf("failures decayed to %d", a.pairFailures)
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() { defer wg.Done(); a.checkPairingCode(wrong) }()
	}
	wg.Wait()
	if a.pairFailures != 10 {
		t.Fatalf("count = %d after concurrent last guess", a.pairFailures)
	}
	a = newApp(dir, "http://127.0.0.1:1/rpc", "secret")
	now = now.Add(48 * time.Hour)
	a.now = func() time.Time { return now }
	a.pairingCode = func() (string, error) { return testCode, nil }
	s := httptest.NewServer(a)
	defer s.Close()
	id := registerClient(t, s, testRedirect)
	resp, _ := postAuthorize(t, s, authorizeForm(id, testCode))
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "" {
		t.Fatal("hard lock must require reset on phone")
	}
	if status, _ := a.ownerLogin(httptest.NewRecorder(), httptest.NewRequest("POST", "/approve", nil), defaultCatalog, testCode); status != 429 {
		t.Fatal("owner login bypassed hard lock")
	}
	if a.unlockPairing() != 10 {
		t.Fatal("owner reset failed")
	}
	approve(t, s, id)
}

func TestPairingNotifiesOnlyOnApprovedConsent(t *testing.T) {
	app, _, s := newTestApp(t)
	done := captureOutput(t, "secret")
	id := registerClient(t, s, testRedirect)
	postAuthorize(t, s, authorizeForm(id, ""))
	approve(t, s, id)
	c := deviceClient(t, s, "none")
	_, form := deviceRequest(t, s, url.Values{"client_id": {c.ClientID}}, 200)
	form.Set("pairing_code", testCode)
	verifyDevice(t, s, form, true, 200)
	if status, _ := app.ownerLogin(httptest.NewRecorder(), httptest.NewRequest("POST", "/approve", nil), defaultCatalog, testCode); status != 0 {
		t.Fatal("owner login failed")
	}
	count := 0
	for _, line := range done() {
		if strings.Contains(line, testCode) {
			t.Fatal("pairing value in output")
		}
		if line == "@"+eventTagFor("secret")+" CLIENT_APPROVED" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("want one private event per approval, got %d", count)
	}
}

func TestEnrollmentPagesAndCallbackPolicy(t *testing.T) {
	_, _, s := newTestApp(t)
	id := registerClient(t, s, testRedirect)
	form := authorizeForm(id, "")
	form.Del("pairing_code")
	for _, path := range []string{"/oauth/authorize?" + form.Encode(), "/oauth/verify"} {
		resp, err := http.Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Error("missing consent headers")
		}
	}
	for _, uri := range []string{"http://example.org/cb", "custom://host/cb", "https://user@host/cb", "https://:443/", "https://example.org/#fragment", "http://localhost.example/cb", "https://example.org/#", "https://example.org/\\bad"} {
		if validRedirectURI(uri) || redirectAllowed(OAuthClient{RedirectURIs: []string{uri}}, uri) {
			t.Errorf("accepted %s", uri)
		}
	}
	for _, uri := range []string{testRedirect, "http://127.0.0.1:3210/cb", "http://[::1]/cb", "http://localhost/cb", "cursor://app/callback", "vscode://client/callback"} {
		if !validRedirectURI(uri) {
			t.Errorf("refused %s", uri)
		}
	}
}
