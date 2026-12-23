package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// What must hold after a tie between two phones is taken apart, and who may
// take it apart (security review of 2026-12-23).

// tieByCable makes the tie the owner makes with secondphone hub add.
func (f *joinFixture) tieByCable(t *testing.T, readOnly bool) {
	t.Helper()
	if code, out := controlCall(t, f.phone, map[string]any{"action": "hub_pin", "name": "sp1", "key": f.hub.hubPublicKey(), "host": f.hubHost, "read_only": readOnly}); code != 200 {
		t.Fatalf("hub_pin: %d %v", code, out)
	}
	if code, out := controlCall(t, f.hub, map[string]any{"action": "hub_add", "name": "sp2", "host": f.phoneHost}); code != 200 {
		t.Fatalf("hub_add: %d %v", code, out)
	}
}

func (f *joinFixture) remove(t *testing.T) map[string]any {
	t.Helper()
	return tool(t, f.hub, hubAI, map[string]any{"action": "remove", "name": "sp2"})
}

// The invite is still open when the owner takes the hub off after the notice.
func TestARevokedHubDoesNotComeBackOnTheOldInvite(t *testing.T) {
	id := func(f *joinFixture) string { return hubKeyID(f.hub.hubPublicKey()) }
	for why, end := range map[string]func(f *joinFixture){
		"revoked on the phone": func(f *joinFixture) { _, _, _ = f.phone.revokeClient(id(f)) },
		"revoked by an AI": func(f *joinFixture) {
			callTool(t, f.phone, asCaller(phoneAI), "phone_connections", map[string]any{"action": "revoke", "client_id": id(f)})
		},
		"taken off over the cable": func(f *joinFixture) { controlCall(t, f.phone, map[string]any{"action": "hub_unpin", "name": "sp1"}) },
		"replaced over the cable": func(f *joinFixture) {
			other, host := relayHostOf(t)
			controlCall(t, f.phone, map[string]any{"action": "hub_pin", "name": "sp1", "key": pubText(other), "host": host})
		},
		// Pinned at one relay, invited at another: the same hub.
		"it has moved since": func(f *joinFixture) {
			label, _, _ := strings.Cut(f.hubHost, ".")
			f.phone.state.HubPins[0].Host = label + ".old.example"
			_, _, _ = f.phone.revokeClient(id(f))
		},
	} {
		f := newJoinFixture(t)
		f.allow(t)
		if out := f.add(t); out["added"] != "sp2" {
			t.Fatalf("add = %v", out)
		}
		end(f)
		wantCode(t, why, f.add(t), "hub_not_allowed")
		if f.phone.hubPinnedLocked(id(f)) {
			t.Errorf("%s: pinned again without a new allow", why)
		}
		if f.allow(t); f.add(t)["added"] != "sp2" {
			t.Errorf("%s: a new allow does not work", why)
		}
	}
}

// Another hub's invite is not touched.
func TestRevokingAHubLeavesTheInviteOfAnother(t *testing.T) {
	f := newJoinFixture(t)
	other, host := relayHostOf(t)
	f.phone.state.HubPins = []hubPin{{Name: "old", Key: pubText(other), Host: host, Scope: scopeFull}}
	f.allow(t)
	_, _, _ = f.phone.revokeClient(hubKeyID(pubText(other)))
	if out := f.add(t); out["added"] != "sp2" {
		t.Fatalf("add = %v", out)
	}
}

// A tie the owner made is the owner's on each phone whose switch is off:
// without the switch it takes a cable to tie them again.
func TestAnAIDoesNotUndoTheOwnersTieWhileTheSwitchIsOff(t *testing.T) {
	for why, on := range map[string][2]bool{"both off": {false, false}, "off on the phone": {true, false}, "off on the hub": {false, true}} {
		f := newJoinFixture(t)
		f.tieByCable(t, true)
		f.hub.setAgentConnections(on[0])
		f.phone.setAgentConnections(on[1])
		wantCode(t, why, f.remove(t), "hub_tied_by_owner")
		if len(f.phone.state.HubPins) != 1 || len(f.hub.state.Hub.Remotes) != 1 {
			t.Errorf("%s: something was undone: %+v %+v", why, f.phone.state.HubPins, f.hub.state.Hub.Remotes)
		}
		if text, isErr := callTool(t, f.hub, asCaller(hubAI), "phone_status", map[string]any{"device": "sp2"}); isErr {
			t.Errorf("%s: the phone is cut off: %s", why, text)
		}
		if n := len(logged(f.hub, activityPhoneRemoved)); n != 0 {
			t.Errorf("%s: the log says it was removed", why)
		}
	}
	f := newJoinFixture(t)
	f.tieByCable(t, false)
	f.hub.setAgentConnections(true)
	if out := f.remove(t); out["removed"] != "sp2" || out["hub_forgotten_there"] != true {
		t.Fatalf("both switches on: %v", out)
	}
	f.apart(t, "both switches on")
	// What an AI tied, an AI undoes, whatever the switches say by then.
	f = newJoinFixture(t)
	f.allow(t)
	f.add(t)
	f.phone.setAgentConnections(false)
	if out := f.remove(t); out["removed"] != "sp2" || out["hub_forgotten_there"] != true {
		t.Fatalf("a tie by an AI: %v", out)
	}
	f.apart(t, "a tie by an AI")
}

