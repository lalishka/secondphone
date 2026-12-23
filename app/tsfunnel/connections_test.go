package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// connFixture is a phone whose owner has not opened the pairing window, with
// one connected AI ("driver", full control) and the notices the app received.
type connFixture struct {
	app     *App
	clock   *fakeClock
	srv     *httptest.Server
	ctl     *httptest.Server
	mu      sync.Mutex
	notices []bridgeRequest
}

func newConnFixture(t *testing.T, allowed bool) *connFixture {
	t.Helper()
	f := &connFixture{}
	f.app = newBridgeApp(t, func(req bridgeRequest) any {
		if req.Action == "connection_notice" {
			f.mu.Lock()
			f.notices = append(f.notices, req)
			f.mu.Unlock()
		}
		return map[string]any{"ok": true}
	})
	f.clock = &fakeClock{t: time.Unix(1_800_000_000, 0)}
	f.app.now = f.clock.now
	f.app.pairingCode = func() (string, error) { return "", errors.New("no window") }
	f.srv = httptest.NewServer(f.app)
	t.Cleanup(f.srv.Close)
	f.ctl = newControlServer(t, f.app)
	f.app.setAgentConnections(allowed)
	return f
}

func (f *connFixture) seen() []bridgeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bridgeRequest(nil), f.notices...)
}

// ai connects an AI and returns the caller its token stands for.
func (f *connFixture) ai(id, name, scope string) rpcCaller {
	tok := "tok_" + id
	f.app.mu.Lock()
	defer f.app.mu.Unlock()
	f.app.state.Clients[id] = OAuthClient{ClientID: id, ClientName: name, CreatedAt: 1}
	f.app.state.Tokens[tokenHash(tok)] = TokenRecord{ClientID: id, Scope: scope, ExpiresAt: f.app.now().Add(time.Hour).UnixMilli()}
	return rpcCaller{ClientID: id, ClientName: name, Scope: scope, TokenHash: tokenHash(tok), AuthGen: f.app.authGen.Load()}
}

func (f *connFixture) call(t *testing.T, c rpcCaller, args map[string]any) (map[string]any, bool) {
	t.Helper()
	text, isErr := callTool(t, f.app, asCaller(c), "phone_connections", args)
	return decode(t, text), isErr
}

func (f *connFixture) must(t *testing.T, c rpcCaller, args map[string]any) map[string]any {
	t.Helper()
	out, isErr := f.call(t, c, args)
	if isErr {
		t.Fatalf("phone_connections %v: %v", args, out)
	}
	return out
}

func (f *connFixture) refused(t *testing.T, c rpcCaller, args map[string]any, code string) {
	t.Helper()
	out, isErr := f.call(t, c, args)
	if !isErr || out["error_code"] != code {
		t.Fatalf("phone_connections %v = %v, want %s", args, out, code)
	}
	if out["hint"] == nil || out["hint"] == "" {
		t.Errorf("%s has no hint", code)
	}
}

