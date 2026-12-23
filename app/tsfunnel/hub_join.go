package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tying a phone to a hub without a cable (phone_hub, owner decision
// 2026-12-23). An AI that is connected to both phones carries each one's
// address to the other:
//
//  1. phone_hub info on each phone gives its address. The first label is
//     derived from the phone's public key, so the address is the fingerprint.
//  2. allow on the other phone names the one hub it will take, for 10 minutes.
//  3. add on the hub names that phone. The hub sends it a signed request; the
//     phone pins the hub only if the signing key derives the address it was
//     told, and signs its answer; the hub adds the phone only if that key
//     derives the address it was told.
//
// A third phone, or whoever runs the relay between them, has no key that
// derives either address, so neither side takes it. Names are only labels.
//
// Pinning a hub lets its AIs use the phone, so the phone needs its owner's
// switch AIs connect other AIs, like phone_connections. The pin remembers the
// AI that allowed it and ends with that AI's access.
//
// remove takes apart what an AI tied. A tie the owner made over the cable goes
// that way only while the switch is on, on each phone for its own side: while
// it is off, only a cable could tie them again. A hub the owner let only read
// comes back read-only (pinGoneLocked).

const (
	hubJoinPath      = "/hub/join"
	hubJoinContext   = "secondphone/hub-join/v1\n"
	hubJoinedContext = "secondphone/hub-joined/v1\n"
	hubInviteTTL     = 10 * time.Minute
	hubJoinTimeout   = 20 * time.Second
	maxHubJoinBody   = 4096
)

type hubInvite struct {
	host  string
	by    rpcCaller
	until time.Time
}

// hubJoinClaims is what the hub signs. Act is join, leave: the hub gives its
// access to Aud up, or here: is the phone at Aud (hub_relay.go).
type hubJoinClaims struct {
	V     int    `json:"v"`
	Act   string `json:"act"`
	Key   string `json:"key"`
	Host  string `json:"host"`
	Aud   string `json:"aud"`
	Name  string `json:"name"`
	Self  string `json:"self"`
	TS    int64  `json:"ts"`
	Nonce string `json:"nonce"`
}

// hubJoinedClaims is the phone's signed answer to one request.
type hubJoinedClaims struct {
	V     int    `json:"v"`
	Act   string `json:"act"`
	Key   string `json:"key"`
	Host  string `json:"host"`
	Hub   string `json:"hub"`
	Nonce string `json:"nonce"`
}

type hubSigned struct {
	Payload string `json:"payload"`
	Sig     string `json:"sig"`
}

func signHub(key ed25519.PrivateKey, context string, claims any) hubSigned {
	raw, _ := json.Marshal(claims)
	p := base64.RawURLEncoding.EncodeToString(raw)
	return hubSigned{Payload: p, Sig: base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(context+p)))}
}

// openHubSigned decodes claims and checks that the key they name signed them
// and derives the address they name.
func openHubSigned(body []byte, context string, claims any, who func() (key, host string)) bool {
	var s hubSigned
	if strictJSON(body, &s) != nil {
		return false
	}
	raw, err1 := base64.RawURLEncoding.DecodeString(s.Payload)
	sig, err2 := base64.RawURLEncoding.DecodeString(s.Sig)
	if err1 != nil || err2 != nil || strictJSON(raw, claims) != nil {
		return false
	}
	key, host := who()
	pub, err := base64.RawURLEncoding.DecodeString(key)
	return err == nil && len(pub) == ed25519.PublicKeySize && validRelayHost(pub, host) &&
		ed25519.Verify(pub, []byte(context+s.Payload), sig)
}

func strictJSON(raw []byte, to any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(to); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("more than one value")
	}
	return nil
}

func init() {
	for code, hint := range map[string]string{
		"hub_direct_only":   "Nothing was changed. Call phone_hub over your own connection to that phone, not through another one with device.",
		"hub_is_main_phone": "Nothing was changed. A main phone (its name starts with mp) is never a hub.",
		"hub_name_taken":    "Nothing was changed. The hub has another phone with that name or that address; see phones in action \"info\".",
		"hub_not_allowed":   "Nothing was changed. That phone does not expect this hub. Over your own connection to that phone call allow with this hub's address from info here, then add again within 10 minutes. Check that both addresses were copied exactly.",
		"hub_join_failed":   "The hub has not added the phone. Whatever answered did not prove to be the phone at that address. Compare the address with info on that phone and try again.",
		"hub_unavailable":   "Nothing was changed. This phone has no relay address yet; check phone_status.",
		"hub_tied_by_owner": "Nothing was changed. The owner tied these phones over the cable, and while AIs connect other AIs is off there only a cable could tie them again. Ask the owner: SecondPhone > Home > AIs connect other AIs on that phone, or secondphone hub remove over the cable.",
		"hub_phone_unknown": "Nothing was changed. The hub has no phone with that name; see phones in action \"info\".",
	} {
		if errorHints[code] == "" {
			errorHints[code] = hint
		}
		activityCodes[code] = true
	}
}

