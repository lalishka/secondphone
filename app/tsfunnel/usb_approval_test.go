package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func usb(t *testing.T, app *App, body map[string]string) (int, map[string]any) {
	t.Helper()
	ctl := newControlServer(t, app)
	raw, _ := json.Marshal(body)
	return control(t, ctl, "secret", "POST", "/control/usb-approval", string(raw))
}

// armTicket arms approval over USB with a fresh ticket, as the CLI does, and
// returns the ticket the CLI keeps.
func armTicket(t *testing.T, app *App) string {
	t.Helper()
	n := randomB64(32)
	sum := sha256.Sum256([]byte(n))
	if status, out := usb(t, app, map[string]string{"action": "arm", "ticket": hex.EncodeToString(sum[:])}); status != http.StatusOK || out["ok"] != true {
		t.Fatalf("arm: status %d body %v", status, out)
	}
	return n
}

// claim opens the claim link in "the browser" and returns its cookie.
func claim(t *testing.T, srvURL, ticket string) (int, string) {
	t.Helper()
	resp, err := noRedirect.Get(srvURL + "/oauth/usb-claim?t=" + url.QueryEscape(ticket))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == usbCookie {
			if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/oauth" {
				t.Fatalf("cookie flags: %+v", c)
			}
			return resp.StatusCode, c.Value
		}
	}
	return resp.StatusCode, ""
}

// askPhoneAs is askPhone from a browser that may hold the claim cookie.
func askPhoneAs(t *testing.T, srvURL, clientID, cookie string) (status int, id string) {
	t.Helper()
	req, _ := http.NewRequest("POST", srvURL+"/oauth/authorize", strings.NewReader(askPhoneForm(clientID).Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: usbCookie, Value: cookie})
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	_, _ = io.Copy(&b, resp.Body)
	if m := waitLinkRE.FindStringSubmatch(b.String()); m != nil {
		id = m[1]
	}
	return resp.StatusCode, id
}

func windowClosed(app *App) {
	app.pairingCode = func() (string, error) { return "", errors.New("closed") }
	forgetWindow(app)
}

// forgetWindow stands for the second that passes after the owner's tap
// (windowCacheTTL), where the clock stands still.
func forgetWindow(app *App) {
	app.window.mu.Lock()
	app.window.at = time.Time{}
	app.window.mu.Unlock()
}

func TestUsbApprovalApprovesTheClaimedBrowserOnly(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	// Arming does not open the pairing window: a stranger finds it closed.
	windowClosed(app)
	ticket := armTicket(t, app)
	stranger := registerClient(t, srv, testRedirect)
	if status, _ := askPhoneAs(t, srv.URL, stranger, ""); status == http.StatusOK {
		t.Fatal("a stranger parked a request while only the cable was armed")
	}
	status, cookie := claim(t, srv.URL, ticket)
	if status != http.StatusOK || cookie == "" {
		t.Fatalf("claim: status %d cookie %q", status, cookie)
	}
	if status, again := claim(t, srv.URL, ticket); status == http.StatusOK || again != "" {
		t.Fatal("a ticket was claimed twice")
	}
	if _, forged := askPhoneAs(t, srv.URL, stranger, "forged"); forged != "" {
		t.Fatal("a wrong cookie parked a request")
	}
	client := registerClient(t, srv, testRedirect)
	status, waitID := askPhoneAs(t, srv.URL, client, cookie)
	if status != http.StatusOK || waitID == "" {
		t.Fatalf("claimed browser: status %d", status)
	}
	_, pending := usb(t, app, map[string]string{"action": "pending"})
	if pending["bound"] != true || pending["ref"] == nil {
		t.Fatalf("pending: %v", pending)
	}
	if strings.Contains(mustJSON(pending), waitID) {
		t.Fatal("pending leaks the browser's wait id")
	}
	// The name plays no part: the ref alone, of the bound request.
	status, out := usb(t, app, map[string]string{"action": "approve", "ref": pending["ref"].(string)})
	if status != http.StatusOK || out["approved"] != true {
		t.Fatalf("approve: status %d body %v", status, out)
	}
	if pendingOnPhone(t, ctl) != nil {
		t.Fatal("an approved request is still shown on the phone")
	}
	resp, _ := getWait(t, srv.URL, waitID)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("wait after USB approval: status %d, want 302", resp.StatusCode)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if code, body := exchange(t, srv, url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"code_verifier": {testVerifier}, "client_id": {client}, "redirect_uri": {testRedirect}}); code != http.StatusOK {
		t.Fatalf("token exchange: status %d body %v", code, body)
	}
	// One arm approves one request: the cookie is spent too.
	client2 := registerClient(t, srv, testRedirect)
	if status, _ := askPhoneAs(t, srv.URL, client2, cookie); status == http.StatusOK {
		t.Fatal("a used cookie parked a second request")
	}
	if _, p := usb(t, app, map[string]string{"action": "pending"}); p["armed"] != false {
		t.Fatalf("still armed after one approval: %v", p)
	}
}

