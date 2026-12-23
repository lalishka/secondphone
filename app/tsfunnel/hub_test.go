package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
)

type hubFixture struct {
	hub, target         *App
	hubKey              ed25519.PrivateKey
	hubHost, targetHost string
	targetURL           string
	mu                  sync.Mutex
	hubCalls, tgtCalls  []bridgeRequest
}

func (f *hubFixture) calls() (hub, target []bridgeRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bridgeRequest(nil), f.hubCalls...), append([]bridgeRequest(nil), f.tgtCalls...)
}

func relayHostOf(t *testing.T) (ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return priv, client.Host(pub, "sp.example.net")
}

func controlCall(t *testing.T, app *App, body map[string]any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	app.controlUsbApproval(w, httptest.NewRequest(http.MethodPost, "/control/usb-approval", bytes.NewReader(raw)))
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// newHubFixture is sp1 (the hub) and mp1 (the target), the target served over
// HTTP as through the relay. pin says whether mp1 pinned sp1's key.
func newHubFixture(t *testing.T, pin bool) *hubFixture {
	t.Helper()
	f := &hubFixture{}
	f.hub = newBridgeApp(t, func(req bridgeRequest) any {
		f.mu.Lock()
		f.hubCalls = append(f.hubCalls, req)
		f.mu.Unlock()
		if req.Action == "status" {
			return map[string]any{"model": "SM-S926N"}
		}
		return map[string]any{"outcome": outcomeSent}
	})
	f.target = newBridgeApp(t, func(req bridgeRequest) any {
		f.mu.Lock()
		f.tgtCalls = append(f.tgtCalls, req)
		f.mu.Unlock()
		if req.Action == "status" {
			return map[string]any{"model": "SM-S947N"}
		}
		return map[string]any{"outcome": outcomeSent}
	})
	var targetKey ed25519.PrivateKey
	f.hubKey, f.hubHost = relayHostOf(t)
	targetKey, f.targetHost = relayHostOf(t)
	f.hub.setHubKey(f.hubKey)
	f.target.setHubKey(targetKey)
	f.hub.publicBase, f.target.publicBase = "https://"+f.hubHost, "https://"+f.targetHost
	srv := httptest.NewServer(f.target)
	t.Cleanup(srv.Close)
	f.targetURL = srv.URL
	f.hub.hubURL = func(string) string { return srv.URL }
	if code, out := controlCall(t, f.hub, map[string]any{"action": "hub_add", "name": "mp1", "host": f.targetHost, "self": "sp1",
		"key": base64.RawURLEncoding.EncodeToString(targetKey.Public().(ed25519.PublicKey))}); code != 200 {
		t.Fatalf("hub_add: %d %v", code, out)
	}
	if pin {
		if code, out := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": f.hubHost,
			"key": f.hub.hubPublicKey()}); code != 200 {
			t.Fatalf("hub_pin: %d %v", code, out)
		}
	}
	return f
}

func asCaller(c rpcCaller) context.Context { return withCaller(context.Background(), c) }

func TestHubDeviceOmittedRunsOnTheHub(t *testing.T) {
	f := newHubFixture(t, true)
	for _, dev := range []any{nil, "", "sp1", " SP1 "} {
		args := map[string]any{"x": 10, "y": 10}
		if dev != nil {
			args["device"] = dev
		}
		text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_click", args)
		if isErr {
			t.Fatalf("device %v: %s", dev, text)
		}
	}
	hub, tgt := f.calls()
	if len(hub) != 4 || len(tgt) != 0 {
		t.Fatalf("hub got %d, target got %d; want 4 and 0", len(hub), len(tgt))
	}
	for _, c := range hub {
		if _, leaked := c.Params["device"]; leaked {
			t.Fatalf("device reached the phone bridge: %v", c.Params)
		}
	}
}

