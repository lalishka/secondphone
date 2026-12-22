package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// scriptHub is newHubFixture with A and B connected to the hub.
func scriptHub(t *testing.T) *hubFixture {
	t.Helper()
	f := newHubFixture(t, true)
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	for _, c := range []rpcCaller{aiA, aiB} {
		f.hub.state.Clients[c.ClientID] = OAuthClient{ClientID: c.ClientID, ClientName: c.ClientName}
		f.hub.state.Tokens["hash-"+c.ClientID] = TokenRecord{ClientID: c.ClientID, Scope: scopeFull, ExpiresAt: f.hub.now().UnixMilli() + 1<<30}
	}
	return f
}

func scriptsVia(t *testing.T, f *hubFixture, c rpcCaller, args map[string]any) (string, bool) {
	t.Helper()
	args["device"] = "mp1"
	return callTool(t, f.hub, asCaller(c), "phone_scripts", args)
}

func saveVia(t *testing.T, f *hubFixture, c rpcCaller, name, code string) {
	t.Helper()
	if text, isErr := scriptsVia(t, f, c, map[string]any{"action": "save", "name": name, "code": code}); isErr {
		t.Fatalf("%s saves %s on mp1: %s", c.ClientID, name, text)
	}
}

func revokeOn(t *testing.T, app *App, c rpcCaller) {
	t.Helper()
	if found, _, err := app.revokeClient(c.ClientID); !found || err != nil {
		t.Fatalf("revoke %s: found=%v err=%v", c.ClientID, found, err)
	}
}

func wantScripts(t *testing.T, app *App, when string, want map[string]string) {
	t.Helper()
	for name, code := range want {
		if got := savedCode(app, name); got != code {
			t.Errorf("%s: %s = %q, want %q", when, name, got, code)
		}
	}
}

// olderPhone serves the target the way 0.4.10 does: it does not know what the
// hub adds to a call, nor who saved a script, and keeps no earlier version.
func (f *hubFixture) olderPhone(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, body, reason := f.target.authenticateHub(w, r)
		if reason != "" {
			t.Errorf("hub call refused: %s", reason)
			return
		}
		var msg map[string]any
		_ = json.Unmarshal(body, &msg)
		delete(msg["params"].(map[string]any), "_meta")
		answer := f.target.handleRPC(asCaller(caller), msg)
		f.target.scripts.mu.Lock()
		for _, s := range f.target.scripts.scripts {
			s.SavedBy, s.Replaced = "", nil
		}
		f.target.scripts.mu.Unlock()
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(srv.Close)
	f.hub.hubURL = func(string) string { return srv.URL }
}

// Revoking an AI on the hub also takes back what it saved on the phones behind
// it, and nothing of anyone else's.
func TestHubRevokeTakesBackScriptsOnThePhonesBehindIt(t *testing.T) {
	f := scriptHub(t)
	saveVia(t, f, aiA, "daily", "return 'a'")
	saveVia(t, f, aiB, "daily", "return 'b'")
	saveVia(t, f, aiB, "b-only", "return 'b only'")
	saveVia(t, f, aiB, "under", "return 'b under'")
	saveVia(t, f, aiA, "under", "return 'a over'")
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "B revoked", map[string]string{"daily": "return 'a'", "b-only": "", "under": "return 'a over'"})
	next, _ := restartApp(t, f.target)
	wantScripts(t, next, "after a restart of mp1", map[string]string{"daily": "return 'a'", "b-only": "", "under": "return 'a over'"})
	// B's version does not wait below A's for A's own revoke.
	revokeOn(t, f.hub, aiA)
	f.hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "A revoked", map[string]string{"daily": "", "under": ""})
}

func TestHubRevokeAllTakesBackScriptsOnThePhonesBehindIt(t *testing.T) {
	f := scriptHub(t)
	if _, err := f.target.scripts.put("mine", "", "return 'owner'", "Owner", true, true); err != nil {
		t.Fatal(err)
	}
	saveVia(t, f, aiA, "daily", "return 'a'")
	saveVia(t, f, aiB, "mine", "return 'b'")
	if _, _, err := f.hub.revokeAll(); err != nil {
		t.Fatal(err)
	}
	f.hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "all revoked", map[string]string{"daily": "", "mine": "return 'owner'"})
}

