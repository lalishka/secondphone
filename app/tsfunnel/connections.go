package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

// phone_connections: an AI that is already connected lets a new AI in, or
// takes one's access away, without anyone touching the phone. SecondPhone's
// own screen is closed to AIs (protected_ui) unless the owner opens it with a
// switch of its own, and this needs none of it. The rules, and why each is there, are in
// docs/security.md ("Approval by a connected AI"):
//
//   - One switch per phone: on for a new install, off on a phone that updated.
//     Only the owner changes it, on the phone or over the USB cable; no tool,
//     script or hub can.
//   - The caller holds phone:control. Through a hub, the phone it is about
//     decides with its own switch.
//   - A request is taken only in a window: the owner's, or the one "open"
//     starts here. The switch alone lets no stranger put anything up.
//   - Approving takes the two digits the new AI's consent page shows. The
//     answers here never hold them, so an AI that has not seen that page, or
//     was told to by one, cannot let a stranger's request in. Wrong numbers
//     are limited for each request, each AI and the whole phone.
//   - The pairing code, tokens and the browser's wait id are never in an
//     answer or in the log.
//   - Who did it is in the activity log and in a notification on the phone.
//   - A client an AI let in is marked with that AI (approver). It may look
//     here, but lets nobody in or out, and its access ends with that of the
//     AI that let it in (dropApprovedLocked). So one AI that was tricked
//     cannot leave a chain of others behind. Behind a hub it is taken only by
//     a phone whose own switch is on.

const (
	agentWindowTTL = 10 * time.Minute
	// Wrong numbers: for one request, then for one AI and for all of them
	// together in agentTryWindow.
	agentTriesPerRequest = 3
	agentTriesPerCaller  = 6
	agentTriesPerPhone   = 12
	agentTryWindow       = time.Hour
	// Approvals and revokes in agentTryWindow, by one AI and by all of them.
	agentChangesPerCaller = 6
	agentChangesPerPhone  = 12
	// connectionNoticeBudget is how long the app may take to show the notice.
	connectionNoticeBudget = 3 * time.Second
)

// agentTry is one wrong number, or one approval or revoke (change).
type agentTry struct {
	clientID string
	at       time.Time
	change   bool
}

// approver is the AI that let a client in. HubID is the pinned hub it came
// through, if any.
type approver struct {
	ClientID string `json:"client_id"`
	Name     string `json:"name"`
	HubID    string `json:"hub_id,omitempty"`
}

// aiApprovedLocked reports whether an AI, not the owner, let caller in. The
// caller holds a.mu.
func (a *App) aiApprovedLocked(caller rpcCaller) bool {
	return caller.ByAI || caller.HubID == "" && a.state.Clients[caller.ClientID].ApprovedBy != nil
}

// markApproverLocked notes who approved clientID with the scope granted: by,
// or the owner when it is empty. The owner's approval counts for everything
// the client holds only if it covers that, and an AI does not take over a
// client the owner approved unless it widens its access. It comes before the
// new authorization code is stored; the state is saved when that code is
// exchanged. The caller holds a.mu.
func (a *App) markApproverLocked(clientID, granted string, by rpcCaller) {
	c, ok := a.state.Clients[clientID]
	if !ok {
		return
	}
	held, control := false, false
	for _, t := range a.state.Tokens {
		if t.ClientID == clientID {
			held, control = true, control || scopeAllowsControl(t.Scope)
		}
	}
	for _, code := range a.authCodes {
		if code.ClientID == clientID {
			held, control = true, control || scopeAllowsControl(code.Scope)
		}
	}
	switch {
	case by.ClientID == "":
		if control && !scopeAllowsControl(granted) {
			return
		}
		c.ApprovedBy = nil
	case c.ApprovedBy == nil && held && (control || !scopeAllowsControl(granted)):
		return
	default:
		c.ApprovedBy = &approver{ClientID: by.ClientID, Name: by.displayName(), HubID: by.HubID}
	}
	a.state.Clients[clientID] = c
}

// activityWithApprover is the detail of a client that ended with the AI that had let it in.
const activityWithApprover = "with_approver"

const numberIsOnThePage = "The two-digit number is shown on the new AI's consent page in the browser, after Approve on the phone instead is pressed."

