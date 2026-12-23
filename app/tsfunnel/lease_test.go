package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newLeasedBridgeApp(t *testing.T, handle func(req bridgeRequest) any) (*App, *fakeClock) {
	t.Helper()
	app := newBridgeApp(t, handle)
	clock := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	app.now = clock.now
	return app, clock
}

func TestScreenLeaseControlBlocksOtherClientAndExpires(t *testing.T) {
	var calls atomic.Int32
	app, clock := newLeasedBridgeApp(t, func(req bridgeRequest) any {
		calls.Add(1)
		if req.Action == "status" {
			return map[string]any{"screen_on": true}
		}
		if req.Action == "get_notifications" {
			return map[string]any{"count": 0, "notifications": []any{}}
		}
		return map[string]any{"outcome": "sent"}
	})

	ctxA := withCaller(context.Background(), rpcCaller{ClientID: "client_a", ClientName: "Bot A"})
	ctxB := withCaller(context.Background(), rpcCaller{ClientID: "client_b", ClientName: "Bot B"})

	// Bot A acquires the 30s control lease.
	_, isErr := callTool(t, app, ctxA, "phone_click", map[string]any{"text": "OK"})
	if isErr {
		t.Fatal("Bot A phone_click unexpectedly failed")
	}

	// 5 seconds later, Bot B's screen tools (both control and read) are rejected
	// before reaching the Android bridge.
	clock.t = clock.t.Add(5 * time.Second)
	beforeCalls := calls.Load()

	text, isErr := callTool(t, app, ctxB, "phone_click", map[string]any{"text": "Cancel"})
	if !isErr {
		t.Fatalf("Bot B phone_click should be rejected as busy: %s", text)
	}
	m := decode(t, text)
	if m["outcome"] != "not_sent" || m["error_code"] != "busy" {
		t.Fatalf("unexpected busy payload for click: %s", text)
	}
	if m["busy_by"] != "Bot A" {
		t.Errorf("busy_by = %v, want Bot A", m["busy_by"])
	}
	if m["retry_after_ms"] != float64(25000) {
		t.Errorf("retry_after_ms = %v, want 25000", m["retry_after_ms"])
	}
	if m["hint"] == nil || m["hint"] == "" {
		t.Errorf("busy result missing hint: %s", text)
	}

	readCalls := []struct {
		tool string
		args map[string]any
	}{
		{"phone_get_tree", nil},
		{"phone_screenshot", nil},
		{"phone_wait", map[string]any{"text": "Done"}},
	}
	for _, rc := range readCalls {
		rText, rErr := callTool(t, app, ctxB, rc.tool, rc.args)
		if !rErr {
			t.Fatalf("Bot B %s should be rejected while Bot A holds lease: %s", rc.tool, rText)
		}
		rm := decode(t, rText)
		if rm["error_code"] != "busy" || rm["busy_by"] != "Bot A" {
			t.Errorf("Bot B %s unexpected payload: %s", rc.tool, rText)
		}
		if _, hasOutcome := rm["outcome"]; hasOutcome {
			t.Errorf("non-mutating tool %s should not carry outcome: %s", rc.tool, rText)
		}
	}
	if calls.Load() != beforeCalls {
		t.Fatalf("rejected calls reached bridge: got %d, want %d", calls.Load()-beforeCalls, 0)
	}

	// Non-screen tools still succeed for Bot B while Bot A holds the screen.
	nonScreenCalls := []struct {
		tool string
		args map[string]any
	}{
		{"phone_list_apps", nil},
		{"phone_notifications", nil},
		{"phone_reply_notification", map[string]any{"reply_key": "k~1", "message": "hi"}},
	}
	for _, nc := range nonScreenCalls {
		if nText, nErr := callTool(t, app, ctxB, nc.tool, nc.args); nErr {
			t.Fatalf("non-screen tool %s failed for Bot B: %s", nc.tool, nText)
		}
	}

	// phone_status reports screen_lease with mine=false for Bot B and mine=true for Bot A.
	stBText, stBErr := callTool(t, app, ctxB, "phone_status", nil)
	if stBErr {
		t.Fatalf("phone_status failed for Bot B: %s", stBText)
	}
	stB := decode(t, stBText)
	leaseB, ok := stB["screen_lease"].(map[string]any)
	if !ok {
		t.Fatalf("phone_status missing screen_lease: %s", stBText)
	}
	if leaseB["owner"] != "Bot A" || leaseB["mine"] != false || leaseB["in_flight"] != false || leaseB["expires_in_ms"] != float64(25000) {
		t.Errorf("unexpected screen_lease for Bot B: %v", leaseB)
	}

	stAText, _ := callTool(t, app, ctxA, "phone_status", nil)
	leaseA := decode(t, stAText)["screen_lease"].(map[string]any)
	if leaseA["mine"] != true {
		t.Errorf("screen_lease.mine for Bot A = %v, want true", leaseA["mine"])
	}

	// Sliding TTL: Bot A acts again at t=25s, extending the lease to t=55s.
	clock.t = clock.t.Add(20 * time.Second)
	if _, isErr := callTool(t, app, ctxA, "phone_type", map[string]any{"text": "hi"}); isErr {
		t.Fatal("Bot A phone_type failed while holding lease")
	}

	// At t=35s (past the original 30s expiry), Bot B is still blocked with 20s left.
	clock.t = clock.t.Add(10 * time.Second)
	text, isErr = callTool(t, app, ctxB, "phone_click", map[string]any{"text": "Go"})
	if !isErr {
		t.Fatalf("Bot B should still be blocked after sliding renewal: %s", text)
	}
	if got := decode(t, text)["retry_after_ms"]; got != float64(20000) {
		t.Errorf("retry_after_ms = %v, want 20000", got)
	}

	// At t=55s (30s after Bot A's last call), the lease expires and Bot B takes over.
	clock.t = clock.t.Add(20 * time.Second)
	stFreeText, _ := callTool(t, app, ctxB, "phone_status", nil)
	if _, hasLease := decode(t, stFreeText)["screen_lease"]; hasLease {
		t.Errorf("expired lease should not appear in phone_status: %s", stFreeText)
	}
	if text, isErr := callTool(t, app, ctxB, "phone_click", map[string]any{"text": "Go"}); isErr {
		t.Fatalf("Bot B should acquire lease after expiry: %s", text)
	}
	stAfterText, _ := callTool(t, app, ctxA, "phone_status", nil)
	leaseAfter := decode(t, stAfterText)["screen_lease"].(map[string]any)
	if leaseAfter["owner"] != "Bot B" || leaseAfter["mine"] != false {
		t.Errorf("Bot B should now own screen_lease: %v", leaseAfter)
	}
}

