package main

import (
	"context"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// letIn has by approve a new AI from the consent page to its token.
func (f *connFixture) letIn(t *testing.T, by rpcCaller) rpcCaller {
	t.Helper()
	f.must(t, by, map[string]any{"action": "open"})
	client := registerClient(t, f.srv, testRedirect)
	waitID, digits := askPhone(t, f.srv.URL, client)
	req := waitingOf(t, f.must(t, by, map[string]any{"action": "list"}))[0]["request"]
	f.must(t, by, map[string]any{"action": "approve", "request": req, "number": digits})
	return f.collect(t, client, waitID)
}

func (f *connFixture) collect(t *testing.T, client, waitID string) rpcCaller {
	t.Helper()
	resp, _ := getWait(t, f.srv.URL, waitID)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	code, body := exchange(t, f.srv, url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"code_verifier": {testVerifier}, "client_id": {client}, "redirect_uri": {testRedirect}})
	if code != http.StatusOK {
		t.Fatalf("token: %d %v", code, body)
	}
	return rpcCaller{ClientID: client, ClientName: "Test Client", Scope: body["scope"].(string),
		TokenHash: tokenHash(body["access_token"].(string)), AuthGen: f.app.authGen.Load()}
}

func (f *connFixture) row(t *testing.T, by rpcCaller, id string) map[string]any {
	t.Helper()
	rows, _ := f.must(t, by, map[string]any{"action": "list"})["connected"].([]any)
	for _, r := range rows {
		if m := r.(map[string]any); m["client_id"] == id {
			return m
		}
	}
	return nil
}

// An AI that was tricked lets a stranger in. Revoking it ends that too.
func TestRevokingTheApproverEndsWhatItLetIn(t *testing.T) {
	for name, revoke := range map[string]func(t *testing.T, f *connFixture, other rpcCaller){
		"the owner": func(t *testing.T, f *connFixture, _ rpcCaller) { f.app.revokeClient("driver") },
		"another AI": func(t *testing.T, f *connFixture, other rpcCaller) {
			out := f.must(t, other, map[string]any{"action": "revoke", "client_id": "driver"})
			if also := mustJSON(out["also_ended"]); also != `["Test Client"]` {
				t.Fatalf("also_ended = %s", also)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newConnFixture(t, true)
			driver, other := f.ai("driver", "Claude", scopeFull), f.ai("other", "Codex", scopeFull)
			in := f.letIn(t, driver)
			saveAs(t, f.app, in, "its-job", "return 1")
			row := f.row(t, other, in.ClientID)
			if row["approved_by"] != "Claude" || row["approved_by_client_id"] != "driver" {
				t.Fatalf("the list does not say who let it in: %v", row)
			}
			if row := f.row(t, other, "driver"); row["approved_by"] != nil {
				t.Fatalf("the owner's own looks like an AI's: %v", row)
			}
			ctx, done := f.app.trackRun(context.Background(), in.ClientID)
			defer done()
			revoke(t, f, other)
			if !f.app.callerRevoked(in) || f.row(t, other, in.ClientID) != nil {
				t.Fatal("the AI it let in is still connected")
			}
			if !revokedContext(ctx) {
				t.Error("its running call goes on")
			}
			if _, ok := f.app.scripts.get("its-job"); ok {
				t.Error("its script is still there")
			}
			if f.app.callerRevoked(other) {
				t.Error("an AI the owner approved went with it")
			}
			logged := false
			for _, e := range f.app.activity.list() {
				logged = logged || e.Kind == activityClientRevoked && e.ClientName == "Test Client" && e.Detail == activityWithApprover
			}
			told := func() bool {
				for _, n := range f.seen() {
					if n.Params["kind"] == "ended_with" && n.Params["client_id"] == in.ClientID && n.CallerName == "Claude" {
						return true
					}
				}
				return false
			}
			for i := 0; i < 200 && !told(); i++ {
				time.Sleep(10 * time.Millisecond)
			}
			if !told() {
				t.Error("the phone does not say that it ended")
			}
			if !logged {
				t.Error("the log does not say that it ended")
			}
		})
	}
}

func TestWhoApprovedSurvivesARestart(t *testing.T) {
	f := newConnFixture(t, true)
	in := f.letIn(t, f.ai("driver", "Claude", scopeFull))
	again := newApp(filepath.Dir(f.app.statePath), f.app.localRPCURL, "secret")
	again.now = f.app.now
	if found, _, err := again.revokeClient("driver"); !found || err != nil {
		t.Fatalf("revoke: %v %v", found, err)
	}
	if _, ok := again.state.Clients[in.ClientID]; ok || again.connectedLocked()[in.ClientID] {
		t.Fatal("after a restart the phone no longer knew who let it in")
	}
}

