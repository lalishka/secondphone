package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// readOnlyState makes every write next to the state file fail until the
// returned func is called, as a full disk does.
func readOnlyState(t *testing.T, app *App) (restore func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	dir := filepath.Dir(app.statePath)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	restore = func() { _ = os.Chmod(dir, 0o700) }
	t.Cleanup(restore)
	return restore
}

func clientIDs(st controlStatus) []string {
	var ids []string
	for _, c := range st.Clients {
		ids = append(ids, c.ClientID)
	}
	return ids
}

func revokeEvents(app *App, kind string) int {
	n := 0
	for _, e := range app.activity.list() {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// A revoke that could not be written down cuts the client off at once, but it
// stays listed, and is not called revoked, until it is on disk.
func TestRevokeIsNotDoneUntilItIsSaved(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	id := registerClient(t, srv, testRedirect)
	access, _ := issueToken(t, srv, id)
	restore := readOnlyState(t, app)

	for i := 0; i < 2; i++ {
		if code, out := control(t, ctl, "secret", "POST", "/control/revoke", `{"client_id":"`+id+`"}`); code != 500 || out["error"] != "persist_failed" {
			t.Fatalf("revoke %d while nothing can be saved: %d %v", i, code, out)
		}
		if st := app.controlStatus(); !slices.Contains(clientIDs(st), id) || st.ClientCount != 1 {
			t.Fatalf("the client left the list before its revoke was saved: %+v", st.Clients)
		}
	}
	if code, _ := postMCP(t, srv, access); code != http.StatusUnauthorized {
		t.Fatalf("the token still works after a revoke that was not saved: %d", code)
	}
	if n := revokeEvents(app, activityClientRevoked); n != 0 {
		t.Fatalf("recorded as revoked %d times before it was saved", n)
	}

	restore()
	if code, out := control(t, ctl, "secret", "POST", "/control/revoke", `{"client_id":"`+id+`"}`); code != 200 || out["ok"] != true {
		t.Fatalf("revoke again: %d %v", code, out)
	}
	if st := app.controlStatus(); st.ClientCount != 0 {
		t.Fatalf("still listed after it was saved: %+v", st.Clients)
	}
	if n := revokeEvents(app, activityClientRevoked); n != 1 {
		t.Fatalf("recorded as revoked %d times, want 1", n)
	}
	_, srv2 := restartApp(t, app)
	if code, _ := postMCP(t, srv2, access); code != http.StatusUnauthorized {
		t.Fatalf("the token came back after a restart: %d", code)
	}
	if code, _ := control(t, ctl, "secret", "POST", "/control/revoke", `{"client_id":"`+id+`"}`); code != 404 {
		t.Fatalf("a client that is gone: %d, want 404", code)
	}
}

// The app asks for the status all the time; that alone saves what is left.
func TestStatusSavesAnUnsavedRevoke(t *testing.T) {
	app, _, srv := newTestApp(t)
	id := registerClient(t, srv, testRedirect)
	access, _ := issueToken(t, srv, id)
	restore := readOnlyState(t, app)
	if _, _, err := app.revokeClient(id); err == nil {
		t.Fatal("revoke reported success although nothing could be saved")
	}
	restore()
	if st := app.controlStatus(); st.ClientCount != 0 {
		t.Fatalf("still listed: %+v", st.Clients)
	}
	if n := revokeEvents(app, activityClientRevoked); n != 1 {
		t.Fatalf("recorded %d times, want 1", n)
	}
	_, srv2 := restartApp(t, app)
	if code, _ := postMCP(t, srv2, access); code != http.StatusUnauthorized {
		t.Fatalf("the token came back after a restart: %d", code)
	}
}

// Revoke All stays available, with everyone still listed, until it is saved.
func TestRevokeAllIsNotDoneUntilItIsSaved(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	id := registerClient(t, srv, testRedirect)
	access, _ := issueToken(t, srv, id)
	app.mu.Lock()
	app.state.OwnerSessions["h"] = OwnerSessionRecord{ExpiresAt: app.now().UnixMilli() + 1<<30}
	sessions := app.ownerSessionCountLocked()
	app.mu.Unlock()
	restore := readOnlyState(t, app)

	if code, out := control(t, ctl, "secret", "POST", "/control/revoke_all", ""); code != 500 || out["error"] != "persist_failed" {
		t.Fatalf("revoke_all while nothing can be saved: %d %v", code, out)
	}
	if st := app.controlStatus(); st.ClientCount != 1 || st.OwnerSessionCount != sessions {
		t.Fatalf("clients %d, sessions %d (want 1 and %d): nothing left to press Revoke All for", st.ClientCount, st.OwnerSessionCount, sessions)
	}
	if n := revokeEvents(app, activityAllRevoked); n != 0 {
		t.Fatalf("recorded %d times before it was saved", n)
	}
	restore()
	if code, out := control(t, ctl, "secret", "POST", "/control/revoke_all", ""); code != 200 || out["revoked_clients"] != float64(1) {
		t.Fatalf("revoke_all again: %d %v", code, out)
	}
	if st := app.controlStatus(); st.ClientCount != 0 || st.OwnerSessionCount != 0 {
		t.Fatalf("after it was saved: %+v", st)
	}
	if n := revokeEvents(app, activityAllRevoked); n != 1 {
		t.Fatalf("recorded %d times, want 1", n)
	}
	_, srv2 := restartApp(t, app)
	if code, _ := postMCP(t, srv2, access); code != http.StatusUnauthorized {
		t.Fatalf("the token came back after a restart: %d", code)
	}
}

// Removing a hub is a revoke like any other, from the app and over adb.
func TestHubRevokeIsNotDoneUntilItIsSaved(t *testing.T) {
	f := newHubFixture(t, true)
	id := hubKeyID(f.hub.hubPublicKey())
	restore := readOnlyState(t, f.target)
	if found, _, err := f.target.revokeClient(id); !found || err == nil {
		t.Fatalf("revoke hub while nothing can be saved: found=%v err=%v", found, err)
	}
	if !slices.Contains(clientIDs(f.target.controlStatus()), id) {
		t.Fatal("the hub left the list before its removal was saved")
	}
	if code, out := controlCall(t, f.target, map[string]any{"action": "hub_unpin", "name": "sp1"}); code != 500 {
		t.Fatalf("hub_unpin again: %d %v", code, out)
	}
	if text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_click", map[string]any{"x": 1, "y": 1, "device": "mp1"}); !isErr {
		t.Fatalf("a hub being removed still reaches the phone: %s", text)
	}
	restore()
	if code, out := controlCall(t, f.target, map[string]any{"action": "hub_unpin", "name": "sp1"}); code != 200 || out["removed"] != true {
		t.Fatalf("hub_unpin after the disk is back: %d %v", code, out)
	}
	if len(reloadState(t, f.target).HubPins) != 0 {
		t.Fatal("the pin is still on disk")
	}
}

func saveAs(t *testing.T, app *App, c rpcCaller, name, code string) {
	t.Helper()
	if text, isErr := callTool(t, app, asCaller(c), "phone_scripts", map[string]any{"action": "save", "name": name, "code": code}); isErr {
		t.Fatalf("%s saves %s: %s", c.ClientID, name, text)
	}
}

func savedCode(app *App, name string) string {
	s, ok := app.scripts.get(name)
	if !ok {
		return ""
	}
	return s.Code
}

var (
	aiA = rpcCaller{ClientID: "client_a", ClientName: "Claude", Scope: scopeFull}
	aiB = rpcCaller{ClientID: "client_b", ClientName: "Claude", Scope: scopeFull}
)

func scriptApp(t *testing.T) *App {
	t.Helper()
	app, _, _ := newTestApp(t)
	for _, c := range []rpcCaller{aiA, aiB} {
		app.state.Clients[c.ClientID] = OAuthClient{ClientID: c.ClientID, ClientName: c.ClientName}
		app.state.Tokens["hash-"+c.ClientID] = TokenRecord{ClientID: c.ClientID, Scope: scopeFull, ExpiresAt: app.now().UnixMilli() + 1<<30}
	}
	return app
}

// What a revoked AI saved goes with it; what others and the owner saved stays,
// also where the revoked AI had saved over it.
func TestRevokeDropsTheScriptsOfThatClient(t *testing.T) {
	app := scriptApp(t)
	if _, err := app.scripts.put("mine", "", "return 'owner'", "Owner", true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := app.scripts.put("kept", "", "return 'owner kept'", "Owner", true, true); err != nil {
		t.Fatal(err)
	}
	saveAs(t, app, aiA, "daily", "return 'a'")
	saveAs(t, app, aiA, "a-only", "return 'a only'")
	saveAs(t, app, aiB, "b-only", "return 'b only'")
	saveAs(t, app, aiB, "daily", "return 'b'")
	saveAs(t, app, aiB, "daily", "return 'b again'")
	saveAs(t, app, aiB, "mine", "return 'b over owner'")
	if got := savedCode(app, "daily"); got != "return 'b again'" {
		t.Fatalf("saving over another AI's script: %q", got)
	}
	// The owner's off on the name outlives the change of code.
	off := false
	if _, err := app.scripts.setFlags("mine", nil, &off); err != nil {
		t.Fatal(err)
	}
	if found, _, err := app.revokeClient(aiB.ClientID); !found || err != nil {
		t.Fatalf("revoke B: %v %v", found, err)
	}
	check := func(app *App, when string) {
		t.Helper()
		for name, want := range map[string]string{"daily": "return 'a'", "a-only": "return 'a only'", "b-only": "", "mine": "return 'owner'", "kept": "return 'owner kept'"} {
			if got := savedCode(app, name); got != want {
				t.Errorf("%s: %s = %q, want %q", when, name, got, want)
			}
		}
		if s, _ := app.scripts.get("mine"); s != nil && s.Enabled {
			t.Errorf("%s: the owner's off was lost", when)
		}
	}
	check(app, "after revoking B")
	next, _ := restartApp(t, app)
	check(next, "after a restart")
}

func TestRevokeAllKeepsOnlyWhatTheOwnerSaved(t *testing.T) {
	app := scriptApp(t)
	for _, n := range []string{"mine", "kept"} {
		if _, err := app.scripts.put(n, "", "return 'owner'", "Owner", true, true); err != nil {
			t.Fatal(err)
		}
	}
	saveAs(t, app, aiA, "mine", "return 'a'")
	saveAs(t, app, aiB, "mine", "return 'b'")
	saveAs(t, app, aiA, "daily", "return 'a'")
	recipes := len(app.recipeSummaries())
	if _, _, err := app.revokeAll(); err != nil {
		t.Fatal(err)
	}
	if savedCode(app, "mine") != "return 'owner'" || savedCode(app, "kept") != "return 'owner'" || savedCode(app, "daily") != "" {
		t.Fatalf("left: %+v", app.scripts.list())
	}
	if len(app.recipeSummaries()) != recipes {
		t.Fatal("a built-in recipe went with Revoke All")
	}
}

// A script saved while its AI is being revoked does not outlive the revoke.
func TestSaveThatRacesARevokeIsDropped(t *testing.T) {
	app := scriptApp(t)
	c := aiB
	c.TokenHash, c.AuthGen = "hash-"+aiB.ClientID, app.authGen.Load()
	if _, _, err := app.revokeClient(aiB.ClientID); err != nil {
		t.Fatal(err)
	}
	if err := app.saveScriptFor(c, "late", "", "return 'late'", true); err == nil || savedCode(app, "late") != "" {
		t.Fatalf("a revoked AI's late save stayed (err=%v)", err)
	}
}

// An access token that runs out during a save is not a revoke: what the AI
// saved stays.
func TestSaveWithAnExpiringTokenKeepsTheScripts(t *testing.T) {
	app := scriptApp(t)
	saveAs(t, app, aiB, "earlier", "return 1")
	c := aiB
	c.TokenHash, c.AuthGen = "hash-"+aiB.ClientID, app.authGen.Load()
	delete(app.state.Tokens, c.TokenHash)
	if err := app.saveScriptFor(c, "late", "", "return 2", true); err != nil {
		t.Fatal(err)
	}
	if savedCode(app, "earlier") == "" || savedCode(app, "late") == "" {
		t.Fatalf("left: %+v", app.scripts.list())
	}
}

// Through a hub, the scripts go with the hub's pin.
func TestHubRevokeDropsItsScripts(t *testing.T) {
	f := newHubFixture(t, true)
	if text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_scripts",
		map[string]any{"action": "save", "name": "via-hub", "code": "return 1", "device": "mp1"}); isErr {
		t.Fatal(text)
	}
	if savedCode(f.target, "via-hub") == "" {
		t.Fatal("not saved on the target")
	}
	if _, _, err := f.target.revokeClient(hubKeyID(f.hub.hubPublicKey())); err != nil {
		t.Fatal(err)
	}
	if savedCode(f.target, "via-hub") != "" {
		t.Fatal("the hub's script outlived its pin")
	}
}

// Scripts that could not be deleted on disk keep the revoke open too, and the
// ids of other clients are not shown to an AI.
func TestScriptsOfAnUnsavedRevoke(t *testing.T) {
	app := scriptApp(t)
	saveAs(t, app, aiA, "daily", "return 'a'")
	saveAs(t, app, aiB, "daily", "return 'b'")
	text, _ := callTool(t, app, asCaller(aiA), "phone_scripts", map[string]any{"action": "get", "name": "daily"})
	s, _ := decode(t, text)["script"].(map[string]any)
	if s["code"] != "return 'b'" || s["saved_by"] != nil || s["replaced"] != nil {
		t.Fatalf("phone_scripts get: %s", text)
	}
	restore := readOnlyState(t, app)
	if _, _, err := app.revokeClient(aiB.ClientID); err == nil {
		t.Fatal("reported as done")
	}
	if savedCode(app, "daily") != "return 'a'" {
		t.Fatal("B's code can still run")
	}
	restore()
	if st := app.controlStatus(); slices.Contains(clientIDs(st), aiB.ClientID) {
		t.Fatal("still open after a save worked")
	}
	next, _ := restartApp(t, app)
	if got := savedCode(next, "daily"); got != "return 'a'" {
		t.Fatalf("after a restart: %q", got)
	}
}

// blockScriptFile makes writing scripts.json fail while the state file still works.
func blockScriptFile(t *testing.T, app *App) (restore func()) {
	t.Helper()
	tmp := filepath.Join(filepath.Dir(app.statePath), scriptsFileName+".tmp")
	if err := os.MkdirAll(filepath.Join(tmp, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.RemoveAll(tmp) }
}

// Only the script file could not be written, and the phone restarts: the
// revoked AI's scripts do not come back, since nobody could revoke it again.
// Those of an AI whose sign-in only ran out stay, listed or not.
func TestScriptsOfARevokedClientDoNotComeBackAfterARestart(t *testing.T) {
	app := scriptApp(t)
	saveAs(t, app, aiA, "daily", "return 'a'")
	saveAs(t, app, aiB, "daily", "return 'b'")
	saveAs(t, app, aiB, "b-only", "return 'b only'")
	saveAs(t, app, rpcCaller{ClientID: "client_expired", ClientName: "Old", Scope: scopeFull}, "expired", "return 'expired'")
	restore := blockScriptFile(t, app)
	if _, _, err := app.revokeClient(aiB.ClientID); err == nil {
		t.Fatal("reported as done")
	}
	want := map[string]string{"daily": "return 'a'", "b-only": "", "expired": "return 'expired'"}
	blocked, _ := restartApp(t, app)
	wantScripts(t, blocked, "restarted, still not writable", want)
	restore()
	next, _ := restartApp(t, blocked)
	wantScripts(t, next, "restarted, writable", want)
	last, _ := restartApp(t, next)
	wantScripts(t, last, "once more", want)
	if left := reloadState(t, last).ScriptDrops; len(left) != 0 {
		t.Fatalf("still to do: %v", left)
	}
}

func TestRevokeAllDoesNotComeBackAfterARestart(t *testing.T) {
	app := scriptApp(t)
	saveAs(t, app, aiB, "b-only", "return 'b only'")
	if _, err := app.scripts.put("mine", "", "return 'owner'", "Owner", true, true); err != nil {
		t.Fatal(err)
	}
	blockScriptFile(t, app)
	if _, _, err := app.revokeAll(); err == nil {
		t.Fatal("reported as done")
	}
	next, _ := restartApp(t, app)
	wantScripts(t, next, "restarted", map[string]string{"b-only": "", "mine": "return 'owner'"})
}

// Nobody is noted for scripts saved up to 0.4.10. They count as the owner's
// and come back on, which the update notes tell the owner to look at.
func TestAScriptWithoutAnAuthorComesBack(t *testing.T) {
	app := scriptApp(t)
	if _, err := app.scripts.put("old", "", "return 'old'", "Claude", true, true); err != nil {
		t.Fatal(err)
	}
	saveAs(t, app, aiA, "old", "return 'a'")
	revokeOn(t, app, aiA)
	if s, ok := app.scripts.get("old"); !ok || s.Code != "return 'old'" || !s.Enabled {
		t.Fatalf("left: %+v", s)
	}
}