func init() {
	for code, hint := range map[string]string{
		"connections_off":    "Nothing was done. The owner decides this for each phone: SecondPhone > Home > AIs connect other AIs, or over its USB cable: secondphone approve --by-ai on. Do not retry until they say it is on.",
		"not_waiting":        "Nothing was approved. The request ran out (3 minutes), was answered, or was dropped because a second one came. Call action \"open\", press Approve on the phone instead on the consent page again, then \"list\".",
		"wrong_number":       "Not approved. " + numberIsOnThePage + " Read it there; do not guess. At tries_left 0 the request is dropped.",
		"too_many_tries":     "Not approved, whatever the number. Wait for retry_after_ms, or let the owner approve on the phone. " + numberIsOnThePage,
		"too_many_changes":   "Nothing was done. An AI may change connections, ties to a hub and the relay only a few times an hour. Wait for retry_after_ms, or let the owner do it on the phone.",
		"approved_by_ai":     "Nothing was done. An AI let this connection in, so it only reads here (list, get, info). The user can ask an AI they approved themselves, or approve this one on the phone.",
		"approval_not_noted": "Nothing was approved. The phone you are connected to could not write the approval down (storage full?), so it could not take it back later.",
		"hub_ai_approved":    "Nothing was done. That phone takes such a connection only while its own switch AIs connect other AIs is on. The user can turn that on there, or approve this AI on the hub themselves (Connect a new AI).",
		"client_not_found":   "Nothing was revoked. Use a client_id from connected in action \"list\".",
		"own_connection":     "Nothing was revoked. This is the connection you are using; another connected AI or the owner can revoke it.",
		"revoke_not_saved":   "Its access has ended, but the phone could not write that down (storage full?), so a restart could bring it back. The phone keeps trying; revoke again later to check.",
	} {
		errorHints[code] = hint
	}
	for _, code := range []string{"too_many_changes", "approved_by_ai", "approval_not_noted", "hub_ai_approved"} {
		activityCodes[code] = true
	}
	activityDetails[activityClientRevoked] = append(activityDetails[activityClientRevoked], activityWithApprover)
}

var connectionsTool = map[string]any{
	"name": "phone_connections",
	"description": "See, approve or revoke the AIs connected to this phone, without touching it. Works only while the owner's switch on that phone is on. " +
		"To let a new AI in: 1) open: requests are taken for 10 minutes. 2) On the new AI's consent page in a browser, press Approve on the phone instead; the page then shows a two-digit number. " +
		"3) list: the request under waiting. 4) approve with that request and the number shown on the consent page (this tool never tells it). The page goes on by itself. " +
		"Approve only what the user asked for: names are chosen by the client and not verified. An AI you let in can only list here. revoke ends an AI's access at once, with that of every AI it let in, and deletes the scripts they saved; a hub is added again over USB or with phone_hub.",
	"inputSchema": func() map[string]any {
		s := schema([]string{"action"}, map[string]any{
			"action":    enumProp("", "list", "open", "approve", "decline", "revoke"),
			"request":   prop("string", "For approve and decline: request from waiting in list."),
			"number":    prop("string", "For approve: the two digits the new AI's consent page shows."),
			"client_id": prop("string", "For revoke: client_id from connected in list."),
		})
		s["additionalProperties"] = false
		return s
	}(),
	"annotations": map[string]any{"readOnlyHint": false, "idempotentHint": false, "destructiveHint": true, "openWorldHint": false},
}

// connectionArgs are the arguments each action takes, all of them required.
var connectionArgs = map[string][]string{
	"list": nil, "open": nil, "approve": {"request", "number"}, "decline": {"request"}, "revoke": {"client_id"},
}

func checkConnectionArgs(args map[string]any) string {
	action, ok, msg := checkEnum(args, "action", "list", "open", "approve", "decline", "revoke")
	if msg != "" {
		return msg
	}
	if !ok {
		return "action must be list, open, approve, decline or revoke."
	}
	for _, k := range []string{"request", "number", "client_id"} {
		if _, _, msg := checkString(args, k); msg != "" {
			return msg
		}
		wanted := slices.Contains(connectionArgs[action], k)
		if !wanted && nonNil(args, k) {
			return k + " is not used with action \"" + action + "\"."
		}
		if wanted && optString(args, k) == "" {
			return k + " is required for action \"" + action + "\"."
		}
	}
	if action == "approve" {
		n := optString(args, "number")
		if len(n) != 2 || n[0] < '0' || n[0] > '9' || n[1] < '0' || n[1] > '9' {
			return "number must be the two digits the consent page shows, as a string."
		}
	}
	return ""
}

