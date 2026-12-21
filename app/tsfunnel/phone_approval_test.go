package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// askPhoneForm is the consent form posted with "Approve on the phone" instead
// of a pairing code.
func askPhoneForm(clientID string) url.Values {
	f := authorizeForm(clientID, "")
	f.Del("pairing_code")
	f.Set("ask_phone", "1")
	return f
}

var waitLinkRE = regexp.MustCompile(`/oauth/phone-wait\?id=([A-Za-z0-9_-]+)`)
var shownDigitsRE = regexp.MustCompile(`<p class="digits"[^>]*>(\d\d)</p>`)

// askPhone posts the form and returns the wait id and the two digits the
// browser shows.
func askPhone(t *testing.T, srvURL, clientID string) (id, digits string) {
	t.Helper()
	resp, err := noRedirect.PostForm(srvURL+"/oauth/authorize", askPhoneForm(clientID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	_, _ = io.Copy(&b, resp.Body)
	body := b.String()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ask_phone: status %d body %s", resp.StatusCode, body)
	}
	m := waitLinkRE.FindStringSubmatch(body)
	d := shownDigitsRE.FindStringSubmatch(body)
	if m == nil || d == nil {
		t.Fatalf("ask_phone page has no wait link or digits: %s", body)
	}
	return m[1], d[1]
}

func getWait(t *testing.T, srvURL, id string) (*http.Response, string) {
	t.Helper()
	resp, err := noRedirect.Get(srvURL + "/oauth/phone-wait?id=" + url.QueryEscape(id))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	_, _ = io.Copy(&b, resp.Body)
	return resp, b.String()
}

// pendingOnPhone reads what the app would show from /control/status.
func pendingOnPhone(t *testing.T, ctl *httptest.Server) map[string]any {
	t.Helper()
	_, st := control(t, ctl, "secret", "GET", "/control/status", "")
	p, _ := st["phone_approval"].(map[string]any)
	return p
}

func decide(t *testing.T, ctl *httptest.Server, ref, pick string) (int, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"ref": ref, "pick": pick})
	return control(t, ctl, "secret", "POST", "/control/phone-approval", string(body))
}

func choicesOf(p map[string]any) []string {
	var out []string
	raw, _ := p["choices"].([]any)
	for _, c := range raw {
		s, _ := c.(string)
		out = append(out, s)
	}
	return out
}

func TestPhoneApprovalNeedsTheOwnersWindow(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	app.pairingCode = func() (string, error) { return "", errors.New("no window") }
	id := registerClient(t, srv, testRedirect)
	resp, body := postAuthorize(t, srv, askPhoneForm(id))
	if resp.StatusCode != http.StatusConflict || waitLinkRE.MatchString(body) {
		t.Fatalf("ask_phone without an open window: status %d, want 409 and no wait link", resp.StatusCode)
	}
	if p := pendingOnPhone(t, ctl); p != nil {
		t.Fatalf("nothing may wait on the phone without the owner's window: %v", p)
	}
}

func TestPhoneApprovalRightPickIssuesACode(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	client := registerClient(t, srv, testRedirect)
	waitID, digits := askPhone(t, srv.URL, client)

	// Before the owner answers, the browser keeps waiting.
	if resp, body := getWait(t, srv.URL, waitID); resp.StatusCode != http.StatusOK || !strings.Contains(body, `http-equiv="refresh"`) {
		t.Fatalf("wait before answer: status %d", resp.StatusCode)
	}
	p := pendingOnPhone(t, ctl)
	if p == nil || p["client_name"] != "Test Client" || p["returns_to"] != "client.example" {
		t.Fatalf("phone shows %v", p)
	}
	choices := choicesOf(p)
	if len(choices) != 3 || !contains(choices, digits) {
		t.Fatalf("choices %v must be three and hold the browser's %s", choices, digits)
	}
	// The browser's secret id never reaches the app.
	if strings.Contains(mustJSON(p), waitID) {
		t.Fatal("control status leaks the browser's wait id")
	}
	if status, out := decide(t, ctl, p["ref"].(string), digits); status != http.StatusOK || out["approved"] != true {
		t.Fatalf("decide: status %d body %v", status, out)
	}
	resp, _ := getWait(t, srv.URL, waitID)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("wait after approval: status %d, want 302", resp.StatusCode)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if loc.Host != "client.example" || loc.Query().Get("state") != "state-xyz" || loc.Query().Get("code") == "" {
		t.Fatalf("redirect = %s", loc)
	}
	if code, out := exchange(t, srv, url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"code_verifier": {testVerifier}, "client_id": {client}, "redirect_uri": {testRedirect}}); code != http.StatusOK {
		t.Fatalf("token exchange: status %d body %v", code, out)
	}
	// The code is handed out once.
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("a second visit got another code")
	}
	if pendingOnPhone(t, ctl) != nil {
		t.Fatal("request still waiting after it was approved")
	}
}

func TestPhoneApprovalWrongPickDeclinesAndCounts(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	client := registerClient(t, srv, testRedirect)
	waitID, digits := askPhone(t, srv.URL, client)
	p := pendingOnPhone(t, ctl)
	wrong := ""
	for _, c := range choicesOf(p) {
		if c != digits {
			wrong = c
		}
	}
	if status, out := decide(t, ctl, p["ref"].(string), wrong); status != http.StatusOK || out["approved"] != false {
		t.Fatalf("wrong pick: status %d body %v", status, out)
	}
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("a wrong pick must not issue a code")
	}
	app.mu.Lock()
	failures := app.pairFailures
	app.mu.Unlock()
	if failures != 1 {
		t.Fatalf("pairFailures = %d, want the wrong pick counted", failures)
	}
}