func TestHubDeviceNamedRunsOnTheTarget(t *testing.T) {
	f := newHubFixture(t, true)
	text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_click", map[string]any{"x": 10, "y": 20, "device": "mp1"})
	if isErr {
		t.Fatalf("phone_click on mp1: %s", text)
	}
	hub, tgt := f.calls()
	if len(hub) != 0 || len(tgt) != 1 || tgt[0].Action != "click" {
		t.Fatalf("hub got %v, target got %v", hub, tgt)
	}
	if _, leaked := tgt[0].Params["device"]; leaked {
		t.Fatal("device was passed on to the target")
	}
	if tgt[0].CallerName != "Driver via sp1" {
		t.Fatalf("target bridge saw caller %q, want %q", tgt[0].CallerName, "Driver via sp1")
	}
}

func TestHubTargetRecordsTheActor(t *testing.T) {
	f := newHubFixture(t, true)
	muse := rpcCaller{ClientID: "client_muse", ClientName: "Muse", Scope: scopeFull}
	if text, isErr := callTool(t, f.hub, asCaller(muse), "phone_open_app", map[string]any{"app": "Settings", "device": "mp1"}); isErr {
		t.Fatalf("open_app on mp1: %s", text)
	}
	entries := f.target.activity.list()
	if len(entries) == 0 {
		t.Fatal("the target recorded nothing")
	}
	got := entries[0]
	if got.ClientName != "Muse via sp1" || got.Tool != "phone_open_app" {
		t.Fatalf("target activity = %+v, want Muse via sp1 / phone_open_app", got)
	}
	// The hub says which phone its own record was for.
	if h := f.hub.activity.list(); len(h) == 0 || h[0].Device != "mp1" {
		t.Fatalf("hub activity = %+v, want device mp1", h)
	}
}

func TestHubWildcardNeverReachesTheTarget(t *testing.T) {
	f := newHubFixture(t, true)
	for _, dev := range []any{"all", "ALL", "*", "전부", "mp*", "mp", "sp1,mp1", "mp1 sp1", []any{"mp1"}, 1} {
		text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_click", map[string]any{"x": 1, "y": 1, "device": dev})
		if !isErr {
			t.Fatalf("device %v was accepted: %s", dev, text)
		}
		code := decode(t, text)["error_code"]
		if code != "unknown_device" && code != "invalid_args" {
			t.Fatalf("device %v: error_code %v", dev, code)
		}
	}
	if hub, tgt := f.calls(); len(hub)+len(tgt) != 0 {
		t.Fatalf("a wildcard reached a phone: hub %v target %v", hub, tgt)
	}
}

func TestHubUnpinnedHubIsRefused(t *testing.T) {
	f := newHubFixture(t, false)
	text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_click", map[string]any{"x": 1, "y": 1, "device": "mp1"})
	if !isErr || decode(t, text)["error_code"] != "hub_not_pinned" || decode(t, text)["outcome"] != outcomeNotSent {
		t.Fatalf("unpinned hub: %s", text)
	}
	if _, tgt := f.calls(); len(tgt) != 0 {
		t.Fatalf("target ran %v", tgt)
	}
	f.target.hubUpdates.Store(true)
	text, _ = callTool(t, f.hub, asCaller(fullCaller), "phone_update", map[string]any{"device": "mp1"})
	if strings.Contains(text, "hub_cannot_update") {
		t.Fatalf("allowed, still refused: %s", text)
	}
}

