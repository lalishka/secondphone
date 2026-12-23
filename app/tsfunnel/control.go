package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
)

// The control API is how the Android app manages this process: it lists the
// connected clients, revokes them, pauses the server and hands over webhook
// deliveries. It listens on loopback only and accepts nothing but requests
// sealed with the per-launch LOCAL_SECRET (see locallink.go), so nothing
// reachable through the Funnel or the tailnet can call it, and neither can
// another app on the phone.

const defaultControlAddr = "127.0.0.1:19788"

const pausedMessage = "SecondPhone is paused on the device."

type controlClient struct {
	ClientID   string `json:"client_id"`
	ClientName string `json:"client_name"`
	CreatedAt  int64  `json:"created_at"`
	// by is the AI that revoked it, "" for the owner (unsavedRevokes).
	by string
}

type controlStatus struct {
	// ClientCount counts the clients that hold a token. Registering is open to
	// anyone who can reach the Funnel, so a registration alone is not access.
	ClientCount     int             `json:"client_count"`
	TokenCount      int             `json:"token_count"`
	RegisteredCount int             `json:"registered_count"`
	Clients         []controlClient `json:"clients"`
	Paused          bool            `json:"paused"`
	HubUpdates      bool            `json:"hub_updates"`
	// AgentConnections is the owner's switch for phone_connections (connections.go).
	AgentConnections bool `json:"agent_connections"`
	// HubPins is how many hubs may call this phone (the app shows the hub window switch only then).
	HubPins int `json:"hub_pins"`
	// Webhook is the outcome of recent webhook deliveries, for the app's
	// status line. It holds no URL, secret or notification content.
	Webhook webhookStatus `json:"webhook"`
	// Pairing is the state of the wrong-code limiter. The limit is global, so
	// anyone who can reach the consent page can keep it locked; the app shows
	// the lock and lets the owner lift it.
	Pairing controlPairing `json:"pairing"`
	// Tailscale is the live node health (online state, key expiry, runtime
	// auth URL) once tsnet.Up has finished.
	Tailscale *tailscaleHealth `json:"tailscale,omitempty"`
	// The built-in recipes and the saved scripts, without their code.
	Scripts []scriptSummary `json:"scripts"`
	// OwnerSessionCount is the number of browsers signed in as the owner
	// (consent pages). Revoke All signs them out too, so the app offers
	// it while any is left even with no client connected.
	OwnerSessionCount int `json:"owner_session_count"`
	// Activity is the latest tool call; the log itself is /control/activity.
	Activity activitySummary `json:"activity"`
	// PhoneApproval is a consent waiting for the owner's tap, absent when none.
	PhoneApproval *controlPhoneApproval `json:"phone_approval,omitempty"`
}

type controlPairing struct {
	OwnerResetRequired bool `json:"owner_reset_required"`
	// Failures is the number of wrong codes counted at the moment.
	Failures int `json:"failures"`
	// LockedForMS is how much longer pairing stays locked; 0 when it is open.
	LockedForMS int64 `json:"locked_for_ms"`
}

func (a *App) isPaused() bool { return a.paused.Load() }

// setPaused sets the kill switch and reports whether that changed it.
func (a *App) setPaused(paused bool) bool {
	if a.paused.Swap(paused) == paused {
		return false
	}
	if paused {
		a.mu.Lock()
		a.endUsbArmLocked()
		a.agentWindowUntil = time.Time{}
		if p := a.phoneApproval; p != nil && p.by.ClientID != "" {
			a.phoneApproval = nil // an AI's approval nobody has collected yet
		}
		a.mu.Unlock()
		a.dropRelayTrial()
	} else {
		a.kickHubScripts()
	}
	log.Printf("[Control] paused=%v", paused)
	return true
}

// connectedLocked returns the ids of the clients that hold at least one
// token. The caller holds a.mu.
func (a *App) connectedLocked() map[string]bool {
	ids := make(map[string]bool)
	for _, t := range a.state.Tokens {
		ids[t.ClientID] = true
	}
	return ids
}

