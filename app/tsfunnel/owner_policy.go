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
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// An owner policy lets the phone approve a client without the pairing code.
// Nothing here is on by default. The owner first pins the public key of their
// own computer, which takes the pairing code from the phone screen. After that
// the phone accepts policies signed with that key, and applies them on its
// own: the computer does not have to be reachable when a client connects.
//
// A policy approves a client in two cases only. With reconnect, a client that
// still holds a token may authorize again. Otherwise the client must have
// registered through the owner link, whose key only the owner hands out, and
// match an allow rule. A name and a redirect host alone are never enough:
// anyone can register under any name, and anyone with an account on a
// platform can make that platform's redirect address appear.
const (
	ownerPolicyContext = "secondphone/owner-policy/v1\n"
	ownerPolicyMaxLife = 400 * 24 * time.Hour
	maxOwnerBody       = 16 << 10
	maxAllowRules      = 50
	maxRuleHosts       = 10
)

type ownerState struct {
	// Key is the pinned Ed25519 public key, base64url.
	Key string `json:"key"`
	// Pin names this pinning. A policy must carry it, so one signed for
	// another phone, or for an earlier pinning, is refused.
	Pin string `json:"pin"`
	// PinnedAt is when the key was pinned, in Unix milliseconds.
	PinnedAt int64        `json:"pinned_at,omitempty"`
	Policy   *ownerPolicy `json:"policy,omitempty"`
}

// controlOwner is what the app shows about the pinned key. The start of the
// pin is enough to compare with what the owner's computer printed.
type controlOwner struct {
	PinPrefix     string `json:"pin_prefix"`
	PinnedAt      int64  `json:"pinned_at"`
	PolicySerial  int64  `json:"policy_serial,omitempty"`
	PolicyExpires int64  `json:"policy_expires,omitempty"` // Unix seconds
	AutoApprove   bool   `json:"auto_approve"`
}

const ownerPinPrefixLen = 8

// controlOwnerLocked describes the pinned key, or returns nil when there is
// none. The caller holds a.mu.
func (a *App) controlOwnerLocked() *controlOwner {
	o := a.state.Owner
	if o == nil {
		return nil
	}
	out := &controlOwner{PinPrefix: o.Pin[:min(len(o.Pin), ownerPinPrefixLen)], PinnedAt: o.PinnedAt}
	if o.Policy != nil {
		out.PolicySerial, out.PolicyExpires, out.AutoApprove = o.Policy.Serial, o.Policy.Expires, o.Policy.AutoApprove
	}
	return out
}

// unpinOwner forgets the pinned key and its policy, and withdraws codes the
// policy handed out that nobody exchanged yet. Clients keep their tokens.
func (a *App) unpinOwner() (removed bool, err error) {
	a.mu.Lock()
	removed = a.state.Owner != nil
	if removed {
		a.state.Owner = nil
		for code, rec := range a.authCodes {
			if rec.ByPolicy {
				delete(a.authCodes, code)
			}
		}
		err = a.saveStateLocked()
	}
	a.mu.Unlock()
	if removed {
		a.recordEvent(activityOwnerKeyRemoved, "", "", "", "")
	}
	return removed, err
}

type ownerPolicy struct {
	Pin         string      `json:"pin"`
	Serial      int64       `json:"serial"`
	Expires     int64       `json:"expires"` // Unix seconds
	AutoApprove bool        `json:"autoApprove"`
	Reconnect   bool        `json:"reconnect,omitempty"`
	LinkHash    string      `json:"linkHash,omitempty"` // hex SHA-256 of the link key
	Allow       []allowRule `json:"allow,omitempty"`
}

type allowRule struct {
	Name          string   `json:"name"`
	RedirectHosts []string `json:"redirectHosts"`
	ReadOnly      bool     `json:"readOnly,omitempty"`
}

