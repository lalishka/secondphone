package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// moveClock gives both phones one clock that the test can move ahead.
func (f *hubFixture) moveClock() (ahead func(time.Duration)) {
	var skew atomic.Int64
	f.hub.now = func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }
	f.target.now = f.hub.now
	return func(d time.Duration) { skew.Add(int64(d)) }
}

func hubDrops(f *hubFixture) int {
	f.hub.mu.Lock()
	defer f.hub.mu.Unlock()
	return len(f.hub.state.HubScriptDrops)
}

func runVia(t *testing.T, f *hubFixture, c rpcCaller, name string) string {
	t.Helper()
	text, _ := callTool(t, f.hub, asCaller(c), "phone_run_script", map[string]any{"name": name, "device": "mp1"})
	return text
}

// cutSave sends a save of B's that the hub gives up on while it is on its way
// (what cuts it is up to cut). land hands it to the phone, which still does
// what it is told.
func (f *hubFixture) cutSave(t *testing.T, name, code string, cut func(cancel func())) (land func()) {
	t.Helper()
	arrived := make(chan *http.Request, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		late := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
		late.Header = r.Header.Clone()
		arrived <- late
		<-r.Context().Done()
	}))
	defer srv.Close()
	back := f.hub.hubURL
	f.hub.hubURL = func(string) string { return srv.URL }
	ctx, cancel := context.WithCancel(asCaller(aiB))
	defer cancel()
	ctx, untrack := f.hub.trackRun(ctx, aiB.ClientID)
	defer untrack()
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		f.hub.handleRPC(ctx, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
			"name": "phone_scripts", "arguments": map[string]any{"action": "save", "name": name, "code": code, "device": "mp1"}}})
	}()
	late := <-arrived
	cut(cancel)
	<-saved
	f.hub.hubURL = back
	return func() {
		t.Helper()
		f.target.ServeHTTP(httptest.NewRecorder(), late)
		if got := savedCode(f.target, name); got != code {
			t.Fatalf("the late save did not land: %q", got)
		}
	}
}

// N1: what an AI saved while the phone was on 0.4.10 carries no mark of it
// there. The hub knows the code, also after the phone was updated.
func TestHubTakesBackWhatWasSavedBeforeThePhoneWasUpdated(t *testing.T) {
	f := scriptHub(t)
	updated := f.hub.hubURL
	f.olderPhone(t)
	saveVia(t, f, aiB, "daily", "return 'b'")
	saveVia(t, f, aiB, "now-owner", "return 'b'")
	saveVia(t, f, aiB, "now-a", "return 'b'")
	f.hub.hubURL = updated
	saveVia(t, f, aiA, "now-a", "return 'a'")
	if _, err := f.target.scripts.put("now-owner", "", "return 'owner'", "Owner", true, true); err != nil {
		t.Fatal(err)
	}
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "B revoked", map[string]string{"daily": "", "now-owner": "return 'owner'", "now-a": "return 'a'"})
	if n := hubDrops(f); n != 0 {
		t.Fatalf("still to do: %d", n)
	}
}

type afterAnswer struct{ do func() }

func (h *afterAnswer) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return resp, err
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(b))
	if do := h.do; do != nil {
		h.do = nil
		do()
	}
	return resp, nil
}

// N2: the phone has answered the save, and the revoke comes before the hub
// has written that down.
func TestHubRevokeBetweenTheAnswerAndTheNote(t *testing.T) {
	for _, old := range []bool{true, false} {
		t.Run(fmt.Sprintf("old=%v", old), func(t *testing.T) {
			f := scriptHub(t)
			ahead := f.moveClock()
			if old {
				f.olderPhone(t)
			}
			f.hub.hubClient = &http.Client{Transport: &afterAnswer{do: func() { revokeOn(t, f.hub, aiB) }}}
			_, _ = scriptsVia(t, f, aiB, map[string]any{"action": "save", "name": "late", "code": "return 'late'"})
			if notes := f.hub.state.HubScripts[aiB.ClientID]; len(notes) != 0 {
				t.Errorf("noted for a revoked AI: %+v", notes)
			}
			f.hub.settleHubScripts(context.Background())
			wantScripts(t, f.target, "revoked", map[string]string{"late": ""})
			ahead(hubClockSkew)
			f.hub.settleHubScripts(context.Background())
			if n := hubDrops(f); n != 0 {
				t.Errorf("still to do: %d", n)
			}
		})
	}
}