var hubActionArgs = map[string][]string{"info": nil, "allow": {"address"}, "add": {"address", "name"}, "remove": {"name"}}

var hubActions = []string{"info", "allow", "add", "remove"}

var hubTool = map[string]any{
	"name": "phone_hub",
	"description": "Tie another phone to a hub without a cable, when the user asks for it, so that one connection reaches both. You need your own connection to each phone (two MCP servers); device is not taken. " +
		"1) info on both phones gives each one's address. 2) On the other phone: allow with the hub's address (10 minutes; its owner's switch AIs connect other AIs must be on). " +
		"3) On the hub: add with the other phone's address and a name such as sp2. Each phone checks the other's key against the address you gave, so copy both from info and from nowhere else. " +
		"remove on the hub undoes it; a tie the owner made over the cable only while that switch is on, on both phones. On the other phone, phone_connections revoke ends the hub's access.",
	"inputSchema": func() map[string]any {
		s := schema([]string{"action"}, map[string]any{
			"action":  enumProp("", hubActions...),
			"address": prop("string", "For allow: address of the hub. For add: address of the phone to add. From info on that phone."),
			"name":    prop("string", "For add and remove: the name the hub reaches the phone by. A main phone's name starts with mp."),
		})
		s["additionalProperties"] = false
		return s
	}(),
	"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": false, "destructiveHint": true, "openWorldHint": true},
}

func checkHubArgs(args map[string]any) string {
	action, ok, msg := checkEnum(args, "action", hubActions...)
	if msg != "" {
		return msg
	}
	if !ok {
		return "action must be one of: " + strings.Join(hubActions, ", ") + "."
	}
	for _, k := range []string{"address", "name"} {
		wanted := slices.Contains(hubActionArgs[action], k)
		if !wanted && nonNil(args, k) {
			return k + " is not used with action \"" + action + "\"."
		}
		if wanted && !nonNil(args, k) {
			return k + " is required for action \"" + action + "\"."
		}
	}
	if nonNil(args, "address") && !validHubAddress(hubAddress(args)) {
		return "address must be the address from info on the other phone, such as abc123.sp.example.com."
	}
	if nonNil(args, "name") && !hubNamePattern.MatchString(optString(args, "name")) {
		return "name must be 1 to 16 lowercase letters, digits and -, starting with a letter."
	}
	return ""
}

// hubAddress takes an MCP URL too, which is what people have at hand.
func hubAddress(args map[string]any) string {
	s := strings.ToLower(strings.TrimSpace(optString(args, "address")))
	return strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(s, "https://"), "/"), "/mcp")
}

func validHubAddress(host string) bool {
	_, domain, _ := strings.Cut(host, ".")
	return validDNSName(host) && validDNSName(domain)
}

