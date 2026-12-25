package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Several phones behind one MCP address: the first phone is the hub.
//
// An AI connects to one phone (the hub, sp1) as before. Every tool takes an
// optional "device": left out, the call runs on the hub itself; naming
// another phone sends it there. The hub reaches the other phone through the
// relay like any client, end to end over TLS, and signs each call with its
// own relay identity key. The other phone accepts the call only if that key
// was pinned on it over the USB cable (hub_pin, adb shell only). There is no
// OAuth token for a hub, no approval request to pick by name, and the AI's
// own token never leaves the hub. The rules, and why each is there, are in
// docs/security.md ("Several phones: the first phone is the hub"):
//
//   - A phone is reached only by its exact name. No device means the hub
//     itself; "all", "*" or anything else that is not a name is refused.
//   - The target phone names the caller itself: "<AI> via <hub>", with the
//     hub's name from its own pin, so a hub cannot pass as another hub.
//   - Through a hub, phone_resume is refused on both phones: a paused phone is
//     resumed on that phone only. A paused target refuses hub calls as it
//     refuses everyone (503).
//   - A hub call cannot be sent on by the target (no "device" there).
//   - Removing the hub on the target (Connected clients → Revoke, or Revoke
//     All) cuts it off at once, calls in flight included.

const (
	hubCallContext = "secondphone/hub-call/v1\n"
	hubAuthScheme  = "SecondPhone-Hub"
	hubClockSkew   = 2 * time.Minute
	hubMaxNonces   = 4096
	hubCallBudget  = 2 * time.Minute
	hubListBudget  = 6 * time.Second
	// hubMaxAnswer bounds what a target may send back (screenshots included).
	hubMaxAnswer   = 24 << 20
	hubDefaultSelf = "sp1"
	// hubWindowLength is how long hub calls are taken after the owner taps
	// SecondPhone, when the owner turned the hub window on.
	hubWindowLength = time.Hour
)

// hubWindow is set only by the app, through the sealed control API.
type hubWindow struct {
	Limit     bool  `json:"limit,omitempty"`
	OpenUntil int64 `json:"open_until_ms,omitempty"`
}

// controlHubWindow: {"limit": bool, "open": bool}. limit turns the window on
// or off; open (the owner switched it on or tapped SecondPhone) starts an
// hour from now.
func (a *App) controlHubWindow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	var body struct {
		Limit *bool `json:"limit"`
		Open  bool  `json:"open"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || body.Limit == nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "limit (boolean) is required"})
		return
	}
	a.mu.Lock()
	before := a.state.HubWindow
	next := hubWindow{Limit: *body.Limit, OpenUntil: before.OpenUntil}
	if body.Open {
		next.OpenUntil = a.now().Add(hubWindowLength).UnixMilli()
	}
	if !next.Limit {
		next.OpenUntil = 0
	}
	a.state.HubWindow = next
	err := a.saveStateLocked()
	if err != nil {
		a.state.HubWindow = before
	}
	a.mu.Unlock()
	if err != nil {
		writeControlJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "persist_failed"})
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "limit": next.Limit, "open_until_ms": next.OpenUntil})
}

// hubWindowClosedLocked reports whether the owner's hub window shuts hub
// calls out now. The caller holds a.mu.
func (a *App) hubWindowClosedLocked() bool {
	hw := a.state.HubWindow
	return hw.Limit && a.now().UnixMilli() >= hw.OpenUntil
}

var hubNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,15}$`)

// hubState is kept on the hub: its own name and the phones it reaches. It
// holds no credential; the hub signs with its relay identity key.
type hubState struct {
	Name    string      `json:"name,omitempty"`
	Remotes []hubRemote `json:"remotes,omitempty"`
}

type hubRemote struct {
	Name    string `json:"name"`
	Host    string `json:"host"`
	AddedAt int64  `json:"added_at"`
	// NextHost is where the phone answers once it has moved to another relay,
	// noted before relay_confirm is sent there (hub_relay.go).
	NextHost string `json:"next_host,omitempty"`
	// ByAI: an AI added it (hub_join.go), not the owner over the cable.
	ByAI bool `json:"by_ai,omitempty"`
}

// hubPin is kept on a target: a hub whose calls it accepts.
type hubPin struct {
	Name     string `json:"name"`
	Key      string `json:"key"` // Ed25519 public key, base64url
	Host     string `json:"host"`
	Scope    string `json:"scope"`
	PinnedAt int64  `json:"pinned_at"` // Unix seconds
	// AddedBy is the AI that let the hub in (hub_join.go), nil for the owner
	// at the cable. The pin ends with that AI's access.
	AddedBy *approver `json:"added_by,omitempty"`
}

// hubClaims is what a hub signs for one call.
type hubClaims struct {
	V       int    `json:"v"`
	Key     string `json:"key"`
	Aud     string `json:"aud"`
	TS      int64  `json:"ts"`
	Nonce   string `json:"nonce"`
	Actor   string `json:"actor"`
	ActorID string `json:"actor_id"`
	Scope   string `json:"scope"`
	Body    string `json:"body"`
	// ByAI: an AI let the actor in at the hub (connections.go). A phone that
	// does not know the field refuses the call, and so do phones whose own
	// switch is off.
	ByAI bool `json:"by_ai,omitempty"`
}