// A phone that is off, paused or out of reach is asked again later, also by a
// hub that was restarted in between.
func TestHubTakesScriptsBackOnceThePhoneAnswers(t *testing.T) {
	f := scriptHub(t)
	saveVia(t, f, aiB, "b-only", "return 'b only'")
	back := f.hub.hubURL
	f.hub.hubURL = func(string) string { return "http://127.0.0.1:1" }
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "off", map[string]string{"b-only": "return 'b only'"})

	hub, _ := restartApp(t, f.hub)
	hub.setHubKey(f.hubKey)
	hub.hubURL = back
	f.target.setPaused(true)
	hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "paused", map[string]string{"b-only": "return 'b only'"})
	f.target.setPaused(false)
	hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "back", map[string]string{"b-only": ""})
	if left := reloadState(t, hub).HubScriptDrops; len(left) != 0 {
		t.Fatalf("still to do after it was done: %+v", left)
	}
}

// 0.4.10 and older only know phone_scripts delete. It is sent when the code
// there is still the revoked AI's.
func TestHubTakesScriptsBackFromAnOlderPhone(t *testing.T) {
	f := scriptHub(t)
	f.olderPhone(t)
	saveVia(t, f, aiB, "b-only", "return 'b only'")
	saveVia(t, f, aiB, "twice", "return 'b 1'")
	saveVia(t, f, aiB, "twice", "return 'b 2'")
	saveVia(t, f, aiB, "now-a", "return 'b'")
	saveVia(t, f, aiA, "now-a", "return 'a'")
	saveVia(t, f, aiB, "same", "return 'same'")
	saveVia(t, f, aiA, "same", "return 'same'")
	saveVia(t, f, aiB, "now-owner", "return 'b'")
	if _, err := f.target.scripts.put("now-owner", "", "return 'owner'", "Owner", true, true); err != nil {
		t.Fatal(err)
	}
	saveVia(t, f, aiB, "gone", "return 'b'")
	if err := f.target.scripts.remove("gone"); err != nil {
		t.Fatal(err)
	}
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "B revoked", map[string]string{"b-only": "", "twice": "", "now-a": "return 'a'",
		"same": "return 'same'", "now-owner": "return 'owner'", "gone": ""})
	if left := reloadState(t, f.hub).HubScriptDrops; len(left) != 0 {
		t.Fatalf("still to do: %+v", left)
	}
}

// A save on its way to another phone while its AI is revoked does not stay there.
func TestHubSaveThatRacesARevokeIsTakenBack(t *testing.T) {
	f := scriptHub(t)
	arrived, goOn := make(chan struct{}), make(chan struct{})
	var held atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if held.CompareAndSwap(false, true) {
			close(arrived)
			<-goOn
		}
		f.target.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.hub.hubURL = func(string) string { return srv.URL }
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		f.hub.handleRPC(asCaller(aiB), map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
			"name": "phone_scripts", "arguments": map[string]any{"action": "save", "name": "late", "code": "return 'late'", "device": "mp1"}}})
	}()
	<-arrived
	revokeOn(t, f.hub, aiB)
	settled := make(chan struct{})
	go func() { defer close(settled); f.hub.settleHubScripts(context.Background()) }()
	time.Sleep(20 * time.Millisecond)
	close(goOn)
	<-saved
	<-settled
	wantScripts(t, f.target, "after the race", map[string]string{"late": ""})
}

// Only a hub takes back, and only what the AI it speaks for saved.
func TestTakingBackReachesOnlyTheCallersOwnScripts(t *testing.T) {
	f := scriptHub(t)
	saveVia(t, f, aiA, "a-only", "return 'a'")
	ask := func(app *App, c rpcCaller) {
		app.handleRPC(asCaller(c), map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
			"name": "phone_scripts", "arguments": map[string]any{"action": "get", "name": "a-only"},
			"_meta": map[string]any{"secondphone/revoked": true}}})
	}
	hubID := hubKeyID(f.hub.hubPublicKey())
	ask(f.target, rpcCaller{ClientID: hubID + "-client_b", ClientName: "B via sp1", Scope: scopeFull, HubID: hubID, AuthGen: f.target.authGen.Load()})
	ask(f.target, rpcCaller{ClientID: hubID + "-client_a", ClientName: "not through a hub", Scope: scopeFull})
	wantScripts(t, f.target, "asked by others", map[string]string{"a-only": "return 'a'"})
	// Without a name nothing goes, not even the AI's own.
	f.target.handleRPC(asCaller(rpcCaller{ClientID: hubID + "-client_a", ClientName: "A via sp1", Scope: scopeFull, HubID: hubID, AuthGen: f.target.authGen.Load()}),
		map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
			"name": "phone_scripts", "arguments": map[string]any{"action": "get"}, "_meta": map[string]any{"secondphone/revoked": true}}})
	wantScripts(t, f.target, "asked without a name", map[string]string{"a-only": "return 'a'"})
}