func TestHubCannotResumeAPausedTarget(t *testing.T) {
	f := newHubFixture(t, true)
	f.target.setPaused(true)
	text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_resume", map[string]any{"device": "mp1"})
	if !isErr || decode(t, text)["error_code"] != "hub_cannot_resume" {
		t.Fatalf("resume through the hub: %s", text)
	}
	// A signed call straight to the target is refused too.
	status, answer := f.signedCall(t, f.hubKey, f.targetHost, "phone_resume", nil, time.Now())
	if status == http.StatusOK && !strings.Contains(answer, "hub_cannot_resume") {
		t.Fatalf("direct hub resume: %d %s", status, answer)
	}
	if !f.target.isPaused() {
		t.Fatal("the target was resumed through the hub")
	}
	// While paused, other hub calls are refused as for everyone.
	text, isErr = callTool(t, f.hub, asCaller(fullCaller), "phone_click", map[string]any{"x": 1, "y": 1, "device": "mp1"})
	if !isErr || decode(t, text)["error_code"] != "paused" {
		t.Fatalf("click on a paused target: %s", text)
	}
	if _, tgt := f.calls(); len(tgt) != 0 {
		t.Fatalf("paused target ran %v", tgt)
	}
	// The tool list a hub caller sees has no phone_resume.
	caller := rpcCaller{ClientID: "hub-x-y", Scope: scopeFull, HubID: "hub-x"}
	resp := f.target.handleRPC(asCaller(caller), map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	for _, tool := range resp["result"].(map[string]any)["tools"].([]map[string]any) {
		if tool["name"] == "phone_resume" {
			t.Fatal("phone_resume is listed for a hub caller")
		}
	}
}

func TestHubRevokeOnTheTargetCutsItOff(t *testing.T) {
	f := newHubFixture(t, true)
	st := f.target.controlStatus()
	var id string
	for _, c := range st.Clients {
		if c.ClientName == "sp1 (hub)" {
			id = c.ClientID
		}
	}
	if id == "" {
		t.Fatalf("the hub is not in Connected clients: %+v", st.Clients)
	}
	if found, _, err := f.target.revokeClient(id); !found || err != nil {
		t.Fatalf("revoke hub: found=%v err=%v", found, err)
	}
	text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_click", map[string]any{"x": 1, "y": 1, "device": "mp1"})
	if !isErr || decode(t, text)["error_code"] != "hub_not_pinned" {
		t.Fatalf("after revoke: %s", text)
	}
	// Revoke All removes pinned hubs as well.
	f2 := newHubFixture(t, true)
	if _, _, err := f2.target.revokeAll(); err != nil {
		t.Fatal(err)
	}
	if text, isErr := callTool(t, f2.hub, asCaller(fullCaller), "phone_status", map[string]any{"device": "mp1"}); !isErr {
		t.Fatalf("after Revoke All: %s", text)
	}
}

func TestHubCallerRevokedWhenUnpinned(t *testing.T) {
	f := newHubFixture(t, true)
	caller := rpcCaller{ClientID: "x", AuthGen: f.target.authGen.Load(), HubID: hubKeyID(f.hub.hubPublicKey())}
	if f.target.callerRevoked(caller) {
		t.Fatal("a pinned hub counts as revoked")
	}
	if found, _, _ := f.target.unpinHub(caller.HubID); !found {
		t.Fatal("unpin found nothing")
	}
	if !f.target.callerRevoked(caller) {
		t.Fatal("an unpinned hub still counts as allowed")
	}
}

// signedCall sends one signed tools/call to the target directly.
func (f *hubFixture) signedCall(t *testing.T, key ed25519.PrivateKey, aud, tool string, args map[string]any, at time.Time) (int, string) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	return f.post(t, signHubCall(key, aud, "Muse", "client_muse", scopeFull, false, body, at), body)
}