// The window is open (the owner tapped Connect a new AI): a stranger's request
// is never the one approved over the cable, and cannot crowd the owner's out.
func TestUsbApprovalStrangerCannotTakeOrBlockTheBoundRequest(t *testing.T) {
	app, _, srv := newTestApp(t)
	ticket := armTicket(t, app)
	_, cookie := claim(t, srv.URL, ticket)
	stranger := registerClient(t, srv, testRedirect)
	strangerWait, _ := askPhone(t, srv.URL, stranger)
	_, p := usb(t, app, map[string]string{"action": "pending"})
	if p["bound"] == true {
		t.Fatal("a stranger's request is bound")
	}
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("a stranger's request was approved over USB")
	}
	// The owner's request replaces it instead of contesting it.
	owner := registerClient(t, srv, testRedirect)
	if status, _ := askPhoneAs(t, srv.URL, owner, cookie); status != http.StatusOK {
		t.Fatalf("bound request refused after a stranger's: %d", status)
	}
	if resp, _ := getWait(t, srv.URL, strangerWait); resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusOK {
		t.Fatalf("stranger's request survived: %d", resp.StatusCode)
	}
	// A stranger arriving now does not drop the owner's.
	if status, _ := askPhoneAs(t, srv.URL, registerClient(t, srv, testRedirect), ""); status == http.StatusOK {
		t.Fatal("a stranger parked over the bound request")
	}
	_, p = usb(t, app, map[string]string{"action": "pending"})
	if p["bound"] != true {
		t.Fatalf("bound request dropped: %v", p)
	}
	if status, out := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p)}); status != http.StatusOK || out["approved"] != true {
		t.Fatalf("approve: %d %v", status, out)
	}
}

func TestUsbArmNeedsATicket(t *testing.T) {
	app, _, _ := newTestApp(t)
	for _, tk := range []string{"", "abc", strings.Repeat("g", 64)} {
		if status, _ := usb(t, app, map[string]string{"action": "arm", "ticket": tk}); status == http.StatusOK {
			t.Fatalf("armed with ticket %q", tk)
		}
	}
}

func TestUsbClaimRefused(t *testing.T) {
	app, _, srv := newTestApp(t)
	if status, cookie := claim(t, srv.URL, "nothing-armed"); status == http.StatusOK || cookie != "" {
		t.Fatal("claimed with nothing armed")
	}
	ticket := armTicket(t, app)
	if status, cookie := claim(t, srv.URL, ticket+"x"); status == http.StatusOK || cookie != "" {
		t.Fatal("claimed with a wrong ticket")
	}
	app.setPaused(true)
	if status, cookie := claim(t, srv.URL, ticket); status == http.StatusOK || cookie != "" {
		t.Fatal("claimed after Pause ended the arm")
	}
}

// F-01: any approval ends the arm, the 6-digit code too.
func TestAnyApprovalEndsTheArm(t *testing.T) {
	app, _, srv := newTestApp(t)
	ticket := armTicket(t, app)
	_, cookie := claim(t, srv.URL, ticket)
	client := registerClient(t, srv, testRedirect)
	resp, err := noRedirect.PostForm(srv.URL+"/oauth/authorize", authorizeForm(client, testCode))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("code approval: %d", resp.StatusCode)
	}
	if _, p := usb(t, app, map[string]string{"action": "pending"}); p["armed"] != false {
		t.Fatalf("still armed after an approval by code: %v", p)
	}
	if status, _ := askPhoneAs(t, srv.URL, registerClient(t, srv, testRedirect), cookie); status == http.StatusOK {
		// The window is open in this test, so the request parks; it must not be bound.
		if _, p := usb(t, app, map[string]string{"action": "pending"}); p["bound"] == true {
			t.Fatal("the cookie still binds after the arm ended")
		}
	}
}

func refOf(p map[string]any) string {
	s, _ := p["ref"].(string)
	return s
}

