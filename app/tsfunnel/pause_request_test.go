package main

import (
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// The owner presses Pause and Cancel at once. What was asked before that ends, whatever part of it is running.

func pauseAndCancel(a *App) {
	a.setPaused(true)
	a.setPaused(false)
}

func TestPauseThenCancelEndsTheRestOfABatch(t *testing.T) {
	var app *App
	var clicks atomic.Int32
	app, bridge := newScriptApp(t, func(r bridgeRequest) any {
		if r.Action == "click" && clicks.Add(1) == 1 {
			pauseAndCancel(app)
		}
		return nil
	})
	srv := httptest.NewServer(app)
	defer srv.Close()
	tok := tokenFor(app, "driver")
	postMCPBody(t, srv, tok, []any{scriptCall(1, "click(1); return 1;"), scriptCall(2, "click(2); return 2;")})
	if n := bridge.count("click"); n != 1 {
		t.Fatalf("clicks = %d, want only the one before the pause", n)
	}
	// A new request is a new decision of the AI: it goes through.
	postMCPBody(t, srv, tok, scriptCall(3, "click(3); return 3;"))
	if n := bridge.count("click"); n != 2 {
		t.Fatalf("clicks = %d after a new request, want 2", n)
	}
}

func TestPauseThenCancelDuringTheCheckOfStepsRunsNone(t *testing.T) {
	var app *App
	app, bridge := newScriptApp(t, func(r bridgeRequest) any {
		if r.Action == "check" {
			pauseAndCancel(app)
			return step("ok", true)
		}
		return nil
	})
	srv := httptest.NewServer(app)
	defer srv.Close()
	postMCPBody(t, srv, tokenFor(app, "driver"), step("jsonrpc", "2.0", "id", 1, "method", "tools/call",
		"params", step("name", "phone_script", "arguments",
			step("steps", []any{step("x", 1, "y", 1), step("wait", step("text", "A"))}))))
	if bridge.count("check") != 1 || bridge.count("click") != 0 {
		t.Fatalf("phone calls = %v, want the check and no click", bridge.list())
	}
}

func TestPauseThenCancelSkipsTheKakaoCleanUp(t *testing.T) {
	var app *App
	app, bridge := newScriptApp(t, func(r bridgeRequest) any {
		switch r.Action {
		case "click":
			pauseAndCancel(app)
			return step("outcome", "unknown", "error_code", "action_timeout", "error", "timeout")
		case "find":
			return step("count", 0, "matches", []any{})
		}
		return nil
	})
	installKakaoFixtures(t, app)
	callScriptTool(t, app, fullCaller, kakaoShareRecipe, step("to", "Sample", "text", "demo"))
	if bridge.count("click") == 0 || bridge.count("global_action") != 0 {
		t.Fatalf("phone calls = %v, want a click and no clean-up after it", bridge.list())
	}
}
