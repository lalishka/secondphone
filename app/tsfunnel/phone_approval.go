package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// One-tap approval on the phone, the alternative to typing the 6-digit code.
//
// The consent page's "Approve on the phone" button parks the request here and
// shows two digits in the browser. The app shows the request with three
// two-digit numbers; the owner taps the one the browser shows. The rules,
// and why each is there, are in docs/security.md ("One-tap approval"):
//
//   - A request is taken only while the owner's pairing window is open (the
//     owner tapped Connect a new AI, which shows the code for 10 minutes), or
//     the one a connected AI opened, if the owner lets it (connections.go),
//     and the window must still be open when the owner answers.
//   - One request waits at a time. A second one while one waits means
//     someone else may be racing the owner, so both are dropped and only the
//     6-digit code works for phoneApprovalCooldown.
//   - A wrong number declines the request and counts as a wrong code.
//   - The answer is given in SecondPhone's own screen, which the
//     accessibility service refuses to tap or capture for a remote AI unless
//     the owner opened that screen to AIs (Prefs.ownScreenOpen), through the
//     loopback control API sealed with the per-launch secret.
//   - The browser holds a secret wait id; the app only sees a separate ref.

const (
	phoneApprovalTTL      = 3 * time.Minute
	phoneApprovalCooldown = 10 * time.Minute
	phoneApprovalRefresh  = 3 // seconds between the waiting page's reloads
)

const (
	phoneApprovalPending  = "pending"
	phoneApprovalApproved = "approved"
	phoneApprovalDeclined = "declined"
)

type phoneApproval struct {
	waitID  string // the browser's bearer for /oauth/phone-wait
	ref     string // what the app answers with
	digits  string
	choices []string
	gen     uint64
	started time.Time
	d       consentData
	granted string
	expires time.Time
	status  string
	// bound: parked from the browser that claimed the USB arm (usb_approval.go).
	bound bool
	// by is the connected AI that approved it (connections.go), empty for the
	// owner; wrong counts the wrong numbers AIs gave for it.
	by    rpcCaller
	wrong int
}

// newPhoneApprovalDigits picks the browser's two digits and three distinct
// choices for the phone, the right one at a random place.
func newPhoneApprovalDigits() (string, []string) {
	pick := func(n int64) int {
		v, err := rand.Int(rand.Reader, big.NewInt(n))
		if err != nil {
			panic(err)
		}
		return int(v.Int64())
	}
	seen := map[int]bool{}
	var nums []int
	for len(nums) < 3 {
		n := 10 + pick(90)
		if !seen[n] {
			seen[n] = true
			nums = append(nums, n)
		}
	}
	choices := make([]string, 3)
	for i, n := range nums {
		choices[i] = string(rune('0'+n/10)) + string(rune('0'+n%10))
	}
	return choices[pick(3)], choices
}

// phoneWindowOpen reports whether the owner's pairing window is open.
func (a *App) phoneWindowOpen() bool {
	code, err := a.pairingCode()
	return err == nil && isSixDigits(code)
}

// windowCacheTTL is how long an answer about the pairing window is good for
// requests anyone can make.
const windowCacheTTL = time.Second

type windowCache struct {
	mu   sync.Mutex
	at   time.Time
	open bool
}

// phoneWindowOpenLately is phoneWindowOpen for registrations and consent
// pages: a burst of them asks the app once a second, not once each.
func (a *App) phoneWindowOpenLately() bool {
	a.window.mu.Lock()
	defer a.window.mu.Unlock()
	if age := a.now().Sub(a.window.at); a.window.at.IsZero() || age < 0 || age >= windowCacheTTL {
		a.window.open = a.connectWindowOpen()
		a.window.at = a.now()
	}
	return a.window.open
}

// livePhoneApprovalLocked drops a request that ran out. The caller holds a.mu.
func (a *App) livePhoneApprovalLocked() *phoneApproval {
	p := a.phoneApproval
	if p != nil && !a.now().Before(p.expires) {
		a.phoneApproval = nil
		return nil
	}
	return p
}

