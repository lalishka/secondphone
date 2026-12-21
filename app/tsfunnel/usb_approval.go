package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// Approval over the USB cable, the third way to answer a one-tap request.
//
// A person who plugged the phone into a computer and tapped "Allow USB
// debugging" on it is the owner, or someone the owner let in. SecondPhone
// takes that as the owner's answer, but only along one path: the app's
// UsbApprovalProvider, which Android lets only the adb shell (uid 2000) call,
// forwards to this endpoint on the sealed loopback control API. Nothing on the
// public side, no MCP tool and no other app reaches it. The rules, and why
// each is there, are in docs/security.md ("Approval over USB"):
//
//   - "arm" carries the SHA-256 of a one-time ticket the computer made and
//     keeps. It does not open the pairing window: a stranger who asks the
//     phone meanwhile finds it closed, as if nothing were armed.
//   - The computer opens /oauth/usb-claim?t=<ticket> in its browser. The
//     ticket is spent, and that browser gets a cookie in its place.
//   - Only a request parked from that browser (it sends the cookie) is
//     "bound". "approve" approves the bound request it names by ref, and
//     nothing else; a client's name plays no part.
//   - One arm approves one request. Any approval (over USB, by the 6-digit
//     code or by a tap on the phone), Pause, Revoke All, approve --off and
//     expiry end it.

// Long enough to add a connector in a web app (Muse and others). The app keeps
// the pairing window open as long (UsbApprovalProvider).
const usbArmTTL = 30 * time.Minute

// usbCookie holds what the claim link gave the computer's browser.
const usbCookie = "secondphone_usb"

// endUsbArmLocked ends an arm and everything it handed out. The caller holds a.mu.
func (a *App) endUsbArmLocked() {
	a.usbArmedAt, a.usbArmedUntil = time.Time{}, time.Time{}
	a.usbTicket, a.usbBrowser = "", ""
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}

// usbBoundLocked reports whether r comes from the browser that claimed the
// live arm. The caller holds a.mu.
func (a *App) usbBoundLocked(r *http.Request) bool {
	if a.usbBrowser == "" || !a.now().Before(a.usbArmedUntil) {
		return false
	}
	c, err := r.Cookie(usbCookie)
	if err != nil || c.Value == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(sha256Hex(c.Value)), []byte(a.usbBrowser)) == 1
}

// handleUsbClaim trades the armed ticket for a cookie in the browser that
// opens the link. Every refusal looks the same, so the link tells a stranger
// nothing about whether something is armed.
func (a *App) handleUsbClaim(w http.ResponseWriter, r *http.Request) {
	cat := catalogForRequest(r)
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	ticket := r.URL.Query().Get("t")
	now := a.now()
	a.mu.Lock()
	ok := !a.isPaused() && ticket != "" && a.usbTicket != "" && now.Before(a.usbArmedUntil) &&
		subtle.ConstantTimeCompare([]byte(sha256Hex(ticket)), []byte(a.usbTicket)) == 1
	var cookie string
	var left time.Duration
	if ok {
		cookie = randomB64(32)
		a.usbTicket, a.usbBrowser = "", sha256Hex(cookie)
		left = a.usbArmedUntil.Sub(now)
	}
	a.mu.Unlock()
	if !ok {
		renderConsent(w, http.StatusNotFound, cat, consentData{Fatal: true, Error: cat.T("err_usb_claim")})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: usbCookie, Value: cookie, Path: "/oauth", MaxAge: int(left / time.Second),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	log.Printf("[Control] USB approval claimed by a browser")
	page := consentHeadHTML(cat) + consentBrandMark + "<h1>" + esc(cat.T("usb_claimed_heading")) + "</h1></div>\n<p>" + esc(cat.T("usb_claimed")) + "</p>"
	writeConsentPage(w, http.StatusOK, cat, page, false)
}

func (a *App) controlUsbApproval(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	var body struct {
		Action string `json:"action"`
		Ref    string `json:"ref"`
		Ticket string `json:"ticket"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad_request"})
		return
	}
	// Hub actions (hub.go). Looking and taking access away work while
	// paused; adding access does not.
	switch body.Action {
	case "hub_info", "hub_unpin", "hub_remove", "hub_pin", "hub_add", "hub_rename":
		if a.isPaused() && (body.Action == "hub_pin" || body.Action == "hub_add" || body.Action == "hub_rename") {
			writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "paused"})
			return
		}
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields)
		delete(fields, "action")
		rest, _ := json.Marshal(fields)
		a.controlHub(w, body.Action, rest)
		return
	}
	if body.Action == "disarm" {
		// Ending an arm early takes a way in away, so it works while paused too.
		a.mu.Lock()
		a.endUsbArmLocked()
		a.mu.Unlock()
		log.Printf("[Control] USB approval disarmed")
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if a.isPaused() {
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "paused"})
		return
	}
	switch body.Action {
	case "arm":
		if !isSHA256Hex(body.Ticket) {
			// An older CLI arms without a ticket. Arming it would approve
			// whichever request came first, so it gets nothing.
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "ticket_required"})
			return
		}
		now := a.now()
		a.mu.Lock()
		a.endUsbArmLocked()
		a.usbArmedAt, a.usbArmedUntil = now, now.Add(usbArmTTL)
		a.usbTicket = body.Ticket
		a.mu.Unlock()
		log.Printf("[Control] USB approval armed")
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "expires_in_ms": usbArmTTL.Milliseconds()})
	case "pending":
		a.mu.Lock()
		p := a.phoneApprovalStatusLocked()
		armed := a.now().Before(a.usbArmedUntil)
		bound := p != nil && a.phoneApproval != nil && a.phoneApproval.bound
		a.mu.Unlock()
		out := map[string]any{"ok": true, "armed": armed, "bound": bound}
		if p != nil {
			out["ref"], out["client_name"], out["returns_to"] = p.Ref, p.ClientName, p.ReturnsTo
		}
		writeControlJSON(w, http.StatusOK, out)
	case "approve":
		a.usbApprove(w, body.Ref)
	default:
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown_action"})
	}
}

func (a *App) usbApprove(w http.ResponseWriter, ref string) {
	if ref == "" {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "ref is required"})
		return
	}
	now := a.now()
	a.mu.Lock()
	if !now.Before(a.usbArmedUntil) {
		a.mu.Unlock()
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "not_armed"})
		return
	}
	p := a.livePhoneApprovalLocked()
	if p == nil || p.status != phoneApprovalPending || !p.bound ||
		subtle.ConstantTimeCompare([]byte(ref), []byte(p.ref)) != 1 ||
		p.started.Before(a.usbArmedAt) {
		// Not the request the person at the computer asked for: leave it to
		// the owner's tap or the 6-digit code.
		a.mu.Unlock()
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "not_pending"})
		return
	}
	if p.gen != a.authGen.Load() {
		a.phoneApproval = nil
		a.mu.Unlock()
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "revoked"})
		return
	}
	p.status = phoneApprovalApproved
	p.expires = now.Add(time.Minute)
	a.endUsbArmLocked()
	a.mu.Unlock()
	log.Printf("[Control] phone approval answered over USB")
	writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "approved": true})
}
