package main

import (
	"context"
	"errors"
	"slices"
)

// errAccessRevoked is the cause an in-flight request or script is cancelled
// with when the owner taps Revoke All, or Revoke on its client.
var errAccessRevoked = errors.New("access was revoked on the phone")

// errHubPaused is the cause a call this phone has sent on to another phone is
// cancelled with when its owner pauses it.
var errHubPaused = errors.New("this phone was paused")

type activeRun struct {
	clientID string
	cancel   context.CancelCauseFunc
	forward  bool // a call to another phone, which cannot see this phone's Pause
}

// trackRun derives a context from ctx that Revoke All, or Revoke on
// clientID, cancels with errAccessRevoked. The returned func untracks it and
// releases the context.
func (a *App) trackRun(ctx context.Context, clientID string) (context.Context, func()) {
	return a.track(ctx, clientID, false)
}

func (a *App) track(ctx context.Context, clientID string, forward bool) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	a.runsMu.Lock()
	a.runSeq++
	id := a.runSeq
	a.runs[id] = activeRun{clientID: clientID, cancel: cancel, forward: forward}
	a.runsMu.Unlock()
	return ctx, func() {
		a.runsMu.Lock()
		delete(a.runs, id)
		a.runsMu.Unlock()
		cancel(nil)
	}
}

// cancelRuns stops every tracked run of clientID, or every run when
// clientID is "".
func (a *App) cancelRuns(clientID string) int {
	return a.cancelRunsWithCause(clientID, errAccessRevoked)
}

func (a *App) cancelRunsWithCause(clientID string, cause error) int {
	a.files.endRun(clientID, "revoked", cause.Error())
	a.runsMu.Lock()
	defer a.runsMu.Unlock()
	n := 0
	for _, r := range a.runs {
		if clientID == "" || r.clientID == clientID {
			r.cancel(cause)
			n++
		}
	}
	return n
}

// cancelForwards ends every call on its way to another phone. That phone stops
// the run when its connection goes, so no further input of it starts there.
func (a *App) cancelForwards() {
	a.runsMu.Lock()
	defer a.runsMu.Unlock()
	for _, r := range a.runs {
		if r.forward {
			r.cancel(errHubPaused)
		}
	}
}

// revokedContext reports whether ctx ended because access was revoked.
func revokedContext(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), errAccessRevoked)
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