func (a *App) handleHubTool(ctx context.Context, id any, args map[string]any, caller rpcCaller) map[string]any {
	refuse := func(code, msg string) map[string]any {
		return errorResult(id, true, &phoneError{outcomeNotSent, code, msg})
	}
	if caller.ClientID == "" || !slices.Contains(strings.Fields(caller.Scope), scopeControl) {
		return refuse("insufficient_scope", "this connection needs "+scopeControl+" to use phone_hub")
	}
	if nonNil(args, "device") || caller.viaHub() {
		return refuse("hub_direct_only", "phone_hub works only over a direct connection to the phone.")
	}
	if a.isPaused() {
		return refuse("paused", pausedMessage)
	}
	if a.callerRevoked(caller) {
		return refuse("revoked", errAccessRevoked.Error())
	}
	if pe := validateToolArgs("phone_hub", args); pe != nil {
		return errorResult(id, true, pe)
	}
	a.mu.Lock()
	byAI := a.aiApprovedLocked(caller)
	a.mu.Unlock()
	action := optString(args, "action")
	if byAI && action != "info" {
		return refuse("approved_by_ai", "An AI let this connection in, so it does not tie phones together.")
	}
	if a.hubPublicKey() == "" || a.ownHost() == "" {
		return refuse("hub_unavailable", "This phone has no relay address yet.")
	}
	var out map[string]any
	var pe *phoneError
	switch action {
	case "info":
		return textResult(id, marshalResult(a.hubInfo()), false)
	case "allow":
		if !a.agentConn.Load() {
			return refuse("connections_off", "The owner has not let AIs connect others on this phone.")
		}
		var wait time.Duration
		if out, wait, pe = a.allowHub(hubAddress(args), caller); wait > 0 {
			return tooManyChanges(id, wait)
		}
	case "add":
		var wait time.Duration
		if out, wait, pe = a.addPhone(ctx, optString(args, "name"), hubAddress(args), caller); wait > 0 {
			return tooManyChanges(id, wait)
		}
	case "remove":
		var wait time.Duration
		if out, wait, pe = a.removePhone(ctx, optString(args, "name"), caller); wait > 0 {
			return tooManyChanges(id, wait)
		}
	}
	if pe != nil {
		return errorResult(id, true, pe)
	}
	out["outcome"] = outcomeSent
	return textResult(id, marshalResult(out), false)
}

func (a *App) hubInfo() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	phones, hubs := []map[string]any{}, []map[string]any{}
	if a.state.Hub != nil {
		for _, r := range a.state.Hub.Remotes {
			phones = append(phones, map[string]any{"name": r.Name, "address": r.Host})
		}
	}
	for _, p := range a.state.HubPins {
		row := map[string]any{"name": p.Name, "address": p.Host, "client_id": hubKeyID(p.Key)}
		if !scopeAllowsControl(p.Scope) {
			row["read_only"] = true // only the cable changes that
		}
		hubs = append(hubs, row)
	}
	out := map[string]any{"name": a.hubSelfNameLocked(), "address": a.ownHost(), "phones": phones, "hubs": hubs,
		"may_allow": a.agentConn.Load()}
	if v := a.hubInvite; v != nil && a.now().Before(v.until) {
		out["allowed"] = map[string]any{"address": v.host, "expires_in_ms": v.until.Sub(a.now()).Milliseconds()}
	}
	return out
}

// spendChangeLocked counts one change by an AI against the hourly limits it
// shares with phone_connections. The caller holds a.mu.
func (a *App) spendChangeLocked(caller rpcCaller) (wait time.Duration) {
	now := a.now()
	if wait = a.changesBlockedLocked(caller, now); wait <= 0 {
		a.agentTries = append(a.agentTries, agentTry{clientID: caller.ClientID, at: now, change: true})
	}
	return wait
}

