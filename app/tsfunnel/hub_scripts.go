package main

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"
)

// Scripts saved through this hub on the phones behind it. The hub notes who
// saved what where, so that revoking an AI here also takes its scripts back
// there. A phone that cannot be reached is asked again later.
//
// The phone is asked in the revoked AI's name with phone_scripts get and
// hubRevokedMeta. A phone that knows the mark drops what that AI saved under
// the name and says taken_back. If it does not know who saved the script (up
// to 0.4.10, or saved there before the phone was updated) it answers with the
// script instead; the hub then sends phone_scripts delete if the code is still
// the AI's own.
//
// The AIs it let in there (phone_connections approve) go the same way: they
// are noted as hubApprovals, a name no script can have, and the phone ends
// their access when it is asked for that name (takeBackApproved).
//
// A save that was cut off can still arrive while its signature holds
// (hubClockSkew by the phone's clock). A script such a save was sent for is
// taken back once more after that time, and for the last time when it has
// passed by any clock the phone may have (hubLastTakeBack).

const (
	hubRevokedMeta    = "secondphone/revoked"
	hubTakeBackBudget = 20 * time.Second
	// hubLastTakeBack: the phone's clock may be hubClockSkew behind this
	// one, and it looks at the time before it reads the body.
	hubLastTakeBack    = 2*hubClockSkew + publicBodyTimeout
	hubScriptsMinWait  = time.Minute
	hubScriptsMaxWait  = 15 * time.Minute
	hubScriptsSeenWait = 30 * time.Second
	// maxHubScriptHashes bounds the versions kept while it is not known
	// which of them arrived.
	maxHubScriptHashes = 16
	// hubApprovals stands in hubScript.Name for the connections an AI approved.
	hubApprovals    = ""
	hubApprovedNote = "approved"
)

// hubScript is a script one client saved on the phone at Host. Hashes are the
// codes that may be there: more than one only when a save was cut off.
type hubScript struct {
	Host   string   `json:"host"`
	Name   string   `json:"name"`
	Hashes []string `json:"hashes"`
	// Confirmed is the hash of the last save the phone answered.
	Confirmed string `json:"confirmed,omitempty"`
	// Unsure: the answer to a save is missing, so it may still arrive.
	Unsure bool `json:"unsure,omitempty"`
}

// hubScriptDrop is a script of a revoked client still to be taken back.
type hubScriptDrop struct {
	hubScript
	ClientID   string `json:"client_id"`
	ClientName string `json:"client_name"`
	// AgainAt is set once it was taken back but a save may still arrive: when
	// to do it again, and LastAt when for the last time, in Unix ms. Versions
	// without LastAt meant AgainAt as the last.
	AgainAt int64 `json:"again_ms,omitempty"`
	LastAt  int64 `json:"last_ms,omitempty"`
}

func (d hubScriptDrop) same(o hubScriptDrop) bool {
	return d.ClientID == o.ClientID && d.Host == o.Host && d.Name == o.Name
}

// lockHubScripts orders the script changes this hub sends to one phone, so a
// revoke neither overtakes a save on its way nor deletes a newer one. Those
// who wait take turns; ok is false when ctx ended first.
func (a *App) lockHubScripts(ctx context.Context, host string) (unlock func(), ok bool) {
	a.hub.mu.Lock()
	if a.hub.scriptLocks == nil {
		a.hub.scriptLocks = make(map[string]chan struct{})
	}
	l := a.hub.scriptLocks[host]
	if l == nil {
		l = make(chan struct{}, 1)
		a.hub.scriptLocks[host] = l
	}
	a.hub.mu.Unlock()
	select {
	case l <- struct{}{}:
		return func() { <-l }, true
	case <-ctx.Done():
		return nil, false
	}
}