func waitingOf(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	var rows []map[string]any
	raw, _ := json.Marshal(out["waiting"])
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

// The whole of (a): an AI lets a new AI in and nobody touches the phone.
func TestAgentApprovesANewConnection(t *testing.T) {
	f := newConnFixture(t, true)
	driver := f.ai("driver", "Claude", scopeFull)
	f.must(t, driver, map[string]any{"action": "open"})
	client := registerClient(t, f.srv, testRedirect)
	waitID, digits := askPhone(t, f.srv.URL, client)

	listed := f.must(t, driver, map[string]any{"action": "list"})
	rows := waitingOf(t, listed)
	if len(rows) != 1 || rows[0]["client_name"] != "Test Client" || rows[0]["returns_to"] != "client.example" {
		t.Fatalf("waiting = %v", rows)
	}
	raw := mustJSON(listed)
	for name, secret := range map[string]string{"wait id": waitID, "number": `"` + digits + `"`, "choices": "choices"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("list shows the %s: %s", name, raw)
		}
	}
	out := f.must(t, driver, map[string]any{"action": "approve", "request": rows[0]["request"], "number": digits})
	if out["approved"] != true || out["outcome"] != outcomeSent {
		t.Fatalf("approve = %v", out)
	}
	resp, _ := getWait(t, f.srv.URL, waitID)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || loc.Query().Get("code") == "" {
		t.Fatalf("the browser got no code: %d", resp.StatusCode)
	}
	if code, body := exchange(t, f.srv, url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"code_verifier": {testVerifier}, "client_id": {client}, "redirect_uri": {testRedirect}}); code != http.StatusOK {
		t.Fatalf("token: %d %v", code, body)
	}
	if list := mustJSON(f.must(t, driver, map[string]any{"action": "list"})["connected"]); !strings.Contains(list, client) {
		t.Fatalf("the new AI is not listed as connected: %s", list)
	}
	// Who let whom in: in the log, and one line on the phone.
	var paired *activityEntry
	for _, e := range f.app.activity.list() {
		if e.Kind == activityPaired {
			paired = &e
			break
		}
	}
	if paired == nil || paired.ClientName != "Test Client" || paired.By != "Claude" {
		t.Fatalf("activity = %+v", paired)
	}
	for i := 0; i < 200 && len(f.seen()) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	n := f.seen()
	if len(n) != 1 || n[0].Params["kind"] != "approved" || n[0].Params["client_name"] != "Test Client" || n[0].CallerName != "Claude" {
		t.Fatalf("notices = %+v", n)
	}
	// One open window lets one AI in.
	other := registerClient(t, f.srv, testRedirect)
	if resp, _ := postAuthorize(t, f.srv, askPhoneForm(other)); resp.StatusCode != http.StatusConflict {
		t.Fatalf("the window stayed open after the approval: %d", resp.StatusCode)
	}
}

// The whole of (b): the AI disappears from the list with its scripts.
func TestAgentRevokesAnotherConnection(t *testing.T) {
	f := newConnFixture(t, true)
	driver, muse := f.ai("driver", "Claude", scopeFull), f.ai("client_muse", "Muse", scopeFull)
	saveAs(t, f.app, muse, "muse-job", "return 1")
	saveAs(t, f.app, driver, "my-job", "return 2")
	out := f.must(t, driver, map[string]any{"action": "revoke", "client_id": "client_muse"})
	if out["revoked"] != true || out["outcome"] != outcomeSent {
		t.Fatalf("revoke = %v", out)
	}
	if list := mustJSON(f.must(t, driver, map[string]any{"action": "list"})); strings.Contains(list, "client_muse") || !strings.Contains(list, "driver") {
		t.Fatalf("list after the revoke: %s", list)
	}
	if !f.app.callerRevoked(muse) {
		t.Fatal("the revoked AI's token still works")
	}
	if _, ok := f.app.scripts.get("muse-job"); ok {
		t.Fatal("the revoked AI's script is still there")
	}
	if _, ok := f.app.scripts.get("my-job"); !ok {
		t.Fatal("another AI's script went with it")
	}
	found := false
	for _, e := range f.app.activity.list() {
		found = found || e.Kind == activityClientRevoked && e.ClientName == "Muse" && e.By == "Claude"
	}
	n := f.seen()
	if !found || len(n) != 1 || n[0].Params["kind"] != "revoked" || n[0].Params["client_id"] != "client_muse" || n[0].CallerName != "Claude" {
		t.Fatalf("recorded=%v notices=%+v", found, n)
	}
	f.refused(t, driver, map[string]any{"action": "revoke", "client_id": "client_muse"}, "client_not_found")
	f.refused(t, driver, map[string]any{"action": "revoke", "client_id": "driver"}, "own_connection")
}