// hubRuntime is the hub's memory-only state.
type hubRuntime struct {
	mu     sync.Mutex
	key    ed25519.PrivateKey
	nonces map[string]int64 // nonce → Unix ms after which it may be forgotten
	seen   map[string]int64 // remote name → last answer, Unix ms
	// Taking scripts back from the phones behind this one (hub_scripts.go).
	scriptLocks  map[string]chan struct{} // by host
	scriptsTried time.Time
	scriptsKick  chan struct{}
	settleMu     sync.Mutex
}

// hubIDLen is the length of a hubKeyID.
const hubIDLen = len("hub-") + 12

func hubKeyID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "hub-" + hex.EncodeToString(sum[:6])
}

func (c rpcCaller) viaHub() bool { return c.HubID != "" }

// runID is what Revoke cancels a request by.
func (c rpcCaller) runID() string {
	if c.HubID != "" {
		return c.HubID
	}
	return c.ClientID
}

func (a *App) setHubKey(key ed25519.PrivateKey) {
	a.hub.mu.Lock()
	a.hub.key = key
	a.hub.mu.Unlock()
	a.kickHubScripts()
}

func (a *App) hubPublicKey() string {
	a.hub.mu.Lock()
	defer a.hub.mu.Unlock()
	if a.hub.key == nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(a.hub.key.Public().(ed25519.PublicKey))
}

func (a *App) ownHost() string {
	return strings.TrimPrefix(a.publicBase, "https://")
}

// hubSelfNameLocked is the hub's own name, the device a call with no device
// goes to. The caller holds a.mu.
func (a *App) hubSelfNameLocked() string {
	if a.state.Hub != nil && a.state.Hub.Name != "" {
		return a.state.Hub.Name
	}
	return hubDefaultSelf
}

func cleanDeviceName(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// resolveDevice says where a call goes: nil for this phone, or the remote
// named. Only an exact name reaches another phone.
func (a *App) resolveDevice(raw any, present bool, caller rpcCaller) (*hubRemote, *phoneError) {
	if !present || raw == nil {
		return nil, nil
	}
	s, ok := raw.(string)
	if !ok {
		return nil, &phoneError{outcomeNotSent, "invalid_args", "device must be one phone name from phone_list."}
	}
	name := cleanDeviceName(s)
	if name == "" {
		return nil, nil
	}
	if caller.viaHub() {
		return nil, &phoneError{outcomeNotSent, "invalid_args", "device cannot be passed on: this call already came through a hub."}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if name == a.hubSelfNameLocked() {
		return nil, nil
	}
	if a.state.Hub != nil {
		for _, r := range a.state.Hub.Remotes {
			if r.Name == name {
				if caller.ClientID == "" {
					break
				}
				out := r
				return &out, nil
			}
		}
	}
	return nil, &phoneError{outcomeNotSent, "unknown_device",
		"No phone is named " + quoteName(s) + " here. Name exactly one phone from phone_list; there is no wildcard. Leave device out for " + a.hubSelfNameLocked() + "."}
}

func quoteName(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 32 {
		r = append(r[:32], '…')
	}
	b, _ := json.Marshal(string(r))
	return string(b)
}

// signHubCall returns the Authorization header for one call to aud.
func signHubCall(key ed25519.PrivateKey, aud, actor, actorID, scope string, byAI bool, body []byte, now time.Time) string {
	sum := sha256.Sum256(body)
	claims := hubClaims{
		V: 1, Key: base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey)),
		Aud: aud, TS: now.UnixMilli(), Nonce: randomB64(18),
		Actor: actor, ActorID: actorID, Scope: scope, ByAI: byAI,
		Body: base64.RawURLEncoding.EncodeToString(sum[:]),
	}
	raw, _ := json.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := ed25519.Sign(key, []byte(hubCallContext+payload))
	return hubAuthScheme + " " + payload + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func isHubAuth(r *http.Request) bool {
	scheme, _, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	return strings.EqualFold(scheme, hubAuthScheme)
}

// cleanActor keeps a display name a hub sent printable, short enough that
// " via <hub>" always fits in the activity log, and free of links.
func cleanActor(s, hubName string) string {
	s = printable(s)
	room := maxActivityNameRunes - len([]rune(" via "+hubName))
	if r := []rune(s); len(r) > room {
		s = string(r[:room-1]) + "…"
	}
	if s == "" || activityLink.MatchString(s) {
		s = "AI"
	}
	return s
}

func cleanActorID(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-') {
			return r
		}
		return -1
	}, s)
	if len(s) > 48 {
		s = s[:48]
	}
	if s == "" {
		s = "ai"
	}
	return s
}