var (
	ownerLinkPath      = regexp.MustCompile(`^/k/([A-Za-z0-9_-]{20,64})(/.*)$`)
	ownerLinkWellKnown = regexp.MustCompile(`^(/\.well-known/[a-z-]+)/k/([A-Za-z0-9_-]{20,64})(?:/mcp)?$`)
	hexSHA256          = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type ownerLinkKey struct{}

// withOwnerLink takes the owner link key out of the path. Every key is served
// alike; only a policy knows which one is right. The request that comes back
// no longer carries the key in its path, so it cannot reach the log.
func withOwnerLink(r *http.Request) *http.Request {
	path, key := r.URL.Path, ""
	if m := ownerLinkPath.FindStringSubmatch(path); m != nil {
		key, path = m[1], m[2]
	} else if m := ownerLinkWellKnown.FindStringSubmatch(path); m != nil {
		path, key = m[1], m[2]
	} else {
		return r
	}
	r = r.Clone(context.WithValue(r.Context(), ownerLinkKey{}, key))
	r.URL.Path = path
	return r
}

func ownerLink(r *http.Request) string {
	key, _ := r.Context().Value(ownerLinkKey{}).(string)
	return key
}

// issuer is the address a client was given: the base, or the base under the
// owner link it came through.
func (a *App) issuer(r *http.Request) string {
	if key := ownerLink(r); key != "" {
		return a.baseURL(r) + "/k/" + key
	}
	return a.baseURL(r)
}

func linkHashOf(key string) string {
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func ownerRefused(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]any{"error": code})
}

func ownerBody(a *App, w http.ResponseWriter, r *http.Request, into any) bool {
	if r.Method != http.MethodPost {
		ownerRefused(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return false
	}
	if a.isPaused() {
		ownerRefused(w, http.StatusServiceUnavailable, "paused")
		return false
	}
	raw, err := readBody(w, r, maxOwnerBody, a.bodyTimeout)
	if err != nil {
		ownerRefused(w, bodyErrorStatus(err), "invalid_request")
		return false
	}
	if json.Unmarshal(raw, into) != nil {
		ownerRefused(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	return true
}

// handleOwnerKey pins the owner's public key. It takes the pairing code, so
// only someone the owner opened a pairing window for can do it, and wrong
// codes count toward the same lockout as on the consent page.
func (a *App) handleOwnerKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key  string `json:"key"`
		Code string `json:"pairing_code"`
	}
	if !ownerBody(a, w, r, &req) {
		return
	}
	if pub, err := base64.RawURLEncoding.DecodeString(req.Key); err != nil || len(pub) != ed25519.PublicKeySize {
		ownerRefused(w, http.StatusBadRequest, "invalid_key")
		return
	}
	gen := a.authGen.Load()
	switch res, wait := a.checkPairingCode(req.Code); res {
	case pairingOK:
	case pairingLocked:
		if wait > 0 {
			w.Header().Set("Retry-After", "60")
		}
		ownerRefused(w, http.StatusTooManyRequests, "pairing_locked")
		return
	case pairingUnavailable:
		ownerRefused(w, http.StatusServiceUnavailable, "pairing_unavailable")
		return
	default:
		ownerRefused(w, http.StatusUnauthorized, "pairing_mismatch")
		return
	}
	pin := randomB64(18)
	var saveErr error
	if !a.unlessRevoked(gen, func() {
		a.mu.Lock()
		a.state.Owner = &ownerState{Key: req.Key, Pin: pin, PinnedAt: a.now().UnixMilli()}
		saveErr = a.saveStateLocked()
		a.mu.Unlock()
		a.recordEvent(activityOwnerKeySet, "", "", "", "")
	}) {
		ownerRefused(w, http.StatusUnauthorized, "pairing_mismatch")
		return
	}
	if saveErr != nil {
		log.Printf("[Owner] The owner key was pinned but could not be saved: %v", saveErr)
	}
	log.Printf("[Owner] Owner key pinned")
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"pin": pin})
}

// validOwnerPolicy checks the form of a policy, not who signed it.
func validOwnerPolicy(p ownerPolicy, now time.Time) bool {
	if p.Serial <= 0 || p.Expires <= now.Unix() || p.Expires > now.Add(ownerPolicyMaxLife).Unix() ||
		p.LinkHash != "" && !hexSHA256.MatchString(p.LinkHash) || len(p.Allow) > maxAllowRules {
		return false
	}
	for _, rule := range p.Allow {
		if rule.Name == "" || len(rule.Name) > 200 || len(rule.RedirectHosts) == 0 || len(rule.RedirectHosts) > maxRuleHosts {
			return false
		}
		for _, h := range rule.RedirectHosts {
			if h == "" || len(h) > 253 {
				return false
			}
		}
	}
	return true
}