// The owner let the hub only read. Taking it off and tying it again does not
// give it control; only the cable does.
func TestAReadOnlyHubStaysReadOnly(t *testing.T) {
	id := func(f *joinFixture) string { return hubKeyID(f.hub.hubPublicKey()) }
	for why, end := range map[string]func(f *joinFixture){
		"remove": func(f *joinFixture) { f.remove(t) },
		"revoked by an AI": func(f *joinFixture) {
			callTool(t, f.phone, asCaller(phoneAI), "phone_connections", map[string]any{"action": "revoke", "client_id": id(f)})
		},
		"revoked, and the phone restarted": func(f *joinFixture) {
			_, _, _ = f.phone.revokeClient(id(f))
			f.phone.state = PersistedState{}
			f.phone.loadState()
		},
		"revoke all": func(f *joinFixture) {
			_, _, _ = f.phone.revokeAll()
			f.phone.state.Clients[phoneAI.ClientID] = OAuthClient{ClientID: phoneAI.ClientID, CreatedAt: 1}
		},
		"twice, the second time with the AI that tied it": func(f *joinFixture) {
			f.remove(t)
			f.allow(t)
			f.add(t)
			_, _, _ = f.phone.revokeClient(phoneAI.ClientID)
		},
	} {
		f := newJoinFixture(t)
		f.tieByCable(t, true)
		f.hub.setAgentConnections(true)
		end(f)
		if len(f.phone.state.HubPins) != 0 {
			t.Fatalf("%s: still pinned", why)
		}
		f.allow(t)
		if out := f.add(t); out["added"] != "sp2" {
			t.Fatalf("%s: add = %v", why, out)
		}
		if p := f.phone.state.HubPins; len(p) != 1 || p[0].Scope != scopeRead {
			t.Fatalf("%s: a read-only hub came back as %+v", why, p)
		}
		if hubs, _ := tool(t, f.phone, phoneAI, map[string]any{"action": "info"})["hubs"].([]any); len(hubs) != 1 || hubs[0].(map[string]any)["read_only"] != true {
			t.Errorf("%s: info does not say so: %v", why, hubs)
		}
		if _, isErr := callTool(t, f.hub, asCaller(hubAI), "phone_click", map[string]any{"x": 1, "y": 2, "device": "sp2"}); !isErr {
			t.Errorf("%s: it taps", why)
		}
		// The owner at the cable decides anew.
		f.tieByCable(t, false)
		f.remove(t)
		f.allow(t)
		f.add(t)
		if p := f.phone.state.HubPins; len(p) != 1 || p[0].Scope != scopeFull {
			t.Errorf("%s: the cable does not lift it: %+v", why, p)
		}
	}
}

func TestRemoveCountsAgainstTheHourlyLimit(t *testing.T) {
	f := newJoinFixture(t)
	for range agentChangesPerCaller {
		f.hub.state.Hub = &hubState{Name: "sp1", Remotes: []hubRemote{{Name: "sp2", Host: f.phoneHost, ByAI: true}}}
		if out := f.remove(t); out["removed"] != "sp2" {
			t.Fatalf("remove = %v", out)
		}
	}
	f.hub.state.Hub.Remotes = []hubRemote{{Name: "sp2", Host: f.phoneHost, ByAI: true}}
	wantCode(t, "one too many", f.remove(t), "too_many_changes")
	if len(f.hub.state.Hub.Remotes) != 1 {
		t.Fatal("removed all the same")
	}
}