func TestPhoneApprovalDenyButton(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	client := registerClient(t, srv, testRedirect)
	waitID, _ := askPhone(t, srv.URL, client)
	p := pendingOnPhone(t, ctl)
	if status, out := decide(t, ctl, p["ref"].(string), ""); status != http.StatusOK || out["approved"] != false {
		t.Fatalf("deny: status %d body %v", status, out)
	}
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("deny issued a code")
	}
}

// A second request while one waits means someone else may be racing the
// owner: both are dropped and only the 6-digit code works until the window
// has passed.
func TestPhoneApprovalContestedFallsBackToCode(t *testing.T) {
	app, clock, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	first := registerClient(t, srv, testRedirect)
	second := registerClient(t, srv, testRedirect)
	waitID, _ := askPhone(t, srv.URL, first)
	resp, _ := postAuthorize(t, srv, askPhoneForm(second))
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("second ask_phone: status %d, want 409", resp.StatusCode)
	}
	if p := pendingOnPhone(t, ctl); p != nil {
		t.Fatalf("a contested request must not stay on the phone: %v", p)
	}
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("contested request issued a code")
	}
	clock.t = clock.t.Add(5 * time.Minute)
	if resp, _ := postAuthorize(t, srv, askPhoneForm(first)); resp.StatusCode != http.StatusConflict {
		t.Fatalf("ask_phone during the cool-down: status %d, want 409", resp.StatusCode)
	}
	// The 6-digit code still works.
	approve(t, srv, first)
	clock.t = clock.t.Add(phoneApprovalCooldown)
	askPhone(t, srv.URL, first)
}

func TestPhoneApprovalExpires(t *testing.T) {
	app, clock, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	client := registerClient(t, srv, testRedirect)
	waitID, digits := askPhone(t, srv.URL, client)
	p := pendingOnPhone(t, ctl)
	clock.t = clock.t.Add(phoneApprovalTTL + time.Second)
	if pendingOnPhone(t, ctl) != nil {
		t.Fatal("expired request still shown on the phone")
	}
	if status, _ := decide(t, ctl, p["ref"].(string), digits); status != http.StatusConflict {
		t.Fatalf("decide after expiry: status %d, want 409", status)
	}
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("expired request issued a code")
	}
}

func TestPhoneApprovalRefusedWhenWindowClosedBeforeAnswer(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	client := registerClient(t, srv, testRedirect)
	waitID, digits := askPhone(t, srv.URL, client)
	p := pendingOnPhone(t, ctl)
	app.pairingCode = func() (string, error) { return "", errors.New("closed") }
	if status, _ := decide(t, ctl, p["ref"].(string), digits); status != http.StatusConflict {
		t.Fatalf("decide after the window closed: status %d, want 409", status)
	}
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("closed window issued a code")
	}
}

func TestPhoneApprovalUnknownWaitID(t *testing.T) {
	app, _, srv := newTestApp(t)
	_ = newControlServer(t, app)
	client := registerClient(t, srv, testRedirect)
	askPhone(t, srv.URL, client)
	if resp, _ := getWait(t, srv.URL, "not-the-id"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown id: status %d, want 404", resp.StatusCode)
	}
}

func TestPhoneApprovalPausedAndRevoked(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	client := registerClient(t, srv, testRedirect)
	waitID, digits := askPhone(t, srv.URL, client)
	p := pendingOnPhone(t, ctl)
	app.revokeAll()
	if pendingOnPhone(t, ctl) != nil {
		t.Fatal("Revoke All left a request on the phone")
	}
	if status, _ := decide(t, ctl, p["ref"].(string), digits); status != http.StatusConflict {
		t.Fatalf("decide after Revoke All: status %d, want 409", status)
	}
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("Revoke All did not stop the code")
	}
	client = registerClient(t, srv, testRedirect)
	app.setPaused(true)
	if resp, _ := postAuthorize(t, srv, askPhoneForm(client)); resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("ask_phone while paused: status %d, want 503", resp.StatusCode)
	}
}

func TestPhoneApprovalChoicesAreDistinctTwoDigits(t *testing.T) {
	for i := 0; i < 200; i++ {
		digits, choices := newPhoneApprovalDigits()
		if len(choices) != 3 || !contains(choices, digits) {
			t.Fatalf("choices %v digits %s", choices, digits)
		}
		seen := map[string]bool{}
		for _, c := range choices {
			if len(c) != 2 || c[0] < '1' || c[0] > '9' || c[1] < '0' || c[1] > '9' || seen[c] {
				t.Fatalf("bad choices %v", choices)
			}
			seen[c] = true
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestConsentPageOffersPhoneApprovalAfterTheMainButton(t *testing.T) {
	_, _, srv := newTestApp(t)
	client := registerClient(t, srv, testRedirect)
	q := authorizeForm(client, "")
	q.Del("pairing_code")
	resp, err := http.Get(srv.URL + "/oauth/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	body := string(b)
	main, phone := strings.Index(body, `<button type="submit">`), strings.Index(body, `name="ask_phone"`)
	if main < 0 || phone < 0 || phone < main || !strings.Contains(body[phone-200:phone+60], "formnovalidate") {
		t.Fatalf("phone button missing, before the main button, or validated: main=%d phone=%d", main, phone)
	}
}