// authenticateHub checks a call signed by a pinned hub and returns the
// caller it stands for with the body it carried. reason says why not.
func (a *App) authenticateHub(w http.ResponseWriter, r *http.Request) (rpcCaller, []byte, string) {
	_, cred, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	payload, sigText, ok := strings.Cut(strings.TrimSpace(cred), ".")
	if !ok {
		return rpcCaller{}, nil, "hub_bad_signature"
	}
	raw, err1 := base64.RawURLEncoding.DecodeString(payload)
	sig, err2 := base64.RawURLEncoding.DecodeString(sigText)
	var c hubClaims
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err1 != nil || err2 != nil || dec.Decode(&c) != nil || c.V != 1 {
		return rpcCaller{}, nil, "hub_bad_signature"
	}
	a.mu.Lock()
	var pin *hubPin
	for i := range a.state.HubPins {
		if subtle.ConstantTimeCompare([]byte(a.state.HubPins[i].Key), []byte(c.Key)) == 1 {
			p := a.state.HubPins[i]
			pin = &p
		}
	}
	closed := a.hubWindowClosedLocked()
	a.mu.Unlock()
	if pin == nil {
		return rpcCaller{}, nil, "hub_not_pinned"
	}
	if closed {
		return rpcCaller{}, nil, "hub_window_closed"
	}
	pub, err := base64.RawURLEncoding.DecodeString(pin.Key)
	if err != nil || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, []byte(hubCallContext+payload), sig) {
		return rpcCaller{}, nil, "hub_bad_signature"
	}
	// By the relay being tried, the phone has another address (relay_trial.go).
	own := a.ownHost()
	if base := servedBase(r.Context()); base != "" {
		own = strings.TrimPrefix(base, "https://")
	}
	if own == "" || subtle.ConstantTimeCompare([]byte(strings.ToLower(c.Aud)), []byte(own)) != 1 {
		return rpcCaller{}, nil, "hub_wrong_audience"
	}
	now := a.now()
	if d := now.Sub(time.UnixMilli(c.TS)); d > hubClockSkew || d < -hubClockSkew {
		return rpcCaller{}, nil, "hub_clock"
	}
	if r.Method != http.MethodPost {
		return rpcCaller{}, nil, "hub_method"
	}
	body, err := readBody(w, r, maxMCPBody, a.bodyTimeout)
	if err != nil {
		return rpcCaller{}, nil, "hub_body"
	}
	sum := sha256.Sum256(body)
	if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(c.Body)) != 1 {
		return rpcCaller{}, nil, "hub_bad_signature"
	}
	if n := len(c.Nonce); n < 16 || n > 64 || !a.useHubNonce(c.Nonce, now) {
		return rpcCaller{}, nil, "hub_replay"
	}
	scope := scopeRead
	if scopeAllowsControl(pin.Scope) && scopeAllowsControl(c.Scope) {
		scope = scopeFull
	}
	// Who an AI let in at the hub is let in here only by this phone's own switch.
	if c.ByAI && !a.agentConn.Load() {
		return rpcCaller{}, nil, "hub_ai_approved"
	}
	id := hubKeyID(pin.Key)
	return rpcCaller{
		ClientID:   id + "-" + cleanActorID(c.ActorID),
		ClientName: cleanActor(c.Actor, pin.Name) + " via " + pin.Name,
		Scope:      scope,
		AuthGen:    a.authGen.Load(),
		HubID:      id,
		// Whoever comes through a hub that an AI let in was let in by an AI.
		ByAI: c.ByAI || pin.AddedBy != nil,
	}, body, ""
}

// useHubNonce records a nonce and reports whether it was new. When too many
// are live it refuses: better a retry than a replay.
func (a *App) useHubNonce(nonce string, now time.Time) bool {
	a.hub.mu.Lock()
	defer a.hub.mu.Unlock()
	if a.hub.nonces == nil {
		a.hub.nonces = make(map[string]int64)
	}
	nowMS := now.UnixMilli()
	if _, used := a.hub.nonces[nonce]; used {
		return false
	}
	if len(a.hub.nonces) >= hubMaxNonces {
		for k, until := range a.hub.nonces {
			if until < nowMS {
				delete(a.hub.nonces, k)
			}
		}
		if len(a.hub.nonces) >= hubMaxNonces {
			return false
		}
	}
	a.hub.nonces[nonce] = nowMS + 2*hubClockSkew.Milliseconds()
	return true
}

// hubPinned reports whether the hub id is still pinned here.
func (a *App) hubPinnedLocked(id string) bool {
	for _, p := range a.state.HubPins {
		if hubKeyID(p.Key) == id {
			return true
		}
	}
	return false
}

// unpinHub removes the hub pinned under id (Revoke on its Connected clients
// row) and stops its calls in flight.
func (a *App) unpinHub(id string) (found bool, name string, err error) {
	return a.unpinHubBy(id, "")
}

