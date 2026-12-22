package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func postUpdate(t *testing.T, app *App, body string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	app.controlUpdate(rec, httptest.NewRequest(http.MethodPost, "/control/update", bytes.NewBufferString(body)))
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("answer %q: %v", rec.Body.String(), err)
	}
	return m
}

func TestUpdateWaitsForAClientInTheMiddleOfSomething(t *testing.T) {
	app, clock := newLeasedBridgeApp(t, func(req bridgeRequest) any { return map[string]any{"outcome": "sent"} })
	ctxA := withCaller(context.Background(), rpcCaller{ClientID: "client_a", ClientName: "Bot A"})
	if _, isErr := callTool(t, app, ctxA, "phone_click", map[string]any{"text": "OK"}); isErr {
		t.Fatal("click failed")
	}
	if m := postUpdate(t, app, `{"action":"begin"}`); m["ok"] != false || m["reason"] != "screen" {
		t.Fatalf("a control lease must hold the update back: %v", m)
	}
	if m := postUpdate(t, app, `{"action":"begin","ignore_reads":true}`); m["ok"] != false {
		t.Fatalf("72 hours do not cut off a client that acts: %v", m)
	}
	if m := postUpdate(t, app, `{"action":"begin","except_client":"client_a"}`); m["ok"] != true {
		t.Fatalf("the client that asked for the update does not hold it back: %v", m)
	}
	// From now on no screen work is taken, from anyone.
	text, isErr := callTool(t, app, ctxA, "phone_click", map[string]any{"text": "OK"})
	m := decode(t, text)
	if !isErr || m["error_code"] != "updating" || m["outcome"] != "not_sent" {
		t.Fatalf("screen work during an update: %s", text)
	}
	postUpdate(t, app, `{"action":"end"}`)
	if _, isErr := callTool(t, app, ctxA, "phone_click", map[string]any{"text": "OK"}); isErr {
		t.Fatal("after end, screen work is taken again")
	}
	// The stop ends by itself when the app never says so.
	clock.t = clock.t.Add(time.Minute)
	postUpdate(t, app, `{"action":"begin"}`)
	clock.t = clock.t.Add(updateGateLength)
	if _, isErr := callTool(t, app, ctxA, "phone_click", map[string]any{"text": "OK"}); isErr {
		t.Fatal("the stop must expire")
	}
}

func TestUpdateIgnoresAReaderOnlyAfterTheLongWait(t *testing.T) {
	app, _ := newLeasedBridgeApp(t, func(req bridgeRequest) any { return map[string]any{"screen_on": true, "outcome": "sent"} })
	ctxA := withCaller(context.Background(), rpcCaller{ClientID: "client_a", ClientName: "Bot A"})
	if _, isErr := callTool(t, app, ctxA, "phone_get_tree", map[string]any{}); isErr {
		t.Fatal("read failed")
	}
	if m := postUpdate(t, app, `{"action":"begin"}`); m["ok"] != false {
		t.Fatalf("a reader holds the update back at first: %v", m)
	}
	if m := postUpdate(t, app, `{"action":"begin","ignore_reads":true}`); m["ok"] != true {
		t.Fatalf("after 72 hours a reader does not: %v", m)
	}
}

func TestUpdateWaitsForAnApprovalOfTheOwner(t *testing.T) {
	app, _ := newLeasedBridgeApp(t, func(req bridgeRequest) any { return map[string]any{} })
	app.mu.Lock()
	app.approvals["x"] = &approvalRequest{ID: "x", CreatedAt: app.now(), ExpiresAt: app.now().Add(time.Minute)}
	app.mu.Unlock()
	if m := postUpdate(t, app, `{"action":"begin"}`); m["ok"] != false || m["reason"] != "approval" {
		t.Fatalf("a waiting approval would be lost by the restart: %v", m)
	}
}

func TestTheHubUpdatesAPhoneOnlyWhereTheOwnerAllowedIt(t *testing.T) {
	app, _ := newLeasedBridgeApp(t, func(req bridgeRequest) any { return map[string]any{"outcome": "sent"} })
	ctx := withCaller(context.Background(), rpcCaller{ClientID: "hub-1-client", HubID: "hub-1", Scope: scopeControl})
	// Allowed unless the owner turned it off (owner decision 2026-12-22).
	text, _ := callTool(t, app, ctx, "phone_update", map[string]any{})
	if m := decode(t, text); m["error_code"] == "hub_cannot_update" {
		t.Fatalf("refused by default: %s", text)
	}
	if m := postUpdate(t, app, `{"action":"policy","hub_updates":false}`); m["ok"] != true {
		t.Fatalf("policy: %v", m)
	}
	text, isErr := callTool(t, app, ctx, "phone_update", map[string]any{})
	if m := decode(t, text); !isErr || m["error_code"] != "hub_cannot_update" {
		t.Fatalf("not allowed: %s", text)
	}
	if m := postUpdate(t, app, `{"action":"policy","hub_updates":true}`); m["ok"] != true {
		t.Fatalf("policy: %v", m)
	}
	text, _ = callTool(t, app, ctx, "phone_update", map[string]any{})
	if m := decode(t, text); m["error_code"] == "hub_cannot_update" {
		t.Fatalf("allowed, the call reaches the app: %s", text)
	}
	if m := postUpdate(t, app, `{"action":"bogus"}`); m["ok"] != false {
		t.Fatalf("unknown action: %v", m)
	}
}

// A main phone (mp…) takes an update through the hub like any phone that
// allowed it (owner decision 2026-12-21).
func TestAMainPhoneIsUpdatedThroughTheHubWhenAllowed(t *testing.T) {
	app, _ := newLeasedBridgeApp(t, func(req bridgeRequest) any { return map[string]any{"outcome": "sent"} })
	app.mu.Lock()
	app.state.Hub = &hubState{Name: "mp1"}
	app.mu.Unlock()
	postUpdate(t, app, `{"action":"policy","hub_updates":true}`)
	ctx := withCaller(context.Background(), rpcCaller{ClientID: "hub-1-client", HubID: "hub-1", Scope: scopeControl})
	text, _ := callTool(t, app, ctx, "phone_update", map[string]any{})
	if m := decode(t, text); m["error_code"] == "hub_cannot_update" {
		t.Fatalf("mp1 refused an update through the hub: %s", text)
	}
}
