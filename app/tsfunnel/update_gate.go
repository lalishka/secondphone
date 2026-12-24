package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// An update replaces the app and restarts this process. The app asks here
// first (Updater.java, ControlClient.beginUpdate): in the one lock that hands
// out the phone screen, it checks that no client is in the middle of
// something and then stops taking screen work, so nothing new can start
// between the look and the stop. docs/updates.md, "Not in the middle of a task".

// updateGateLength is how long screen work stays stopped when the app never
// says it is over: an install normally restarts the process well before.
const updateGateLength = 15 * time.Minute

// beginUpdate stops screen work for an update unless a client is busy.
// exceptClient (the client that asked for the update) does not count;
// ignoreReads lets a client that only reads the screen be cut off. It returns
// "" when screen work stopped, or what holds the update back.
func (l *screenLease) beginUpdate(exceptClient string, ignoreReads bool, until time.Time) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.expireIfIdleLocked(now)
	if l.ownerID != "" && (exceptClient == "" || l.ownerID != exceptClient) {
		script := strings.HasPrefix(l.activeTool, "phone_script") || l.activeTool == "phone_run_script"
		if l.hasControl || script || !ignoreReads {
			if script {
				return "script"
			}
			return "screen"
		}
	}
	l.resetLocked()
	l.updatingUntil = until
	return ""
}

// endUpdate takes screen work again (an update that did not replace the app).
func (l *screenLease) endUpdate() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.updatingUntil = time.Time{}
}

// updateWait is how long screen work stays stopped for an update, or 0.
func (l *screenLease) updateWait() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return min(l.updatingLocked(l.now()), time.Minute)
}

// updatingLocked reports how long screen work stays stopped, 0 when it is not.
func (l *screenLease) updatingLocked(now time.Time) time.Duration {
	if l.updatingUntil.IsZero() || !now.Before(l.updatingUntil) {
		return 0
	}
	return l.updatingUntil.Sub(now)
}

// controlUpdate is POST /control/update: {"action":"begin","except_client":"","ignore_reads":false},
// {"action":"end"}, or {"action":"policy","hub_updates":true} (whether the hub may start this phone's update).
func (a *App) controlUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	var body struct {
		Action       string `json:"action"`
		ExceptClient string `json:"except_client"`
		IgnoreReads  bool   `json:"ignore_reads"`
		HubUpdates   *bool  `json:"hub_updates"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad_request"})
		return
	}
	switch body.Action {
	case "begin":
		// The restart would lose a file on its way.
		if a.files.busy() {
			writeControlJSON(w, http.StatusOK, map[string]any{"ok": false, "reason": "file"})
			return
		}
		if reason := a.lease.beginUpdate(body.ExceptClient, body.IgnoreReads, a.now().Add(updateGateLength)); reason != "" {
			writeControlJSON(w, http.StatusOK, map[string]any{"ok": false, "reason": reason})
			return
		}
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "end":
		a.lease.endUpdate()
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "policy":
		if body.HubUpdates == nil {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "hub_updates (boolean) is required"})
			return
		}
		a.hubUpdates.Store(*body.HubUpdates)
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "hub_updates": *body.HubUpdates})
	default:
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "action is begin, end or policy"})
	}
}