// unpinHubBy is unpinHub with the name of the AI that asked for it, or "".
func (a *App) unpinHubBy(id, by string) (found bool, name string, err error) {
	a.mu.Lock()
	if u, ok := a.unsaved.clients[id]; ok {
		found, name = true, strings.TrimSuffix(u.ClientName, " (hub)")
	}
	var rows []controlClient
	a.state.HubPins = slices.DeleteFunc(slices.Clone(a.state.HubPins), func(p hubPin) bool {
		if hubKeyID(p.Key) != id {
			return false
		}
		found, name = true, p.Name
		a.pinGoneLocked(p)
		row := hubClientRow(p)
		row.by = by
		rows = append(rows, row)
		return true
	})
	if len(rows) > 0 {
		// After the list is settled: this may take more pins off (dropHubsAddedByLocked).
		a.beginRevokeLocked(rows...)
	}
	if found {
		_ = a.saveRevokesLocked() // settleRevokes reports it
	}
	a.mu.Unlock()
	if found {
		a.cancelRuns(id)
		if a.lease != nil {
			a.lease.clearHub(id)
		}
		err = a.settleRevokes()
	}
	return found, name, err
}

func hubClientRow(p hubPin) controlClient {
	c := controlClient{ClientID: hubKeyID(p.Key), ClientName: p.Name + " (hub)", CreatedAt: p.PinnedAt}
	if p.AddedBy != nil {
		c.ApprovedBy = p.AddedBy.Name
	}
	return c
}

// hubClientsLocked lists the pinned hubs as rows of Connected clients, so the
// owner sees them and can revoke them with the button that is already there.
func (a *App) hubClientsLocked() []controlClient {
	var out []controlClient
	for _, p := range a.state.HubPins {
		out = append(out, hubClientRow(p))
	}
	return out
}

func (a *App) hubURLFor(host string) string {
	if a.hubURL != nil {
		return a.hubURL(host)
	}
	return "https://" + host
}

func (a *App) noteHubSeen(name string) {
	a.hub.mu.Lock()
	if a.hub.seen == nil {
		a.hub.seen = make(map[string]int64)
	}
	a.hub.seen[name] = a.now().UnixMilli()
	a.hub.mu.Unlock()
}

func (a *App) hubSeen(name string) int64 {
	a.hub.mu.Lock()
	defer a.hub.mu.Unlock()
	return a.hub.seen[name]
}

// callRemote sends one tools/call to a remote and returns its JSON-RPC
// result, or a phoneError that says how far it got.
func (a *App) callRemote(ctx context.Context, name string, args map[string]any, caller rpcCaller, r hubRemote, mutating bool) (map[string]any, *phoneError) {
	out, pe := a.sendRemote(ctx, name, args, caller, r, mutating, nil)
	if pe == nil {
		a.hubPhoneAnswered(r)
	}
	return out, pe
}

// sendRemote is callRemote with the hub's own _meta for the call.
func (a *App) sendRemote(ctx context.Context, name string, args map[string]any, caller rpcCaller, r hubRemote, mutating bool, meta map[string]any) (map[string]any, *phoneError) {
	// A call that came through a hub goes no further, phone_list included.
	if caller.viaHub() {
		return nil, &phoneError{outcomeNotSent, "invalid_args", "A call that came through a hub is not sent on."}
	}
	// Known to Pause before Pause is looked at, so no call slips through between the two.
	ctx, done := a.track(ctx, caller.ClientID, true)
	defer done()
	pausedMidway := func() *phoneError {
		if !errors.Is(context.Cause(ctx), errHubPaused) {
			return nil
		}
		outcome := outcomeNotSent
		if mutating {
			outcome = outcomeUnknown
		}
		return &phoneError{outcome, "paused", "This phone was paused while " + r.Name + " was at work. " + r.Name + " stops as soon as that reaches it."}
	}
	// A paused hub sends nothing on, not even a status read.
	if a.pausedSince(ctx) {
		return nil, &phoneError{outcomeNotSent, "paused", pausedMessage}
	}
	a.hub.mu.Lock()
	key := a.hub.key
	a.hub.mu.Unlock()
	if key == nil {
		return nil, &phoneError{outcomeNotSent, "hub_unavailable", "This phone has no relay identity yet, so it cannot reach " + r.Name + "."}
	}
	a.mu.Lock()
	byAI := a.aiApprovedLocked(caller)
	a.mu.Unlock()
	if args == nil {
		args = map[string]any{}
	}
	params := map[string]any{"name": name, "arguments": args}
	if meta != nil {
		params["_meta"] = meta
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params})
	if err != nil {
		return nil, &phoneError{outcomeNotSent, "invalid_args", "arguments could not be sent."}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.hubURLFor(r.Host)+"/mcp", bytes.NewReader(body))
	if err != nil {
		return nil, &phoneError{outcomeNotSent, "device_unreachable", r.Name + " has an address this phone cannot use."}
	}
	req.Header.Set("Authorization", signHubCall(key, r.Host, caller.displayName(), caller.ClientID, normalizeScope(caller.Scope), byAI, body, a.now()))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := a.hubClient.Do(req)
	if err != nil {
		if pe := pausedMidway(); pe != nil {
			return nil, pe
		}
		outcome := outcomeUnknown
		var op *net.OpError
		var dns *net.DNSError
		if !mutating || errors.As(err, &dns) || errors.As(err, &op) && op.Op == "dial" {
			outcome = outcomeNotSent
		}
		return nil, &phoneError{outcome, "device_unreachable", r.Name + " did not answer through the relay. Check that it is online in phone_list."}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, hubMaxAnswer+1))
	if pe := pausedMidway(); err != nil && pe != nil {
		return nil, pe
	}
	unknown := outcomeNotSent
	if mutating {
		unknown = outcomeUnknown
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized && hubRefusal(raw) == "hub_window_closed":
		return nil, &phoneError{outcomeNotSent, "hub_window_closed", r.Name + " takes hub calls only for an hour after its owner taps SecondPhone. Ask its owner to open SecondPhone on " + r.Name + " and tap its screen."}
	case resp.StatusCode == http.StatusUnauthorized && byAI && (hubRefusal(raw) == "hub_ai_approved" || hubRefusal(raw) == "hub_bad_signature"):
		// Before 0.4.12 a phone does not know by_ai and calls it a bad signature.
		return nil, &phoneError{outcomeNotSent, "hub_ai_approved", r.Name + " does not take calls from a connection that an AI, not the owner, let in here."}
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, &phoneError{outcomeNotSent, "hub_not_pinned", r.Name + " does not accept calls from this hub (needs SecondPhone 0.3.4 and this hub pinned over USB: secondphone hub add). It may have been removed on " + r.Name + "."}
	case resp.StatusCode == http.StatusServiceUnavailable:
		return nil, &phoneError{outcomeNotSent, "paused", r.Name + " is paused on the device. Only its owner resumes it, on that phone."}
	case resp.StatusCode != http.StatusOK || err != nil || len(raw) > hubMaxAnswer:
		return nil, &phoneError{unknown, "device_error", r.Name + " gave no usable answer."}
	}
	var answer struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if json.Unmarshal(raw, &answer) != nil || answer.Result == nil && answer.Error == nil {
		return nil, &phoneError{unknown, "device_error", r.Name + " gave no usable answer."}
	}
	a.noteHubSeen(r.Name)
	if answer.Error != nil {
		return map[string]any{"error": answer.Error}, nil
	}
	// Content blocks come back as []any; the rest of the server reads them
	// as []map[string]any.
	if blocks, ok := answer.Result["content"].([]any); ok {
		content := make([]map[string]any, 0, len(blocks))
		for _, b := range blocks {
			if m, ok := b.(map[string]any); ok {
				content = append(content, m)
			}
		}
		answer.Result["content"] = content
	}
	return map[string]any{"result": answer.Result}, nil
}