func TestScreenLeaseInFlightDoesNotExpire(t *testing.T) {
	started := make(chan struct{})
	finish := make(chan struct{})
	app, clock := newLeasedBridgeApp(t, func(req bridgeRequest) any {
		if req.Action == "status" {
			return map[string]any{"screen_on": true}
		}
		if req.Action == "scroll" {
			close(started)
			<-finish
		}
		return map[string]any{"outcome": "sent"}
	})
	var clockMu sync.Mutex
	app.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clock.t
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		clock.t = clock.t.Add(d)
		clockMu.Unlock()
	}

	ctxA := withCaller(context.Background(), rpcCaller{ClientID: "client_a", ClientName: "Bot A"})
	ctxB := withCaller(context.Background(), rpcCaller{ClientID: "client_b", ClientName: "Bot B"})

	done := make(chan bool, 1)
	go func() {
		_, isErr := callTool(t, app, ctxA, "phone_scroll", map[string]any{"direction": "down"})
		done <- isErr
	}()
	<-started

	// Even if 45s pass while the tool is still in flight, the lease stays active.
	advance(45 * time.Second)
	text, isErr := callTool(t, app, ctxB, "phone_click", map[string]any{"text": "Next"})
	if !isErr {
		t.Fatalf("Bot B should be rejected while Bot A is in flight: %s", text)
	}
	m := decode(t, text)
	if m["error_code"] != "busy" || m["in_flight"] != true || m["busy_by"] != "Bot A" {
		t.Errorf("unexpected in-flight busy payload: %s", text)
	}

	stText, _ := callTool(t, app, ctxB, "phone_status", nil)
	lease := decode(t, stText)["screen_lease"].(map[string]any)
	if lease["in_flight"] != true || lease["active_tool"] != "phone_scroll" {
		t.Errorf("unexpected in-flight screen_lease: %v", lease)
	}
	if _, hasExp := lease["expires_in_ms"]; hasExp {
		t.Errorf("in-flight screen_lease should not report expires_in_ms: %v", lease)
	}

	close(finish)
	if <-done {
		t.Fatal("Bot A phone_scroll failed")
	}

	// Idle TTL starts when the call finishes: 29s later still held, 30s later free.
	advance(29 * time.Second)
	if _, isErr := callTool(t, app, ctxB, "phone_click", map[string]any{"text": "Next"}); !isErr {
		t.Fatal("Bot B should still be blocked 29s after Bot A finished")
	}
	advance(1 * time.Second)
	if text, isErr := callTool(t, app, ctxB, "phone_click", map[string]any{"text": "Next"}); isErr {
		t.Fatalf("Bot B should succeed 30s after Bot A finished: %s", text)
	}
}