// N2: only an AI that still has access keeps a script it also saved.
func TestHubCountsOnlyListedAIsAsOthers(t *testing.T) {
	f := scriptHub(t)
	f.olderPhone(t)
	saveVia(t, f, aiB, "same", "return 'same'")
	f.hub.mu.Lock()
	f.hub.state.HubScripts["client_gone"] = slices.Clone(f.hub.state.HubScripts[aiB.ClientID])
	f.hub.mu.Unlock()
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "B revoked", map[string]string{"same": ""})
}

// N3: a save that was cut off can reach the phone after the script was taken
// back, for as long as its signature holds. It is asked for once more then.
func TestHubTakesBackASaveThatArrivesLate(t *testing.T) {
	f := scriptHub(t)
	ahead := f.moveClock()
	land := f.cutSave(t, "late", "return 'late'", func(func()) { revokeOn(t, f.hub, aiB) })
	f.hub.settleHubScripts(context.Background())
	land()
	hub, _ := restartApp(t, f.hub)
	hub.setHubKey(f.hubKey)
	hub.hubURL, hub.now = f.hub.hubURL, f.hub.now
	f.hub = hub
	f.hub.settleHubScripts(context.Background())
	if n := hubDrops(f); n != 1 {
		t.Fatalf("remembered before the signature ran out: %d, want 1", n)
	}
	ahead(hubClockSkew)
	f.hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "2 minutes later", map[string]string{"late": ""})
	if n := hubDrops(f); n != 0 {
		t.Fatalf("still to do: %d", n)
	}
}

// N3: a later save that was answered does not make up for one that was not.
func TestHubTakesBackALateSaveFromBeforeAnAnsweredOne(t *testing.T) {
	for _, old := range []bool{true, false} {
		t.Run(fmt.Sprintf("old=%v", old), func(t *testing.T) {
			f := scriptHub(t)
			ahead := f.moveClock()
			if old {
				f.olderPhone(t)
			}
			land := f.cutSave(t, "daily", "return 1", func(cancel func()) { cancel() })
			saveVia(t, f, aiB, "daily", "return 2")
			revokeOn(t, f.hub, aiB)
			f.hub.settleHubScripts(context.Background())
			wantScripts(t, f.target, "revoked", map[string]string{"daily": ""})
			land()
			ahead(hubClockSkew)
			f.hub.settleHubScripts(context.Background())
			wantScripts(t, f.target, "2 minutes later", map[string]string{"daily": ""})
			if n := hubDrops(f); n != 0 {
				t.Fatalf("still to do: %d", n)
			}
		})
	}
}

// The loop wakes up for the second time by itself, not only after its pause.
func TestHubWaitsNoLongerThanTheSecondTryNeeds(t *testing.T) {
	f := scriptHub(t)
	ahead := f.moveClock()
	f.cutSave(t, "late", "return 'late'", func(func()) { revokeOn(t, f.hub, aiB) })
	f.hub.settleHubScripts(context.Background())
	ahead(hubClockSkew - 10*time.Second)
	if wait, pending := f.hub.hubScriptsWait(hubScriptsMaxWait); !pending || wait > 10*time.Second || wait <= 0 {
		t.Fatalf("wait %v pending %v, want at most 10s", wait, pending)
	}
	ahead(10 * time.Second)
	if wait, pending := f.hub.hubScriptsWait(hubScriptsMinWait); !pending || wait != hubScriptsMinWait {
		t.Fatalf("a script that is due waits %v, pending %v", wait, pending)
	}
}