// callerRevoked reports whether a caller that was authenticated earlier has
// lost its access since: Revoke All ran (another generation), or the token it
// came with is gone (Revoke on its client) or has expired. A caller that did
// not come with a token (an internal call, a test) is never revoked here.
func (a *App) callerRevoked(c rpcCaller) bool {
	if c.HubID != "" {
		if c.AuthGen != a.authGen.Load() {
			return true
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		return !a.hubPinnedLocked(c.HubID)
	}
	if c.TokenHash == "" {
		return false
	}
	if c.AuthGen != a.authGen.Load() {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	rec, ok := a.state.Tokens[c.TokenHash]
	if !ok || rec.ClientID != c.ClientID {
		return true
	}
	return rec.ExpiresAt > 0 && a.now().UnixMilli() > rec.ExpiresAt
}

// clientGoneLocked reports whether the caller's client (or hub pin) itself was
// revoked. Unlike callerRevoked, a token that only ran out does not count. The
// caller holds a.mu.
func (a *App) clientGoneLocked(c rpcCaller) bool {
	if c.HubID == "" && c.TokenHash == "" {
		return false // an internal call, a test
	}
	if c.AuthGen != a.authGen.Load() {
		return true
	}
	if c.HubID != "" {
		return !a.hubPinnedLocked(c.HubID)
	}
	_, ok := a.state.Clients[c.ClientID]
	return !ok
}

// unsavedRevokes are revokes that have ended access in memory but are not on
// disk yet (a full disk). Until they are, a restart would bring the access
// back, so the clients stay listed, the app does not call them revoked, and
// every status request and revoke tries again. Guarded by App.mu.
type unsavedRevokes struct {
	state   bool // the state file still has them
	all     bool // Revoke All was among them
	clients map[string]controlClient
}

// beginRevokeLocked notes clients whose access was just taken from a.state,
// and drops the scripts they saved. settleRevokes completes it. The caller
// holds a.mu, and saves (saveRevokesLocked) before it lets go.
func (a *App) beginRevokeLocked(rows ...controlClient) {
	a.unsaved.state = true
	if a.unsaved.clients == nil {
		a.unsaved.clients = make(map[string]controlClient)
	}
	for _, c := range rows {
		a.unsaved.clients[c.ClientID] = c
		a.dropScriptsLocked(c.ClientID)
		a.dropHubScriptsLocked(c.ClientID, c.ClientName)
		a.dropApprovedLocked(c)
	}
}

// dropApprovedLocked ends the access of every client that gone let in through
// phone_connections, or that an AI behind the hub gone did, and drops an
// approval of theirs nobody has collected yet. The caller holds a.mu and saves.
func (a *App) dropApprovedLocked(gone controlClient) {
	if p := a.phoneApproval; p != nil && p.by.ClientID != "" && (p.by.ClientID == gone.ClientID || p.by.HubID == gone.ClientID) {
		a.phoneApproval = nil
	}
	a.dropHubsAddedByLocked(gone)
	a.dropRelayTrialOf(gone.ClientID)
	for id, c := range a.state.Clients {
		if c.ApprovedBy == nil || c.ApprovedBy.ClientID != gone.ClientID && c.ApprovedBy.HubID != gone.ClientID {
			continue
		}
		row := a.clientRowLocked(id)
		row.by, row.with = gone.by, c.ApprovedBy
		a.dropClientLocked(id)
		a.beginRevokeLocked(row)
		a.cancelRuns(id)
		if a.lease != nil {
			a.lease.clearOwner(id)
		}
	}
}

// dropClientLocked takes the registration, tokens and pending codes of a
// client. The caller holds a.mu.
func (a *App) dropClientLocked(clientID string) (hadClient, hadCode bool, tokens int) {
	_, hadClient = a.state.Clients[clientID]
	delete(a.state.Clients, clientID)
	for tok, rec := range a.state.Tokens {
		if rec.ClientID == clientID {
			delete(a.state.Tokens, tok)
			tokens++
		}
	}
	for key, g := range a.devices {
		if g.clientID == clientID {
			delete(a.devices, key)
		}
	}
	for code, rec := range a.authCodes {
		if rec.ClientID == clientID {
			delete(a.authCodes, code)
			hadCode = true
		}
	}
	return hadClient, hadCode, tokens
}

// noteScriptDropsLocked puts client ("" for every AI) into the state as one
// whose scripts are to go. The state file is written before the script file;
// if the second fails and the phone restarts, the client is no longer listed,
// so its scripts could not be revoked again: dropNotedScriptsLocked drops
// them then. Only a revoke leaves this note. A script whose client is merely
// missing from the state stays: its sign-in ran out and the registration made
// room for others, which is no wish of the owner's to lose the script.
func (a *App) noteScriptDropsLocked(client string) {
	if a.scripts == nil {
		return
	}
	for _, id := range a.scripts.savers() {
		if (client == "" || id == client) && !slices.Contains(a.state.ScriptDrops, id) {
			a.state.ScriptDrops = append(slices.Clone(a.state.ScriptDrops), id)
			a.unsaved.state = true
		}
	}
}

// dropScriptsLocked drops the scripts client saved, or every AI's for "". They
// are off the disk after saveRevokesLocked.
func (a *App) dropScriptsLocked(client string) {
	if a.scripts != nil {
		a.noteScriptDropsLocked(client)
		a.scripts.dropSavedBy(client, "")
	}
}

// dropNotedScriptsLocked finishes at the start what a revoke before it could
// not write. A hub that was pinned again since keeps its scripts.
func (a *App) dropNotedScriptsLocked() {
	if a.scripts == nil || len(a.state.ScriptDrops) == 0 {
		return
	}
	for _, id := range a.state.ScriptDrops {
		if _, known := a.state.Clients[id]; !known && !a.hubPinnedLocked(id) {
			a.scripts.dropSavedBy(id, "")
		}
	}
	if a.scripts.flush() == nil {
		a.state.ScriptDrops = nil
	}
}

// saveRevokesLocked writes what a revoke changed and is not on disk yet. The
// caller holds a.mu.
func (a *App) saveRevokesLocked() error {
	var err error
	if a.unsaved.state {
		err = a.saveStateLocked()
	}
	if a.scripts != nil {
		if serr := a.scripts.flush(); serr != nil {
			return errors.Join(err, serr)
		}
		// The note may stay on disk until the next write: ids are not used
		// again, and a hub that is pinned again is written with it.
		a.state.ScriptDrops = nil
	}
	return err
}

// settleRevokes writes the revokes that are not on disk yet. Only when both
// files are written do they count as revoked: they leave the list of clients
// and go into the activity log.
func (a *App) settleRevokes() error {
	a.mu.Lock()
	if !a.unsaved.all && !a.unsaved.state && len(a.unsaved.clients) == 0 && len(a.state.ScriptDrops) == 0 {
		a.mu.Unlock()
		return nil
	}
	if err := a.saveRevokesLocked(); err != nil {
		a.mu.Unlock()
		return err
	}
	done := a.unsaved
	a.unsaved = unsavedRevokes{}
	a.mu.Unlock()
	// Not under a.mu: the log may be busy writing.
	if done.all {
		a.recordEvent(activityAllRevoked, "", "", "", "")
		return nil
	}
	for id, c := range done.clients {
		e := activityEntry{Kind: activityClientRevoked, ClientID: id, ClientName: c.ClientName, By: c.by}
		if c.with != nil {
			e.Detail = activityWithApprover
			a.tellConnection("ended_with", id, c.ClientName, rpcCaller{ClientID: c.with.ClientID, ClientName: c.with.Name})
		}
		a.activity.add(e)
	}
	return nil
}
