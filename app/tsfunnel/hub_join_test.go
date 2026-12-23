package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// joinFixture is a hub and a phone that do not know each other, with one AI
// connected to both. between, when set, stands where the relay is.
type joinFixture struct {
	hub, phone         *App
	hubKey, phoneKey   ed25519.PrivateKey
	hubHost, phoneHost string
	phoneURL           string
	between            func(w http.ResponseWriter, r *http.Request, body []byte) bool
	asked              atomic.Int32
}

// The AI's two connections, one on each phone.
var hubAI = rpcCaller{ClientID: "client_onhub", ClientName: "Claude", Scope: scopeFull}
var phoneAI = rpcCaller{ClientID: "client_onphone", ClientName: "Claude", Scope: scopeFull}

func newJoinFixture(t *testing.T) *joinFixture {
	t.Helper()
	f := &joinFixture{}
	ok := func(bridgeRequest) any { return map[string]any{"outcome": outcomeSent, "ok": true} }
	f.hub, f.phone = newBridgeApp(t, ok), newBridgeApp(t, ok)
	f.hubKey, f.hubHost = relayHostOf(t)
	f.phoneKey, f.phoneHost = relayHostOf(t)
	f.hub.setHubKey(f.hubKey)
	f.phone.setHubKey(f.phoneKey)
	f.hub.publicBase, f.phone.publicBase = "https://"+f.hubHost, "https://"+f.phoneHost
	f.phone.setAgentConnections(true)
	for app, c := range map[*App]rpcCaller{f.hub: hubAI, f.phone: phoneAI} {
		app.state.Clients[c.ClientID] = OAuthClient{ClientID: c.ClientID, ClientName: c.ClientName, CreatedAt: 1}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == hubJoinPath {
			f.asked.Add(1)
			body, _ := io.ReadAll(r.Body)
			if f.between != nil && f.between(w, r, body) {
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		f.phone.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	f.phoneURL = srv.URL
	f.hub.hubURL = func(string) string { return srv.URL }
	return f
}

func tool(t *testing.T, app *App, c rpcCaller, args map[string]any) map[string]any {
	t.Helper()
	text, _ := callTool(t, app, asCaller(c), "phone_hub", args)
	return decode(t, text)
}

func (f *joinFixture) allow(t *testing.T) map[string]any {
	t.Helper()
	return tool(t, f.phone, phoneAI, map[string]any{"action": "allow", "address": f.hubHost})
}

func (f *joinFixture) add(t *testing.T) map[string]any {
	t.Helper()
	return tool(t, f.hub, hubAI, map[string]any{"action": "add", "address": f.phoneHost, "name": "sp2"})
}

func (f *joinFixture) apart(t *testing.T, why string) {
	t.Helper()
	if n := len(f.phone.state.HubPins); n != 0 {
		t.Errorf("%s: the phone pinned %+v", why, f.phone.state.HubPins)
	}
	if f.hub.state.Hub != nil && len(f.hub.state.Hub.Remotes) != 0 {
		t.Errorf("%s: the hub added %+v", why, f.hub.state.Hub.Remotes)
	}
}

func wantCode(t *testing.T, why string, out map[string]any, code string) {
	t.Helper()
	if out["error_code"] != code || out["hint"] == nil && code != "invalid_args" {
		t.Errorf("%s: got %v, want %s with a hint", why, out, code)
	}
}

func TestAnAITiesAPhoneToAHub(t *testing.T) {
	f := newJoinFixture(t)
	if got := tool(t, f.hub, hubAI, map[string]any{"action": "info"}); got["address"] != f.hubHost {
		t.Fatalf("info = %v", got)
	}
	if out := f.allow(t); out["allowed"] != f.hubHost || out["address"] != f.phoneHost {
		t.Fatalf("allow = %v", out)
	}
	if out := f.add(t); out["added"] != "sp2" || out["outcome"] != outcomeSent {
		t.Fatalf("add = %v", out)
	}
	text, isErr := callTool(t, f.hub, asCaller(hubAI), "phone_click", map[string]any{"x": 1, "y": 2, "device": "sp2"})
	if isErr {
		t.Fatalf("a call through the hub: %s", text)
	}
	pin := f.phone.state.HubPins[0]
	if pin.Key != f.hub.hubPublicKey() || pin.Host != f.hubHost || pin.AddedBy == nil || pin.AddedBy.ClientID != phoneAI.ClientID {
		t.Fatalf("pin = %+v", pin)
	}
	if e := logged(f.phone, activityHubJoined); len(e) != 1 || e[0].By != "Claude" || e[0].ClientName != "sp1" {
		t.Fatalf("the phone's log: %+v", e)
	}
	if e := logged(f.hub, activityPhoneAdded); len(e) != 1 || e[0].By != "Claude" || e[0].ClientName != "sp2" {
		t.Fatalf("the hub's log: %+v", e)
	}
	for _, app := range []*App{f.hub, f.phone} {
		if s := mustJSON(app.activity.list()); strings.Contains(s, "example.net") {
			t.Fatalf("the log holds an address: %s", s)
		}
	}
	// Again: nothing new, and no second entry.
	if out := f.add(t); out["added"] != "sp2" || len(f.hub.state.Hub.Remotes) != 1 || len(f.phone.state.HubPins) != 1 || len(logged(f.hub, activityPhoneAdded)) != 1 {
		t.Fatalf("again = %v", out)
	}
	// Who comes through a hub an AI let in lets nobody else in.
	out, isErr := callTool(t, f.hub, asCaller(hubAI), "phone_connections", map[string]any{"action": "open", "device": "sp2"})
	if !isErr || !strings.Contains(out, "approved_by_ai") {
		t.Fatalf("it opens the phone to others: %s", out)
	}
}

func TestUndoingATie(t *testing.T) {
	joined := func() *joinFixture {
		f := newJoinFixture(t)
		f.allow(t)
		if out := f.add(t); out["added"] != "sp2" {
			t.Fatalf("add = %v", out)
		}
		return f
	}
	f := joined()
	if out := tool(t, f.hub, hubAI, map[string]any{"action": "remove", "name": "sp2"}); out["removed"] != "sp2" || out["hub_forgotten_there"] != true {
		t.Fatalf("remove = %v", out)
	}
	f.apart(t, "removed on the hub")
	wantCode(t, "the invite outlives remove", f.add(t), "hub_not_allowed")
	wantCode(t, "removed twice", tool(t, f.hub, hubAI, map[string]any{"action": "remove", "name": "sp2"}), "hub_phone_unknown")

	// Not reachable: gone here, and said that it is not gone there.
	f = joined()
	f.hub.hubURL = func(string) string { return "http://127.0.0.1:1" }
	if out := tool(t, f.hub, hubAI, map[string]any{"action": "remove", "name": "sp2"}); out["hub_forgotten_there"] != false || out["next"] == nil {
		t.Fatalf("remove = %v", out)
	}
	if len(f.phone.state.HubPins) != 1 || len(f.hub.state.Hub.Remotes) != 0 {
		t.Fatal("wrong side changed")
	}

	// On the phone: revoking the hub, or the AI that let it in, or everything.
	for why, end := range map[string]func(f *joinFixture){
		"the hub":    func(f *joinFixture) { _, _, _ = f.phone.revokeClient(hubKeyID(f.hub.hubPublicKey())) },
		"the AI":     func(f *joinFixture) { _, _, _ = f.phone.revokeClient(phoneAI.ClientID) },
		"revoke all": func(f *joinFixture) { _, _, _ = f.phone.revokeAll() },
	} {
		f := joined()
		end(f)
		if len(f.phone.state.HubPins) != 0 {
			t.Fatalf("%s: still pinned", why)
		}
		if text, isErr := callTool(t, f.hub, asCaller(hubAI), "phone_status", map[string]any{"device": "sp2"}); !isErr {
			t.Fatalf("%s: the hub still gets in: %s", why, text)
		}
	}
	// A hub the owner pinned at the cable stays when that AI goes.
	f = joined()
	f.phone.state.HubPins[0].AddedBy = nil
	_, _, _ = f.phone.revokeClient(phoneAI.ClientID)
	if len(f.phone.state.HubPins) != 1 {
		t.Fatal("the owner's hub went with an AI")
	}
}

func TestATieNeedsBothSides(t *testing.T) {
	f := newJoinFixture(t)
	wantCode(t, "nobody allowed it", f.add(t), "hub_not_allowed")
	f.apart(t, "nobody allowed it")

	f.phone.setAgentConnections(false)
	wantCode(t, "switch off", f.allow(t), "connections_off")
	f.phone.setAgentConnections(true)
	for why, end := range map[string]func(){
		"switched off since": func() { f.phone.setAgentConnections(false); f.phone.setAgentConnections(true) },
		"paused since":       func() { f.phone.setPaused(true); f.phone.setPaused(false) },
		"10 minutes later": func() {
			now := time.Now().Add(hubInviteTTL + time.Second)
			f.phone.now, f.hub.now = func() time.Time { return now }, func() time.Time { return now }
		},
	} {
		f = newJoinFixture(t)
		f.allow(t)
		end()
		wantCode(t, why, f.add(t), "hub_not_allowed")
		f.apart(t, why)
	}
	f = newJoinFixture(t)
	f.allow(t)
	_, _, _ = f.phone.revokeClient(phoneAI.ClientID)
	wantCode(t, "that AI was revoked", f.add(t), "hub_not_allowed")
	f.apart(t, "that AI was revoked")
}

func TestWhoMayTiePhones(t *testing.T) {
	f := newJoinFixture(t)
	allow := map[string]any{"action": "allow", "address": f.hubHost}
	read := phoneAI
	read.Scope = scopeRead
	wantCode(t, "read only", tool(t, f.phone, read, allow), "insufficient_scope")
	old := phoneAI
	old.Scope = ""
	wantCode(t, "no recorded scope", tool(t, f.phone, old, allow), "insufficient_scope")
	through := phoneAI
	through.HubID = "hub-000000000000"
	wantCode(t, "through a hub", tool(t, f.phone, through, allow), "hub_direct_only")
	wantCode(t, "to another phone", tool(t, f.phone, phoneAI, map[string]any{"action": "info", "device": "sp2"}), "hub_direct_only")
	let := phoneAI
	let.ByAI = true
	wantCode(t, "let in by an AI", tool(t, f.phone, let, allow), "approved_by_ai")
	f.phone.setPaused(true)
	wantCode(t, "paused", tool(t, f.phone, phoneAI, allow), "paused")
	f.phone.setPaused(false)
	if f.phone.hubInvite != nil {
		t.Fatal("a refused call left an invite")
	}
	for _, args := range []map[string]any{
		{}, {"action": "pin"}, {"action": "allow"}, {"action": "allow", "address": "sp1"}, {"action": "allow", "address": "10.0.0.1"},
		{"action": "allow", "address": "a.b.example/x"}, {"action": "allow", "address": "u@a.b.example"}, {"action": "allow", "address": "a.b.example:443"},
		{"action": "allow", "address": f.hubHost, "name": "sp2"}, {"action": "add", "address": f.phoneHost}, {"action": "add", "address": f.phoneHost, "name": "SP 2"},
		{"action": "remove"}, {"action": "info", "address": f.hubHost}, {"action": "allow", "address": f.phoneHost},
	} {
		wantCode(t, mustJSON(args), tool(t, f.phone, phoneAI, args), "invalid_args")
	}
	// The MCP URL people have at hand is the address too.
	if out := tool(t, f.phone, phoneAI, map[string]any{"action": "allow", "address": " https://" + strings.ToUpper(f.hubHost) + "/mcp "}); out["allowed"] != f.hubHost {
		t.Fatalf("allow by URL = %v", out)
	}
	f.hub.state.Hub = &hubState{Name: "mp1"}
	wantCode(t, "a main phone as hub", f.add(t), "hub_is_main_phone")
}

// ---- Someone in between

func (f *joinFixture) post(t *testing.T, body any) (int, []byte) {
	t.Helper()
	raw, _ := json.Marshal(body)
	res, err := http.Post(f.phoneURL+hubJoinPath, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func (f *joinFixture) claims(act string) hubJoinClaims {
	return hubJoinClaims{V: 1, Act: act, Key: f.hub.hubPublicKey(), Host: f.hubHost, Aud: f.phoneHost, Name: "sp1", Self: "sp2", TS: time.Now().UnixMilli(), Nonce: randomB64(18)}
}

// A third phone that reaches the phone while it waits for the hub.
func TestAThirdPhoneDoesNotGetIn(t *testing.T) {
	f := newJoinFixture(t)
	f.allow(t)
	third, thirdHost := relayHostOf(t)
	thirdPub := pubText(third)
	for why, body := range map[string]hubSigned{
		"as itself":                      signHub(third, hubJoinContext, with(f.claims("join"), func(c *hubJoinClaims) { c.Key, c.Host = thirdPub, thirdHost })),
		"with the hub's address":         signHub(third, hubJoinContext, with(f.claims("join"), func(c *hubJoinClaims) { c.Key = thirdPub })),
		"with the hub's key and address": signHub(third, hubJoinContext, f.claims("join")),
		"with the hub's label at another domain": signHub(f.hubKey, hubJoinContext, with(f.claims("join"), func(c *hubJoinClaims) {
			c.Host = strings.Split(f.hubHost, ".")[0] + ".evil.example"
		})),
		"for another phone":        signHub(f.hubKey, hubJoinContext, with(f.claims("join"), func(c *hubJoinClaims) { c.Aud = thirdHost })),
		"signed as something else": signHub(f.hubKey, hubCallContext, f.claims("join")),
		"another act":              signHub(f.hubKey, hubJoinContext, f.claims("pin")),
		"another version":          signHub(f.hubKey, hubJoinContext, with(f.claims("join"), func(c *hubJoinClaims) { c.V = 2 })),
		"short nonce":              signHub(f.hubKey, hubJoinContext, with(f.claims("join"), func(c *hubJoinClaims) { c.Nonce = "x" })),
		"a stranger leaves":        signHub(third, hubJoinContext, with(f.claims("leave"), func(c *hubJoinClaims) { c.Key, c.Host = thirdPub, thirdHost })),
		"nothing":                  {},
	} {
		if code, out := f.post(t, body); code != http.StatusForbidden || !strings.Contains(string(out), "hub_not_allowed") {
			t.Errorf("%s: %d %s", why, code, out)
		}
	}
	for _, off := range []time.Duration{-3 * time.Minute, 3 * time.Minute} {
		c := with(f.claims("join"), func(c *hubJoinClaims) { c.TS = time.Now().Add(off).UnixMilli() })
		if code, out := f.post(t, signHub(f.hubKey, hubJoinContext, c)); code != http.StatusForbidden || !strings.Contains(string(out), "hub_clock") {
			t.Errorf("clock off by %s: %d %s", off, code, out)
		}
	}
	f.apart(t, "after all of them")
	if out := f.add(t); out["added"] != "sp2" {
		t.Fatalf("the hub itself after that: %v", out)
	}
}

func with(c hubJoinClaims, change func(*hubJoinClaims)) hubJoinClaims { change(&c); return c }

// Whoever sits on the way to the phone cannot pass for it, whatever it does
// with the request and the answer.
func TestTheHubTakesOnlyThePhoneAtThatAddress(t *testing.T) {
	third, thirdHost := relayHostOf(t)
	answer := func(w http.ResponseWriter, key ed25519.PrivateKey, c hubJoinedClaims) bool {
		writeJSON(w, http.StatusOK, signHub(key, hubJoinedContext, c))
		return true
	}
	read := func(body []byte) (c hubJoinClaims) {
		var s hubSigned
		_ = json.Unmarshal(body, &s)
		raw, _ := b64(s.Payload)
		_ = json.Unmarshal(raw, &c)
		return c
	}
	var f *joinFixture
	for why, between := range map[string]func(http.ResponseWriter, *http.Request, []byte) bool{
		"answers as itself": func(w http.ResponseWriter, _ *http.Request, b []byte) bool {
			return answer(w, third, hubJoinedClaims{1, "join", pubText(third), thirdHost, f.hubHost, read(b).Nonce})
		},
		"gives the phone's address with its own key": func(w http.ResponseWriter, _ *http.Request, b []byte) bool {
			return answer(w, third, hubJoinedClaims{1, "join", pubText(third), f.phoneHost, f.hubHost, read(b).Nonce})
		},
		"gives the phone's key without having it": func(w http.ResponseWriter, _ *http.Request, b []byte) bool {
			return answer(w, third, hubJoinedClaims{1, "join", f.phone.hubPublicKey(), f.phoneHost, f.hubHost, read(b).Nonce})
		},
		"has an answer of the phone to another request": func(w http.ResponseWriter, _ *http.Request, b []byte) bool {
			return answer(w, f.phoneKey, hubJoinedClaims{1, "join", f.phone.hubPublicKey(), f.phoneHost, f.hubHost, "another nonce here"})
		},
		"has an answer of the phone to another hub": func(w http.ResponseWriter, _ *http.Request, b []byte) bool {
			return answer(w, f.phoneKey, hubJoinedClaims{1, "join", f.phone.hubPublicKey(), f.phoneHost, thirdHost, read(b).Nonce})
		},
		"has the phone's answer to leave": func(w http.ResponseWriter, _ *http.Request, b []byte) bool {
			return answer(w, f.phoneKey, hubJoinedClaims{1, "leave", f.phone.hubPublicKey(), f.phoneHost, f.hubHost, read(b).Nonce})
		},
		"just says yes": func(w http.ResponseWriter, _ *http.Request, _ []byte) bool {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return true
		},
	} {
		f = newJoinFixture(t)
		f.allow(t)
		f.between = between
		wantCode(t, why, f.add(t), "hub_join_failed")
		f.apart(t, why)
	}
	// It sends the hub on: not followed.
	f = newJoinFixture(t)
	f.allow(t)
	f.between = func(w http.ResponseWriter, r *http.Request, _ []byte) bool {
		if r.URL.RawQuery != "" {
			return false
		}
		http.Redirect(w, r, hubJoinPath+"?again", http.StatusTemporaryRedirect)
		return true
	}
	wantCode(t, "redirect", f.add(t), "hub_not_allowed")
	f.apart(t, "redirect")
}

// The request that let the hub in does not let it in again after it was taken
// off, and one that made it leave does not work twice.
func TestAJoinIsNotReplayed(t *testing.T) {
	f := newJoinFixture(t)
	var sent [][]byte
	f.between = func(_ http.ResponseWriter, _ *http.Request, b []byte) bool { sent = append(sent, b); return false }
	f.allow(t)
	f.add(t)
	tool(t, f.hub, hubAI, map[string]any{"action": "remove", "name": "sp2"})
	f.allow(t)
	if code, _ := f.post(t, json.RawMessage(sent[0])); code != http.StatusForbidden {
		t.Fatalf("the first join again: %d", code)
	}
	f.apart(t, "replayed join")
	if out := f.add(t); out["added"] != "sp2" {
		t.Fatalf("add = %v", out)
	}
	if code, _ := f.post(t, json.RawMessage(sent[1])); code != http.StatusForbidden || len(f.phone.state.HubPins) != 1 {
		t.Fatalf("the first leave again: %d", code)
	}
}

func TestAnAnswerThatWasLostIsAskedForAgain(t *testing.T) {
	f := newJoinFixture(t)
	f.allow(t)
	f.between = func(w http.ResponseWriter, _ *http.Request, b []byte) bool {
		r := httptest.NewRequest(http.MethodPost, hubJoinPath, bytes.NewReader(b))
		f.phone.ServeHTTP(httptest.NewRecorder(), r)
		w.WriteHeader(http.StatusBadGateway)
		return true
	}
	if out := f.add(t); out["error_code"] == nil || len(f.phone.state.HubPins) != 1 {
		t.Fatalf("add = %v", out)
	}
	f.between = nil
	if out := f.add(t); out["added"] != "sp2" || len(f.phone.state.HubPins) != 1 {
		t.Fatalf("again = %v", out)
	}
}

// ---- What is there already stays

func TestATieReplacesNothing(t *testing.T) {
	f := newJoinFixture(t)
	other, otherHost := relayHostOf(t)
	f.phone.state.HubPins = []hubPin{{Name: "sp1", Key: pubText(other), Host: otherHost, Scope: scopeFull}}
	f.hub.state.Hub = &hubState{Name: "sp1", Remotes: []hubRemote{{Name: "sp2", Host: otherHost}}}
	f.allow(t)
	wantCode(t, "a name in use", f.add(t), "hub_name_taken")
	if f.asked.Load() != 0 {
		t.Fatal("the phone was asked before the hub knew it could keep it")
	}
	out := tool(t, f.hub, hubAI, map[string]any{"action": "add", "address": f.phoneHost, "name": "sp3"})
	if out["added"] != "sp3" || len(f.hub.state.Hub.Remotes) != 2 {
		t.Fatalf("add = %v", out)
	}
	if p := f.phone.state.HubPins; len(p) != 2 || p[0].Key != pubText(other) || p[1].Name != "sp1-2" {
		t.Fatalf("pins = %+v", p)
	}
	wantCode(t, "an address in use", tool(t, f.hub, hubAI, map[string]any{"action": "add", "address": f.phoneHost, "name": "sp4"}), "hub_name_taken")

	// The owner let this hub only read: an AI does not widen that.
	f = newJoinFixture(t)
	f.phone.state.HubPins = []hubPin{{Name: "sp1", Key: f.hub.hubPublicKey(), Host: f.hubHost, Scope: scopeRead}}
	f.allow(t)
	if out := f.add(t); out["added"] != "sp2" || f.phone.state.HubPins[0].Scope != scopeRead || f.phone.state.HubPins[0].AddedBy != nil {
		t.Fatalf("add = %v, pin = %+v", out, f.phone.state.HubPins)
	}
}

func TestTiesAreLimitedPerHour(t *testing.T) {
	f := newJoinFixture(t)
	for range agentChangesPerCaller {
		if out := f.allow(t); out["allowed"] == nil {
			t.Fatalf("allow = %v", out)
		}
	}
	wantCode(t, "one too many", f.allow(t), "too_many_changes")
}

func pubText(k ed25519.PrivateKey) string { return b64text(k.Public().(ed25519.PublicKey)) }

func b64text(b []byte) string      { return base64.RawURLEncoding.EncodeToString(b) }
func b64(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

// Revoking a hub ends the AI it let in here, and with that one the other hub
// this AI had tied: the outer list must not bring that pin back.
func TestRevokingAHubEndsWhatHangsOnItAllTheWay(t *testing.T) {
	f := newJoinFixture(t)
	first, firstHost := relayHostOf(t)
	second, secondHost := relayHostOf(t)
	kept, keptHost := relayHostOf(t)
	id := hubKeyID(pubText(first))
	f.phone.state.Clients["client_let"] = OAuthClient{ClientID: "client_let", CreatedAt: 1, ApprovedBy: &approver{ClientID: "client_x", Name: "X", HubID: id}}
	f.phone.state.HubPins = []hubPin{
		{Name: "tied", Key: pubText(second), Host: secondHost, Scope: scopeFull, AddedBy: &approver{ClientID: "client_let", Name: "Let"}},
		{Name: "first", Key: pubText(first), Host: firstHost, Scope: scopeFull},
		{Name: "kept", Key: pubText(kept), Host: keptHost, Scope: scopeFull},
	}
	if found, name, err := f.phone.unpinHub(id); !found || name != "first" || err != nil {
		t.Fatalf("unpin = %v %q %v", found, name, err)
	}
	if p := f.phone.state.HubPins; len(p) != 1 || p[0].Name != "kept" {
		t.Fatalf("pins = %+v", p)
	}
	if _, ok := f.phone.state.Clients["client_let"]; ok {
		t.Fatal("the AI the hub let in is still connected")
	}
}