func (a *App) allowHub(host string, caller rpcCaller) (map[string]any, time.Duration, *phoneError) {
	if host == a.ownHost() || host == a.trialHost() {
		return nil, 0, &phoneError{outcomeNotSent, "invalid_args", "address is this phone's own. Give the hub's."}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.clientGoneLocked(caller) {
		return nil, 0, &phoneError{outcomeNotSent, "revoked", errAccessRevoked.Error()}
	}
	if wait := a.spendChangeLocked(caller); wait > 0 {
		return nil, wait, nil
	}
	a.hubInvite = &hubInvite{host: host, by: caller, until: a.now().Add(hubInviteTTL)}
	log.Printf("[Hub] an AI lets one hub in for %s", hubInviteTTL)
	return map[string]any{"allowed": host, "address": a.ownHost(), "expires_in_ms": hubInviteTTL.Milliseconds(),
		"next": "On the hub, over your connection to it, call add with this phone's address and a name."}, 0, nil
}

func (a *App) addPhone(ctx context.Context, name, host string, caller rpcCaller) (map[string]any, time.Duration, *phoneError) {
	if host == a.ownHost() || host == a.trialHost() {
		return nil, 0, &phoneError{outcomeNotSent, "invalid_args", "address is the hub's own. Give the other phone's."}
	}
	a.mu.Lock()
	self, taken, known := a.hubSelfNameLocked(), false, false
	if a.state.Hub != nil {
		for _, r := range a.state.Hub.Remotes {
			known = known || r.Name == name && r.Host == host
			taken = taken || (r.Name == name) != (r.Host == host)
		}
	}
	gone := a.clientGoneLocked(caller)
	a.mu.Unlock()
	switch {
	case gone:
		return nil, 0, &phoneError{outcomeNotSent, "revoked", errAccessRevoked.Error()}
	case strings.HasPrefix(self, "mp"):
		return nil, 0, &phoneError{outcomeNotSent, "hub_is_main_phone", self + " is a main phone."}
	case taken || name == self:
		return nil, 0, &phoneError{outcomeNotSent, "hub_name_taken", "The hub already uses that name or address."}
	}
	a.mu.Lock()
	wait := a.spendChangeLocked(caller)
	a.mu.Unlock()
	if wait > 0 {
		return nil, wait, nil
	}
	if pe := a.askPhone(ctx, "join", name, self, host); pe != nil {
		return nil, 0, pe
	}
	if !known {
		if _, code := a.addRemote(name, host, "", false); code != "" {
			// The phone lets this hub in already, but nothing here can use it.
			a.askToLeave(name, self, host)
			if code == "persist_failed" {
				return nil, 0, &phoneError{outcomeNotSent, "setting_not_saved", "This hub could not write the phone down."}
			}
			return nil, 0, &phoneError{outcomeNotSent, "hub_name_taken", "The hub already uses that name or address."}
		}
		a.activity.add(activityEntry{Kind: activityPhoneAdded, ClientName: name, By: caller.displayName()})
		a.tellConnection("phone_added", "", name, caller)
	}
	return map[string]any{"added": name, "next": "Pass device: \"" + name + "\" to use it. phone_list shows it."}, 0, nil
}

// removePhone takes the phone off this hub, and asks it to forget the hub.
// Either side may refuse for a tie the owner made; then both keep it.
func (a *App) removePhone(ctx context.Context, name string, caller rpcCaller) (map[string]any, time.Duration, *phoneError) {
	var r *hubRemote
	a.mu.Lock()
	self := a.hubSelfNameLocked()
	if a.state.Hub != nil {
		if i := slices.IndexFunc(a.state.Hub.Remotes, func(r hubRemote) bool { return r.Name == name }); i >= 0 {
			cp := a.state.Hub.Remotes[i]
			r = &cp
		}
	}
	may := r != nil && (r.ByAI || a.agentConn.Load())
	var wait time.Duration
	if may {
		wait = a.spendChangeLocked(caller)
	}
	a.mu.Unlock()
	switch {
	case r == nil:
		return nil, 0, &phoneError{outcomeNotSent, "hub_phone_unknown", "This hub has no phone with that name."}
	case !may:
		return nil, 0, &phoneError{outcomeNotSent, "hub_tied_by_owner", "The owner added " + name + " over the cable, and does not let AIs connect others on this hub."}
	case wait > 0:
		return nil, wait, nil
	}
	// What AIs saved there is taken back while the hub can still reach it.
	no := a.askPhone(ctx, "leave", name, self, r.Host)
	if no != nil && no.Code == "hub_tied_by_owner" {
		return nil, 0, no
	}
	left := no == nil
	removed, err := a.removeRemote(name)
	if err != nil {
		return nil, 0, &phoneError{outcomeUnknown, "setting_not_saved", "This hub could not write that down."}
	}
	if removed {
		a.activity.add(activityEntry{Kind: activityPhoneRemoved, ClientName: name, By: caller.displayName()})
		a.tellConnection("phone_removed", "", name, caller)
	}
	out := map[string]any{"removed": name, "hub_forgotten_there": left}
	if !left {
		out["next"] = "The phone could not be reached, so it still accepts this hub. End that over your connection to it: phone_connections revoke with the hub's client_id from its phone_hub info."
	}
	return out, 0, nil
}

func (a *App) askToLeave(name, self, host string) {
	ctx, cancel := context.WithTimeout(context.Background(), hubJoinTimeout)
	defer cancel()
	if a.askPhone(ctx, "leave", name, self, host) != nil {
		log.Printf("[Hub] a phone still accepts this hub")
	}
}

// askPhone sends act to the phone at host and checks that this very phone
// answered this very request.
func (a *App) askPhone(ctx context.Context, act, name, self, host string) *phoneError {
	a.hub.mu.Lock()
	key := a.hub.key
	a.hub.mu.Unlock()
	if key == nil {
		return &phoneError{outcomeNotSent, "hub_unavailable", "This phone has no relay identity yet."}
	}
	ask := hubJoinClaims{V: 1, Act: act, Key: a.hubPublicKey(), Host: a.ownHost(), Aud: host, Name: self, Self: name, TS: a.now().UnixMilli(), Nonce: randomB64(18)}
	body, _ := json.Marshal(signHub(key, hubJoinContext, ask))
	ctx, cancel := context.WithTimeout(ctx, hubJoinTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.hubURLFor(host)+hubJoinPath, bytes.NewReader(body))
	if err != nil {
		return &phoneError{outcomeNotSent, "invalid_args", "That address cannot be used."}
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := a.hubClient.Do(req)
	if err != nil {
		return &phoneError{outcomeUnknown, "device_unreachable", "No answer from the phone at that address."}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxHubJoinBody))
	if res.StatusCode != http.StatusOK {
		var no struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &no)
		if no.Error == "hub_clock" {
			return &phoneError{outcomeNotSent, "device_error", "The clocks of the two phones differ by more than " + strconv.Itoa(int(hubClockSkew.Minutes())) + " minutes. Set both to automatic time."}
		}
		if no.Error == "hub_tied_by_owner" {
			return &phoneError{outcomeNotSent, "hub_tied_by_owner", "The owner tied " + name + " to this hub over the cable, and does not let AIs connect others on " + name + "."}
		}
		if res.StatusCode == http.StatusNotFound {
			return &phoneError{outcomeNotSent, "device_error", "That phone needs SecondPhone 0.4.12 or newer."}
		}
		return &phoneError{outcomeNotSent, "hub_not_allowed", "The phone at that address does not expect this hub."}
	}
	var got hubJoinedClaims
	if !openHubSigned(raw, hubJoinedContext, &got, func() (string, string) { return got.Key, got.Host }) ||
		got.V != 1 || got.Act != act || got.Host != host || got.Hub != ask.Host || got.Nonce != ask.Nonce {
		return &phoneError{outcomeUnknown, "hub_join_failed", "The answer was not signed by the phone at that address."}
	}
	return nil
}