// handleOwnerPolicy stores a policy signed with the pinned key. Every refusal
// looks the same, so the answer does not say whether a key is pinned.
func (a *App) handleOwnerPolicy(w http.ResponseWriter, r *http.Request) {
	var env struct {
		Policy    string `json:"policy"`
		Signature string `json:"signature"`
	}
	if !ownerBody(a, w, r, &env) {
		return
	}
	gen := a.authGen.Load()
	a.mu.Lock()
	var pinned ownerState
	if a.state.Owner != nil {
		pinned = *a.state.Owner
	}
	a.mu.Unlock()
	pub, _ := base64.RawURLEncoding.DecodeString(pinned.Key)
	sig, _ := base64.RawURLEncoding.DecodeString(env.Signature)
	raw, err := base64.RawURLEncoding.DecodeString(env.Policy)
	var p ownerPolicy
	ok := len(pub) == ed25519.PublicKeySize && err == nil &&
		ed25519.Verify(pub, []byte(ownerPolicyContext+env.Policy), sig)
	if ok {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		ok = dec.Decode(&p) == nil && !dec.More() && validOwnerPolicy(p, a.now()) &&
			subtle.ConstantTimeCompare([]byte(p.Pin), []byte(pinned.Pin)) == 1
	}
	stored := false
	if ok {
		a.unlessRevoked(gen, func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			cur := a.state.Owner
			if cur == nil || cur.Pin != p.Pin || cur.Policy != nil && cur.Policy.Serial >= p.Serial {
				return
			}
			cur.Policy = &p
			if err := a.saveStateLocked(); err != nil {
				log.Printf("[Owner] The owner policy could not be saved: %v", err)
			}
			stored = true
		})
	}
	if !stored {
		ownerRefused(w, http.StatusForbidden, "invalid_policy")
		return
	}
	detail := "off"
	if p.AutoApprove {
		detail = "on"
	}
	a.recordEvent(activityOwnerPolicySet, "", "", "", detail)
	log.Printf("[Owner] Owner policy stored (auto approval %s, rules=%d)", detail, len(p.Allow))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ownerDecision says whether the owner's policy approves this authorization
// request, and with which scope. requested is the normalized scope.
func (a *App) ownerDecision(client OAuthClient, redirectURI, requested string) (granted string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.Owner == nil || a.state.Owner.Policy == nil {
		return "", false
	}
	p := a.state.Owner.Policy
	if !p.AutoApprove || p.Expires <= a.now().Unix() {
		return "", false
	}
	if p.Reconnect {
		// The scope never grows past what the owner gave this client by hand.
		held, control := false, false
		nowMS := a.now().UnixMilli()
		for _, t := range a.state.Tokens {
			if t.ClientID == client.ClientID && (t.ExpiresAt > nowMS || t.RefreshExpiresAt > nowMS) {
				held = true
				control = control || scopeAllowsControl(t.Scope)
			}
		}
		if held {
			if !control {
				return scopeRead, true
			}
			return requested, true
		}
	}
	if p.LinkHash == "" || subtle.ConstantTimeCompare([]byte(client.LinkHash), []byte(p.LinkHash)) != 1 {
		return "", false
	}
	u, err := url.Parse(redirectURI)
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	for _, rule := range p.Allow {
		if rule.Name != client.ClientName {
			continue
		}
		for _, h := range rule.RedirectHosts {
			if strings.ToLower(h) == host {
				if rule.ReadOnly {
					return scopeRead, true
				}
				return requested, true
			}
		}
	}
	return "", false
}

// ownerPolicyActive reports whether a policy is switched on, which is when a
// request it does not approve is worth a line in the activity log.
func (a *App) ownerPolicyActive() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	o := a.state.Owner
	return o != nil && o.Policy != nil && o.Policy.AutoApprove && o.Policy.Expires > a.now().Unix()
}