func (f *hubFixture) post(t *testing.T, auth string, body []byte) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, f.targetURL+"/mcp", bytes.NewReader(body))
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func TestHubSignatureIsChecked(t *testing.T) {
	f := newHubFixture(t, true)
	now := time.Now()
	if code, out := f.signedCall(t, f.hubKey, f.targetHost, "phone_status", nil, now); code != 200 {
		t.Fatalf("a good call was refused: %d %s", code, out)
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "phone_status", "arguments": map[string]any{}}})
	auth := signHubCall(f.hubKey, f.targetHost, "Muse", "c", scopeFull, false, body, now)
	if code, _ := f.post(t, auth, body); code != 200 {
		t.Fatalf("first use: %d", code)
	}
	if code, _ := f.post(t, auth, body); code != 401 {
		t.Fatalf("replay: %d, want 401", code)
	}
	other := bytes.Replace(body, []byte("phone_status"), []byte("phone_click!"), 1)
	if code, _ := f.post(t, signHubCall(f.hubKey, f.targetHost, "Muse", "c", scopeFull, false, body, now), other); code != 401 {
		t.Fatalf("changed body: %d, want 401", code)
	}
	if code, _ := f.signedCall(t, f.hubKey, "other."+f.targetHost, "phone_status", nil, now); code != 401 {
		t.Fatalf("another audience: %d, want 401", code)
	}
	if code, _ := f.signedCall(t, f.hubKey, f.targetHost, "phone_status", nil, now.Add(-10*time.Minute)); code != 401 {
		t.Fatalf("old signature: %d, want 401", code)
	}
	stranger, _ := relayHostOf(t)
	if code, _ := f.signedCall(t, stranger, f.targetHost, "phone_status", nil, now); code != 401 {
		t.Fatalf("unpinned key: %d, want 401", code)
	}
	// A pinned key's signature does not cover another key's claim. The call is a
	// new one: a used nonce would be refused whatever the signature says.
	unused := signHubCall(f.hubKey, f.targetHost, "Muse", "c", scopeFull, false, body, now)
	payload, _, _ := strings.Cut(strings.TrimPrefix(unused, hubAuthScheme+" "), ".")
	forged := hubAuthScheme + " " + payload + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(stranger, []byte(hubCallContext+payload)))
	if code, _ := f.post(t, forged, body); code != 401 {
		t.Fatalf("forged signature: %d, want 401", code)
	}
	if _, tgt := f.calls(); len(tgt) != 2 {
		t.Fatalf("target ran %d calls, want the 2 good ones", len(tgt))
	}
}

func TestHubActorCannotPassAsAnotherHub(t *testing.T) {
	f := newHubFixture(t, true)
	forger := rpcCaller{ClientID: "client_x", ClientName: "Muse via sp9\n\u202e", Scope: scopeFull}
	if text, isErr := callTool(t, f.hub, asCaller(forger), "phone_status", map[string]any{"device": "mp1"}); isErr {
		t.Fatal(text)
	}
	got := f.target.activity.list()[0].ClientName
	if got != "Muse via sp9 via sp1" {
		t.Fatalf("target named the caller %q", got)
	}
}

func TestHubReadOnlyStaysReadOnly(t *testing.T) {
	f := newHubFixture(t, true)
	text, isErr := callTool(t, f.hub, asCaller(readCaller), "phone_click", map[string]any{"x": 1, "y": 1, "device": "mp1"})
	if !isErr || decode(t, text)["error_code"] != "insufficient_scope" {
		t.Fatalf("read-only caller clicked on mp1: %s", text)
	}
	// A hub pinned read-only cannot control, whatever the caller holds.
	if code, out := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": f.hubHost,
		"key": f.hub.hubPublicKey(), "read_only": true}); code != 200 {
		t.Fatalf("re-pin: %d %v", code, out)
	}
	text, isErr = callTool(t, f.hub, asCaller(fullCaller), "phone_click", map[string]any{"x": 1, "y": 1, "device": "mp1"})
	if !isErr || decode(t, text)["error_code"] != "insufficient_scope" {
		t.Fatalf("read-only pin allowed a click: %s", text)
	}
	if _, tgt := f.calls(); len(tgt) != 0 {
		t.Fatalf("target ran %v", tgt)
	}
}

func TestHubCallIsNotPassedOn(t *testing.T) {
	f := newHubFixture(t, true)
	code, out := f.signedCall(t, f.hubKey, f.targetHost, "phone_click", map[string]any{"x": 1, "y": 1, "device": "mp2"}, time.Now())
	if code != 200 || !strings.Contains(out, "invalid_args") {
		t.Fatalf("a hub call with device: %d %s", code, out)
	}
}