// forwardToRemote answers a tools/call meant for another phone.
func (a *App) forwardToRemote(ctx context.Context, id any, name string, spec toolSpec, args map[string]any, caller rpcCaller, r hubRemote) map[string]any {
	noteFrom(ctx).device = r.Name
	if name == "phone_resume" {
		return errorResult(id, true, &phoneError{outcomeNotSent, "hub_cannot_resume",
			"A paused " + r.Name + " is resumed only on " + r.Name + " itself, not through another phone."})
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, hubCallBudget)
	defer cancel()
	// A script is listed as not mutating so read-only callers may run
	// read-only ones, but one a caller with control sends on may tap and
	// send: if the relay drops it midway, whether it ran is unknown.
	mutating := spec.mutating
	if spec.local && scopeAllowsControl(caller.Scope) {
		mutating = mutating || name == "phone_script" || name == "phone_run_script" ||
			name == "phone_scripts" && (optString(args, "action") == "save" || optString(args, "action") == "delete")
	}
	send := func() (map[string]any, *phoneError) { return a.callRemote(ctx, name, args, caller, r, mutating) }
	var out map[string]any
	var pe *phoneError
	switch name {
	case "phone_connections":
		if optString(args, "action") == "approve" {
			out, pe = a.forwardApproval(ctx, caller, r, send)
		} else {
			out, pe = send()
		}
	case "phone_scripts":
		out, pe = a.forwardScriptChange(ctx, args, caller, r, send)
	case "phone_settings":
		if optString(args, "action") == "relay_confirm" {
			out, pe = a.confirmRemoteRelay(ctx, args, caller, r)
		} else {
			out, pe = send()
		}
	case "phone_run_script":
		if pe = a.takeBackBeforeRun(ctx, r, optString(args, "name")); pe == nil {
			out, pe = send()
		}
	case "phone_file":
		if out, pe = send(); pe == nil {
			out, pe = remoteFileAnswer(out, args, r)
		}
	default:
		out, pe = send()
	}
	if pe != nil {
		if name == "phone_script" && nonNil(args, "steps") && pe.Outcome == outcomeUnknown {
			return a.lostSteps(parent, id, caller, r, pe)
		}
		return errorResult(id, mutating, pe)
	}
	if name == "phone_script" && nonNil(args, "steps") {
		oldPhoneSteps(out, r.Name)
	}
	out["jsonrpc"], out["id"] = "2.0", id
	return out
}