// One step only: who was let in by an AI can look, and lets nobody in or out.
func TestAnAIThatAnAIApprovedPassesNothingOn(t *testing.T) {
	f := newConnFixture(t, true)
	driver := f.ai("driver", "Claude", scopeFull)
	in := f.letIn(t, driver)
	f.must(t, in, map[string]any{"action": "list"})
	for _, args := range []map[string]any{{"action": "open"}, {"action": "approve", "request": "x", "number": "12"},
		{"action": "decline", "request": "x"}, {"action": "revoke", "client_id": "driver"}} {
		f.refused(t, in, args, "approved_by_ai")
	}
	if f.app.callerRevoked(driver) || f.app.connectWindowOpen() {
		t.Fatal("something changed all the same")
	}
}

// The latest approval by the owner counts, and an AI's does not take over one of the owner's.
func TestTheOwnersApprovalOutranksAnAIs(t *testing.T) {
	f := newConnFixture(t, true)
	in := f.letIn(t, f.ai("driver", "Claude", scopeFull))
	mark := func(id, scope string, by rpcCaller) *approver {
		f.app.mu.Lock()
		defer f.app.mu.Unlock()
		f.app.markApproverLocked(id, scope, by)
		return f.app.state.Clients[id].ApprovedBy
	}
	driver := rpcCaller{ClientID: "driver", ClientName: "Claude"}
	if mark(in.ClientID, scopeRead, rpcCaller{}) == nil {
		t.Error("the owner's approval to read vouched for the control an AI gave")
	}
	if mark(in.ClientID, scopeFull, rpcCaller{}) != nil {
		t.Error("the owner approved it, and it still counts as an AI's")
	}
	if mark(in.ClientID, scopeFull, driver) != nil {
		t.Error("an AI took over a connection of the owner's")
	}
	f.ai("reader", "Reader", scopeRead)
	if mark("reader", scopeFull, driver) == nil {
		t.Error("an AI widened a read-only connection without a trace")
	}
}

// The window is looked at when the AI answers, as when the owner does.
func TestAgentApprovalNeedsAnOpenWindow(t *testing.T) {
	f := newConnFixture(t, true)
	driver := f.ai("driver", "Claude", scopeFull)
	req, digits := f.park(t, driver)
	f.app.mu.Lock()
	f.app.agentWindowUntil = f.clock.now()
	f.app.mu.Unlock()
	f.refused(t, driver, map[string]any{"action": "approve", "request": req, "number": digits}, "not_waiting")
}

func TestSwitchingOffDropsAnApprovalNobodyCollected(t *testing.T) {
	f := newConnFixture(t, true)
	driver := f.ai("driver", "Claude", scopeFull)
	f.must(t, driver, map[string]any{"action": "open"})
	waitID, digits := askPhone(t, f.srv.URL, registerClient(t, f.srv, testRedirect))
	req := waitingOf(t, f.must(t, driver, map[string]any{"action": "list"}))[0]["request"]
	f.must(t, driver, map[string]any{"action": "approve", "request": req, "number": digits})
	f.app.setAgentConnections(false)
	if resp, _ := getWait(t, f.srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("the new AI got in after the switch went off")
	}
}

func TestAgentChangesAreLimitedPerHour(t *testing.T) {
	f := newConnFixture(t, true)
	driver, second := f.ai("driver", "Claude", scopeFull), f.ai("second", "Codex", scopeFull)
	revoke := func(c rpcCaller, id string) (map[string]any, bool) {
		f.ai(id, "AI", scopeFull)
		return f.call(t, c, map[string]any{"action": "revoke", "client_id": id})
	}
	for i := range agentChangesPerCaller {
		if out, isErr := revoke(driver, "a"+string(rune('a'+i))); isErr {
			t.Fatalf("revoke %d: %v", i, out)
		}
	}
	out, _ := revoke(driver, "one-more")
	if out["error_code"] != "too_many_changes" || out["retry_after_ms"] != float64(time.Hour.Milliseconds()) || out["hint"] == nil {
		t.Fatalf("over the limit: %v", out)
	}
	req, digits := f.park(t, driver)
	f.refused(t, driver, map[string]any{"action": "approve", "request": req, "number": digits}, "too_many_changes")
	f.must(t, second, map[string]any{"action": "approve", "request": req, "number": digits})
	f.clock.t = f.clock.t.Add(time.Hour)
	if out, isErr := revoke(driver, "later"); isErr {
		t.Fatalf("an hour later: %v", out)
	}
}

// The browser goes on without waiting for the notice on the phone.
func TestTheNoticeDoesNotHoldTheBrowserUp(t *testing.T) {
	hold := make(chan struct{})
	app := newBridgeApp(t, func(req bridgeRequest) any {
		if req.Action == "connection_notice" {
			<-hold
		}
		return map[string]any{"ok": true}
	})
	t.Cleanup(func() { close(hold) })
	if app.recipes == nil {
		t.Fatal("no app")
	}
	start := time.Now()
	app.tellConnection("approved", "c1", "Muse", rpcCaller{ClientID: "driver", ClientName: "Claude"})
	if d := time.Since(start); d > time.Second {
		t.Fatalf("held up for %v", d)
	}
	if strings.TrimSpace(errorHints["approved_by_ai"]) == "" {
		t.Error("no hint")
	}
}