func TestHubPinNeedsKeyMatchingHost(t *testing.T) {
	f := newHubFixture(t, false)
	_, otherHost := relayHostOf(t)
	if code, _ := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": otherHost, "key": f.hub.hubPublicKey()}); code != 400 {
		t.Fatalf("pin with a host of another key: %d", code)
	}
	if code, _ := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "Sp 1!", "host": f.hubHost, "key": f.hub.hubPublicKey()}); code != 400 {
		t.Fatalf("pin with a bad name: %d", code)
	}
	if code, _ := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "self", "host": f.targetHost, "key": f.target.hubPublicKey()}); code != 400 {
		t.Fatalf("pin of its own key: %d", code)
	}
	if code, _ := controlCall(t, f.hub, map[string]any{"action": "hub_add", "name": "sp1", "host": f.targetHost}); code != 400 {
		t.Fatalf("a remote named like the hub itself: %d", code)
	}
}

func TestHubPhoneListShowsNamesOnly(t *testing.T) {
	f := newHubFixture(t, true)
	text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_list", nil)
	if isErr {
		t.Fatal(text)
	}
	if strings.Contains(text, f.targetHost) || strings.Contains(text, f.hubHost) {
		t.Fatalf("phone_list shows an address: %s", text)
	}
	devices := decode(t, text)["devices"].([]any)
	if len(devices) != 2 {
		t.Fatalf("devices = %v", devices)
	}
	sp1, mp1 := devices[0].(map[string]any), devices[1].(map[string]any)
	if sp1["name"] != "sp1" || sp1["default"] != true || sp1["model"] != "SM-S926N" {
		t.Fatalf("sp1 = %v", sp1)
	}
	if mp1["name"] != "mp1" || mp1["default"] != false || mp1["online"] != true || mp1["explicit_only"] != true || mp1["model"] != "SM-S947N" || mp1["last_seen"] == nil {
		t.Fatalf("mp1 = %v", mp1)
	}
}

func TestEveryToolTakesDevice(t *testing.T) {
	app := newApp(t.TempDir(), "http://127.0.0.1:1/rpc", "secret")
	resp := app.handleRPC(asCaller(fullCaller), map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	seenList := false
	for _, tool := range resp["result"].(map[string]any)["tools"].([]map[string]any) {
		name := tool["name"].(string)
		props := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		if name == "phone_hub" {
			continue // it needs a connection of its own to each phone
		}
		if name == "phone_list" {
			seenList = true
			continue
		}
		if _, ok := props["device"]; !ok {
			t.Errorf("%s has no device argument", name)
		}
	}
	if !seenList {
		t.Fatal("phone_list is not listed")
	}
}

// Review fixes (ccg 2026-12-21).

func TestHubCallerGetsNoListOfTheTargetsPhones(t *testing.T) {
	f := newHubFixture(t, true)
	// mp1 is a hub for a phone of its own.
	_, otherHost := relayHostOf(t)
	if code, out := controlCall(t, f.target, map[string]any{"action": "hub_add", "name": "mp2", "host": otherHost, "self": "mp1"}); code != 200 {
		t.Fatalf("hub_add on mp1: %d %v", code, out)
	}
	code, out := f.signedCall(t, f.hubKey, f.targetHost, "phone_list", nil, time.Now())
	if code != 200 || strings.Contains(out, "mp2") {
		t.Fatalf("phone_list through a hub showed the target's phones: %d %s", code, out)
	}
}

func TestHubRepinStopsCallsOfTheOldPin(t *testing.T) {
	f := newHubFixture(t, true)
	id := hubKeyID(f.hub.hubPublicKey())
	ctx, done := f.target.trackRun(context.Background(), id)
	defer done()
	if code, out := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": f.hubHost,
		"key": f.hub.hubPublicKey(), "read_only": true}); code != 200 {
		t.Fatalf("re-pin: %d %v", code, out)
	}
	if ctx.Err() == nil {
		t.Fatal("a call running under the old pin was not stopped")
	}
}