// handlePhoneList answers phone_list: this phone and the phones it reaches.
// It never shows an address, a key or a serial.
func (a *App) handlePhoneList(ctx context.Context, id any, caller rpcCaller) map[string]any {
	a.mu.Lock()
	self := a.hubSelfNameLocked()
	var remotes []hubRemote
	if a.state.Hub != nil && !caller.viaHub() {
		remotes = slices.Clone(a.state.Hub.Remotes)
	}
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, hubListBudget)
	defer cancel()
	entries := make([]map[string]any, 1+len(remotes))
	var wg sync.WaitGroup
	wg.Add(1 + len(remotes))
	go func() {
		defer wg.Done()
		e := map[string]any{"name": self, "default": true, "online": true, "paused": a.isPaused(), "last_seen": a.now().UnixMilli()}
		if !a.isPaused() {
			if raw, err := a.callPhoneRPCBudget(ctx, "status", nil, caller, 0, hubListBudget.Milliseconds()-1000); err == nil {
				var st struct {
					Model string `json:"model"`
				}
				if json.Unmarshal(raw, &st) == nil && st.Model != "" {
					e["model"] = st.Model
				}
			}
		}
		entries[0] = e
	}()
	for i, r := range remotes {
		go func() {
			defer wg.Done()
			e := map[string]any{"name": r.Name, "default": false, "explicit_only": true, "online": false}
			out, pe := a.callRemote(ctx, "phone_status", nil, caller, r, false)
			switch {
			case pe != nil && pe.Code == "paused":
				e["online"], e["paused"] = true, true
			case pe != nil:
				e["error_code"] = pe.Code
			default:
				e["online"] = true
				st := remoteStatusFields(out)
				if v, ok := st["paused"].(bool); ok && v {
					e["paused"] = true
				} else {
					e["paused"] = false
				}
				if m, ok := st["model"].(string); ok && m != "" {
					e["model"] = m
				}
			}
			if seen := a.hubSeen(r.Name); seen > 0 {
				e["last_seen"] = seen
			}
			entries[i+1] = e
		}()
	}
	wg.Wait()
	m := map[string]any{"devices": entries,
		"hint": "No device = " + self + ". Others: exact name only."}
	return textResult(id, marshalResult(m), false)
}

// remoteStatusFields reads the JSON of a phone_status answer.
func remoteStatusFields(out map[string]any) map[string]any {
	res, _ := out["result"].(map[string]any)
	content, _ := res["content"].([]map[string]any)
	for _, c := range content {
		if text, ok := c["text"].(string); ok {
			var m map[string]any
			if json.NewDecoder(strings.NewReader(text)).Decode(&m) == nil {
				return m
			}
		}
	}
	return map[string]any{}
}