// clientRowLocked is how a client is listed. The caller holds a.mu.
func (a *App) clientRowLocked(id string) controlClient {
	c := controlClient{ClientID: id, ClientName: id}
	if rec, ok := a.state.Clients[id]; ok {
		c.CreatedAt = rec.CreatedAt
		if rec.ClientName != "" {
			c.ClientName = rec.ClientName
		}
	}
	return c
}

func (a *App) controlStatus() controlStatus {
	// The app asks every few seconds: a revoke that could not be saved is
	// tried again here, and stays on the list until it is.
	_ = a.settleRevokes()
	// Before a.mu: the log may be busy writing, and Revoke needs a.mu.
	activity := a.activity.summary()
	a.mu.Lock()
	defer a.mu.Unlock()
	st := controlStatus{
		TokenCount:       len(a.state.Tokens),
		RegisteredCount:  len(a.state.Clients),
		Clients:          []controlClient{},
		Paused:           a.isPaused(),
		HubUpdates:       a.hubUpdates.Load(),
		AgentConnections: a.agentConn.Load(),
		HubPins:          len(a.state.HubPins),
		Webhook:          a.webhooks.snapshot(),
		Activity:         activity,
	}
	if wd := a.watchdog.Load(); wd != nil {
		st.Tailscale = wd.snapshot()
	}
	st.Pairing = a.pairingStatusLocked()
	st.PhoneApproval = a.phoneApprovalStatusLocked()
	st.OwnerSessionCount = a.ownerSessionCountLocked() + a.unsaved.sessions
	if a.scripts != nil {
		st.Scripts = append(a.recipeSummaries(), a.scripts.list()...)
	}
	st.Clients = append(st.Clients, a.clientRowsLocked()...)
	st.ClientCount = len(st.Clients)
	return st
}

// clientRowsLocked lists everyone with access: the clients with a token, the
// hubs pinned here, and those whose revoke is not saved yet. The caller holds
// a.mu.
func (a *App) clientRowsLocked() []controlClient {
	var rows []controlClient
	for id := range a.connectedLocked() {
		rows = append(rows, a.clientRowLocked(id))
	}
	rows = append(rows, a.hubClientsLocked()...)
	for _, c := range a.unsaved.clients {
		rows = append(rows, c)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CreatedAt != rows[j].CreatedAt {
			return rows[i].CreatedAt < rows[j].CreatedAt
		}
		return rows[i].ClientID < rows[j].ClientID
	})
	return rows
}

// revokeAll drops every client registration, access and refresh token,
// pending authorization code, owner browser session and pending script
// approval in one step, so nothing issued before the call
// works after it. The scripts AIs saved go too; the owner's stay. It reports
// how many connected clients and tokens were cut off; err is set when that
// could not be written to disk: access ends either way, but everyone stays
// listed until it is (settleRevokes). Every in-flight MCP request and script
// is cancelled, and an owner-page change still on its way is refused
// (ownerGate).
func (a *App) revokeAll() (clients, tokens int, err error) {
	a.ownerGate.Lock()
	defer a.ownerGate.Unlock()
	a.mu.Lock()
	a.authGen.Add(1)
	var rows []controlClient
	for id := range a.connectedLocked() {
		rows = append(rows, a.clientRowLocked(id))
	}
	rows = append(rows, a.hubClientsLocked()...)
	sessions := a.ownerSessionCountLocked()
	tokens = len(a.state.Tokens)
	a.state.Clients = make(map[string]OAuthClient)
	a.state.Tokens = make(map[string]TokenRecord)
	clear(a.devices)
	a.authCodes = make(map[string]AuthCodeRecord)
	// The owner's browser sessions go too: after Revoke All nothing issued
	// before it works remotely.
	a.state.OwnerSessions = make(map[string]OwnerSessionRecord)
	// And every hub pinned here.
	a.state.HubPins = nil
	a.phoneApproval = nil
	a.endUsbArmLocked()
	a.agentWindowUntil = time.Time{}
	a.beginRevokeLocked(rows...)
	a.unsaved.all = true
	a.unsaved.sessions += sessions
	for id := range a.unsaved.clients {
		if !strings.HasPrefix(id, "hub-") {
			clients++
		}
	}
	a.dropScriptsLocked("")
	for id := range a.state.HubScripts {
		a.dropHubScriptsLocked(id, "")
	}
	_ = a.saveRevokesLocked() // settleRevokes reports it
	a.mu.Unlock()
	a.cancelRuns("")
	a.dropRelayTrial()
	if a.lease != nil {
		a.lease.clear()
	}
	return clients, tokens, a.settleRevokes()
}

