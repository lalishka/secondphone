package main

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"log"
	"net/http"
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
//   - "arm" opens a usbArmTTL window. The provider opens the owner's pairing
//     window first, so every one-tap rule (window open, one request at a time,
//     contested requests dropped) still applies.
//   - "approve" names the request it means: its ref and client name must match
//     the one waiting, and that request must have started after the arm.
//   - One arm approves one request. Pause, Revoke All and expiry end it.

// Long enough to add a connector in a web app (Muse and others). The app keeps
// the pairing window open as long (UsbApprovalProvider).
const usbArmTTL = 30 * time.Minute

func (a *App) controlUsbApproval(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	var body struct {
		Action     string `json:"action"`
		Ref        string `json:"ref"`
		ClientName string `json:"client_name"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil || json.Unmarshal(raw, &body) != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad_request"})
		return
	}
	// Hub actions (hub.go). Looking and taking access away work while
	// paused; adding access does not.
	switch body.Action {
	case "hub_info", "hub_unpin", "hub_remove", "hub_pin", "hub_add":
		if a.isPaused() && (body.Action == "hub_pin" || body.Action == "hub_add") {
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
		a.usbArmedUntil = time.Time{}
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
		now := a.now()
		a.mu.Lock()
		a.usbArmedAt, a.usbArmedUntil = now, now.Add(usbArmTTL)
		a.mu.Unlock()
		log.Printf("[Control] USB approval armed")
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "expires_in_ms": usbArmTTL.Milliseconds()})
	case "pending":
		a.mu.Lock()
		p := a.phoneApprovalStatusLocked()
		armed := a.now().Before(a.usbArmedUntil)
		a.mu.Unlock()
		out := map[string]any{"ok": true, "armed": armed}
		if p != nil {
			out["ref"], out["client_name"], out["returns_to"] = p.Ref, p.ClientName, p.ReturnsTo
		}
		writeControlJSON(w, http.StatusOK, out)
	case "approve":
		a.usbApprove(w, body.Ref, body.ClientName)
	default:
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown_action"})
	}
}

func (a *App) usbApprove(w http.ResponseWriter, ref, clientName string) {
	if ref == "" || clientName == "" {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "ref and client_name are required"})
		return
	}
	open := a.phoneWindowOpen()
	now := a.now()
	a.mu.Lock()
	if !now.Before(a.usbArmedUntil) {
		a.mu.Unlock()
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "not_armed"})
		return
	}
	p := a.livePhoneApprovalLocked()
	if p == nil || p.status != phoneApprovalPending ||
		subtle.ConstantTimeCompare([]byte(ref), []byte(p.ref)) != 1 ||
		subtle.ConstantTimeCompare([]byte(clientName), []byte(p.d.ClientName)) != 1 ||
		p.started.Before(a.usbArmedAt) {
		// Not the request the person at the computer asked for: leave it to
		// the owner's tap or the 6-digit code.
		a.mu.Unlock()
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "not_pending"})
		return
	}
	if !open || p.gen != a.authGen.Load() {
		a.phoneApproval = nil
		a.mu.Unlock()
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "window_closed"})
		return
	}
	p.status = phoneApprovalApproved
	p.expires = now.Add(time.Minute)
	a.usbArmedAt, a.usbArmedUntil = time.Time{}, time.Time{}
	a.mu.Unlock()
	log.Printf("[Control] phone approval answered over USB")
	writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "approved": true})
}