// N4: the first call a phone answers once it is back does not run a script
// that is still to be taken back there.
func TestHubTakesBackBeforeARun(t *testing.T) {
	f := scriptHub(t)
	ahead := f.moveClock()
	saveVia(t, f, aiA, "daily", "return 'from-a'")
	saveVia(t, f, aiB, "daily", "return 'from-b'")
	saveVia(t, f, aiB, "b-only", "return 'from-b'")
	f.target.setPaused(true)
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	f.target.setPaused(false)
	if text := runVia(t, f, aiA, "daily"); strings.Contains(text, "from-b") || !strings.Contains(text, "from-a") {
		t.Errorf("A ran: %s", text)
	}
	if text := runVia(t, f, aiA, "b-only"); strings.Contains(text, "from-b") || !strings.Contains(text, "script_not_found") {
		t.Errorf("A ran B's own: %s", text)
	}
	if left := reloadState(t, f.hub).HubScriptDrops; len(left) != 0 {
		t.Errorf("still to do: %+v", left)
	}
	// Also what a late save brought back before its second time is due.
	f.hub.mu.Lock()
	f.hub.state.Clients[aiB.ClientID] = OAuthClient{ClientID: aiB.ClientID, ClientName: aiB.ClientName}
	f.hub.mu.Unlock()
	land := f.cutSave(t, "late", "return 'from-b'", func(func()) { revokeOn(t, f.hub, aiB) })
	f.hub.settleHubScripts(context.Background())
	land()
	if text := runVia(t, f, aiA, "late"); strings.Contains(text, "from-b") {
		t.Errorf("A ran the late save: %s", text)
	}
	if n := hubDrops(f); n != 1 {
		t.Errorf("remembered before it is due: %d, want 1", n)
	}
	ahead(hubClockSkew)
	f.hub.settleHubScripts(context.Background())
	if n := hubDrops(f); n != 0 {
		t.Errorf("still to do: %d", n)
	}
}

// N4: a phone that cannot be asked cannot run it either; the run was not sent.
func TestHubDoesNotRunWhatItCouldNotTakeBack(t *testing.T) {
	f := scriptHub(t)
	saveVia(t, f, aiB, "daily", "return 'from-b'")
	revokeOn(t, f.hub, aiB)
	back := f.hub.hubURL
	var asked atomic.Int32
	cut := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1); panic(http.ErrAbortHandler) }))
	defer cut.Close()
	f.hub.hubURL = func(string) string { return cut.URL }
	if text := runVia(t, f, aiA, "daily"); !strings.Contains(text, outcomeNotSent) || !strings.Contains(text, "device_unreachable") {
		t.Errorf("run: %s", text)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the phone was asked %d times, want 1", n)
	}
	f.hub.hubURL = back
	if text := runVia(t, f, aiA, "daily"); !strings.Contains(text, "script_not_found") {
		t.Errorf("run once it is back: %s", text)
	}
}

// N5: saves whose answer never came do not push out the version that is known
// to be there.
func TestHubKeepsTheHashThatIsKnownToBeThere(t *testing.T) {
	f := scriptHub(t)
	f.olderPhone(t)
	saveVia(t, f, aiB, "daily", "return 'from-b'")
	back := f.hub.hubURL
	cut := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer cut.Close()
	f.hub.hubURL = func(string) string { return cut.URL }
	for i := range 2 * maxHubScriptHashes {
		_, _ = scriptsVia(t, f, aiB, map[string]any{"action": "save", "name": "daily", "code": fmt.Sprintf("return %d", i)})
	}
	f.hub.hubURL = back
	hashes := f.hub.state.HubScripts[aiB.ClientID][0].Hashes
	if len(hashes) != maxHubScriptHashes || !slices.Contains(hashes, codeHash("return 'from-b'")) ||
		!slices.Contains(hashes, codeHash(fmt.Sprintf("return %d", 2*maxHubScriptHashes-1))) {
		t.Errorf("%d hashes kept, want %d with the first and the last", len(hashes), maxHubScriptHashes)
	}
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	wantScripts(t, f.target, "B revoked", map[string]string{"daily": ""})
}