// setAgentConnections is the owner's switch. Off also ends an open window and
// drops an AI's approval nobody has collected yet.
func (a *App) setAgentConnections(allow bool) {
	if a.agentConn.Swap(allow) == allow {
		return
	}
	a.mu.Lock()
	a.agentWindowUntil, a.hubInvite = time.Time{}, nil
	if p := a.phoneApproval; !allow && p != nil && p.by.ClientID != "" {
		a.phoneApproval = nil
	}
	a.mu.Unlock()
	log.Printf("[Control] connections by an AI allowed=%v", allow)
}

// controlAgentConnections: {"allow": bool}, the owner's switch on the phone.
// The app keeps it and hands it over at launch and whenever the two differ.
func (a *App) controlAgentConnections(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	var body struct {
		Allow *bool `json:"allow"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || body.Allow == nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "allow (boolean) is required"})
		return
	}
	a.setAgentConnections(*body.Allow)
	writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "allow": *body.Allow})
}

// connectWindowOpen reports whether a new AI may ask now: in the owner's
// pairing window, or in the one a connected AI opened.
func (a *App) connectWindowOpen() bool {
	a.mu.Lock()
	open := a.agentWindowLeftLocked() > 0
	a.mu.Unlock()
	return open || a.phoneWindowOpen()
}

func (a *App) agentWindowLeftLocked() time.Duration {
	if !a.agentConn.Load() || a.isPaused() {
		return 0
	}
	return max(a.agentWindowUntil.Sub(a.now()), 0)
}

func (a *App) handleConnections(id any, args map[string]any, caller rpcCaller) map[string]any {
	refuse := func(code, msg string) map[string]any {
		return errorResult(id, true, &phoneError{outcomeNotSent, code, msg})
	}
	// Like phone_resume, this needs a recorded control grant: an old token
	// without a scope does not do.
	if caller.ClientID == "" || !slices.Contains(strings.Fields(caller.Scope), scopeControl) {
		return refuse("insufficient_scope", "this connection needs "+scopeControl+" to use phone_connections")
	}
	if a.isPaused() {
		return refuse("paused", pausedMessage)
	}
	if a.callerRevoked(caller) {
		return refuse("revoked", errAccessRevoked.Error())
	}
	if !a.agentConn.Load() {
		return refuse("connections_off", "The owner has not let AIs approve or revoke connections on this phone.")
	}
	if pe := validateToolArgs("phone_connections", args); pe != nil {
		return errorResult(id, true, pe)
	}
	a.mu.Lock()
	byAI := a.aiApprovedLocked(caller)
	a.mu.Unlock()
	if byAI && optString(args, "action") != "list" {
		return refuse("approved_by_ai", "An AI let this connection in, so it does not let others in or out.")
	}
	done := func(m map[string]any) map[string]any {
		m["outcome"] = outcomeSent
		return textResult(id, marshalResult(m), false)
	}
	switch optString(args, "action") {
	case "open":
		a.mu.Lock()
		a.agentWindowUntil = a.now().Add(agentWindowTTL)
		a.mu.Unlock()
		// A consent page that asked a moment ago sees the window at once.
		a.window.mu.Lock()
		a.window.at = time.Time{}
		a.window.mu.Unlock()
		log.Printf("[Connections] window opened by an AI")
		return done(map[string]any{"open": true, "expires_in_ms": agentWindowTTL.Milliseconds(),
			"next": "On the new AI's consent page press Approve on the phone instead, then call list. " + numberIsOnThePage})
	case "approve":
		return a.approveByAgent(id, optString(args, "request"), optString(args, "number"), caller)
	case "decline":
		a.mu.Lock()
		p := a.waitingLocked(optString(args, "request"))
		if p != nil {
			p.status = phoneApprovalDeclined
		}
		a.mu.Unlock()
		if p == nil {
			return refuse("not_waiting", "That request is not waiting.")
		}
		return done(map[string]any{"declined": true})
	case "revoke":
		return a.revokeByAgent(id, optString(args, "client_id"), caller)
	}
	return textResult(id, marshalResult(a.connectionList(caller)), false)
}

// waitingLocked is the waiting request ref names, or nil. The caller holds a.mu.
func (a *App) waitingLocked(ref string) *phoneApproval {
	p := a.livePhoneApprovalLocked()
	if p == nil || p.status != phoneApprovalPending || p.gen != a.authGen.Load() ||
		subtle.ConstantTimeCompare([]byte(ref), []byte(p.ref)) != 1 {
		return nil
	}
	return p
}

// connectionList says who waits and who is connected. It leaves out the
// numbers of a request, the right one and the choices the phone shows.
func (a *App) connectionList(caller rpcCaller) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	waiting := []map[string]any{}
	if p := a.phoneApprovalStatusLocked(); p != nil {
		waiting = append(waiting, map[string]any{"request": p.Ref, "client_name": p.ClientName, "returns_to": p.ReturnsTo,
			"scope": p.Scope, "expires_in_ms": p.ExpiresInMS})
	}
	connected := []map[string]any{}
	for _, c := range a.clientRowsLocked() {
		row := map[string]any{"client_id": c.ClientID, "client_name": c.ClientName, "connected_at": c.CreatedAt}
		if c.ClientID == caller.runID() {
			row["this_connection"] = true
		}
		if _, unsaved := a.unsaved.clients[c.ClientID]; unsaved {
			row["revoke_not_saved"] = true
		}
		if by := a.state.Clients[c.ClientID].ApprovedBy; by != nil {
			row["approved_by"], row["approved_by_client_id"] = by.Name, by.ClientID
		}
		connected = append(connected, row)
	}
	out := map[string]any{"waiting": waiting, "connected": connected, "window_open_ms": a.agentWindowLeftLocked().Milliseconds()}
	if len(waiting) > 0 {
		out["hint"] = numberIsOnThePage + " client_name is not verified; check returns_to."
	}
	return out
}

// triesBlockedLocked is how long caller has to wait after too many wrong
// numbers, or 0. The caller holds a.mu.
func (a *App) triesBlockedLocked(caller rpcCaller, now time.Time) time.Duration {
	return a.agentLimitLocked(caller, now, false, agentTriesPerCaller, agentTriesPerPhone)
}

// changesBlockedLocked is the same for approvals and revokes.
func (a *App) changesBlockedLocked(caller rpcCaller, now time.Time) time.Duration {
	return a.agentLimitLocked(caller, now, true, agentChangesPerCaller, agentChangesPerPhone)
}

func (a *App) agentLimitLocked(caller rpcCaller, now time.Time, change bool, perCaller, perPhone int) time.Duration {
	a.agentTries = slices.DeleteFunc(a.agentTries, func(t agentTry) bool {
		return now.Sub(t.at) >= agentTryWindow || now.Before(t.at)
	})
	var own, all []agentTry
	for _, t := range a.agentTries {
		if t.change != change {
			continue
		}
		all = append(all, t)
		if t.clientID == caller.ClientID {
			own = append(own, t)
		}
	}
	var wait time.Duration
	// The list is in order of time: the limit lifts when the oldest one that
	// counts towards it is an hour old.
	if n := len(own) - perCaller; n >= 0 {
		wait = own[n].at.Add(agentTryWindow).Sub(now)
	}
	if n := len(all) - perPhone; n >= 0 {
		wait = max(wait, all[n].at.Add(agentTryWindow).Sub(now))
	}
	return wait
}

// connectionFailure refuses with more than a code and a message.
func connectionFailure(id any, code, msg string, more map[string]any) map[string]any {
	m := map[string]any{"error_code": code, "error": msg, "outcome": outcomeNotSent}
	for k, v := range more {
		m[k] = v
	}
	addHint(m, code)
	return textResult(id, marshalResult(m), true)
}

func tooManyChanges(id any, wait time.Duration) map[string]any {
	return connectionFailure(id, "too_many_changes", "Too many changes to connections by AIs in the last hour.", map[string]any{"retry_after_ms": wait.Milliseconds()})
}

func (a *App) approveByAgent(id any, ref, number string, caller rpcCaller) map[string]any {
	fail := func(code, msg string, more map[string]any) map[string]any {
		return connectionFailure(id, code, msg, more)
	}
	open := a.connectWindowOpen() // asks the app: not under a.mu
	now := a.now()
	a.mu.Lock()
	if wait := a.triesBlockedLocked(caller, now); wait > 0 {
		a.mu.Unlock()
		return fail("too_many_tries", "Too many wrong numbers in the last hour.", map[string]any{"retry_after_ms": wait.Milliseconds()})
	}
	if wait := a.changesBlockedLocked(caller, now); wait > 0 {
		a.mu.Unlock()
		return tooManyChanges(id, wait)
	}
	p := a.waitingLocked(ref)
	// As for the owner's answer, the window must still be open. A request from
	// the browser on the cable has the arm for its window.
	if p != nil && (!open && !p.bound || !a.agentConn.Load() || a.isPaused()) {
		a.phoneApproval, p = nil, nil
	}
	if p == nil {
		a.mu.Unlock()
		return fail("not_waiting", "That request is not waiting.", nil)
	}
	if subtle.ConstantTimeCompare([]byte(number), []byte(p.digits)) != 1 {
		p.wrong++
		a.agentTries = append(a.agentTries, agentTry{clientID: caller.ClientID, at: now})
		left := agentTriesPerRequest - p.wrong
		if left <= 0 {
			p.status = phoneApprovalDeclined
		}
		a.mu.Unlock()
		log.Printf("[Connections] wrong number from an AI (tries left for this request: %d)", left)
		return fail("wrong_number", "That is not the number on the consent page of this request.", map[string]any{"tries_left": left})
	}
	name := p.d.ClientName
	p.by = caller
	a.approveWaitingLocked(p, now)
	a.agentTries = append(a.agentTries, agentTry{clientID: caller.ClientID, at: now, change: true})
	a.mu.Unlock()
	log.Printf("[Connections] a request was approved by an AI")
	return textResult(id, marshalResult(map[string]any{"outcome": outcomeSent, "approved": true, "client_name": name,
		"next": "The consent page goes on by itself within a few seconds. Keep it open; list then shows the new AI under connected."}), false)
}

func (a *App) revokeByAgent(id any, clientID string, caller rpcCaller) map[string]any {
	if clientID == caller.runID() {
		return errorResult(id, true, &phoneError{outcomeNotSent, "own_connection", "An AI does not revoke the connection it is using."})
	}
	now := a.now()
	a.mu.Lock()
	rows, gone := a.clientRowsLocked(), a.clientGoneLocked(caller)
	i := slices.IndexFunc(rows, func(c controlClient) bool { return c.ClientID == clientID })
	wait := a.changesBlockedLocked(caller, now)
	also := []string{}
	for id, c := range a.state.Clients {
		if c.ApprovedBy != nil && (c.ApprovedBy.ClientID == clientID || c.ApprovedBy.HubID == clientID) {
			also = append(also, a.clientRowLocked(id).ClientName)
		}
	}
	for _, p := range a.state.HubPins {
		if p.AddedBy != nil && p.AddedBy.ClientID == clientID {
			also = append(also, hubClientRow(p).ClientName)
		}
	}
	if !gone && i >= 0 && wait <= 0 {
		a.agentTries = append(a.agentTries, agentTry{clientID: caller.ClientID, at: now, change: true})
	}
	a.mu.Unlock()
	if gone {
		return errorResult(id, true, &phoneError{outcomeNotSent, "revoked", errAccessRevoked.Error()})
	}
	if i >= 0 && wait > 0 {
		return tooManyChanges(id, wait)
	}
	found, err := false, error(nil)
	if i >= 0 {
		found, _, err = a.revokeClientBy(clientID, caller.displayName())
	}
	if !found {
		return errorResult(id, true, &phoneError{outcomeNotSent, "client_not_found", "No connected AI has that client_id."})
	}
	log.Printf("[Connections] a client was revoked by an AI (saved=%v)", err == nil)
	m := map[string]any{"outcome": outcomeSent, "revoked": true, "client_name": rows[i].ClientName}
	if len(also) > 0 {
		m["also_ended"] = also // what it had let in
	}
	if err == nil {
		a.noticeConnection("revoked", clientID, rows[i].ClientName, caller)
	} else {
		// Nothing says it was revoked before that is on disk (settleRevokes).
		a.noticeConnection("revoke_not_saved", clientID, rows[i].ClientName, caller)
		m["error_code"], m["error"] = "revoke_not_saved", "The access ended, but the phone could not save that."
		addHint(m, "revoke_not_saved")
	}
	return textResult(id, marshalResult(m), err != nil)
}

// tellConnection is noticeConnection for a caller that does not wait: the
// browser of the new AI goes on meanwhile.
func (a *App) tellConnection(kind, clientID, clientName string, by rpcCaller) {
	go a.noticeConnection(kind, clientID, clientName, by)
}

// noticeConnection has the app show who approved or revoked whom, and drop
// what it holds for a client that is gone. The change stands whether or not
// the app answers; it is in the activity log too.
func (a *App) noticeConnection(kind, clientID, clientName string, by rpcCaller) {
	ctx, cancel := context.WithTimeout(context.Background(), connectionNoticeBudget)
	defer cancel()
	if _, err := a.callPhoneRPCBudget(ctx, "connection_notice", map[string]any{"kind": kind, "client_id": clientID, "client_name": clientName},
		by, 0, connectionNoticeBudget.Milliseconds()); err != nil {
		log.Printf("[Connections] the app did not take the notice")
	}
}