func TestUsbApprovalRefused(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string
	}{
		{"no pending request", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			app.mu.Lock()
			app.phoneApproval = nil
			app.mu.Unlock()
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"wrong ref", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			return map[string]string{"action": "approve", "ref": ref + "x", "client_name": "Test Client"}
		}},
		{"request expired", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			clock.t = clock.t.Add(phoneApprovalTTL + time.Second)
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"arm expired", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			app.mu.Lock()
			app.usbArmedUntil = clock.t
			app.mu.Unlock()
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"paused", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			app.setPaused(true)
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"revoked all", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			app.revokeAll()
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"missing ref", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			return map[string]string{"action": "approve", "client_name": "Test Client"}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			app, clock, srv := newTestApp(t)
			_, cookie := claim(t, srv.URL, armTicket(t, app))
			client := registerClient(t, srv, testRedirect)
			_, waitID := askPhoneAs(t, srv.URL, client, cookie)
			_, p := usb(t, app, map[string]string{"action": "pending"})
			status, out := usb(t, app, c.run(t, app, clock, refOf(p)))
			if status == http.StatusOK || out["approved"] == true {
				t.Fatalf("approved: status %d body %v", status, out)
			}
			if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
				t.Fatal("a refused USB approval issued a code")
			}
		})
	}
}

// A request that was already waiting before the cable armed approval is not
// the one the person at the computer asked for.
func TestUsbApprovalIgnoresARequestFromBeforeTheArm(t *testing.T) {
	app, clock, srv := newTestApp(t)
	client := registerClient(t, srv, testRedirect)
	waitID, _ := askPhone(t, srv.URL, client)
	clock.t = clock.t.Add(time.Second)
	armTicket(t, app)
	_, p := usb(t, app, map[string]string{"action": "pending"})
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("a request from before the arm was approved")
	}
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("a request from before the arm got a code")
	}
}

func TestUsbApprovalWithoutArmIsRefused(t *testing.T) {
	app, _, srv := newTestApp(t)
	client := registerClient(t, srv, testRedirect)
	askPhone(t, srv.URL, client)
	_, p := usb(t, app, map[string]string{"action": "pending"})
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("approved without an arm")
	}
}

func TestUsbApprovalArmRefusedWhilePaused(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.setPaused(true)
	if status, _ := usb(t, app, map[string]string{"action": "arm", "ticket": strings.Repeat("a", 64)}); status == http.StatusOK {
		t.Fatal("armed while paused")
	}
}

// Remote callers never reach the endpoint: it is on the sealed loopback
// control API only, and no MCP tool or public route names it.
func TestUsbApprovalIsNotReachableRemotely(t *testing.T) {
	app, _, srv := newTestApp(t)
	for _, method := range []string{"GET", "POST"} {
		req, _ := http.NewRequest(method, srv.URL+"/control/usb-approval", strings.NewReader(`{"action":"arm"}`))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("public %s /control/usb-approval answered 200", method)
		}
	}
	// Without the local secret the control link refuses it too.
	ctl := newControlServer(t, app)
	if status, _ := control(t, ctl, "wrong-secret", "POST", "/control/usb-approval", `{"action":"arm"}`); status == http.StatusOK {
		t.Fatal("control link accepted a wrong secret")
	}
	app.mu.Lock()
	armed := !app.usbArmedUntil.IsZero()
	app.mu.Unlock()
	if armed {
		t.Fatal("a remote call armed USB approval")
	}
	for _, tool := range mcpToolNames() {
		if strings.Contains(tool, "usb") || strings.Contains(tool, "approv") || strings.Contains(tool, "shell") {
			t.Fatalf("MCP tool %q could reach approval", tool)
		}
	}
}

func mcpToolNames() []string {
	var names []string
	for _, t := range mcpTools {
		if n, ok := t["name"].(string); ok {
			names = append(names, n)
		}
	}
	return names
}

// Pause ends the arm: resuming does not bring it back.
func TestUsbApprovalPauseEndsTheArm(t *testing.T) {
	app, _, srv := newTestApp(t)
	_, cookie := claim(t, srv.URL, armTicket(t, app))
	app.setPaused(true)
	app.setPaused(false)
	client := registerClient(t, srv, testRedirect)
	askPhoneAs(t, srv.URL, client, cookie)
	_, p := usb(t, app, map[string]string{"action": "pending"})
	if p["armed"] == true {
		t.Fatal("still armed after Pause")
	}
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("approved with an arm from before Pause")
	}
}

// secondphone approve --off ends an arm early, also while paused.
func TestUsbApprovalDisarm(t *testing.T) {
	app, _, srv := newTestApp(t)
	_, cookie := claim(t, srv.URL, armTicket(t, app))
	app.setPaused(true)
	if status, out := usb(t, app, map[string]string{"action": "disarm"}); status != http.StatusOK || out["ok"] != true {
		t.Fatalf("disarm while paused: %d %v", status, out)
	}
	app.setPaused(false)
	client := registerClient(t, srv, testRedirect)
	askPhoneAs(t, srv.URL, client, cookie)
	_, p := usb(t, app, map[string]string{"action": "pending"})
	if p["armed"] != false || p["bound"] == true {
		t.Fatalf("still armed after disarm: %v", p)
	}
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("approved after disarm")
	}
}