// N6: taking back is the hub's doing, not a call of the revoked AI. The phone
// lists only what was deleted.
func TestTakingBackIsNotListedAsACall(t *testing.T) {
	f := scriptHub(t)
	updated := f.hub.hubURL
	f.olderPhone(t)
	saveVia(t, f, aiB, "unmarked", "return 'b'")
	f.hub.hubURL = updated
	saveVia(t, f, aiB, "marked", "return 'b'")
	if err := f.target.activity.clear(); err != nil {
		t.Fatal(err)
	}
	revokeOn(t, f.hub, aiB)
	f.hub.settleHubScripts(context.Background())
	var deleted []string
	for _, e := range f.target.activity.list() {
		if e.Kind != activityScriptDeleted {
			t.Errorf("listed: kind=%q tool=%q client=%q", e.Kind, e.Tool, e.ClientName)
			continue
		}
		deleted = append(deleted, e.Script)
	}
	slices.Sort(deleted)
	if !slices.Equal(deleted, []string{"marked", "unmarked"}) {
		t.Errorf("deletions listed: %v", deleted)
	}
	// An AI cannot hide its own calls with the mark.
	if err := f.target.activity.clear(); err != nil {
		t.Fatal(err)
	}
	f.target.handleRPC(asCaller(aiA), map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": "phone_scripts", "arguments": map[string]any{"action": "list"}, "_meta": map[string]any{hubRevokedMeta: true}}})
	if l := f.target.activity.list(); len(l) != 1 || l[0].Kind != activityCall {
		t.Errorf("a marked call of an AI connected here: %+v", l)
	}
}

// N7: a save that waits for its turn ends with its request, unsent.
func TestHubSaveWaitingForItsTurnEndsWithItsRequest(t *testing.T) {
	f := scriptHub(t)
	unlock, ok := f.hub.lockHubScripts(context.Background(), f.targetHost)
	if !ok {
		t.Fatal("no lock")
	}
	ctx, cancel := context.WithTimeout(asCaller(aiA), 30*time.Millisecond)
	defer cancel()
	answer := make(chan string, 1)
	go func() {
		text, _ := callTool(t, f.hub, ctx, "phone_scripts", map[string]any{"action": "save", "name": "x", "code": "return 1", "device": "mp1"})
		answer <- text
	}()
	select {
	case text := <-answer:
		if !strings.Contains(text, outcomeNotSent) || !strings.Contains(text, "request_cancelled") {
			t.Errorf("answer: %s", text)
		}
	case <-time.After(5 * time.Second):
		t.Error("still waiting long after its request ended")
	}
	unlock()
	wantScripts(t, f.target, "after", map[string]string{"x": ""})
	if len(f.hub.state.HubScripts[aiA.ClientID]) != 0 {
		t.Error("noted although it was not sent")
	}
	saveVia(t, f, aiA, "x", "return 1") // the lock is free again
}

// N7: another AI's save gets its turn between two scripts that are taken back.
func TestHubSaveGetsItsTurnWhileScriptsAreTakenBack(t *testing.T) {
	f := scriptHub(t)
	for i := range 4 {
		saveVia(t, f, aiB, fmt.Sprintf("b-%d", i), "return 'b'")
	}
	var mu sync.Mutex
	var order []string
	first, goOn := make(chan struct{}), make(chan struct{})
	var held atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var msg struct {
			Params struct {
				Arguments struct {
					Action string `json:"action"`
				} `json:"arguments"`
			} `json:"params"`
		}
		_ = json.Unmarshal(body, &msg)
		mu.Lock()
		order = append(order, msg.Params.Arguments.Action)
		mu.Unlock()
		if held.CompareAndSwap(false, true) {
			close(first)
			<-goOn
		}
		f.target.ServeHTTP(w, r)
	}))
	defer srv.Close()
	f.hub.hubURL = func(string) string { return srv.URL }
	revokeOn(t, f.hub, aiB)
	settled, saved := make(chan struct{}), make(chan struct{})
	go func() { defer close(settled); f.hub.settleHubScripts(context.Background()) }()
	<-first
	go func() {
		defer close(saved)
		callTool(t, f.hub, asCaller(aiA), "phone_scripts", map[string]any{"action": "save", "name": "a", "code": "return 'a'", "device": "mp1"})
	}()
	time.Sleep(50 * time.Millisecond) // the save waits for its turn
	close(goOn)
	<-saved
	<-settled
	if i := slices.Index(order, "save"); i < 0 || i == len(order)-1 {
		t.Errorf("order on the phone: %v, want the save in between", order)
	}
	wantScripts(t, f.target, "after", map[string]string{"a": "return 'a'", "b-0": "", "b-3": ""})
}