// controlHub carries the hub actions of the adb-only provider: hub_info,
// hub_pin and hub_unpin on a target, hub_add and hub_remove on the hub.
func (a *App) controlHub(w http.ResponseWriter, action string, raw json.RawMessage) {
	var body struct {
		Name     string `json:"name"`
		Key      string `json:"key"`
		Host     string `json:"host"`
		Self     string `json:"self"`
		To       string `json:"to"`
		ReadOnly bool   `json:"read_only"`
	}
	if len(raw) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&body) != nil {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad_request"})
			return
		}
	}
	name, host := cleanDeviceName(body.Name), strings.ToLower(strings.TrimSpace(body.Host))
	refuse := func(status int, code string) {
		writeControlJSON(w, status, map[string]any{"ok": false, "error": code})
	}
	switch action {
	case "hub_info":
		a.mu.Lock()
		out := map[string]any{"ok": true, "key": a.hubPublicKey(), "host": a.ownHost(), "name": a.hubSelfNameLocked(),
			"remotes": []map[string]any{}, "pins": []map[string]any{}}
		if a.state.Hub != nil {
			var rs []map[string]any
			for _, r := range a.state.Hub.Remotes {
				rs = append(rs, map[string]any{"name": r.Name, "host": r.Host})
			}
			if rs != nil {
				out["remotes"] = rs
			}
		}
		var ps []map[string]any
		for _, p := range a.state.HubPins {
			ps = append(ps, map[string]any{"name": p.Name, "host": p.Host, "scope": p.Scope, "pinned_at": p.PinnedAt})
		}
		if ps != nil {
			out["pins"] = ps
		}
		a.mu.Unlock()
		writeControlJSON(w, http.StatusOK, out)
	case "hub_pin":
		pub, err := base64.RawURLEncoding.DecodeString(body.Key)
		if !hubNamePattern.MatchString(name) {
			refuse(http.StatusBadRequest, "invalid_name")
			return
		}
		if err != nil || len(pub) != ed25519.PublicKeySize || !validRelayHost(ed25519.PublicKey(pub), host) {
			refuse(http.StatusBadRequest, "invalid_key")
			return
		}
		if body.Key == a.hubPublicKey() {
			refuse(http.StatusBadRequest, "own_key")
			return
		}
		// self is the name the hub reaches this phone by. A phone without a
		// name of its own takes it, so hub_info no longer reports the default.
		self := cleanDeviceName(body.Self)
		if self != "" && !hubNamePattern.MatchString(self) {
			refuse(http.StatusBadRequest, "invalid_name")
			return
		}
		scope := scopeFull
		if body.ReadOnly {
			scope = scopeRead
		}
		a.mu.Lock()
		before, hubBefore, dropsBefore, readBefore := slices.Clone(a.state.HubPins), a.state.Hub, a.state.ScriptDrops, a.state.ReadOnlyHubs
		var replaced []string
		a.state.HubPins = slices.DeleteFunc(a.state.HubPins, func(p hubPin) bool {
			if p.Key == body.Key || p.Name == name {
				replaced = append(replaced, hubKeyID(p.Key))
				a.pinGoneLocked(p)
				return true
			}
			return false
		})
		a.state.HubPins = append(a.state.HubPins, hubPin{Name: name, Key: body.Key, Host: host, Scope: scope, PinnedAt: a.now().Unix()})
		// The owner decides anew what this hub may do.
		a.state.ReadOnlyHubs = slices.DeleteFunc(slices.Clone(a.state.ReadOnlyHubs), func(k string) bool { return k == body.Key })
		if self != "" && (a.state.Hub == nil || a.state.Hub.Name == "") {
			next := hubState{Name: self}
			if a.state.Hub != nil {
				next.Remotes = slices.Clone(a.state.Hub.Remotes)
			}
			a.state.Hub = &next
		}
		// Another key is another hub: what the old one saved goes with it.
		var old []string
		for _, id := range replaced {
			if id != hubKeyID(body.Key) {
				old = append(old, id)
				a.noteScriptDropsLocked(id)
			}
		}
		err = a.saveStateLocked()
		if err != nil {
			// Not kept on disk: not kept at all.
			a.state.HubPins, a.state.Hub, a.state.ScriptDrops, a.state.ReadOnlyHubs = before, hubBefore, dropsBefore, readBefore
		} else {
			for _, id := range old {
				a.dropScriptsLocked(id)
				a.dropApprovedLocked(controlClient{ClientID: id})
			}
			_ = a.saveRevokesLocked() // settleRevokes tries again
		}
		a.mu.Unlock()
		if err != nil {
			refuse(http.StatusInternalServerError, "persist_failed")
			return
		}
		// Calls running under the pin this one replaces (another key, or the
		// same key with another scope) stop where they stand.
		for _, id := range replaced {
			a.cancelRuns(id)
			if a.lease != nil {
				a.lease.clearHub(id)
			}
		}
		_ = a.settleRevokes() // what the old hub's AIs had let in
		log.Printf("[Control] hub %s pinned (scope %s)", name, scope)
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "id": hubKeyID(body.Key), "scope": scope})
	case "hub_unpin":
		a.mu.Lock()
		id := ""
		for _, p := range a.state.HubPins {
			if p.Name == name {
				id = hubKeyID(p.Key)
			}
		}
		for _, c := range a.unsaved.clients {
			if id == "" && c.ClientName == name+" (hub)" {
				id = c.ClientID
			}
		}
		a.mu.Unlock()
		found, _, err := a.unpinHub(id)
		if err != nil {
			refuse(http.StatusInternalServerError, "persist_failed")
			return
		}
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": found})
	case "hub_add":
		self := cleanDeviceName(body.Self)
		if !hubNamePattern.MatchString(name) || self != "" && !hubNamePattern.MatchString(self) {
			refuse(http.StatusBadRequest, "invalid_name")
			return
		}
		_, domain, _ := strings.Cut(host, ".")
		if !validDNSName(host) || !validDNSName(domain) || host == a.ownHost() {
			refuse(http.StatusBadRequest, "invalid_host")
			return
		}
		if body.Key != "" {
			pub, err := base64.RawURLEncoding.DecodeString(body.Key)
			if err != nil || len(pub) != ed25519.PublicKeySize || !validRelayHost(ed25519.PublicKey(pub), host) {
				refuse(http.StatusBadRequest, "invalid_key")
				return
			}
		}
		selfName, code := a.addRemote(name, host, self, true)
		if code != "" {
			status := http.StatusBadRequest
			if code == "persist_failed" {
				status = http.StatusInternalServerError
			}
			refuse(status, code)
			return
		}
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "self": selfName})
	case "hub_rename":
		// Every name for the old one on this phone becomes the new one: its
		// own name, a phone it reaches, a hub pinned on it. Keys, addresses
		// and scopes stay; only the cable reaches this.
		to := cleanDeviceName(body.To)
		if !hubNamePattern.MatchString(name) || !hubNamePattern.MatchString(to) || name == to {
			refuse(http.StatusBadRequest, "invalid_name")
			return
		}
		// mp marks a main phone: never the hub. A rename keeps it.
		if strings.HasPrefix(name, "mp") != strings.HasPrefix(to, "mp") {
			refuse(http.StatusBadRequest, "main_phone_prefix")
			return
		}
		a.mu.Lock()
		hubBefore, pinsBefore := a.state.Hub, slices.Clone(a.state.HubPins)
		selfName := a.hubSelfNameLocked()
		taken := selfName == to
		var next hubState
		if a.state.Hub != nil {
			next = *a.state.Hub
			next.Remotes = slices.Clone(next.Remotes)
		}
		for _, r := range next.Remotes {
			taken = taken || r.Name == to
		}
		for _, p := range a.state.HubPins {
			taken = taken || p.Name == to
		}
		if taken {
			a.mu.Unlock()
			refuse(http.StatusBadRequest, "name_taken")
			return
		}
		// Only a name the phone was given is its own: the default sp1 is not.
		found := false
		if next.Name == name {
			next.Name, found = to, true
		}
		for i := range next.Remotes {
			if next.Remotes[i].Name == name {
				next.Remotes[i].Name, found = to, true
			}
		}
		pins := slices.Clone(a.state.HubPins)
		for i := range pins {
			if pins[i].Name == name {
				pins[i].Name, found = to, true
			}
		}
		if !found {
			a.mu.Unlock()
			refuse(http.StatusNotFound, "not_found")
			return
		}
		a.state.Hub, a.state.HubPins = &next, pins
		err := a.saveStateLocked()
		if err != nil {
			a.state.Hub, a.state.HubPins = hubBefore, pinsBefore
		}
		a.mu.Unlock()
		if err != nil {
			refuse(http.StatusInternalServerError, "persist_failed")
			return
		}
		log.Printf("[Control] hub: %s renamed %s", name, to)
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "renamed": true, "name": to})
	case "hub_remove":
		removed, err := a.removeRemote(name)
		if err != nil {
			refuse(http.StatusInternalServerError, "persist_failed")
			return
		}
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
	default:
		refuse(http.StatusBadRequest, "unknown_action")
	}
}

