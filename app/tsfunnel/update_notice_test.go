package main

import (
	"context"
	"testing"
)

func clientContext(id, scope string) context.Context {
	return withCaller(context.Background(), rpcCaller{ClientID: id, ClientName: id, Scope: scope})
}

func TestUpdateToolTakesNoArguments(t *testing.T) {
	calls := 0
	app := newBridgeApp(t, func(req bridgeRequest) any {
		calls++
		if req.Action != "update" {
			t.Errorf("action %q, want update", req.Action)
		}
		return map[string]any{"outcome": "sent", "from": "0.7.19", "to": "0.8.0", "state": "downloading"}
	})
	ctx := clientContext("a", scopeFull)
	for _, args := range []map[string]any{{"url": "https://example.com/x.apk"}, {"version": "0.1.0"}, {"force": true}} {
		text, isError := callTool(t, app, ctx, "phone_update", args)
		if !isError || decode(t, text)["error_code"] != "invalid_args" {
			t.Errorf("phone_update(%v) = %s, want invalid_args", args, text)
		}
	}
	if calls != 0 {
		t.Fatalf("a refused call reached the phone %d times", calls)
	}
	text, isError := callTool(t, app, ctx, "phone_update", map[string]any{})
	if isError || decode(t, text)["to"] != "0.8.0" || calls != 1 {
		t.Errorf("phone_update = %s (isError=%v, calls=%d)", text, isError, calls)
	}
}

func TestUpdateWaitsForTheClientThatUsesThePhone(t *testing.T) {
	app := newBridgeApp(t, func(bridgeRequest) any { return map[string]any{"outcome": "sent"} })
	if text, isError := callTool(t, app, clientContext("busy", scopeFull), "phone_click", map[string]any{"text": "OK"}); isError {
		t.Fatal(text)
	}
	text, _ := callTool(t, app, clientContext("other", scopeFull), "phone_update", map[string]any{})
	if decode(t, text)["error_code"] != "busy" {
		t.Errorf("an update may start while another client uses the phone: %s", text)
	}
}