// handleHubJoin answers a hub on the phone it wants to reach. Anyone can post
// here, so every refusal but a wrong clock reads the same, except to a hub
// that has proved to be one of the phone's own.
func (a *App) handleHubJoin(w http.ResponseWriter, r *http.Request) {
	refuse := func(code string) { writeJSON(w, http.StatusForbidden, map[string]any{"error": code}) }
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	body, err := readBody(w, r, maxHubJoinBody, a.bodyTimeout)
	var c hubJoinClaims
	if err != nil || !openHubSigned(body, hubJoinContext, &c, func() (string, string) { return c.Key, c.Host }) || c.V != 1 {
		refuse("hub_not_allowed")
		return
	}
	own := a.ownHost()
	if base := servedBase(r.Context()); base != "" {
		own = strings.TrimPrefix(base, "https://")
	}
	a.hub.mu.Lock()
	key := a.hub.key
	a.hub.mu.Unlock()
	if key == nil || own == "" || c.Aud != own || c.Key == a.hubPublicKey() || !hubNamePattern.MatchString(c.Name) || !hubNamePattern.MatchString(c.Self) {
		refuse("hub_not_allowed")
		return
	}
	// Known to be a hub that has something to do here before it learns or
	// takes up anything.
	a.mu.Lock()
	expected := a.hubPinnedLocked(hubKeyID(c.Key))
	if c.Act == "join" {
		expected = a.invitedLocked(c.Host)
	}
	a.mu.Unlock()
	if !expected {
		refuse("hub_not_allowed")
		return
	}
	now := a.now()
	if d := now.Sub(time.UnixMilli(c.TS)); d > hubClockSkew || d < -hubClockSkew {
		refuse("hub_clock")
		return
	}
	if n := len(c.Nonce); n < 16 || n > 64 || !a.useHubNonce(c.Nonce, now) {
		refuse("hub_not_allowed")
		return
	}
	switch c.Act {
	case "join":
		if !a.pinInvited(c) {
			refuse("hub_not_allowed")
			return
		}
	case "here":
		// The signed answer is all it wants.
	case "leave":
		a.mu.Lock()
		byOwner := slices.ContainsFunc(a.state.HubPins, func(p hubPin) bool { return p.Key == c.Key && p.AddedBy == nil })
		a.mu.Unlock()
		if byOwner && !a.agentConn.Load() {
			refuse("hub_tied_by_owner")
			return
		}
		if _, name, err := a.unpinHubBy(hubKeyID(c.Key), c.Name+" (hub)"); err != nil {
			refuse("hub_not_allowed")
			return
		} else {
			a.tellConnection("hub_left", hubKeyID(c.Key), name, rpcCaller{})
		}
	default:
		refuse("hub_not_allowed")
		return
	}
	writeJSON(w, http.StatusOK, signHub(key, hubJoinedContext, hubJoinedClaims{V: 1, Act: c.Act, Key: a.hubPublicKey(), Host: own, Hub: c.Host, Nonce: c.Nonce}))
}