// Off (the default) every action is refused, and nothing on the public side
// or in a tool turns it on.
func TestAgentConnectionsAreOffByDefault(t *testing.T) {
	f := newConnFixture(t, false)
	if newApp(t.TempDir(), "http://127.0.0.1:1/rpc", "s").agentConn.Load() {
		t.Fatal("a fresh phone lets AIs approve")
	}
	driver, _ := f.ai("driver", "Claude", scopeFull), f.ai("client_muse", "Muse", scopeFull)
	for _, args := range []map[string]any{{"action": "list"}, {"action": "open"}, {"action": "approve", "request": "x", "number": "12"},
		{"action": "decline", "request": "x"}, {"action": "revoke", "client_id": "client_muse"}} {
		f.refused(t, driver, args, "connections_off")
	}
	client := registerClient(t, f.srv, testRedirect)
	if resp, _ := postAuthorize(t, f.srv, askPhoneForm(client)); resp.StatusCode != http.StatusConflict {
		t.Fatalf("a request was taken with the switch off: %d", resp.StatusCode)
	}
	if resp, err := http.Post(f.srv.URL+"/control/agent-connections", "application/json", strings.NewReader(`{"allow":true}`)); err == nil {
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("the public side has the switch")
		}
	}
	for _, bad := range []string{`{}`, `{"allow":"yes"}`, `{"allow":true,"x":1}`, `nope`} {
		if status, _ := control(t, f.ctl, "secret", "POST", "/control/agent-connections", bad); status != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, status)
		}
	}
	for _, allow := range []bool{true, false} {
		body, _ := json.Marshal(map[string]bool{"allow": allow})
		if status, _ := control(t, f.ctl, "secret", "POST", "/control/agent-connections", string(body)); status != http.StatusOK {
			t.Fatalf("switch %v: %d", allow, status)
		}
		if _, st := control(t, f.ctl, "secret", "GET", "/control/status", ""); st["agent_connections"] != allow {
			t.Fatalf("status = %v, want %v", st["agent_connections"], allow)
		}
	}
	f.refused(t, driver, map[string]any{"action": "list"}, "connections_off")
}

// Someone who is not connected cannot get in by themselves, and a read-only
// AI cannot let anyone in.
func TestAgentConnectionsNeedAConnectedAIWithControl(t *testing.T) {
	f := newConnFixture(t, true)
	reader := f.ai("reader", "Reader", scopeRead)
	f.refused(t, reader, map[string]any{"action": "open"}, "insufficient_scope")
	legacy := f.ai("legacy", "Legacy", "")
	f.refused(t, legacy, map[string]any{"action": "open"}, "insufficient_scope")
	text, isErr := callTool(t, f.app, context.Background(), "phone_connections", map[string]any{"action": "open"})
	if !isErr || !strings.Contains(text, "insufficient_scope") {
		t.Fatalf("no caller: %s", text)
	}
	body := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "phone_connections", "arguments": map[string]any{"action": "open"}}}
	if code, _ := postMCPBody(t, f.srv, "not-a-token", body); code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d", code)
	}
	// The switch alone opens no window.
	client := registerClient(t, f.srv, testRedirect)
	if resp, _ := postAuthorize(t, f.srv, askPhoneForm(client)); resp.StatusCode != http.StatusConflict {
		t.Fatalf("a stranger parked a request without a window: %d", resp.StatusCode)
	}
	for _, tool := range f.app.toolsForCaller(reader) {
		if tool["name"] == "phone_connections" {
			t.Fatal("listed for a read-only AI")
		}
	}
}

// The number ties the approval to the page the person or AI is looking at.
func TestAgentApprovalNeedsTheNumberOfThePage(t *testing.T) {
	f := newConnFixture(t, true)
	driver := f.ai("driver", "Claude", scopeFull)
	f.must(t, driver, map[string]any{"action": "open"})
	client := registerClient(t, f.srv, testRedirect)
	waitID, digits := askPhone(t, f.srv.URL, client)
	req := waitingOf(t, f.must(t, driver, map[string]any{"action": "list"}))[0]["request"]
	for _, args := range []map[string]any{
		{"action": "approve", "request": req},
		{"action": "approve", "request": req, "number": ""},
		{"action": "approve", "request": req, "number": "1"},
		{"action": "approve", "request": req, "number": 42.0},
		{"action": "approve", "number": digits},
		{"action": "approve", "request": req, "number": digits, "extra": 1},
		{"action": "revoke"}, {"action": "list", "number": digits}, {"action": "nope"}, {},
	} {
		if out, isErr := f.call(t, driver, args); !isErr || out["error_code"] != "invalid_args" {
			t.Fatalf("%v = %v, want invalid_args", args, out)
		}
	}
	f.refused(t, driver, map[string]any{"action": "approve", "request": "other", "number": digits}, "not_waiting")
	wrong := otherNumber(digits)
	for try := 1; try <= agentTriesPerRequest; try++ {
		out, _ := f.call(t, driver, map[string]any{"action": "approve", "request": req, "number": wrong})
		if out["error_code"] != "wrong_number" || out["tries_left"] != float64(agentTriesPerRequest-try) {
			t.Fatalf("wrong number %d: %v", try, out)
		}
	}
	if !strings.Contains(errorHints["wrong_number"], "consent page") {
		t.Error("the hint does not say where the number is")
	}
	// The request is gone, the right number included. The owner's 6-digit
	// code is not locked by it: nobody has to touch the phone.
	f.refused(t, driver, map[string]any{"action": "approve", "request": req, "number": digits}, "not_waiting")
	if resp, _ := getWait(t, f.srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("a wrong number let the AI in")
	}
	if f.app.pairFailures != 0 {
		t.Fatalf("pairFailures = %d, want 0", f.app.pairFailures)
	}
}