// addRemote adds a phone this hub reaches, and says the hub's own name or why
// not. replace is for the owner at the cable: it replaces an entry with the name
// or the address. Without it the entry is noted as made by an AI.
func (a *App) addRemote(name, host, self string, replace bool) (selfName, code string) {
	a.mu.Lock()
	var prev *hubState
	if a.state.Hub != nil {
		cp := *a.state.Hub
		cp.Remotes = slices.Clone(cp.Remotes)
		prev = &cp
	}
	selfName = a.hubSelfNameLocked()
	if self != "" {
		selfName = self
	}
	next := hubState{Name: selfName}
	clash, taken := name == selfName, false
	if prev != nil {
		for _, r := range prev.Remotes {
			clash = clash || r.Name == selfName
			taken = taken || r.Name == name || r.Host == host
		}
		next.Remotes = slices.DeleteFunc(slices.Clone(prev.Remotes), func(r hubRemote) bool { return r.Name == name || r.Host == host })
	}
	if clash || taken && !replace {
		a.mu.Unlock()
		if clash {
			return selfName, "name_is_self"
		}
		return selfName, "name_taken"
	}
	next.Remotes = append(next.Remotes, hubRemote{Name: name, Host: host, AddedAt: a.now().Unix(), ByAI: !replace})
	a.state.Hub = &next
	err := a.saveStateLocked()
	if err != nil {
		a.state.Hub = prev
	}
	a.mu.Unlock()
	if err != nil {
		return selfName, "persist_failed"
	}
	a.kickHubScripts()
	log.Printf("[Control] hub: %s added", name)
	return selfName, ""
}

func (a *App) removeRemote(name string) (removed bool, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.Hub == nil {
		return false, nil
	}
	before := a.state.Hub.Remotes
	after := slices.DeleteFunc(slices.Clone(before), func(r hubRemote) bool { return r.Name == name })
	if len(after) == len(before) {
		return false, nil
	}
	a.state.Hub.Remotes = after
	if err := a.saveStateLocked(); err != nil {
		a.state.Hub.Remotes = before
		return false, err
	}
	return true, nil
}

// deviceProp is added to every tool's input schema.
var deviceProp = prop("string", "Phone name from phone_list. Omit for this phone (the default). Another phone is used only when named exactly; no wildcards.")

var phoneListTool = map[string]any{
	"name":        "phone_list",
	"description": "List the phones this connection can use: name, default, online, paused, model, last_seen. Leave device out for the default phone; pass another phone's exact name as device to use it.",
	"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
	"annotations": map[string]any{"readOnlyHint": true, "openWorldHint": false},
}

func addDeviceProp(tools []map[string]any) {
	for _, t := range tools {
		if t["name"] == "phone_list" || t["name"] == "phone_hub" {
			continue
		}
		s, _ := t["inputSchema"].(map[string]any)
		if s == nil {
			continue
		}
		props, _ := s["properties"].(map[string]any)
		if props == nil {
			props = map[string]any{}
			s["properties"] = props
		}
		props["device"] = deviceProp
	}
}

func init() {
	mcpTools = append(mcpTools, connectionsTool, settingsTool, hubTool, fileTool, phoneListTool)
	addDeviceProp(mcpTools)
	addDeviceProp(kakaoTools)
}

// hubRefusal is the reason a target gave for refusing a hub call.
func hubRefusal(raw []byte) string {
	var r struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(raw, &r)
	return r.Reason
}