func TestHubPinNotKeptWhenItCannotBeSaved(t *testing.T) {
	f := newHubFixture(t, false)
	f.target.mu.Lock()
	f.target.stateReadOnly = true
	f.target.mu.Unlock()
	if code, _ := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": f.hubHost, "key": f.hub.hubPublicKey()}); code != 500 {
		t.Fatalf("pin that could not be saved: %d", code)
	}
	text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_status", map[string]any{"device": "mp1"})
	if !isErr || decode(t, text)["error_code"] != "hub_not_pinned" {
		t.Fatalf("an unsaved pin still works: %s", text)
	}
}

func TestHubNameAlwaysEndsTheLabel(t *testing.T) {
	f := newHubFixture(t, true)
	for _, name := range []string{strings.Repeat("Claude via sp9 ", 6), "see evil.example.com"} {
		c := rpcCaller{ClientID: "client_long", ClientName: name, Scope: scopeFull}
		if text, isErr := callTool(t, f.hub, asCaller(c), "phone_status", map[string]any{"device": "mp1"}); isErr {
			t.Fatal(text)
		}
		got := f.target.activity.list()[0].ClientName
		if !strings.HasSuffix(got, " via sp1") {
			t.Fatalf("label %q lost its hub", got)
		}
	}
}

// The hub updates a phone, main phones included, unless its owner turned that off.
func TestHubCannotUpdateTheTarget(t *testing.T) {
	f := newHubFixture(t, true)
	f.target.hubUpdates.Store(false)
	text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_update", map[string]any{"device": "mp1"})
	if !isErr || decode(t, text)["error_code"] != "hub_cannot_update" {
		t.Fatalf("update through the hub: %s", text)
	}
	if code, out := f.signedCall(t, f.hubKey, f.targetHost, "phone_update", nil, time.Now()); code != 200 || !strings.Contains(out, "hub_cannot_update") {
		t.Fatalf("direct hub update: %d %s", code, out)
	}
	if _, tgt := f.calls(); len(tgt) != 0 {
		t.Fatalf("target ran %v", tgt)
	}
}

func TestHubAddRefusesSelfClashWithoutChangingAnything(t *testing.T) {
	f := newHubFixture(t, true)
	if code, _ := controlCall(t, f.hub, map[string]any{"action": "hub_add", "name": "sp2", "host": f.targetHost, "self": "mp1"}); code != 400 {
		t.Fatalf("self named like a remote: %d", code)
	}
	f.hub.mu.Lock()
	self := f.hub.hubSelfNameLocked()
	f.hub.mu.Unlock()
	if self != "sp1" {
		t.Fatalf("a refused hub_add renamed the hub to %q", self)
	}
}

// A phone the hub reaches learns its own name when it pins the hub: hub info
// on mp1 said "sp1", the default, after hub add (seen on 2026-12-21).
func TestHubPinTeachesThePhoneItsName(t *testing.T) {
	f := newHubFixture(t, false)
	if code, out := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": f.hubHost,
		"key": f.hub.hubPublicKey(), "self": "mp1"}); code != 200 {
		t.Fatalf("hub_pin: %d %v", code, out)
	}
	if _, out := controlCall(t, f.target, map[string]any{"action": "hub_info"}); out["name"] != "mp1" {
		t.Fatalf("hub_info name = %v, want mp1", out["name"])
	}
	// A name the phone already has (it is a hub of its own) is kept.
	if code, _ := controlCall(t, f.hub, map[string]any{"action": "hub_pin", "name": "mp1", "host": f.targetHost,
		"key": f.target.hubPublicKey(), "self": "other"}); code != 200 {
		t.Fatalf("hub_pin on the hub: %d", code)
	}
	if _, out := controlCall(t, f.hub, map[string]any{"action": "hub_info"}); out["name"] != "sp1" {
		t.Fatalf("the hub's own name changed to %v", out["name"])
	}
	if code, _ := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": f.hubHost,
		"key": f.hub.hubPublicKey(), "self": "Not A Name"}); code != 400 {
		t.Fatalf("an invalid self name was accepted")
	}
}