// A slip or two is forgiven.
func TestAgentApprovalAfterAWrongNumber(t *testing.T) {
	f := newConnFixture(t, true)
	driver := f.ai("driver", "Claude", scopeFull)
	req, digits := f.park(t, driver)
	f.refused(t, driver, map[string]any{"action": "approve", "request": req, "number": otherNumber(digits)}, "wrong_number")
	f.must(t, driver, map[string]any{"action": "approve", "request": req, "number": digits})
}

// park opens the window and has a new AI ask; it returns the request and the
// number on its consent page.
func (f *connFixture) park(t *testing.T, c rpcCaller) (req, digits string) {
	t.Helper()
	f.must(t, c, map[string]any{"action": "open"})
	_, digits = askPhone(t, f.srv.URL, registerClient(t, f.srv, testRedirect))
	return waitingOf(t, f.must(t, c, map[string]any{"action": "list"}))[0]["request"].(string), digits
}

func otherNumber(digits string) string {
	if digits == "10" {
		return "11"
	}
	return "10"
}

// New requests do not give fresh guesses for ever: each connection has a
// limit an hour, and so have all of them together.
func TestAgentWrongNumbersAreLimitedPerHour(t *testing.T) {
	f := newConnFixture(t, true)
	driver := f.ai("driver", "Claude", scopeFull)
	wrong := func(c rpcCaller, n int) {
		t.Helper()
		for n > 0 {
			req, digits := f.park(t, c)
			for i := 0; i < agentTriesPerRequest && n > 0; i++ {
				f.refused(t, c, map[string]any{"action": "approve", "request": req, "number": otherNumber(digits)}, "wrong_number")
				n--
			}
			f.call(t, c, map[string]any{"action": "decline", "request": req})
		}
	}
	wrong(driver, agentTriesPerCaller)
	req, digits := f.park(t, driver)
	out, _ := f.call(t, driver, map[string]any{"action": "approve", "request": req, "number": digits})
	if out["error_code"] != "too_many_tries" || out["retry_after_ms"] != float64(time.Hour.Milliseconds()) {
		t.Fatalf("over the limit: %v", out)
	}
	// Another AI still can, until all of them together reach theirs.
	second := f.ai("second", "Codex", scopeFull)
	f.must(t, second, map[string]any{"action": "approve", "request": req, "number": digits})
	for i := agentTriesPerCaller; i < agentTriesPerPhone; i++ {
		wrong(f.ai("ai"+string(rune('a'+i)), "AI", scopeFull), 1)
	}
	req, digits = f.park(t, second)
	f.refused(t, second, map[string]any{"action": "approve", "request": req, "number": digits}, "too_many_tries")
	f.clock.t = f.clock.t.Add(time.Hour)
	req, digits = f.park(t, driver)
	f.must(t, driver, map[string]any{"action": "approve", "request": req, "number": digits})
}