func (a *App) startPhoneApproval(w http.ResponseWriter, r *http.Request, cat *catalog, gen uint64, d consentData, granted string) {
	open := a.connectWindowOpen()
	now := a.now()
	a.mu.Lock()
	// The browser the computer on the cable armed for is known: the arm is
	// its window, and a stranger can neither contest nor lock it out.
	bound := a.usbBoundLocked(r)
	if !open && !bound {
		a.mu.Unlock()
		d.Error = cat.T("err_phone_no_window")
		renderConsent(w, http.StatusConflict, cat, d)
		return
	}
	if !bound && (a.pairFailures >= pairingHardLimit || now.Before(a.pairLockedUntil)) {
		wait := time.Duration(0)
		if a.pairFailures < pairingHardLimit {
			wait = a.pairLockedUntil.Sub(now)
		}
		a.mu.Unlock()
		d.Error = pairingLockMessage(w, cat, wait)
		renderConsent(w, http.StatusTooManyRequests, cat, d)
		return
	}
	if !bound && now.Before(a.phoneApprovalBlockedUntil) {
		a.mu.Unlock()
		d.Error = cat.T("err_phone_contested")
		renderConsent(w, http.StatusConflict, cat, d)
		return
	}
	if p := a.livePhoneApprovalLocked(); p != nil && p.status == phoneApprovalPending && (bound || p.bound) {
		if !bound {
			// The bound request stays; a stranger's does not crowd it out.
			a.mu.Unlock()
			d.Error = cat.T("err_phone_contested")
			renderConsent(w, http.StatusConflict, cat, d)
			return
		}
		// The bound request takes the place of whatever waited.
		a.phoneApproval = nil
	} else if p != nil && p.status == phoneApprovalPending {
		// Two requests in one window: the owner cannot tell which is theirs.
		a.phoneApproval = nil
		a.phoneApprovalBlockedUntil = now.Add(phoneApprovalCooldown)
		a.mu.Unlock()
		log.Printf("[OAuth] Phone approval contested; falling back to the pairing code (client=%s)", d.ClientID)
		d.Error = cat.T("err_phone_contested")
		renderConsent(w, http.StatusConflict, cat, d)
		return
	}
	digits, choices := newPhoneApprovalDigits()
	p := &phoneApproval{
		waitID: randomB64(24), ref: randomB64(12), digits: digits, choices: choices,
		gen: gen, started: now, d: d, granted: granted, expires: now.Add(phoneApprovalTTL), status: phoneApprovalPending,
		bound: bound,
	}
	a.phoneApproval = p
	a.mu.Unlock()
	log.Printf("[OAuth] Waiting for the owner's tap on the phone (client=%s)", d.ClientID)
	renderPhoneWait(w, http.StatusOK, cat, p)
}