// What the hub remembers is what is still there: a refused save and a deleted
// script leave nothing to take back.
func TestHubRemembersOnlyWhatWasSaved(t *testing.T) {
	f := scriptHub(t)
	if _, isErr := scriptsVia(t, f, aiB, map[string]any{"action": "save", "name": "Bad Name", "code": "return 1"}); !isErr {
		t.Fatal("a bad name was saved")
	}
	saveVia(t, f, aiB, "kept", "return 1")
	saveVia(t, f, aiB, "deleted", "return 1")
	if text, isErr := scriptsVia(t, f, aiA, map[string]any{"action": "delete", "name": "deleted"}); isErr {
		t.Fatal(text)
	}
	var names []string
	for _, s := range f.hub.state.HubScripts[aiB.ClientID] {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"kept"}) {
		t.Fatalf("remembered for B: %v", names)
	}
}

// R4: another key under a hub's name is another hub. What the old one saved
// goes; pinning the same key again changes nothing.
func TestAnotherHubKeyDropsTheOldHubsScripts(t *testing.T) {
	f := scriptHub(t)
	saveVia(t, f, aiA, "via-hub", "return 1")
	pin := func(key, host string) {
		t.Helper()
		if code, out := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": host, "key": key}); code != 200 {
			t.Fatalf("hub_pin: %d %v", code, out)
		}
	}
	pin(f.hub.hubPublicKey(), f.hubHost)
	wantScripts(t, f.target, "the same key again", map[string]string{"via-hub": "return 1"})
	other, host := relayHostOf(t)
	f.hub.setHubKey(other)
	restore := readOnlyState(t, f.target)
	if code, _ := controlCall(t, f.target, map[string]any{"action": "hub_pin", "name": "sp1", "host": host, "key": f.hub.hubPublicKey()}); code != 500 {
		t.Fatalf("a pin that cannot be saved: %d", code)
	}
	wantScripts(t, f.target, "a pin that was not saved", map[string]string{"via-hub": "return 1"})
	restore()
	pin(f.hub.hubPublicKey(), host)
	wantScripts(t, f.target, "another key", map[string]string{"via-hub": ""})
	next, _ := restartApp(t, f.target)
	wantScripts(t, next, "after a restart", map[string]string{"via-hub": ""})
}

// Nobody has to ask: the revoke itself starts it, and so does the next call
// the phone answers once it is back.
func TestHubTakesScriptsBackByItself(t *testing.T) {
	f := scriptHub(t)
	var skew atomic.Int64
	f.hub.now = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	f.target.now = f.hub.now
	saveVia(t, f, aiA, "a-only", "return 'a'")
	saveVia(t, f, aiB, "b-only", "return 'b'")
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); f.hub.hubScriptsLoop(ctx) }()
	defer func() { cancel(); <-stopped }()
	eventually := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: not in time", what)
			}
		}
	}
	revokeOn(t, f.hub, aiB)
	eventually("B's script goes", func() bool { return savedCode(f.target, "b-only") == "" })

	f.target.setPaused(true)
	revokeOn(t, f.hub, aiA)
	eventually("the hub tried", func() bool {
		f.hub.hub.mu.Lock()
		defer f.hub.hub.mu.Unlock()
		return time.Since(f.hub.hub.scriptsTried) < 10*time.Second && len(f.hub.hub.scriptsKick) == 0
	})
	f.target.setPaused(false)
	skew.Store(int64(time.Minute))
	if text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_status", map[string]any{"device": "mp1"}); isErr {
		t.Fatal(text)
	}
	eventually("A's script goes once mp1 answers", func() bool { return savedCode(f.target, "a-only") == "" })
}

// An older script that another AI happened to write with the same code stays when the AI that saved over it is revoked.
func TestHubScriptsKeepAnOlderScriptWithTheSameCode(t *testing.T) {
	f := scriptHub(t)
	if _, err := f.target.scripts.put("daily", "from before", "return 'x'", "Someone", true, true); err != nil {
		t.Fatal(err)
	}
	saveVia(t, f, aiB, "daily", "return 'x'")
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	if savedCode(f.target, "daily") == "" {
		t.Fatal("the earlier script was deleted")
	}
}
