package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// letInByAI marks c, connected to the hub, as let in by A.
func letInByAI(f *hubFixture, c rpcCaller) {
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	rec := f.hub.state.Clients[c.ClientID]
	rec.ApprovedBy = &approver{ClientID: aiA.ClientID, Name: aiA.ClientName}
	f.hub.state.Clients[c.ClientID] = rec
}

func via(t *testing.T, f *hubFixture, c rpcCaller, tool string, args map[string]any) (map[string]any, bool) {
	t.Helper()
	args["device"] = "mp1"
	text, isErr := callTool(t, f.hub, asCaller(c), tool, args)
	return decode(t, text), isErr
}

// The switch is on at the hub only: who comes in there through an AI does not
// reach the phone behind it, whose owner left it off.
func TestAnAIThatAnAILetInReachesOnlyPhonesThatAllowIt(t *testing.T) {
	f := scriptHub(t)
	letInByAI(f, aiB)
	f.hub.setAgentConnections(true)
	click := func(c rpcCaller) (map[string]any, bool) {
		return via(t, f, c, "phone_click", map[string]any{"x": 10, "y": 10})
	}
	out, isErr := click(aiB)
	if _, tgt := f.calls(); !isErr || out["error_code"] != "hub_ai_approved" || out["outcome"] != outcomeNotSent || out["hint"] == nil || len(tgt) != 0 {
		t.Fatalf("mp1 is off: %v, %d calls arrived", out, len(tgt))
	}
	if out, isErr := via(t, f, aiB, "phone_status", map[string]any{}); !isErr || out["error_code"] != "hub_ai_approved" {
		t.Fatalf("reading is let through: %v", out)
	}
	if out, isErr := click(aiA); isErr {
		t.Fatalf("an AI the owner approved is refused: %v", out)
	}
	f.target.setAgentConnections(true)
	f.target.lease.clear() // A had the screen
	if out, isErr := click(aiB); isErr {
		t.Fatalf("mp1 is on: %v", out)
	}
	if out, _ := via(t, f, aiB, "phone_connections", map[string]any{"action": "open"}); out["error_code"] != "approved_by_ai" {
		t.Fatalf("it opens the next phone to others: %v", out)
	}
	f.target.setAgentConnections(false)
	if out, _ := click(aiB); out["error_code"] != "hub_ai_approved" {
		t.Fatalf("switching mp1 off did not end it: %v", out)
	}
}

// A phone still on an older version does not know the mark, and takes nothing
// from such an AI.
func TestAnOlderPhoneTakesNothingFromAnAIThatAnAILetIn(t *testing.T) {
	f := scriptHub(t)
	letInByAI(f, aiB)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_token", "reason": "hub_bad_signature"})
	}))
	defer srv.Close()
	f.hub.hubURL = func(string) string { return srv.URL }
	if out, _ := via(t, f, aiB, "phone_click", map[string]any{"x": 1, "y": 1}); out["error_code"] != "hub_ai_approved" {
		t.Fatalf("answer = %v", out)
	}
	if out, _ := via(t, f, aiA, "phone_click", map[string]any{"x": 1, "y": 1}); out["error_code"] != "hub_not_pinned" {
		t.Fatalf("for the owner's AI: %v", out)
	}
}

// approvedVia has B let a new AI into mp1 through the hub.
func approvedVia(t *testing.T, f *hubFixture, collect bool) (client, waitURL string) {
	t.Helper()
	f.target.setAgentConnections(true)
	f.target.pairingCode = func() (string, error) { return "", errors.New("no window") }
	srv := httptest.NewServer(f.target)
	t.Cleanup(srv.Close)
	do := func(args map[string]any) map[string]any {
		out, isErr := via(t, f, aiB, "phone_connections", args)
		if isErr {
			t.Fatalf("%v: %v", args, out)
		}
		return out
	}
	do(map[string]any{"action": "open"})
	client = registerClient(t, srv, testRedirect)
	waitID, digits := askPhone(t, srv.URL, client)
	req := waitingOf(t, do(map[string]any{"action": "list"}))[0]["request"]
	do(map[string]any{"action": "approve", "request": req, "number": digits})
	if collect {
		resp, _ := getWait(t, srv.URL, waitID)
		loc, _ := url.Parse(resp.Header.Get("Location"))
		if code, body := exchange(t, srv, url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
			"code_verifier": {testVerifier}, "client_id": {client}, "redirect_uri": {testRedirect}}); code != http.StatusOK {
			t.Fatalf("token: %d %v", code, body)
		}
	}
	return client, waitID
}

func connectedTo(app *App, id string) bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.connectedLocked()[id]
}

// Revoking the AI on the hub reaches what it let in on the phones behind it,
// also when the phone's switch is off by then, or it answers only later.
func TestHubRevokeEndsWhatTheAILetInBehindIt(t *testing.T) {
	f := scriptHub(t)
	client, _ := approvedVia(t, f, true)
	if !connectedTo(f.target, client) {
		t.Fatal("not connected")
	}
	revokeOn(t, f.hub, aiA)
	f.hub.settleHubScripts(context.Background())
	if !connectedTo(f.target, client) {
		t.Fatal("it went with an AI that did not let it in")
	}
	back := f.hub.hubURL
	f.hub.hubURL = func(string) string { return "http://127.0.0.1:1" }
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	hub, _ := restartApp(t, f.hub)
	hub.setHubKey(f.hubKey)
	hub.hubURL = back
	f.target.setAgentConnections(false)
	hub.settleHubScripts(context.Background())
	if connectedTo(f.target, client) {
		t.Fatal("what the revoked AI let in is still connected behind the hub")
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if len(hub.state.HubScriptDrops) != 0 {
		t.Fatalf("still asking: %+v", hub.state.HubScriptDrops)
	}
}

func TestHubRevokeDropsAnApprovalNobodyCollected(t *testing.T) {
	f := scriptHub(t)
	_, waitID := approvedVia(t, f, false)
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	srv := httptest.NewServer(f.target)
	defer srv.Close()
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("the new AI still got in")
	}
}

func TestRemovingTheHubEndsWhatCameThroughIt(t *testing.T) {
	f := scriptHub(t)
	client, _ := approvedVia(t, f, true)
	if found, _, err := f.target.unpinHub(hubKeyID(f.hub.hubPublicKey())); !found || err != nil {
		t.Fatal(found, err)
	}
	if connectedTo(f.target, client) {
		t.Fatal("it outlived the hub")
	}
}

// Another key pinned under the same name is another hub.
func TestReplacingTheHubEndsWhatCameThroughTheOldOne(t *testing.T) {
	f := scriptHub(t)
	client, _ := approvedVia(t, f, true)
	key, host := relayHostOf(t)
	other := newBridgeApp(t, func(bridgeRequest) any { return nil })
	other.setHubKey(key)
	if code, out := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": host, "key": other.hubPublicKey()}); code != 200 {
		t.Fatalf("hub_pin: %d %v", code, out)
	}
	if connectedTo(f.target, client) {
		t.Fatal("it outlived the hub")
	}
}

// Who let a client in is in the app's list too.
func TestControlStatusSaysWhichAILetAClientIn(t *testing.T) {
	f := newConnFixture(t, true)
	in := f.letIn(t, f.ai("driver", "Claude", scopeFull))
	_, st := control(t, f.ctl, "secret", "GET", "/control/status", "")
	raw := mustJSON(st["clients"])
	if strings.Count(raw, `"approved_by":"Claude"`) != 1 || !strings.Contains(raw, in.ClientID) {
		t.Fatalf("clients = %s", raw)
	}
}