// handlePhoneWait is the page the browser reloads while the owner decides.
func (a *App) handlePhoneWait(w http.ResponseWriter, r *http.Request) {
	cat := catalogForRequest(r)
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	if a.isPaused() {
		renderConsent(w, http.StatusServiceUnavailable, cat, consentData{Fatal: true, Error: cat.T("err_paused")})
		return
	}
	id := r.URL.Query().Get("id")
	a.mu.Lock()
	p := a.livePhoneApprovalLocked()
	if p == nil || id == "" || subtle.ConstantTimeCompare([]byte(id), []byte(p.waitID)) != 1 {
		a.mu.Unlock()
		renderConsent(w, http.StatusNotFound, cat, consentData{Fatal: true, Error: cat.T("err_phone_gone")})
		return
	}
	switch p.status {
	case phoneApprovalPending:
		a.mu.Unlock()
		renderPhoneWait(w, http.StatusOK, cat, p)
		return
	case phoneApprovalDeclined:
		a.phoneApproval = nil
		a.mu.Unlock()
		renderConsent(w, http.StatusForbidden, cat, consentData{Fatal: true, Error: cat.T("err_phone_declined")})
		return
	}
	// Approved: hand out one authorization code, once. An AI that lost its
	// access since lets nobody in any more.
	a.phoneApproval = nil
	gone := p.by.ClientID != "" && a.clientGoneLocked(p.by)
	a.mu.Unlock()
	if gone {
		renderConsent(w, http.StatusNotFound, cat, consentData{Fatal: true, Error: cat.T("err_phone_gone")})
		return
	}
	d := p.d
	u, err := url.Parse(d.RedirectURI)
	if err != nil {
		renderConsent(w, http.StatusBadRequest, cat, consentData{Fatal: true, Error: cat.T("err_redirect_invalid")})
		return
	}
	code := randomB64(24)
	if !a.unlessRevoked(p.gen, func() {
		a.mu.Lock()
		// Once more, now that the code is handed out: what it lets in goes
		// with the AI that approved it only if that AI is still here.
		if gone = p.by.ClientID != "" && (a.clientGoneLocked(p.by) || !a.agentConn.Load()); gone {
			a.mu.Unlock()
			return
		}
		a.markApproverLocked(d.ClientID, p.granted, p.by)
		a.authCodes[code] = AuthCodeRecord{
			ClientID:      d.ClientID,
			RedirectURI:   d.RedirectURI,
			CodeChallenge: d.CodeChallenge,
			Scope:         p.granted,
			ExpiresAt:     a.now().Add(authCodeTTL).UnixMilli(),
		}
		a.mu.Unlock()
		if p.by.ClientID == "" {
			a.recordPaired(d.ClientID, d.ClientName, p.granted)
		} else {
			a.logPaired(d.ClientID, d.ClientName, p.granted, p.by.displayName())
		}
	}) {
		renderConsent(w, http.StatusBadRequest, cat, consentData{Fatal: true, Error: cat.T("err_client_unregistered")})
		return
	}
	if gone {
		renderConsent(w, http.StatusNotFound, cat, consentData{Fatal: true, Error: cat.T("err_phone_gone")})
		return
	}
	if p.by.ClientID != "" {
		a.tellConnection("approved", d.ClientID, d.ClientName, p.by)
	}
	q := u.Query()
	q.Set("code", code)
	if d.State != "" {
		q.Set("state", d.State)
	}
	u.RawQuery = q.Encode()
	log.Printf("[OAuth] Approved client=%s on the phone", d.ClientID)
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func renderPhoneWait(w http.ResponseWriter, status int, cat *catalog, p *phoneApproval) {
	next := "/oauth/phone-wait?id=" + url.QueryEscape(p.waitID)
	w.Header().Set("Refresh", itoa(phoneApprovalRefresh)+";url="+next)
	var b strings.Builder
	b.WriteString(consentHeadHTML(cat))
	// The reload needs no script, which the consent CSP does not allow.
	b.WriteString(`<meta http-equiv="refresh" content="` + itoa(phoneApprovalRefresh) + `;url=` + esc(next) + `">` + "\n")
	b.WriteString(consentBrandMark + "<h1>" + esc(cat.T("phone_wait_heading")) + "</h1></div>\n")
	b.WriteString("<p>" + esc(cat.T("phone_wait_intro")) + "</p>\n")
	b.WriteString(`<p class="digits" aria-label="` + esc(cat.T("phone_wait_digits_label")) + `">` + esc(p.digits) + "</p>\n")
	b.WriteString(`<p class="hint">` + esc(cat.T("phone_wait_hint")) + "</p>\n")
	b.WriteString(`<form method="GET" action="/oauth/phone-wait"><input type="hidden" name="id" value="` + esc(p.waitID) + `"><button class="secondary">` + esc(cat.T("btn_phone_check")) + `</button></form>`)
	b.WriteString(`<style>.digits{font:800 4rem/1.1 ui-monospace,monospace;letter-spacing:.12em;text-align:center;color:var(--ink);margin:24px 0}</style>`)
	writeConsentPage(w, status, cat, b.String(), false)
}

// approveWaitingLocked marks p approved and closes the ways in that were
// open for it: one of them lets one AI in. The caller holds a.mu.
func (a *App) approveWaitingLocked(p *phoneApproval, now time.Time) {
	p.status = phoneApprovalApproved
	// The browser reloads every few seconds; give it time to collect.
	p.expires = now.Add(time.Minute)
	a.endUsbArmLocked()
	a.agentWindowUntil = time.Time{}
}

func itoa(n int) string { return big.NewInt(int64(n)).String() }

// controlPhoneApproval is what the app shows: no wait id.
type controlPhoneApproval struct {
	Ref         string   `json:"ref"`
	ClientName  string   `json:"client_name"`
	ReturnsTo   string   `json:"returns_to"`
	Scope       string   `json:"scope"`
	Choices     []string `json:"choices"`
	ExpiresInMS int64    `json:"expires_in_ms"`
}

// phoneApprovalStatusLocked is the waiting request for /control/status, or
// nil. The caller holds a.mu.
func (a *App) phoneApprovalStatusLocked() *controlPhoneApproval {
	p := a.livePhoneApprovalLocked()
	if p == nil || p.status != phoneApprovalPending {
		return nil
	}
	return &controlPhoneApproval{
		Ref: p.ref, ClientName: p.d.ClientName, ReturnsTo: returnAddress(p.d.RedirectURI), Scope: p.granted,
		Choices: append([]string(nil), p.choices...), ExpiresInMS: p.expires.Sub(a.now()).Milliseconds(),
	}
}

// controlPhoneApprovalDecide takes the owner's tap: pick is the number tapped,
// or "" for Decline.
func (a *App) controlPhoneApprovalDecide(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	var body struct {
		Ref  string `json:"ref"`
		Pick string `json:"pick"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil || body.Ref == "" {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "ref is required"})
		return
	}
	open := a.connectWindowOpen()
	now := a.now()
	a.mu.Lock()
	p := a.livePhoneApprovalLocked()
	if p == nil || p.status != phoneApprovalPending || subtle.ConstantTimeCompare([]byte(body.Ref), []byte(p.ref)) != 1 {
		a.mu.Unlock()
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "not_pending"})
		return
	}
	if !open || a.isPaused() || p.gen != a.authGen.Load() {
		a.phoneApproval = nil
		a.mu.Unlock()
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "window_closed"})
		return
	}
	var counted string
	approved := body.Pick != "" && subtle.ConstantTimeCompare([]byte(body.Pick), []byte(p.digits)) == 1
	if approved {
		a.approveWaitingLocked(p, now)
	} else {
		p.status = phoneApprovalDeclined
		if body.Pick != "" {
			_, _, counted = a.countPairingFailureLocked(now)
		}
	}
	a.mu.Unlock()
	if counted != "" {
		a.recordEvent(counted, "", "", "", "")
	}
	log.Printf("[Control] phone approval answered (approved=%v)", approved)
	writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "approved": approved})
}