// forwardScriptChange sends a phone_scripts save or delete to r with send, and
// keeps the note of what caller has there. The note is on disk before a save
// is sent: a save that cannot be noted could not be taken back.
func (a *App) forwardScriptChange(ctx context.Context, args map[string]any, caller rpcCaller, r hubRemote, send func() (map[string]any, *phoneError)) (map[string]any, *phoneError) {
	action, name := optString(args, "action"), optString(args, "name")
	if action != "save" && action != "delete" || !scopeAllowsControl(caller.Scope) || validateScriptName(name) != nil {
		return send()
	}
	unlock, ok := a.lockHubScripts(ctx, r.Host)
	if !ok {
		return nil, &phoneError{outcomeNotSent, "request_cancelled", "The request ended before it was its turn to be sent to " + r.Name + "."}
	}
	defer unlock()
	code, _ := args["code"].(string)
	hash := codeHash(code)
	var before hubScript
	if action == "save" {
		var pe *phoneError
		if before, pe = a.noteHubSave(caller, r.Host, name, hash); pe != nil {
			return nil, pe
		}
	}
	out, pe := send()
	answer := map[string]any{}
	if pe == nil {
		answer = remoteStatusFields(out)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if action == "delete" {
		if answer["deleted"] == true {
			for id := range a.state.HubScripts {
				if !a.hubNoteLocked(id, r.Host, name).Unsure {
					a.setHubNoteLocked(id, hubScript{Host: r.Host, Name: name})
				}
			}
		}
		return out, pe
	}
	note := a.hubNoteLocked(caller.ClientID, r.Host, name)
	switch {
	case len(note.Hashes) == 0:
		// Revoked since: the note is among the scripts to take back.
	case answer["saved"] == true:
		note.Confirmed = hash
		if !before.Unsure {
			note.Hashes, note.Unsure = []string{hash}, false
		}
		a.setHubNoteLocked(caller.ClientID, note)
	case pe == nil || pe.Outcome == outcomeNotSent:
		a.setHubNoteLocked(caller.ClientID, before)
	}
	return out, pe
}

// forwardApproval sends a phone_connections approve to r with send. That
// caller approved something there is on disk first, as for a script.
func (a *App) forwardApproval(ctx context.Context, caller rpcCaller, r hubRemote, send func() (map[string]any, *phoneError)) (map[string]any, *phoneError) {
	if !scopeAllowsControl(caller.Scope) {
		return send()
	}
	unlock, ok := a.lockHubScripts(ctx, r.Host)
	if !ok {
		return nil, &phoneError{outcomeNotSent, "request_cancelled", "The request ended before it was its turn to be sent to " + r.Name + "."}
	}
	defer unlock()
	before, pe := a.noteHubSave(caller, r.Host, hubApprovals, hubApprovedNote)
	if pe != nil {
		if pe.Code == "script_save_failed" {
			pe = &phoneError{outcomeNotSent, "approval_not_noted", "This phone could not write the approval down, so it was not sent."}
		}
		return nil, pe
	}
	out, pe := send()
	a.mu.Lock()
	defer a.mu.Unlock()
	note := a.hubNoteLocked(caller.ClientID, r.Host, hubApprovals)
	switch {
	case len(note.Hashes) == 0:
		// Revoked since: it is among what is to be taken back.
	case pe == nil && remoteStatusFields(out)["approved"] == true:
		note.Unsure = before.Unsure
		a.setHubNoteLocked(caller.ClientID, note)
	case pe == nil || pe.Outcome == outcomeNotSent:
		a.setHubNoteLocked(caller.ClientID, before)
	}
	return out, pe
}

// noteHubSave writes down that caller is about to save hash under name on
// host, and returns the note as it was.
func (a *App) noteHubSave(caller rpcCaller, host, name, hash string) (before hubScript, pe *phoneError) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.clientGoneLocked(caller) {
		return before, &phoneError{outcomeNotSent, "revoked", errAccessRevoked.Error()}
	}
	before = a.hubNoteLocked(caller.ClientID, host, name)
	next := before
	next.Unsure = true
	next.Hashes = slices.DeleteFunc(slices.Clone(before.Hashes), func(h string) bool { return h == hash })
	if len(next.Hashes) >= maxHubScriptHashes {
		// The oldest goes, but not the one known to be there.
		i := slices.IndexFunc(next.Hashes, func(h string) bool { return h != before.Confirmed })
		next.Hashes = slices.Delete(next.Hashes, i, i+1)
	}
	next.Hashes = append(next.Hashes, hash)
	a.setHubNoteLocked(caller.ClientID, next)
	if err := a.saveStateLocked(); err != nil {
		a.setHubNoteLocked(caller.ClientID, before)
		return before, &phoneError{outcomeNotSent, "script_save_failed", "This phone could not write down who saved the script, so it was not sent: " + err.Error()}
	}
	return before, nil
}