// revokeClient drops one client's registration, access/refresh tokens, pending
// authorization codes, saved scripts, and active screen lease without
// disturbing other clients. With an err it is cut off but not saved: it stays
// listed, and found, until it is (settleRevokes).
func (a *App) revokeClient(clientID string) (found bool, tokens int, err error) {
	return a.revokeClientBy(clientID, "")
}

// revokeClientBy is revokeClient with the name of the AI that asked for it
// (connections.go), or "" for the owner.
func (a *App) revokeClientBy(clientID, by string) (found bool, tokens int, err error) {
	if strings.HasPrefix(clientID, "hub-") {
		found, _, err := a.unpinHubBy(clientID, by)
		return found, 0, err
	}
	a.mu.Lock()
	row := a.clientRowLocked(clientID)
	row.by = by
	_, hadClient := a.state.Clients[clientID]
	delete(a.state.Clients, clientID)
	for tok, rec := range a.state.Tokens {
		if rec.ClientID == clientID {
			delete(a.state.Tokens, tok)
			tokens++
		}
	}
	hadCode := false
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
	_, unsaved := a.unsaved.clients[clientID]
	found = hadClient || tokens > 0 || hadCode
	if found {
		a.beginRevokeLocked(row)
		_ = a.saveRevokesLocked() // settleRevokes reports it
	}
	found = found || unsaved
	a.mu.Unlock()
	// Its scripts and requests in flight stop where they stand.
	a.cancelRuns(clientID)
	if a.lease != nil {
		a.lease.clearOwner(clientID)
	}
	if found {
		err = a.settleRevokes()
	}
	return found, tokens, err
}

func writeControlJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *App) controlHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/control/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		writeControlJSON(w, http.StatusOK, a.controlStatus())
	})
	mux.HandleFunc("/control/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		var body struct {
			ClientID string `json:"client_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "client_id is required"})
			return
		}
		clientID := strings.TrimSpace(body.ClientID)
		if clientID == "" {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "client_id is required"})
			return
		}
		found, tokens, err := a.revokeClient(clientID)
		if !found {
			writeControlJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "client_not_found"})
			return
		}
		log.Printf("[Control] revoke: client=%s tokens=%d", clientID, tokens)
		if err != nil {
			log.Printf("[Control] revoke could not persist state: %v", err)
			writeControlJSON(w, http.StatusInternalServerError, map[string]any{
				"ok": false, "error": "persist_failed", "client_id": clientID, "revoked_tokens": tokens,
			})
			return
		}
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "client_id": clientID, "revoked_tokens": tokens})
	})
	mux.HandleFunc("/control/revoke_all", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		clients, tokens, err := a.revokeAll()
		log.Printf("[Control] revoke_all: %d clients, %d tokens", clients, tokens)
		if err != nil {
			log.Printf("[Control] revoke_all could not persist state: %v", err)
			writeControlJSON(w, http.StatusInternalServerError, map[string]any{
				"ok": false, "error": "persist_failed", "revoked_clients": clients, "revoked_tokens": tokens,
			})
			return
		}
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked_clients": clients, "revoked_tokens": tokens})
	})
	mux.HandleFunc("/control/pause", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		var body struct {
			Paused *bool `json:"paused"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil || body.Paused == nil {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "paused (boolean) is required"})
			return
		}
		// The app repeats its setting on every poll that finds it different,
		// and hands it to a new process at launch; only a change is recorded.
		if changed := a.setPaused(*body.Paused); changed {
			kind := activityResumed
			if *body.Paused {
				kind = activityPaused
			}
			a.recordEvent(kind, "", "", "", "")
		}
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": a.isPaused()})
	})
	mux.HandleFunc("/control/pairing_unlock", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		failures := a.unlockPairing()
		a.recordEvent(activityPairingUnlocked, "", "", "", "")
		log.Printf("[Control] pairing unlocked (wrong codes cleared: %d)", failures)
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared_failures": failures})
	})
	mux.HandleFunc("/control/phone-approval", a.controlPhoneApprovalDecide)
	mux.HandleFunc("/control/usb-approval", a.controlUsbApproval)
	mux.HandleFunc("/control/hub-window", a.controlHubWindow)
	mux.HandleFunc("/control/remote-resume", a.controlRemoteResume)
	mux.HandleFunc("/control/agent-connections", a.controlAgentConnections)
	mux.HandleFunc("/control/update", a.controlUpdate)
	mux.HandleFunc("/control/webhook", a.handleControlWebhook)
	mux.HandleFunc("/control/script-update", a.controlScriptUpdate)
	mux.HandleFunc("/control/script-delete", a.controlScriptDelete)
	mux.HandleFunc("/control/script-get", a.controlScriptGet)
	mux.HandleFunc("/control/activity", a.controlActivity)
	mux.HandleFunc("/control/activity-clear", a.controlActivityClear)
	mux.HandleFunc("/control/network", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		var body struct {
			Ifaces       string `json:"ifaces"`
			DefaultIface string `json:"default_iface"`
			DNS          string `json:"dns"`
			Online       *bool  `json:"online"`
			Reason       string `json:"reason"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body); err != nil {
			writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_json"})
			return
		}
		online := true
		if body.Online != nil {
			online = *body.Online
		}
		rctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		rebound, err := a.net.applyUpdate(rctx, body.Ifaces, body.DefaultIface, body.DNS, online, strings.TrimSpace(body.Reason))
		cancel()
		if rebound {
			if wd := a.watchdog.Load(); wd != nil {
				wd.recheckSoon()
			}
		}
		resp := map[string]any{
			"ok":      err == nil,
			"online":  online,
			"rebound": rebound,
		}
		if err != nil {
			resp["error"] = err.Error()
			writeControlJSON(w, http.StatusBadGateway, resp)
			return
		}
		writeControlJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeControlJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not_found"})
	})

	// Fail closed: only a request sealed with the link secret reaches the mux,
	// and without a configured secret nothing does.
	return a.link.handler(mux)
}

// loopbackAddr rejects a control address that would be reachable from
// anywhere but this device.
func loopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return errors.New("LOCAL_CONTROL_ADDR must be a loopback IP address, got " + host)
	}
	return nil
}

// serveControl keeps the control API up for the life of the process. The
// port can still be held for a moment by the instance this one replaces, so
// a failed bind is retried instead of being fatal.
func (a *App) serveControl(addr string) {
	if err := loopbackAddr(addr); err != nil {
		log.Printf("[Control] disabled: %v", err)
		return
	}
	srv := &http.Server{Handler: a.controlHandler(), ReadHeaderTimeout: 5 * time.Second}
	lastErr := ""
	for {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			if msg := err.Error(); msg != lastErr {
				lastErr = msg
				log.Printf("[Control] listen %s failed, retrying: %v", addr, err)
			}
			time.Sleep(2 * time.Second)
			continue
		}
		emit("CONTROL_LISTENING=%s", addr)
		err = srv.Serve(ln)
		log.Printf("[Control] stopped: %v", err)
		lastErr = ""
		time.Sleep(time.Second)
	}
}

// readControlBody decodes a small JSON body of a POST to the control API.
func readControlBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Method != http.MethodPost {
		writeControlJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(v); err != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_json"})
		return false
	}
	return true
}

// writeScriptStoreError answers a failed script change.
func writeScriptStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errScriptNotFound):
		writeControlJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "script_not_found"})
	case errors.Is(err, errScriptChanged):
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "script_changed"})
	default:
		writeControlJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "persist_failed"})
	}
}

// controlScriptUpdate switches a saved script on or off and approves or
// withdraws it: {name, code_hash, enabled?, approved?}. code_hash is the
// version the app showed; a script saved again since is not changed
// (409 script_changed).
func (a *App) controlScriptUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		CodeHash string `json:"code_hash"`
		Enabled  *bool  `json:"enabled"`
	}
	if !readControlBody(w, r, &body) {
		return
	}
	if body.CodeHash == "" {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "code_hash_required"})
		return
	}
	if spec, ok := a.recipe(body.Name); ok {
		a.controlRecipeSwitch(w, spec, body.CodeHash, body.Enabled)
		return
	}
	prev, _ := a.scripts.get(body.Name)
	s, err := a.scripts.setFlagsIfHash(body.Name, body.CodeHash, nil, body.Enabled)
	if err != nil {
		writeScriptStoreError(w, err)
		return
	}
	if prev != nil && s.Enabled != prev.Enabled {
		kind := activityScriptDisabled
		if s.Enabled {
			kind = activityScriptEnabled
		}
		a.recordEvent(kind, "", "", s.Name, "")
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "script": s.summary()})
}

// controlScriptDelete deletes a saved script: {name, code_hash}, bound to the
// version the app showed like controlScriptUpdate.
func (a *App) controlScriptDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		CodeHash string `json:"code_hash"`
	}
	if !readControlBody(w, r, &body) {
		return
	}
	if body.CodeHash == "" {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "code_hash_required"})
		return
	}
	if _, ok := a.recipe(body.Name); ok {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "built_in_recipe"})
		return
	}
	if err := a.scripts.deleteIfHash(body.Name, body.CodeHash); err != nil {
		writeScriptStoreError(w, err)
		return
	}
	a.recordEvent(activityScriptDeleted, "", "", body.Name, "")
	log.Printf("[Control] deleted a saved script")
	writeControlJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// controlScriptGet returns one saved script with its code, for the app to
// show the owner: {name}.
func (a *App) controlScriptGet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if !readControlBody(w, r, &body) {
		return
	}
	if spec, ok := a.recipe(body.Name); ok {
		code, _ := a.recipeSource(spec)
		writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "script": map[string]any{"name": spec.Name, "description": spec.Description, "code": code}, "code_hash": spec.SHA256})
		return
	}
	s, ok := a.scripts.get(body.Name)
	if !ok {
		writeControlJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "script_not_found"})
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "script": s, "code_hash": codeHash(s.Code)})
}

// recipeSummaries are the built-in recipes as the app lists them: approved,
// with the owner's switch as enabled.
func (a *App) recipeSummaries() []scriptSummary {
	out := make([]scriptSummary, 0, len(a.recipes))
	for _, spec := range a.recipes {
		out = append(out, scriptSummary{Name: spec.Name, Description: spec.Description, CreatedBy: "SecondPhone",
			Approved: true, Enabled: a.recipeOn(spec.Name), CodeHash: spec.SHA256, Recipe: true})
	}
	return out
}

// controlRecipeSwitch sets the owner's switch for a built-in recipe. Only
// enabled counts; the hash is the code the app showed.
func (a *App) controlRecipeSwitch(w http.ResponseWriter, spec recipeSpec, hash string, enabled *bool) {
	if enabled == nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "enabled_required"})
		return
	}
	if hash != spec.SHA256 {
		writeControlJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "script_changed"})
		return
	}
	was := a.recipeOn(spec.Name)
	if err := a.scripts.setRecipeSwitch(spec.Name, *enabled); err != nil {
		writeScriptStoreError(w, err)
		return
	}
	if was != *enabled {
		kind := activityScriptDisabled
		if *enabled {
			kind = activityScriptEnabled
		}
		a.recordEvent(kind, "", "", spec.Name, "")
	}
	for _, s := range a.recipeSummaries() {
		if s.Name == spec.Name {
			writeControlJSON(w, http.StatusOK, map[string]any{"ok": true, "script": s})
		}
	}
}
