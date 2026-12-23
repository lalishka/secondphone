package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"
	"time"
)

func codeHash(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------- owner sessions

const (
	ownerCookieName    = "secondphone_owner"
	ownerSessionTTL    = 30 * 24 * time.Hour
	maxOwnerSessions   = 10
	ownerSessionPrefix = "os_"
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
// cookie can be marked Secure. The public listener only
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