func TestScreenLeaseForwardsCallerMetaToBridge(t *testing.T) {
	var seen []bridgeRequest
	app, _ := newLeasedBridgeApp(t, func(req bridgeRequest) any {
		seen = append(seen, req)
		return map[string]any{"outcome": "sent"}
	})
	ctxA := withCaller(context.Background(), rpcCaller{ClientID: "client_a", ClientName: "Muse"})
	callTool(t, app, ctxA, "phone_get_tree", nil)
	callTool(t, app, ctxA, "phone_click", map[string]any{"text": "OK"})
	callTool(t, app, ctxA, "phone_get_tree", nil)
	callTool(t, app, ctxA, "phone_notifications", nil)

	if len(seen) != 4 {
		t.Fatalf("got %d bridge calls, want 4", len(seen))
	}
	// The phone keys a client's operation_ids by this id, so it has to come
	// from the token and never from the tool's arguments.
	for i, req := range seen {
		if req.CallerID != "client_a" {
			t.Errorf("call %d went out as caller %q, want client_a", i, req.CallerID)
		}
	}
	if seen[0].CallerName != "Muse" || seen[0].LeaseTTLMs != 10000 {
		t.Errorf("read call meta = (%q, %d), want (Muse, 10000)", seen[0].CallerName, seen[0].LeaseTTLMs)
	}
	if seen[1].CallerName != "Muse" || seen[1].LeaseTTLMs != 30000 {
		t.Errorf("control call meta = (%q, %d), want (Muse, 30000)", seen[1].CallerName, seen[1].LeaseTTLMs)
	}
	if seen[2].CallerName != "Muse" || seen[2].LeaseTTLMs != 30000 {
		t.Errorf("post-control read meta = (%q, %d), want (Muse, 30000)", seen[2].CallerName, seen[2].LeaseTTLMs)
	}
	if seen[3].CallerName != "Muse" || seen[3].LeaseTTLMs != 0 {
		t.Errorf("non-screen call meta = (%q, %d), want (Muse, 0)", seen[3].CallerName, seen[3].LeaseTTLMs)
	}
}

func TestReleaseHandsTheScreenOverAtOnce(t *testing.T) {
	var seen []bridgeRequest
	app, _ := newLeasedBridgeApp(t, func(req bridgeRequest) any {
		seen = append(seen, req)
		return map[string]any{"outcome": "sent", "released": req.Action == "release"}
	})
	ctxA := withCaller(context.Background(), rpcCaller{ClientID: "client_a", ClientName: "Bot A"})
	ctxB := withCaller(context.Background(), rpcCaller{ClientID: "client_b", ClientName: "Bot B"})
	// A client that can only read holds the screen too, so it can give it up.
	ctxR := withCaller(context.Background(), rpcCaller{ClientID: "client_r", ClientName: "Reader", Scope: scopeRead})

	release := func(ctx context.Context) map[string]any {
		t.Helper()
		text, isErr := callTool(t, app, ctx, "phone_release", nil)
		if isErr {
			t.Fatalf("phone_release failed: %s", text)
		}
		return decode(t, text)
	}
	refused := func(ctx context.Context) {
		t.Helper()
		if text, isErr := callTool(t, app, ctx, "phone_get_tree", nil); !isErr || decode(t, text)["error_code"] != "busy" {
			t.Fatalf("the screen should be taken: %s", text)
		}
	}

	callTool(t, app, ctxA, "phone_click", map[string]any{"text": "OK"})

	// Nobody else can give up A's screen, and the phone does not hear of it.
	before := len(seen)
	if m := release(ctxB); m["released"] != false || m["reason"] != "not_held" {
		t.Fatalf("release by a client that holds nothing = %v", m)
	}
	if len(seen) != before {
		t.Fatalf("a release that gave nothing up reached the phone: %+v", seen[before:])
	}
	refused(ctxB)

	if m := release(ctxA); m["released"] != true {
		t.Fatalf("release = %v", m)
	}
	if last := seen[len(seen)-1]; last.Action != "release" || last.CallerID != "client_a" || last.LeaseTTLMs != 0 {
		t.Errorf("the phone was told %+v", last)
	}
	if text, isErr := callTool(t, app, ctxB, "phone_click", map[string]any{"text": "OK"}); isErr {
		t.Fatalf("Bot B after the release: %s", text)
	}
	// A second release by A must not take the screen from B.
	if m := release(ctxA); m["released"] != false || m["reason"] != "not_held" {
		t.Fatalf("second release = %v", m)
	}
	refused(ctxA)

	release(ctxB)
	callTool(t, app, ctxR, "phone_get_tree", nil)
	refused(ctxA)
	if m := release(ctxR); m["released"] != true {
		t.Fatalf("release by a read-only client = %v", m)
	}
}