// Whoever let a hub in stays known, or nothing would end with its access.
func TestTheAIThatLetAHubInIsNotForgotten(t *testing.T) {
	f := newJoinFixture(t)
	f.allow(t)
	f.add(t)
	let := OAuthClient{ClientID: "client_let", CreatedAt: 2, ApprovedBy: &approver{ClientID: "client_approver", Name: "X"}}
	f.phone.mu.Lock()
	defer f.phone.mu.Unlock()
	f.phone.state.Clients["client_let"] = let
	f.phone.state.Clients["client_approver"] = OAuthClient{ClientID: "client_approver", CreatedAt: 1}
	f.phone.state.Tokens["t"] = TokenRecord{ClientID: "client_let", ExpiresAt: f.phone.now().UnixMilli() + 1e6}
	for i := range maxUnlinkedClients + 5 {
		id := "client_x" + randomB64(6)
		f.phone.state.Clients[id] = OAuthClient{ClientID: id, CreatedAt: 100 + int64(i)}
	}
	f.phone.pruneUnlinkedLocked("")
	for _, id := range []string{phoneAI.ClientID, "client_approver"} {
		if _, there := f.phone.state.Clients[id]; !there {
			t.Errorf("%s was dropped while what it let in still has access", id)
		}
	}
	if n := len(f.phone.state.Clients); n != maxUnlinkedClients+3 {
		t.Errorf("%d registrations left", n)
	}
}

// ---- A phone behind the hub says it has a new address

// Whoever answers at the old address names one of its own with the same first
// label. It holds no key of the phone, so the hub stays.
func TestAHubMovesOnlyToAnAddressThatHoldsThePhonesKey(t *testing.T) {
	third, _ := relayHostOf(t)
	for why, prove := range map[string]func(w http.ResponseWriter, f *hubFixture, evil string, ask hubJoinClaims){
		"no answer to that": func(w http.ResponseWriter, _ *hubFixture, _ string, _ hubJoinClaims) {
			w.WriteHeader(http.StatusNotFound)
		},
		"signs with its own key": func(w http.ResponseWriter, f *hubFixture, evil string, ask hubJoinClaims) {
			writeJSON(w, http.StatusOK, signHub(third, hubJoinedContext, hubJoinedClaims{1, ask.Act, pubText(third), evil, ask.Host, ask.Nonce}))
		},
		"names the phone's key": func(w http.ResponseWriter, f *hubFixture, evil string, ask hubJoinClaims) {
			writeJSON(w, http.StatusOK, signHub(third, hubJoinedContext, hubJoinedClaims{1, ask.Act, f.target.hubPublicKey(), evil, ask.Host, ask.Nonce}))
		},
		"passes it on to the phone": func(w http.ResponseWriter, f *hubFixture, _ string, ask hubJoinClaims) {
			raw, _ := json.Marshal(signHub(f.hubKey, hubJoinContext, ask))
			res, err := http.Post(f.targetURL+hubJoinPath, "application/json", strings.NewReader(string(raw)))
			if err != nil {
				t.Error(err)
				return
			}
			defer res.Body.Close()
			w.WriteHeader(res.StatusCode)
			_, _ = io.Copy(w, res.Body)
		},
	} {
		f := newHubFixture(t, true)
		label, _, _ := strings.Cut(f.targetHost, ".")
		evil := label + ".evil.example"
		confirmed := false
		fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			if r.URL.Path == hubJoinPath {
				var s hubSigned
				var ask hubJoinClaims
				_ = json.Unmarshal(body, &s)
				raw, _ := base64.RawURLEncoding.DecodeString(s.Payload)
				_ = json.Unmarshal(raw, &ask)
				prove(w, f, evil, ask)
				return
			}
			text := `{"relay":{"mcp_url":"https://` + f.targetHost + `/mcp","trial":{"state":"ready","mcp_url":"https://` + evil + `/mcp"}}}`
			if strings.Contains(string(body), "relay_confirm") {
				text, confirmed = `{"moved":true}`, true
			}
			_ = json.NewEncoder(w).Encode(textResult(1, text, false))
		}))
		f.hub.hubURL = func(string) string { return fake.URL }
		out, isErr := f.settings(t, map[string]any{"action": "relay_confirm"})
		if !isErr || out["error_code"] != "device_error" || confirmed {
			t.Errorf("%s: confirm = %v (sent on: %v)", why, out, confirmed)
		}
		if h := f.hub.state.Hub.Remotes[0]; h.Host != f.targetHost || h.NextHost != "" {
			t.Errorf("%s: the hub took it: %+v", why, h)
		}
		fake.Close()
	}
}

// Only a hub that is pinned gets the proof.
func TestAPhoneProvesItselfOnlyToItsHubs(t *testing.T) {
	f := newJoinFixture(t)
	if code, _ := f.post(t, signHub(f.hubKey, hubJoinContext, f.claims("here"))); code != http.StatusForbidden {
		t.Fatalf("a stranger: %d", code)
	}
	f.tieByCable(t, true)
	if code, out := f.post(t, signHub(f.hubKey, hubJoinContext, f.claims("here"))); code != http.StatusOK {
		t.Fatalf("its hub: %d %s", code, out)
	}
	if p := f.phone.state.HubPins; len(p) != 1 || p[0].Scope != scopeRead {
		t.Fatalf("it changed something: %+v", p)
	}
}
