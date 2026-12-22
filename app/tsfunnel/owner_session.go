package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

func codeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------- owner sessions

const (
	ownerCookieName       = "secondphone_owner"
	legacyOwnerCookieName = "droidpod_owner"
	ownerSessionTTL       = 30 * 24 * time.Hour
	maxOwnerSessions      = 10
	ownerCSRFTTL          = 2 * time.Hour
	ownerSessionPrefix    = "os_"
)

// OwnerSessionRecord is one browser the owner signed in with: by entering
// the pairing code on a consent page or an approval page. Times are Unix ms.
type OwnerSessionRecord struct {
	CreatedAt  int64  `json:"created_at"`
	LastUsedAt int64  `json:"last_used_at"`
	ExpiresAt  int64  `json:"expires_at"`
	Label      string `json:"label,omitempty"`
}

// purgeOwnerSessionsLocked drops expired sessions and keeps the newest
// maxOwnerSessions. The caller holds a.mu.
func (a *App) purgeOwnerSessionsLocked(now time.Time) {
	ms := now.UnixMilli()
	for k, s := range a.state.OwnerSessions {
		if ms >= s.ExpiresAt {
			delete(a.state.OwnerSessions, k)
		}
	}
	if len(a.state.OwnerSessions) <= maxOwnerSessions {
		return
	}
	keys := make([]string, 0, len(a.state.OwnerSessions))
	for k := range a.state.OwnerSessions {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		si, sj := a.state.OwnerSessions[keys[i]], a.state.OwnerSessions[keys[j]]
		if si.CreatedAt != sj.CreatedAt {
			return si.CreatedAt < sj.CreatedAt
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys[:len(keys)-maxOwnerSessions] {
		delete(a.state.OwnerSessions, k)
	}
}

// requestIsHTTPS reports whether the browser reached us over HTTPS, so the
// cookie can be marked Secure. The public listener (Funnel or tailnet) only
// ever serves HTTPS, so its public base decides; limitListener hides the
// *tls.Conn from net/http (r.TLS stays nil), which is why the connection is
// also marked in its context (connIsTLS). Only a plain-HTTP test server with
// no public base gets a cookie without Secure.
func (a *App) requestIsHTTPS(r *http.Request) bool {
	if strings.HasPrefix(a.publicBase, "https://") || r.TLS != nil || connIsTLS(r.Context()) {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// unlessRevoked runs fn, the part of an approval that gives access, unless
// Revoke All ran since the caller read gen from authGen, which it does before
// it checks the client or the pairing code. Revoke All takes ownerGate
// exclusively, so it comes either before fn, which then does not run, or after
// it, and then takes away what fn gave.
func (a *App) unlessRevoked(gen uint64, fn func()) bool {
	a.ownerGate.RLock()
	defer a.ownerGate.RUnlock()
	if gen != a.authGen.Load() {
		return false
	}
	fn()
	return true
}

// issueOwnerSession starts an owner session and sets its cookie on w. It is
// called only after the pairing code was checked, and on a consent page only
// when the owner ticked remember_owner. The caller runs it in unlessRevoked,
// so a racing Revoke All cannot be outlived by a newly minted session.
func (a *App) issueOwnerSession(w http.ResponseWriter, r *http.Request, label string) {
	if a.isPaused() {
		return
	}
	raw := ownerSessionPrefix + randomB64(32)
	now := a.now()
	a.mu.Lock()
	a.state.OwnerSessions[tokenHash(raw)] = OwnerSessionRecord{
		CreatedAt:  now.UnixMilli(),
		LastUsedAt: now.UnixMilli(),
		ExpiresAt:  now.Add(ownerSessionTTL).UnixMilli(),
		Label:      clipRunes(label, 64),
	}
	a.purgeOwnerSessionsLocked(now)
	_ = a.saveStateLocked()
	a.mu.Unlock()
	a.recordEvent(activityOwnerSignedIn, "", "", "", "")
	http.SetCookie(w, &http.Cookie{
		Name:     ownerCookieName,
		Value:    raw,
		Path:     "/",
		MaxAge:   int(ownerSessionTTL / time.Second),
		HttpOnly: true,
		Secure:   a.requestIsHTTPS(r),
		SameSite: http.SameSiteStrictMode,
	})
}

// ownerSession returns the hash of the owner session the request carries,
// or "" when it has none that is valid. Only a POST notes the session's last
// use (in memory, between saves; it is only shown, never checked): a GET
// changes nothing.
func (a *App) ownerSession(r *http.Request) string {
	c, err := r.Cookie(ownerCookieName)
	if err == http.ErrNoCookie {
		// Only previously issued, unexpired sessions can match this cookie.
		c, err = r.Cookie(legacyOwnerCookieName)
	}
	if err != nil || !strings.HasPrefix(c.Value, ownerSessionPrefix) || len(c.Value) > 128 {
		return ""
	}
	key := tokenHash(c.Value)
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.state.OwnerSessions[key]
	if !ok || now.UnixMilli() >= s.ExpiresAt {
		return ""
	}
	if r.Method == http.MethodPost {
		s.LastUsedAt = now.UnixMilli()
		a.state.OwnerSessions[key] = s
	}
	return key
}

// ownerSessionValidLocked reports whether the session key is still signed
// in. The caller holds a.mu.
func (a *App) ownerSessionValidLocked(key string) bool {
	if key == "" {
		return false
	}
	s, ok := a.state.OwnerSessions[key]
	return ok && a.now().UnixMilli() < s.ExpiresAt
}

// errOwnerSignedOut refuses an owner form whose session ended (sign-out,
// Revoke All, expiry) while the form was on its way.
var errOwnerSignedOut = errors.New("the owner session has ended")

// asOwner runs fn, a change an owner page asked for, only while session is
// still signed in. The check and the change happen under ownerGate, which
// Revoke All takes exclusively, so a form whose body was still arriving when
// the owner tapped Revoke All changes nothing.
func (a *App) asOwner(session string, fn func() error) error {
	a.ownerGate.RLock()
	defer a.ownerGate.RUnlock()
	a.mu.Lock()
	ok := a.ownerSessionValidLocked(session)
	a.mu.Unlock()
	if !ok {
		return errOwnerSignedOut
	}
	return fn()
}

func (a *App) clearOwnerCookie(w http.ResponseWriter, r *http.Request) {
	for _, name := range []string{ownerCookieName, legacyOwnerCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name: name, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: a.requestIsHTTPS(r), SameSite: http.SameSiteStrictMode,
		})
	}
}

// endOwnerSessions signs out one session (key) or, with key "", all of them.
func (a *App) endOwnerSessions(key string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	if key == "" {
		n = len(a.state.OwnerSessions)
		a.state.OwnerSessions = make(map[string]OwnerSessionRecord)
	} else if _, ok := a.state.OwnerSessions[key]; ok {
		delete(a.state.OwnerSessions, key)
		n = 1
	}
	_ = a.saveStateLocked()
	return n
}

// ownerSessionCount counts the sessions still signed in. It changes nothing.
func (a *App) ownerSessionCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ownerSessionCountLocked()
}

func (a *App) ownerSessionCountLocked() int {
	ms := a.now().UnixMilli()
	n := 0
	for _, s := range a.state.OwnerSessions {
		if ms < s.ExpiresAt {
			n++
		}
	}
	return n
}

// csrfToken is a per-page token bound to one owner session: a timestamp, a
// nonce and an HMAC over both and the session, under a key that lives as
// long as this process. A form from another session, an old page or another
// run of tsfunnel is refused.
func (a *App) csrfToken(session string) string {
	ts := strconv.FormatInt(a.now().Unix(), 10)
	nonce := randomB64(12)
	return ts + "." + nonce + "." + a.csrfMAC(session, ts, nonce)
}

func (a *App) csrfMAC(session, ts, nonce string) string {
	m := hmac.New(sha256.New, a.csrfKey)
	m.Write([]byte(session + "|" + ts + "|" + nonce))
	return hex.EncodeToString(m.Sum(nil))
}

func (a *App) checkCSRF(session, token string) bool {
	if session == "" {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	ts, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false
	}
	age := a.now().Sub(time.Unix(ts, 0))
	if age < -time.Minute || age > ownerCSRFTTL {
		return false
	}
	want := a.csrfMAC(session, parts[0], parts[1])
	return subtle.ConstantTimeCompare([]byte(want), []byte(parts[2])) == 1
}