// hubNoteLocked is what client is noted to have saved under name on host,
// without hashes if nothing. The caller holds a.mu.
func (a *App) hubNoteLocked(client, host, name string) hubScript {
	for _, s := range a.state.HubScripts[client] {
		if s.Host == host && s.Name == name {
			return s
		}
	}
	return hubScript{Host: host, Name: name}
}

// setHubNoteLocked replaces the note; without hashes it goes. The caller
// holds a.mu. Losing a removal to a restart is harmless: the code is compared
// before anything is deleted.
func (a *App) setHubNoteLocked(client string, note hubScript) {
	list := slices.DeleteFunc(slices.Clone(a.state.HubScripts[client]), func(s hubScript) bool { return s.Host == note.Host && s.Name == note.Name })
	if len(note.Hashes) > 0 {
		list = append(list, note)
	}
	if len(list) == 0 {
		delete(a.state.HubScripts, client)
		return
	}
	if a.state.HubScripts == nil {
		a.state.HubScripts = make(map[string][]hubScript)
	}
	a.state.HubScripts[client] = list
}

// dropHubScriptsLocked marks what client saved on other phones to be taken
// back. The caller holds a.mu and saves the state.
func (a *App) dropHubScriptsLocked(client, name string) {
	for _, s := range a.state.HubScripts[client] {
		a.state.HubScriptDrops = append(a.state.HubScriptDrops, hubScriptDrop{hubScript: s, ClientID: client, ClientName: name})
	}
	delete(a.state.HubScripts, client)
	a.kickHubScripts()
}

// kickHubScripts wakes hubScriptsLoop.
func (a *App) kickHubScripts() {
	select {
	case a.hub.scriptsKick <- struct{}{}:
	default:
	}
}

// hubDropsLocked are the scripts that are due to be taken back, by phone.
// Those on a phone this hub no longer reaches wait until it is added again.
// The caller holds a.mu.
func (a *App) hubDropsLocked() map[hubRemote][]hubScriptDrop {
	out := make(map[hubRemote][]hubScriptDrop)
	if a.state.Hub == nil {
		return out
	}
	now := a.now().UnixMilli()
	for _, r := range a.state.Hub.Remotes {
		for _, d := range a.state.HubScriptDrops {
			if d.Host == r.Host && d.AgainAt <= now {
				out[r] = append(out[r], d)
			}
		}
	}
	return out
}

// hubScriptsWait is how long hubScriptsLoop sleeps: wait while something is
// due, or less if something is due before that.
func (a *App) hubScriptsWait(wait time.Duration) (sleep time.Duration, pending bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.Hub == nil {
		return 0, false
	}
	now := a.now().UnixMilli()
	sleep = wait
	for _, d := range a.state.HubScriptDrops {
		if !slices.ContainsFunc(a.state.Hub.Remotes, func(r hubRemote) bool { return r.Host == d.Host }) {
			continue
		}
		pending = true
		if d.AgainAt > now {
			sleep = min(sleep, time.Duration(d.AgainAt-now)*time.Millisecond)
		}
	}
	return sleep, pending
}

// hubScriptsLoop takes scripts back as soon as a client is revoked, and again
// while a phone has not answered.
func (a *App) hubScriptsLoop(ctx context.Context) {
	wait := hubScriptsMinWait
	for {
		var again <-chan time.Time
		if sleep, pending := a.hubScriptsWait(wait); pending {
			again = time.After(sleep)
		}
		select {
		case <-ctx.Done():
			return
		case <-a.hub.scriptsKick:
			wait = hubScriptsMinWait
		case <-again:
			wait = min(2*wait, hubScriptsMaxWait)
		}
		a.settleHubScripts(ctx)
	}
}