// invitedLocked reports whether an AI that still has its access lets the hub
// at host in now. The caller holds a.mu.
func (a *App) invitedLocked(host string) bool {
	v := a.hubInvite
	return v != nil && !a.isPaused() && a.agentConn.Load() && a.now().Before(v.until) && !a.clientGoneLocked(v.by) &&
		subtle.ConstantTimeCompare([]byte(v.host), []byte(host)) == 1
}

// pinInvited accepts the hub that signed c. The invite stays until it runs
// out, so that a hub whose answer was lost can ask again. A hub that is pinned
// already keeps what its pin says, a read-only one too.
func (a *App) pinInvited(c hubJoinClaims) bool {
	a.mu.Lock()
	if !a.invitedLocked(c.Host) {
		a.mu.Unlock()
		return false
	}
	if a.hubPinnedLocked(hubKeyID(c.Key)) {
		a.mu.Unlock()
		return true
	}
	by := a.hubInvite.by
	pins, hub := a.state.HubPins, a.state.Hub
	// A name is only a label here: a second hub with the same one gets a number.
	name := c.Name
	for n := 2; slices.ContainsFunc(pins, func(p hubPin) bool { return p.Name == name }); n++ {
		tail := "-" + strconv.Itoa(n)
		name = c.Name[:min(len(c.Name), 16-len(tail))] + tail
	}
	scope := scopeFull
	if slices.Contains(a.state.ReadOnlyHubs, c.Key) {
		scope = scopeRead
	}
	pin := hubPin{Name: name, Key: c.Key, Host: c.Host, Scope: scope, PinnedAt: a.now().Unix(), AddedBy: &approver{ClientID: by.ClientID, Name: by.displayName()}}
	a.state.HubPins = append(slices.Clone(pins), pin)
	if hub == nil || hub.Name == "" {
		next := hubState{Name: c.Self}
		if hub != nil {
			next.Remotes = hub.Remotes
		}
		a.state.Hub = &next
	}
	err := a.saveStateLocked()
	if err != nil {
		a.state.HubPins, a.state.Hub = pins, hub
	}
	a.mu.Unlock()
	if err != nil {
		return false
	}
	log.Printf("[Hub] a hub was let in by an AI")
	a.activity.add(activityEntry{Kind: activityHubJoined, ClientID: hubKeyID(c.Key), ClientName: name, By: by.displayName()})
	a.tellConnection("hub_joined", hubKeyID(c.Key), name, by)
	return true
}

// pinGoneLocked settles what a pin leaves behind when it is taken off, by
// whomever: an open invite would let the hub straight back in, and a hub that
// could only read must not come back with more. The hub may have been invited
// at another relay than it was pinned at, so the label counts. The caller
// holds a.mu and saves.
func (a *App) pinGoneLocked(p hubPin) {
	if v := a.hubInvite; v != nil && samePhoneHost(v.host, p.Host) {
		a.hubInvite = nil
	}
	if !scopeAllowsControl(p.Scope) && !slices.Contains(a.state.ReadOnlyHubs, p.Key) {
		a.state.ReadOnlyHubs = append(slices.Clone(a.state.ReadOnlyHubs), p.Key)
	}
}

// dropHubsAddedByLocked ends the access of the hubs that gone let in. The
// caller holds a.mu and saves.
func (a *App) dropHubsAddedByLocked(gone controlClient) {
	if v := a.hubInvite; v != nil && v.by.ClientID == gone.ClientID {
		a.hubInvite = nil
	}
	var rows []controlClient
	a.state.HubPins = slices.DeleteFunc(slices.Clone(a.state.HubPins), func(p hubPin) bool {
		if p.AddedBy == nil || p.AddedBy.ClientID != gone.ClientID {
			return false
		}
		a.pinGoneLocked(p)
		row := hubClientRow(p)
		row.by, row.with = gone.by, p.AddedBy
		rows = append(rows, row)
		return true
	})
	for _, row := range rows {
		a.beginRevokeLocked(row)
		a.cancelRuns(row.ClientID)
		if a.lease != nil {
			a.lease.clearHub(row.ClientID)
		}
	}
}