func TestAgentDeclinesARequest(t *testing.T) {
	f := newConnFixture(t, true)
	driver := f.ai("driver", "Claude", scopeFull)
	f.must(t, driver, map[string]any{"action": "open"})
	client := registerClient(t, f.srv, testRedirect)
	waitID, _ := askPhone(t, f.srv.URL, client)
	req := waitingOf(t, f.must(t, driver, map[string]any{"action": "list"}))[0]["request"]
	if out := f.must(t, driver, map[string]any{"action": "decline", "request": req}); out["declined"] != true {
		t.Fatalf("decline = %v", out)
	}
	if resp, _ := getWait(t, f.srv.URL, waitID); resp.StatusCode != http.StatusForbidden || f.app.pairFailures != 0 {
		t.Fatalf("after a decline: %d, failures %d", resp.StatusCode, f.app.pairFailures)
	}
}

// Whatever takes access away also takes back an approval still on its way.
func TestAgentApprovalEndsWithWhatAllowedIt(t *testing.T) {
	for name, end := range map[string]func(f *connFixture){
		"the approving AI is revoked": func(f *connFixture) { f.app.revokeClient("driver") },
		"revoke all":                  func(f *connFixture) { f.app.revokeAll() },
		"pause, then resume":          func(f *connFixture) { f.app.setPaused(true); f.app.setPaused(false) },
	} {
		f := newConnFixture(t, true)
		driver := f.ai("driver", "Claude", scopeFull)
		f.must(t, driver, map[string]any{"action": "open"})
		waitID, digits := askPhone(t, f.srv.URL, registerClient(t, f.srv, testRedirect))
		req := waitingOf(t, f.must(t, driver, map[string]any{"action": "list"}))[0]["request"]
		f.must(t, driver, map[string]any{"action": "approve", "request": req, "number": digits})
		end(f)
		if resp, _ := getWait(t, f.srv.URL, waitID); resp.StatusCode == http.StatusFound {
			t.Errorf("%s: the new AI still got in", name)
		}
	}
	for name, end := range map[string]func(f *connFixture){
		"switch off": func(f *connFixture) { f.app.setAgentConnections(false); f.app.setAgentConnections(true) },
		"pause":      func(f *connFixture) { f.app.setPaused(true); f.app.setPaused(false) },
		"revoke all": func(f *connFixture) { f.app.revokeAll() },
		"time":       func(f *connFixture) { f.clock.t = f.clock.t.Add(agentWindowTTL) },
	} {
		f := newConnFixture(t, true)
		f.must(t, f.ai("driver", "Claude", scopeFull), map[string]any{"action": "open"})
		end(f)
		if resp, _ := postAuthorize(t, f.srv, askPhoneForm(registerClient(t, f.srv, testRedirect))); resp.StatusCode != http.StatusConflict {
			t.Errorf("%s: the window stayed open (%d)", name, resp.StatusCode)
		}
	}
	// A caller that lost its access meanwhile changes nothing.
	f := newConnFixture(t, true)
	driver, _ := f.ai("driver", "Claude", scopeFull), f.ai("client_muse", "Muse", scopeFull)
	f.app.revokeClient("driver")
	f.refused(t, driver, map[string]any{"action": "revoke", "client_id": "client_muse"}, "revoked")
}