// hubPhoneAnswered: a phone that just answered a call can also take scripts back.
func (a *App) hubPhoneAnswered(r hubRemote) {
	a.mu.Lock()
	pending := len(a.hubDropsLocked()[r]) > 0
	a.mu.Unlock()
	a.hub.mu.Lock()
	recent := a.now().Sub(a.hub.scriptsTried) < hubScriptsSeenWait
	a.hub.mu.Unlock()
	if pending && !recent {
		a.kickHubScripts()
	}
}

// settleHubScripts tries once to take back every script that is due.
func (a *App) settleHubScripts(ctx context.Context) {
	a.hub.settleMu.Lock()
	defer a.hub.settleMu.Unlock()
	a.hub.mu.Lock()
	a.hub.scriptsTried = a.now()
	a.hub.mu.Unlock()
	a.mu.Lock()
	due := a.hubDropsLocked()
	a.mu.Unlock()
	for r, drops := range due {
		if pe := a.takeBackAll(ctx, r, drops); pe != nil {
			log.Printf("[Hub] %s did not take back a revoked client's scripts yet (%s)", r.Name, pe.Code)
		}
	}
}

// takeBackBeforeRun takes back what is still to go under name on r, so that
// the first call a phone answers does not run it. An error means r cannot be
// asked now, and so cannot run anything either.
func (a *App) takeBackBeforeRun(ctx context.Context, r hubRemote, name string) *phoneError {
	var drops []hubScriptDrop
	a.mu.Lock()
	for _, d := range a.state.HubScriptDrops {
		if d.Host == r.Host && d.Name == name {
			drops = append(drops, d)
		}
	}
	a.mu.Unlock()
	if pe := a.takeBackAll(ctx, r, drops); pe != nil {
		return &phoneError{outcomeNotSent, pe.Code, pe.Msg}
	}
	return nil
}

