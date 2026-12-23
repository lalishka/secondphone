package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// PersistedState is everything that survives a restart. There is no static
// or admin credential in it: the only way to reach /mcp is a token issued
// through the pairing-code flow, or approved by a policy signed with the key
// the owner pinned with that code. Revoke All drops the tokens and that key,
// so it revokes all access.
type PersistedState struct {
	Clients map[string]OAuthClient `json:"clients"`
	Tokens  map[string]TokenRecord `json:"tokens"`
	// Pairing is the wrong-code count and lockout, kept so that a restart
	// does not hand a guesser a fresh set of attempts.
	Pairing *pairingState `json:"pairing,omitempty"`
	// OwnerSessions are the owner's browser sessions for consent pages, filed under
	// tokenHash of the cookie value. The cookie itself is never stored.
	OwnerSessions map[string]OwnerSessionRecord `json:"owner_sessions,omitempty"`
	// Hub is this phone's name and the other phones it reaches as a hub;
	// HubPins are the hubs whose calls this phone accepts (hub.go).
	Hub     *hubState `json:"hub,omitempty"`
	HubPins []hubPin  `json:"hub_pins,omitempty"`
	// ReadOnlyHubs are the keys of hubs that were taken off while they could
	// only read. An AI that ties one again gives it no more; the cable does.
	ReadOnlyHubs []string `json:"read_only_hubs,omitempty"`
	// HubWindow is the owner's choice to take hub calls only for an hour
	// after tapping SecondPhone on this phone (hub.go). Off when absent.
	HubWindow hubWindow `json:"hub_window,omitempty"`
	// RemoteResume is the owner's choice to let a directly connected AI
	// with phone:control call phone_resume. Off when absent: a Pause then
	// ends only on the phone or over its USB cable.
	RemoteResume bool `json:"remote_resume,omitempty"`
	// ScriptDrops are the revoked clients and hubs whose scripts may still be
	// in the script file, which is written after this one (revoke.go).
	ScriptDrops []string `json:"script_drops,omitempty"`
	// HubScripts are the scripts each client saved through this phone on the
	// phones behind it, by client id; HubScriptDrops are those of revoked
	// clients that are still to be taken back there (hub_scripts.go).
	HubScripts     map[string][]hubScript `json:"hub_scripts,omitempty"`
	HubScriptDrops []hubScriptDrop        `json:"hub_script_drops,omitempty"`
}