// A revoke that is not on disk is not called done.
func TestAgentRevokeThatCouldNotBeSaved(t *testing.T) {
	f := newConnFixture(t, true)
	driver, _ := f.ai("driver", "Claude", scopeFull), f.ai("client_muse", "Muse", scopeFull)
	// A directory where the temporary file goes makes every write fail.
	if err := os.Mkdir(f.app.statePath+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	f.refused(t, driver, map[string]any{"action": "revoke", "client_id": "client_muse"}, "revoke_not_saved")
	if !strings.Contains(mustJSON(f.must(t, driver, map[string]any{"action": "list"})["connected"]), "client_muse") {
		t.Fatal("a revoke that is not saved must stay listed")
	}
	if err := os.Remove(f.app.statePath + ".tmp"); err != nil {
		t.Fatal(err)
	}
	f.must(t, driver, map[string]any{"action": "revoke", "client_id": "client_muse"})
}

// The other phones are behind the hub: their own switch decides.
func TestAgentConnectionsThroughTheHub(t *testing.T) {
	f := newHubFixture(t, true)
	call := func(args map[string]any) (map[string]any, bool) {
		args["device"] = "mp1"
		text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_connections", args)
		return decode(t, text), isErr
	}
	f.hub.setAgentConnections(true)
	if out, _ := call(map[string]any{"action": "list"}); out["error_code"] != "connections_off" {
		t.Fatalf("the hub's switch opened the other phone: %v", out)
	}
	f.hub.setAgentConnections(false)
	f.target.setAgentConnections(true)
	f.target.pairingCode = func() (string, error) { return "", errors.New("no window") }
	tokenFor(f.target, "client_muse")
	if out, isErr := call(map[string]any{"action": "open"}); isErr {
		t.Fatalf("open: %v", out)
	}
	srv := httptest.NewServer(f.target)
	defer srv.Close()
	waitID, digits := askPhone(t, srv.URL, registerClient(t, srv, testRedirect))
	out, _ := call(map[string]any{"action": "list"})
	if out, isErr := call(map[string]any{"action": "approve", "request": waitingOf(t, out)[0]["request"], "number": digits}); isErr {
		t.Fatalf("approve: %v", out)
	}
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode != http.StatusFound {
		t.Fatalf("the new AI did not get in: %d", resp.StatusCode)
	}
	if out, isErr := call(map[string]any{"action": "revoke", "client_id": "client_muse"}); isErr {
		t.Fatalf("revoke: %v", out)
	}
	by := map[string]string{}
	for _, e := range f.target.activity.list() {
		by[e.Kind] = e.By
	}
	if by[activityPaired] != "Driver via sp1" || by[activityClientRevoked] != "Driver via sp1" {
		t.Fatalf("recorded by %v", by)
	}
	if out, _ := call(map[string]any{"action": "revoke", "client_id": hubKeyID(f.hub.hubPublicKey())}); out["error_code"] != "own_connection" {
		t.Fatalf("an AI cut off the hub it came through: %v", out)
	}
}

// The name of who did it goes through the same cleaning as any client name.
func TestActivityByIsCleanedAndOnlyOnAccessChanges(t *testing.T) {
	e, _ := sanitizeActivity(activityEntry{At: 1, Kind: activityPaired, By: "Mu\nse https://evil.example"})
	if e.By != "an AI" {
		t.Errorf("By = %q: a name that cannot be shown must not read as the owner's doing", e.By)
	}
	if e, _ = sanitizeActivity(activityEntry{At: 1, Kind: activityCall, Tool: "phone_click", By: "Muse"}); e.By != "" {
		t.Errorf("a call says who did it twice: %q", e.By)
	}
}

// The switch is on for a new install, so the page every approval starts from
// says what an approved AI could do with it, and where it is turned off.
func TestConsentSaysThatAConnectedAIMayApproveOthers(t *testing.T) {
	const mark = `id="ais-approve"`
	for _, on := range []bool{true, false} {
		app, _, srv := newTestApp(t)
		app.setAgentConnections(on)
		q := askPhoneForm(registerClient(t, srv, testRedirect))
		q.Del("ask_phone")
		for _, scope := range []string{scopeFull, scopeRead} {
			q.Set("scope", scope)
			resp, err := http.Get(srv.URL + "/oauth/authorize?" + q.Encode())
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("consent page: %d", resp.StatusCode)
			}
			if got, want := strings.Contains(string(body), mark), on && scope == scopeFull; got != want {
				t.Errorf("switch on=%v scope=%s: notice shown=%v, want %v", on, scope, got, want)
			}
		}
	}
	for lang, cat := range catalogs {
		if s := cat.T("ais_approve_notice"); s == "" || s == "ais_approve_notice" {
			t.Errorf("%s has no notice", lang)
		}
	}
}

// An AI that signs in with a request code (device flow) gets the same line.
func TestDeviceConsentSaysItToo(t *testing.T) {
	w := httptest.NewRecorder()
	renderConsent(w, 200, catalogs["en"], consentData{UserCode: "XXXX-XXXX-XXXX", Scope: scopeFull, AIsApprove: true})
	if !strings.Contains(w.Body.String(), `id="ais-approve"`) {
		t.Error("the device page leaves the notice out")
	}
}