// Off by default, a phone takes hub calls whenever it is called by name. With
// the owner's hub window on, it takes them only for an hour after the owner
// opens SecondPhone on it (the app posts /control/hub-window).
func TestHubWindowLimitsHubCalls(t *testing.T) {
	f := newHubFixture(t, true)
	now := time.Now()
	f.target.now = func() time.Time { return now }
	f.hub.now = f.target.now
	click := func() (string, bool) {
		return callTool(t, f.hub, asCaller(fullCaller), "phone_click", map[string]any{"x": 1, "y": 1, "device": "mp1"})
	}
	if text, isErr := click(); isErr {
		t.Fatalf("window off: %s", text)
	}
	// On, opened now: an hour of calls.
	if code, out := hubWindowCall(t, f.target, map[string]any{"limit": true, "open": true}); code != 200 || out["open_until_ms"] != float64(now.Add(time.Hour).UnixMilli()) {
		t.Fatalf("hub-window: %d %v", code, out)
	}
	if text, isErr := click(); isErr {
		t.Fatalf("inside the hour: %s", text)
	}
	now = now.Add(time.Hour + time.Second)
	text, isErr := click()
	if !isErr || decode(t, text)["error_code"] != "hub_window_closed" || decode(t, text)["outcome"] != outcomeNotSent {
		t.Fatalf("after the hour: %s", text)
	}
	// It holds over a restart: the setting is in the state file.
	if !reloadState(t, f.target).HubWindow.Limit {
		t.Fatal("the hub window setting was not saved")
	}
	// Opening the app again opens another hour; switching it off takes calls again.
	hubWindowCall(t, f.target, map[string]any{"limit": true, "open": true})
	if text, isErr := click(); isErr {
		t.Fatalf("reopened: %s", text)
	}
	now = now.Add(2 * time.Hour)
	hubWindowCall(t, f.target, map[string]any{"limit": false})
	if text, isErr := click(); isErr {
		t.Fatalf("window off again: %s", text)
	}
	_, tgt := f.calls()
	if len(tgt) != 4 {
		t.Fatalf("target ran %d calls, want 4", len(tgt))
	}
}

func hubWindowCall(t *testing.T, app *App, body map[string]any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	app.controlHubWindow(w, httptest.NewRequest(http.MethodPost, "/control/hub-window", bytes.NewReader(raw)))
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func reloadState(t *testing.T, app *App) PersistedState {
	t.Helper()
	raw, err := os.ReadFile(app.statePath)
	if err != nil {
		t.Fatal(err)
	}
	var st PersistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

// F-07: a script sent on to another phone may have tapped and sent before the
// relay dropped: the hub must not say it was not sent.
func TestHubScriptCutOffMidCallIsUnknown(t *testing.T) {
	f := newHubFixture(t, true)
	drop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	t.Cleanup(drop.Close)
	f.hub.hubURL = func(string) string { return drop.URL }
	for _, c := range []struct {
		name string
		args map[string]any
	}{
		{"phone_run_script", map[string]any{"device": "mp1", "name": "x"}},
		{"phone_script", map[string]any{"device": "mp1", "code": "return 1"}},
	} {
		text, isErr := callTool(t, f.hub, asCaller(fullCaller), c.name, c.args)
		if !isErr || decode(t, text)["outcome"] != outcomeUnknown {
			t.Errorf("%s cut off mid-call: %s", c.name, text)
		}
	}
	// A read-only caller's script cannot have changed anything.
	text, _ := callTool(t, f.hub, asCaller(rpcCaller{ClientID: "r", ClientName: "Reader", Scope: scopeRead}), "phone_script", map[string]any{"device": "mp1", "code": "return 1"})
	if o := decode(t, text)["outcome"]; o != nil && o != outcomeNotSent {
		t.Errorf("read-only script cut off: %s", text)
	}
}