type OAuthClient struct {
	ClientID string `json:"client_id"`
	// ClientSecret is sent to the client once, in the registration answer.
	// What is stored is ClientSecretHash; a state file written by an earlier
	// version still has the secret here until it is loaded.
	ClientSecret     string `json:"client_secret,omitempty"`
	ClientSecretHash string `json:"client_secret_hash,omitempty"`
	// SecretRequired is set for clients registered since the token endpoint
	// started checking client_secret. Older confidential clients were never
	// asked for theirs, so for them it is checked only when it is sent.
	SecretRequired          bool     `json:"secret_required,omitempty"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	CreatedAt               int64    `json:"created_at"`
	// ApprovedBy is the AI that let it in (connections.go), nil for the owner.
	ApprovedBy   *approver `json:"approved_by,omitempty"`
	consentUntil time.Time // preserve an open consent page during registration churn
	inWindow     bool      // registered while the owner's pairing window was open
}

// TokenRecord is one access token and the refresh token issued with it.
// Neither token is stored: the record is filed under the hash of the access
// token and holds the hash of the refresh token (see tokenHash). Times are
// Unix milliseconds.
type TokenRecord struct {
	ClientID string `json:"client_id"`
	Scope    string `json:"scope"`
	// RefreshToken is only read from state files written before tokens were
	// hashed. Loading moves it to RefreshHash.
	RefreshToken string `json:"refresh_token,omitempty"`
	RefreshHash  string `json:"refresh_hash,omitempty"`
	// ExpiresAt is when the access token stops working.
	ExpiresAt int64 `json:"expires_at"`
	// RefreshRetiredAt is only read from state files written by 0.4.6 and
	// older, which replaced a refresh token at each use: it marks one that was
	// replaced. It works for the client that names itself (exchangeRefresh).
	RefreshRetiredAt int64 `json:"refresh_retired_at,omitempty"`
}

func (a *App) loadState() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.readStateLocked()
	if a.state.Clients == nil {
		a.state.Clients = make(map[string]OAuthClient)
	}
	if a.state.Tokens == nil {
		a.state.Tokens = make(map[string]TokenRecord)
	}
	if a.state.OwnerSessions == nil {
		a.state.OwnerSessions = make(map[string]OwnerSessionRecord)
	}
	for id, c := range a.state.Clients {
		c.ClientName = cleanClientName(c.ClientName)
		a.state.Clients[id] = c
	}
	a.purgeOwnerSessionsLocked(a.now())
	a.hashStoredSecretsLocked()
	a.restorePairingLocked()
	a.adoptLegacyTokensLocked(a.now())
	a.purgeTokensLocked(a.now())
	a.pruneUnlinkedLocked("")
	a.dropNotedScriptsLocked()
	// Rewriting on load also drops fields older versions stored, and replaces
	// tokens an older version stored in the clear with their hashes.
	if err := a.saveStateLocked(); err != nil {
		log.Printf("[State] Could not write the state file: %v", err)
	}
}

// readStateLocked reads the state file into a.state. A file that is there
// but cannot be used is never overwritten: it is moved aside, so whatever
// can be recovered from it still can, and the server starts with no clients.
// If it cannot even be moved, nothing is written for this run. The caller
// holds a.mu.
func (a *App) readStateLocked() {
	raw, err := os.ReadFile(a.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		if len(bytes.TrimSpace(raw)) == 0 {
			// Nothing was ever written to it; there is nothing to keep.
			return
		}
		var st PersistedState
		if err = json.Unmarshal(raw, &st); err == nil {
			a.state = st
			return
		}
	}
	aside := fmt.Sprintf("%s.unreadable-%d", a.statePath, a.now().UnixMilli())
	if mvErr := os.Rename(a.statePath, aside); mvErr != nil {
		a.stateReadOnly = true
		log.Printf("[State] The state file cannot be read (%v) or moved aside (%v). Paired clients are not loaded and nothing will be saved until this is fixed.", err, mvErr)
		return
	}
	log.Printf("[State] The state file could not be read (%v). It was kept as %s; clients have to be paired again.", err, filepath.Base(aside))
}

// pruneUnlinkedLocked keeps at most maxUnlinkedClients registrations that
// hold neither a token nor a pending approval, dropping the oldest first. A
// paired client is never touched. keep (the registration being answered right
// now) is shed instead when all the others belong to a pairing the owner has
// under way: registered in the pairing window, or with a consent page opened
// in it. Registrations from outside the window always make way, however fresh:
// anyone can make them, so they must not keep the owner's next AI out.
// The caller holds a.mu.
func (a *App) pruneUnlinkedLocked(keep string) int {
	linked := a.connectedLocked()
	a.expireDevicesLocked(a.now())
	for _, g := range a.devices {
		linked[g.clientID] = true
	}
	if p := a.livePhoneApprovalLocked(); p != nil {
		linked[p.d.ClientID] = true
	}
	now := a.now()
	for key, rec := range a.authCodes {
		if now.UnixMilli() >= rec.ExpiresAt {
			delete(a.authCodes, key)
			continue
		}
		linked[rec.ClientID] = true
	}
	// What an AI let in ends with it, so it stays known as long as that has
	// access, also when its own sign-in has run out.
	var approvers []string
	for _, p := range a.state.HubPins {
		if p.AddedBy != nil {
			approvers = append(approvers, p.AddedBy.ClientID)
		}
	}
	for id, c := range a.state.Clients {
		if linked[id] && c.ApprovedBy != nil {
			approvers = append(approvers, c.ApprovedBy.ClientID)
		}
	}
	for _, id := range approvers {
		linked[id] = true
	}
	var unlinked []OAuthClient
	for id, c := range a.state.Clients {
		if !linked[id] {
			unlinked = append(unlinked, c)
		}
	}
	excess := len(unlinked) - maxUnlinkedClients
	if excess <= 0 {
		return 0
	}
	sort.Slice(unlinked, func(i, j int) bool {
		if (unlinked[i].ClientID == keep) != (unlinked[j].ClientID == keep) {
			return unlinked[j].ClientID == keep
		}
		if unlinked[i].CreatedAt != unlinked[j].CreatedAt {
			return unlinked[i].CreatedAt < unlinked[j].CreatedAt
		}
		return unlinked[i].ClientID < unlinked[j].ClientID
	})
	removed := 0
	for _, c := range unlinked {
		fresh := c.inWindow && now.Before(time.Unix(c.CreatedAt, 0).Add(deviceTTL))
		if keep != "" && c.ClientID != keep && (fresh || now.Before(c.consentUntil)) {
			continue
		}
		delete(a.state.Clients, c.ClientID)
		removed++
		if removed == excess {
			break
		}
	}
	return removed
}

// errStateReadOnly is returned while an unusable state file is still in
// place (see readStateLocked).
var errStateReadOnly = errors.New("state file is unreadable and was left untouched")

// saveStateLocked writes the state through a temporary file, so a process
// killed mid-write cannot leave a truncated state behind. The file is synced
// before it replaces the old one and the directory after, so a power loss
// right after a pairing cannot bring back the state from before it, or an
// empty file under the right name.
func (a *App) saveStateLocked() error {
	if a.stateReadOnly {
		return errStateReadOnly
	}
	b, err := json.MarshalIndent(a.state, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(a.statePath, b); err != nil {
		return err
	}
	a.unsaved.state = false
	return nil
}

// writeFileAtomic replaces path with data through a temporary file, so a
// process killed mid-write cannot leave a truncated file behind. The file is
// synced before it replaces the old one and the directory after, so a power
// loss cannot bring back the old content or an empty file under the name.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	// Not every filesystem lets a directory be synced; the rename has
	// happened either way.
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}