// takeBackAll takes drops back from r until r cannot be asked. Each has its
// own turn, so another AI's save need not wait for all of them.
func (a *App) takeBackAll(ctx context.Context, r hubRemote, drops []hubScriptDrop) (pe *phoneError) {
	done := 0
	for _, d := range drops {
		var gone bool
		if gone, pe = a.takeBack(ctx, r, d); pe != nil {
			break
		}
		if gone {
			done++
		}
	}
	if done == 0 {
		return pe
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// Not saved: they are asked for again after a restart, which finds nothing.
	_ = a.saveStateLocked()
	log.Printf("[Hub] %s took back %d scripts of revoked clients", r.Name, done)
	return pe
}

// takeBack takes d back from r in its turn and crosses it off, or notes when
// to do it once more.
func (a *App) takeBack(ctx context.Context, r hubRemote, d hubScriptDrop) (gone bool, pe *phoneError) {
	unlock, ok := a.lockHubScripts(ctx, r.Host)
	if !ok {
		return false, &phoneError{outcomeNotSent, "request_cancelled", "The request ended before it was its turn to be sent to " + r.Name + "."}
	}
	defer unlock()
	a.mu.Lock()
	due := slices.ContainsFunc(a.state.HubScriptDrops, d.same)
	a.mu.Unlock()
	if !due { // done meanwhile
		return false, nil
	}
	now := a.now() // what arrives while the phone is asked may come after its answer
	if gone, pe = a.takeBackOn(ctx, r, d); !gone {
		return false, pe
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var left []hubScriptDrop
	for _, o := range a.state.HubScriptDrops {
		if o.same(d) {
			ms := now.UnixMilli()
			if !o.Unsure || o.AgainAt != 0 && max(o.AgainAt, o.LastAt) <= ms {
				continue
			}
			if o.AgainAt == 0 {
				o.AgainAt, o.LastAt = now.Add(hubClockSkew).UnixMilli(), now.Add(hubLastTakeBack).UnixMilli()
			} else if o.AgainAt <= ms {
				o.AgainAt = o.LastAt
			}
		}
		left = append(left, o)
	}
	a.state.HubScriptDrops = left
	return true, nil
}

// takeBackOn asks r to drop the script d. gone: nothing of the client's is
// left there under that name. An error means r cannot be asked now.
func (a *App) takeBackOn(ctx context.Context, r hubRemote, d hubScriptDrop) (gone bool, pe *phoneError) {
	ctx, cancel := context.WithTimeout(ctx, hubTakeBackBudget)
	defer cancel()
	as := rpcCaller{ClientID: d.ClientID, ClientName: d.ClientName, Scope: scopeFull}
	if d.Name == hubApprovals {
		out, pe := a.sendRemote(ctx, "phone_connections", map[string]any{"action": "list"}, as, r, true, map[string]any{hubRevokedMeta: true})
		if pe != nil {
			return false, pe
		}
		return remoteStatusFields(out)["taken_back"] == true, nil
	}
	out, pe := a.sendRemote(ctx, "phone_scripts", map[string]any{"action": "get", "name": d.Name}, as, r, true, map[string]any{hubRevokedMeta: true})
	if pe != nil {
		return false, pe
	}
	answer := remoteStatusFields(out)
	if answer["taken_back"] == true || answer["error_code"] == "script_not_found" {
		return true, nil
	}
	script, _ := answer["script"].(map[string]any)
	code, _ := script["code"].(string)
	if code == "" {
		return false, nil
	}
	hash := codeHash(code)
	if !slices.Contains(d.Hashes, hash) || a.othersSaved(d, hash) {
		return true, nil // someone else's by now
	}
	out, pe = a.sendRemote(ctx, "phone_scripts", map[string]any{"action": "delete", "name": d.Name}, as, r, true, map[string]any{hubRevokedMeta: true})
	if pe != nil {
		return false, pe
	}
	answer = remoteStatusFields(out)
	return answer["deleted"] == true || answer["error_code"] == "script_not_found", nil
}

// othersSaved: a client that still has access saved the same code there.
func (a *App) othersSaved(d hubScriptDrop, hash string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id := range a.state.HubScripts {
		if _, listed := a.state.Clients[id]; listed && slices.Contains(a.hubNoteLocked(id, d.Host, d.Name).Hashes, hash) {
			return true
		}
	}
	return false
}

// takesBack: a hub says it revoked the AI it speaks for (hubRevokedMeta).
func takesBack(caller rpcCaller, tool string, params map[string]any) bool {
	meta, _ := params["_meta"].(map[string]any)
	return caller.viaHub() && (tool == "phone_scripts" || tool == "phone_connections") && meta[hubRevokedMeta] == true
}

// takeBackScript answers it on the phone behind the hub: what that AI saved
// under the name goes, and an earlier version of someone else's comes back. A
// script that is there without a note of who saved it is answered as to any
// get: the hub knows the code it sent (takeBackOn).
func (a *App) takeBackScript(id any, args map[string]any, caller rpcCaller) map[string]any {
	name := optString(args, "name")
	if err := validateScriptName(name); err != nil {
		return scriptArgError(id, err.Error())
	}
	changed := a.scripts.dropSavedBy(caller.ClientID, name)
	if err := a.scripts.flush(); err != nil {
		return scriptToolResult(id, map[string]any{"error_code": "script_delete_failed", "error": err.Error()})
	}
	if changed {
		a.recordEvent(activityScriptDeleted, caller.ClientID, caller.displayName(), name, "")
	}
	// Only a script this AI wrote before the update is handed back for the hub to compare and delete.
	if s := a.scripts.getUnmarked(name); s != nil && s.CreatedBy == clipRunes(strings.TrimSpace(caller.displayName()), maxScriptCreatorRunes) {
		return scriptToolResult(id, map[string]any{"script": s})
	}
	return scriptToolResult(id, map[string]any{"taken_back": true})
}

// takeBackApproved is the same for the connections that AI let in here. It
// works with the switch off too: it only takes access away.
func (a *App) takeBackApproved(id any, caller rpcCaller) map[string]any {
	a.mu.Lock()
	a.dropApprovedLocked(controlClient{ClientID: caller.ClientID})
	_ = a.saveRevokesLocked() // settleRevokes reports it
	a.mu.Unlock()
	if err := a.settleRevokes(); err != nil {
		return errorResult(id, true, &phoneError{outcomeUnknown, "revoke_not_saved", "The access ended, but the phone could not save that."})
	}
	return textResult(id, marshalResult(map[string]any{"taken_back": true}), false)
}
