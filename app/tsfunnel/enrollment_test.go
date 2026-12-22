package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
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
	if res, _ := a.checkPairingCode(testCode); res != pairingLocked {
		t.Fatal("the right code bypassed the hard lock")
	}
	if a.unlockPairing() != 10 {
		t.Fatal("owner reset failed")
	}
	approve(t, s, id)
}

func TestPairingNotifiesOnlyOnApprovedConsent(t *testing.T) {
	_, _, s := newTestApp(t)
	done := captureOutput(t, "secret")
	id := registerClient(t, s, testRedirect)
	postAuthorize(t, s, authorizeForm(id, ""))
	approve(t, s, id)
	c := deviceClient(t, s, "none")
	_, form := deviceRequest(t, s, url.Values{"client_id": {c.ClientID}}, 200)
	form.Set("pairing_code", testCode)
	verifyDevice(t, s, form, true, 200)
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

// openConsent loads the consent page as a browser, with the USB cookie if any.
func openConsent(t *testing.T, s *httptest.Server, clientID, cookie string) {
	t.Helper()
	f := authorizeForm(clientID, "")
	f.Del("pairing_code")
	req, _ := http.NewRequest("GET", s.URL+"/oauth/authorize?"+f.Encode(), nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: usbCookie, Value: cookie})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("consent page: status %d", resp.StatusCode)
	}
}

func windowOpen(app *App) {
	app.pairingCode = func() (string, error) { return testCode, nil }
	forgetWindow(app)
}

// Registrations made while the owner is not connecting anything make way for a
// new one, however fresh they are and however often their page is opened.
func TestRegistrationsOutsideTheWindowMakeWay(t *testing.T) {
	app, clock, s := newTestApp(t)
	windowClosed(app)
	var ids []string
	for range maxUnlinkedClients {
		ids = append(ids, registerClient(t, s, testRedirect))
	}
	connect := func(when string) {
		t.Helper()
		windowClosed(app)
		// The usual order: the AI registers, its page opens, and then the
		// owner taps Connect a new AI and types the code.
		id := registerClient(t, s, testRedirect)
		openConsent(t, s, id, "")
		windowOpen(app)
		issueToken(t, s, id)
		if !hasClient(app, id) {
			t.Fatalf("%s: a paired client is gone", when)
		}
		// The other order: the window is open before the AI registers.
		issueToken(t, s, registerClient(t, s, testRedirect))
		c := deviceClient(t, s, "none")
		_, form := deviceRequest(t, s, url.Values{"client_id": {c.ClientID}}, 200)
		form.Set("pairing_code", testCode)
		verifyDevice(t, s, form, true, 200)
		windowClosed(app)
	}
	connect("fresh")
	for range 3 {
		clock.t = clock.t.Add(deviceTTL - time.Minute)
		for _, id := range ids {
			if hasClient(app, id) {
				openConsent(t, s, id, "")
			}
		}
		for range 4 { // fill up what the last round freed
			ids = append(ids, registerClient(t, s, testRedirect))
		}
		connect("after another round")
	}
}

func TestConsentPageOpenedInTheWindowIsKept(t *testing.T) {
	app, _, s := newTestApp(t)
	windowClosed(app)
	id := registerClient(t, s, testRedirect)
	windowOpen(app)
	openConsent(t, s, id, "")
	windowClosed(app)
	for range maxUnlinkedClients + 10 {
		registerClient(t, s, testRedirect)
	}
	windowOpen(app)
	issueToken(t, s, id)
}

// Over USB the pairing window stays closed; the browser that claimed the
// ticket is the owner's, and only its page is kept.
func TestConsentPageOfTheClaimedBrowserIsKept(t *testing.T) {
	app, clock, s := newTestApp(t)
	windowClosed(app)
	ticket := armTicket(t, app)
	_, cookie := claim(t, s.URL, ticket)
	other := registerClient(t, s, testRedirect)
	openConsent(t, s, other, "")
	clock.t = clock.t.Add(time.Second) // the oldest go first, by the second
	id := registerClient(t, s, testRedirect)
	openConsent(t, s, id, cookie)
	for range maxUnlinkedClients + 10 {
		registerClient(t, s, testRedirect)
	}
	if hasClient(app, other) {
		t.Error("a page opened without the cookie was kept")
	}
	if status, waitID := askPhoneAs(t, s.URL, id, cookie); status != http.StatusOK || waitID == "" {
		t.Fatalf("the claimed browser could not go on: status %d", status)
	}
	_, pending := usb(t, app, map[string]string{"action": "pending"})
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": pending["ref"].(string)}); status != http.StatusOK {
		t.Fatalf("approve over USB: status %d", status)
	}
}

func TestClientWaitingForTheOwnersTapIsKept(t *testing.T) {
	app, _, s := newTestApp(t)
	ctl := newControlServer(t, app)
	windowClosed(app)
	id := registerClient(t, s, testRedirect)
	openConsent(t, s, id, "")
	windowOpen(app)
	waitID, digits := askPhone(t, s.URL, id)
	windowClosed(app)
	for range maxUnlinkedClients + 10 {
		registerClient(t, s, testRedirect)
	}
	windowOpen(app)
	if status, _ := decide(t, ctl, pendingOnPhone(t, ctl)["ref"].(string), digits); status != http.StatusOK {
		t.Fatalf("decide: status %d", status)
	}
	resp, _ := getWait(t, s.URL, waitID)
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || loc.Query().Get("code") == "" {
		t.Fatalf("no code after the tap: status %d", resp.StatusCode)
	}
	if status, body := exchange(t, s, url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"code_verifier": {testVerifier}, "client_id": {id}, "redirect_uri": {testRedirect}}); status != http.StatusOK {
		t.Fatalf("token exchange: status %d body %v", status, body)
	}
}

// At the cap a registration only replaces another unpaired one, which is not
// worth a synced write to flash each time.
func TestRegistrationAtTheCapIsNotWritten(t *testing.T) {
	app, _, s := newTestApp(t)
	windowClosed(app)
	for range maxUnlinkedClients {
		registerClient(t, s, testRedirect)
	}
	before, err := os.ReadFile(app.statePath)
	if err != nil {
		t.Fatal(err)
	}
	id := registerClient(t, s, testRedirect)
	after, _ := os.ReadFile(app.statePath)
	if !bytes.Equal(before, after) {
		t.Fatal("the state file was rewritten")
	}
	windowOpen(app)
	issueToken(t, s, id)
	if after, _ = os.ReadFile(app.statePath); !bytes.Contains(after, []byte(id)) {
		t.Fatal("the paired client was not saved")
	}
}

// Registrations and consent pages come from anyone. They do not each cost a
// call to the app; a code the owner just asked for still counts soon after.
func TestABurstOfRegistrationsAsksTheAppOnce(t *testing.T) {
	var asked atomic.Int32
	var code atomic.Value
	code.Store("")
	app := newBridgeApp(t, func(req bridgeRequest) any {
		if req.Action == "pairing_code" {
			asked.Add(1)
		}
		return map[string]any{"code": code.Load()}
	})
	clock := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	app.now = clock.now
	srv := httptest.NewServer(app)
	defer srv.Close()
	for range 20 {
		registerClient(t, srv, testRedirect)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("the app was asked %d times for 20 registrations, want 1", n)
	}
	code.Store(testCode)
	clock.t = clock.t.Add(1100 * time.Millisecond)
	if id := registerClient(t, srv, testRedirect); !app.state.Clients[id].inWindow || asked.Load() != 2 {
		t.Fatalf("a window opened since: inWindow=%v, asked %d times", app.state.Clients[id].inWindow, asked.Load())
	}
}
