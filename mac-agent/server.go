package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	serverVersion = "0.1.0"

	// Wrong pairing codes count across code rotations and restarts. The tenth
	// has no time-based bypass: only the owner, on this machine, clears it.
	pairingFreeAttempts = 5
	pairingBaseLockout  = 30 * time.Second
	pairingMaxLockout   = 15 * time.Minute
	pairingHardLimit    = 10
	pairingCodeTTL      = 10 * time.Minute

	authCodeTTL       = 2 * time.Minute
	accessTokenTTL    = time.Hour
	refreshTokenTTL   = 60 * 24 * time.Hour
	refreshReuseGrace = 30 * time.Second

	maxUnpairedClients = 20
	maxPendingCodes    = 20
	maxMCPBody         = 1 << 20
	maxFormBody        = 64 << 10

	consentCSP = "default-src 'none'; style-src 'unsafe-inline'; form-action 'self' https: http://127.0.0.1:* http://localhost:* http://[::1]:*; frame-ancestors 'none'; base-uri 'none'"
)

type clientRec struct {
	Name      string   `json:"name"`
	Redirects []string `json:"redirects"`
	Created   int64    `json:"created"`
	// Link is the hash of the owner link key the client registered through.
	Link string `json:"link,omitempty"`
}

// A grant is one approved client. Only token hashes are stored.
type grant struct {
	Client          string `json:"client"`
	ReadOnly        bool   `json:"readOnly"`
	AccessHash      string `json:"accessHash"`
	AccessExpires   int64  `json:"accessExpires"`
	RefreshHash     string `json:"refreshHash"`
	PrevRefreshHash string `json:"prevRefreshHash,omitempty"`
	Rotated         int64  `json:"rotated"`
}

type state struct {
	Clients         map[string]*clientRec `json:"clients"`
	Grants          []*grant              `json:"grants"`
	PairFailures    int                   `json:"pairFailures"`
	PairLockedUntil int64                 `json:"pairLockedUntil"`
}

type pendingCode struct {
	client, redirect, challenge string
	readOnly                    bool
	expires                     time.Time
}

// Server is the OAuth 2.1 authorization server and the MCP endpoint in one.
type Server struct {
	base      string // https://<device host>
	statePath string
	// The owner's policy and the approval log sit beside the state file.
	policyPath, approvalsPath string
	localKey                  ed25519.PublicKey // verifies local tokens
	logMu                     sync.Mutex
	policyProblem             string
	tools                     []Tool
	muse                      *museBridge
	media                     *mediaStore
	limiter                   rateLimiter
	runs                      chan struct{}

	now    func() time.Time
	notify func(code string) // tells the owner, locally, the pairing code

	mu          sync.Mutex
	st          state
	pairCode    string
	pairExpires time.Time
	codes       map[string]pendingCode // by hash of the authorization code
	held        map[string]bool        // clients already recorded as held
}

func newServer(base, statePath string, tools []Tool) (*Server, error) {
	s := &Server{base: strings.TrimRight(base, "/"), statePath: statePath, tools: tools,
		runs: make(chan struct{}, maxConcurrentRuns), now: time.Now, notify: func(string) {},
		codes: map[string]pendingCode{}, held: map[string]bool{},
		policyPath: filepath.Join(filepath.Dir(statePath), "owner.json"), approvalsPath: filepath.Join(filepath.Dir(statePath), "approvals.jsonl")}
	raw, err := os.ReadFile(statePath)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		// A state file that does not parse is left alone for the owner to look at.
		if err := json.Unmarshal(raw, &s.st); err != nil {
			return nil, fmt.Errorf("%s: %w", statePath, err)
		}
	}
	if s.st.Clients == nil {
		s.st.Clients = map[string]*clientRec{}
	}
	return s, nil
}

// saveLocked writes the state file. The caller holds s.mu.
func (s *Server) saveLocked() {
	raw, err := json.MarshalIndent(&s.st, "", " ")
	if err == nil {
		err = writePrivate(s.statePath, raw)
	}
	if err != nil {
		logf("state not saved: %v", err)
	}
}

// writePrivate replaces path with data, readable by the owner only.
func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func randomToken(prefix string) string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (s *Server) unlockPairing() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.PairFailures, s.st.PairLockedUntil = 0, 0
	s.saveLocked()
}

func (s *Server) revokeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.Grants = nil
	s.st.Clients = map[string]*clientRec{}
	s.codes = map[string]pendingCode{}
	s.saveLocked()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if s.media != nil && strings.HasPrefix(r.URL.Path, "/media/") {
		s.media.serve(w, r, s.now())
		return
	}
	// A path under /k/<key> is the same service reached through an owner link.
	// Every key is served alike; only the owner's policy knows the right one.
	path, iss, link := r.URL.Path, s.base, ""
	if m := linkPath.FindStringSubmatch(path); m != nil {
		link, path = m[1], m[2]
	} else if m := wellKnownLink.FindStringSubmatch(path); m != nil {
		path, link = m[1], m[2]
	}
	if link != "" {
		iss, link = s.base+"/k/"+link, hashOf(link)
	}
	switch path {
	case "/health":
		writeJSON(w, 200, map[string]any{"ok": true, "service": "secondphone-mac", "version": serverVersion})
	case "/.well-known/oauth-authorization-server", "/.well-known/openid-configuration":
		writeJSON(w, 200, map[string]any{
			"issuer":                                iss,
			"authorization_endpoint":                iss + "/oauth/authorize",
			"token_endpoint":                        iss + "/oauth/token",
			"registration_endpoint":                 iss + "/oauth/register",
			"response_types_supported":              []string{"code"},
			"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported":      []string{"S256"},
			"token_endpoint_auth_methods_supported": []string{"none"},
		})
	case "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp":
		writeJSON(w, 200, map[string]any{"resource": iss + "/mcp", "authorization_servers": []string{iss},
			"bearer_methods_supported": []string{"header"}})
	case "/oauth/register":
		s.handleRegister(w, r, link)
	case "/oauth/authorize":
		s.handleAuthorize(w, r, iss)
	case "/oauth/token":
		s.handleToken(w, r)
	case "/mcp":
		s.handleMCP(w, r, iss)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, code int, kind, desc string) {
	writeJSON(w, code, map[string]string{"error": kind, "error_description": desc})
}

// validRedirect allows https anywhere and plain http only to this machine's
// loopback, with no fragment and no credentials.
func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2000 || u.Host == "" || u.Fragment != "" || u.User != nil || strings.Contains(raw, "#") {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		host := u.Hostname()
		ip := net.ParseIP(host)
		return host == "localhost" || ip != nil && ip.IsLoopback()
	}
	return false
}

// validResource accepts this server's MCP address, plain or under an owner link.
func (s *Server) validResource(resource string) bool {
	rest, ok := strings.CutPrefix(resource, s.base)
	if m := linkPath.FindStringSubmatch(rest); m != nil {
		rest = m[2]
	}
	return resource == "" || ok && rest == "/mcp"
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request, link string) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Name      string   `json:"client_name"`
		Redirects []string `json:"redirect_uris"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxFormBody)).Decode(&req); err != nil {
		oauthError(w, 400, "invalid_client_metadata", "body must be JSON")
		return
	}
	if len(req.Redirects) == 0 || len(req.Redirects) > 5 {
		oauthError(w, 400, "invalid_redirect_uri", "1 to 5 redirect_uris are required")
		return
	}
	for _, u := range req.Redirects {
		if !validRedirect(u) {
			oauthError(w, 400, "invalid_redirect_uri", "redirect_uris must be https, or http on loopback")
			return
		}
	}
	if len([]rune(req.Name)) > 80 {
		req.Name = string([]rune(req.Name)[:80])
	}
	id := "client_" + randomToken("")[:22]
	s.mu.Lock()
	s.st.Clients[id] = &clientRec{Name: req.Name, Redirects: req.Redirects, Created: s.now().UnixNano(), Link: link}
	s.pruneClientsLocked(id)
	s.saveLocked()
	s.mu.Unlock()
	writeJSON(w, 201, map[string]any{"client_id": id, "client_name": req.Name, "redirect_uris": req.Redirects,
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}})
}

// pruneClientsLocked forgets the oldest clients nobody approved, so open
// registration cannot grow the state file without bound.
func (s *Server) pruneClientsLocked(keep string) {
	paired := map[string]bool{keep: true}
	for _, g := range s.st.Grants {
		paired[g.Client] = true
	}
	var unpaired []string
	for id := range s.st.Clients {
		if !paired[id] {
			unpaired = append(unpaired, id)
		}
	}
	sort.Slice(unpaired, func(i, j int) bool { return s.st.Clients[unpaired[i]].Created < s.st.Clients[unpaired[j]].Created })
	for len(unpaired) >= maxUnpairedClients {
		delete(s.st.Clients, unpaired[0])
		unpaired = unpaired[1:]
	}
}

type authRequest struct {
	client, redirect, state, challenge string
	rec                                clientRec
}

// parseAuthRequest checks everything that must hold before the server may
// redirect anywhere. A failure is shown here, never sent to redirect_uri.
func (s *Server) parseAuthRequest(v url.Values) (authRequest, error) {
	a := authRequest{client: v.Get("client_id"), redirect: v.Get("redirect_uri"), state: v.Get("state"), challenge: v.Get("code_challenge")}
	s.mu.Lock()
	rec, ok := s.st.Clients[a.client]
	if ok {
		a.rec = *rec
	}
	s.mu.Unlock()
	if !s.validResource(v.Get("resource")) {
		return a, errors.New("unknown resource")
	}
	if !ok {
		return a, errors.New("unknown client")
	}
	registered := false
	for _, u := range a.rec.Redirects {
		registered = registered || u == a.redirect
	}
	if !registered {
		return a, errors.New("redirect_uri is not registered for this client")
	}
	if v.Get("response_type") != "code" {
		return a, errors.New("response_type must be code")
	}
	if v.Get("code_challenge_method") != "S256" {
		return a, errors.New("code_challenge_method must be S256")
	}
	if raw, err := base64.RawURLEncoding.DecodeString(a.challenge); err != nil || len(raw) != sha256.Size {
		return a, errors.New("code_challenge is malformed")
	}
	if len(a.state) > 1000 {
		return a, errors.New("state is too long")
	}
	return a, nil
}

// announceLocked makes sure a pairing code is live and tells the owner about a
// new one. Reloading the page inside the lifetime announces nothing.
func (s *Server) announceLocked() (code string, fresh bool) {
	if s.pairCode != "" && s.now().Before(s.pairExpires) {
		return s.pairCode, false
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err)
	}
	s.pairCode, s.pairExpires = fmt.Sprintf("%06d", n), s.now().Add(pairingCodeTTL)
	return s.pairCode, true
}

// tryPairingLocked returns 0 when input is the live code, else the HTTP status
// for the refusal. A matching code is spent.
func (s *Server) tryPairingLocked(input string) (status int, wait time.Duration) {
	now := s.now()
	input = strings.NewReplacer(" ", "", "-", "", "\t", "").Replace(strings.TrimSpace(input))
	if s.st.PairFailures >= pairingHardLimit {
		return 429, 0
	}
	if until := time.Unix(0, s.st.PairLockedUntil); now.Before(until) {
		return 429, until.Sub(now)
	}
	if len(input) != 6 || strings.Trim(input, "0123456789") != "" {
		return 401, 0 // cannot match, and must not spend the owner's attempts
	}
	live := s.pairCode != "" && now.Before(s.pairExpires)
	if live && subtle.ConstantTimeCompare([]byte(input), []byte(s.pairCode)) == 1 {
		s.pairCode = ""
		return 0, 0
	}
	s.st.PairFailures++
	defer s.saveLocked()
	if s.st.PairFailures >= pairingHardLimit {
		s.st.PairLockedUntil = 0
		return 429, 0
	}
	if s.st.PairFailures < pairingFreeAttempts {
		return 401, 0
	}
	lock := pairingMaxLockout
	if shift := s.st.PairFailures - pairingFreeAttempts; shift < 5 {
		lock = pairingBaseLockout << shift
	}
	s.st.PairLockedUntil = now.Add(lock).UnixNano()
	return 429, lock
}

// issueCodeLocked makes the one-time authorization code for an approved request.
func (s *Server) issueCodeLocked(a authRequest, readOnly bool) string {
	code, now := randomToken(""), s.now()
	for h, p := range s.codes {
		if now.After(p.expires) || len(s.codes) >= maxPendingCodes {
			delete(s.codes, h)
		}
	}
	s.codes[hashOf(code)] = pendingCode{client: a.client, redirect: a.redirect, challenge: a.challenge,
		readOnly: readOnly, expires: now.Add(authCodeTTL)}
	return code
}

func (s *Server) redirectWithCode(w http.ResponseWriter, r *http.Request, a authRequest, iss, code string) {
	u, _ := url.Parse(a.redirect)
	q := u.Query()
	q.Set("code", code)
	if a.state != "" {
		q.Set("state", a.state)
	}
	q.Set("iss", iss)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) handleAuthorize(w http.ResponseWriter, r *http.Request, iss string) {
	w.Header().Set("Content-Security-Policy", consentCSP)
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", 400)
		return
	}
	a, err := s.parseAuthRequest(r.Form)
	if err != nil {
		http.Error(w, "This connection request cannot be approved: "+err.Error(), 400)
		return
	}
	if r.Method == http.MethodGet {
		policy := s.policy()
		if rule, readOnly, ok := s.autoDecision(policy, a); ok {
			s.mu.Lock()
			code := s.issueCodeLocked(a, readOnly)
			s.mu.Unlock()
			s.record("auto-approved", a.client, a.rec.Name, a.redirect, rule)
			s.redirectWithCode(w, r, a, iss, code)
			return
		}
		if policy.AutoApprove {
			s.recordHeld(a)
		}
		s.mu.Lock()
		code, fresh := s.announceLocked()
		s.mu.Unlock()
		if fresh {
			s.notify(code)
		}
		s.consentPage(w, 200, a, iss, r.Form, "")
		return
	}
	s.mu.Lock()
	status, wait := s.tryPairingLocked(r.PostForm.Get("pairing_code"))
	var code string
	if status == 0 {
		code = s.issueCodeLocked(a, r.PostForm.Get("read_only") != "")
	}
	s.mu.Unlock()
	switch {
	case status == 401:
		s.consentPage(w, 401, a, iss, r.Form, "That code is not right. Check the code shown on the Mac and try again.")
	case status != 0 && wait > 0:
		s.consentPage(w, 429, a, iss, r.Form, fmt.Sprintf("Too many wrong codes. Try again in %s.", wait.Round(time.Second)))
	case status != 0:
		s.consentPage(w, 429, a, iss, r.Form, "Too many wrong codes. Pairing is locked until the owner runs the unlock command on the Mac.")
	default:
		s.record("approved", a.client, a.rec.Name, a.redirect, "")
		s.redirectWithCode(w, r, a, iss, code)
	}
}

func (s *Server) consentPage(w http.ResponseWriter, status int, a authRequest, iss string, form url.Values, problem string) {
	esc := html.EscapeString
	name := a.rec.Name
	if name == "" {
		name = "An app"
	}
	host := a.redirect
	if u, err := url.Parse(a.redirect); err == nil {
		host = u.Host
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Connect to this Mac</title><style>body{font:16px/1.5 system-ui,sans-serif;max-width:30rem;margin:2rem auto;padding:0 1rem;color:#111}input[type=text]{font-size:1.4rem;letter-spacing:.2em;width:9em;padding:.3em}button{font-size:1rem;padding:.6em 1.2em;margin-top:1rem}.p{color:#b00020}li{margin:.2em 0}small{color:#555}</style></head><body><h1>Connect to this Mac</h1>`)
	fmt.Fprintf(&b, `<p><b>%s</b> wants to use the tools below. After you approve, the browser goes back to <b>%s</b>.</p><ul>`, esc(name), esc(host))
	for _, t := range s.tools {
		fmt.Fprintf(&b, `<li><b>%s</b> <small>(%s)</small> %s</li>`, esc(t.Name), esc(t.Mode), esc(t.Description))
	}
	if len(s.tools) == 0 {
		b.WriteString(`<li>No tools are set up on this Mac yet.</li>`)
	}
	b.WriteString(`</ul>`)
	if problem != "" {
		fmt.Fprintf(&b, `<p class="p">%s</p>`, esc(problem))
	}
	fmt.Fprintf(&b, `<form method="post" action="%s/oauth/authorize">`, esc(strings.TrimPrefix(iss, s.base)))
	for _, k := range []string{"response_type", "client_id", "redirect_uri", "state", "code_challenge", "code_challenge_method"} {
		fmt.Fprintf(&b, `<input type="hidden" name="%s" value="%s">`, k, esc(form.Get(k)))
	}
	b.WriteString(`<p><label>Pairing code from the Mac<br><input type="text" name="pairing_code" inputmode="numeric" autocomplete="off" maxlength="9" required autofocus></label></p><p><label><input type="checkbox" name="read_only" value="1"> Read only (no tools that write)</label></p><button type="submit">Approve</button></form><p><small>The code is shown only on the Mac that runs this agent. If you did not start this, close the page.</small></p></body></html>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	io.WriteString(w, b.String())
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBody)
	if err := r.ParseForm(); err != nil {
		oauthError(w, 400, "invalid_request", "bad form")
		return
	}
	f := r.PostForm
	if !s.validResource(f.Get("resource")) {
		oauthError(w, 400, "invalid_target", "unknown resource")
		return
	}
	policy := s.policy()
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	var g *grant
	switch f.Get("grant_type") {
	case "authorization_code":
		h := hashOf(f.Get("code"))
		p, ok := s.codes[h]
		delete(s.codes, h) // one attempt per code, right or wrong
		verifier := hashVerifier(f.Get("code_verifier"))
		if !ok || now.After(p.expires) || p.client != f.Get("client_id") || f.Get("code_verifier") == "" ||
			subtle.ConstantTimeCompare([]byte(verifier), []byte(p.challenge)) != 1 ||
			f.Get("redirect_uri") != "" && f.Get("redirect_uri") != p.redirect {
			oauthError(w, 400, "invalid_grant", "the authorization code is not valid")
			return
		}
		// A new approval replaces what this client held before.
		kept := s.st.Grants[:0]
		for _, old := range s.st.Grants {
			if old.Client != p.client {
				kept = append(kept, old)
			}
		}
		g = &grant{Client: p.client, ReadOnly: p.readOnly}
		s.st.Grants = append(kept, g)
	case "refresh_token":
		h := hashOf(f.Get("refresh_token"))
		for _, c := range s.st.Grants {
			rotated := time.Unix(0, c.Rotated)
			current := c.RefreshHash == h && now.Sub(rotated) < policy.refreshTTL()
			// A client that lost the answer to its last refresh may repeat it briefly.
			repeated := c.PrevRefreshHash == h && now.Sub(rotated) < policy.refreshGrace()
			if (current || repeated) && (f.Get("client_id") == "" || f.Get("client_id") == c.Client) {
				g = c
			}
		}
		if g == nil || f.Get("refresh_token") == "" {
			oauthError(w, 400, "invalid_grant", "the refresh token is not valid")
			return
		}
		g.PrevRefreshHash = h
	default:
		oauthError(w, 400, "unsupported_grant_type", "use authorization_code or refresh_token")
		return
	}
	access, refresh := randomToken("at_"), randomToken("rt_")
	g.AccessHash, g.AccessExpires = hashOf(access), now.Add(accessTokenTTL).UnixNano()
	g.RefreshHash, g.Rotated = hashOf(refresh), now.UnixNano()
	s.saveLocked()
	writeJSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer",
		"expires_in": int(accessTokenTTL / time.Second), "refresh_token": refresh})
}

func hashVerifier(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// grantFor returns a copy of the grant the request's bearer token belongs to.
func (s *Server) grantFor(r *http.Request) (grant, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return grant{}, false
	}
	if strings.HasPrefix(token, "lt_") {
		return s.localGrant(token)
	}
	h := hashOf(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range s.st.Grants {
		if g.AccessHash == h && s.now().UnixNano() < g.AccessExpires {
			return *g, true
		}
	}
	return grant{}, false
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request, iss string) {
	if origin := r.Header.Get("Origin"); origin != "" && origin != s.base {
		http.Error(w, "forbidden origin", http.StatusForbidden)
		return
	}
	g, ok := s.grantFor(r)
	if !ok {
		meta := s.base + "/.well-known/oauth-protected-resource"
		if iss != s.base {
			meta += strings.TrimPrefix(iss, s.base) + "/mcp"
		}
		w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+meta+`"`)
		oauthError(w, 401, "invalid_token", "a valid access token is required")
		return
	}
	switch r.Method {
	case http.MethodGet:
		// No server-initiated messages exist; the stream only stays open.
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		io.WriteString(w, ": connected\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Minute):
		}
		return
	case http.MethodPost:
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxMCPBody+1))
	if err != nil {
		http.Error(w, "bad request", 400)
		return
	}
	if len(body) > maxMCPBody {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil || req.Method == "" {
		http.Error(w, "one JSON-RPC message per request", 400)
		return
	}
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted) // a notification
		return
	}
	reply := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-06-18"
		}
		reply["result"] = map[string]any{"protocolVersion": p.ProtocolVersion,
			"capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo":   map[string]any{"name": "secondphone-mac", "version": serverVersion}}
	case "ping":
		reply["result"] = map[string]any{}
	case "tools/list":
		list := []any{}
		for _, t := range s.tools {
			if !g.ReadOnly || t.Mode == "read" {
				list = append(list, t.describe())
			}
		}
		reply["result"] = map[string]any{"tools": list}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		json.Unmarshal(req.Params, &p)
		text, err := s.call(r.Context(), g, p.Name, p.Arguments)
		if err != nil {
			text = strings.TrimSpace("Error: " + err.Error() + "\n" + text)
		}
		content := []any{map[string]any{"type": "text", "text": text}}
		if s.media != nil && p.Name == "read_reply" && err == nil {
			content = append(content, s.media.images(text, s.now())...)
		}
		if s.muse != nil && p.Name == "read_reply" && err == nil && strings.HasPrefix(text, "pending\n") {
			// Keep "pending" first for existing clients; the status follows.
			_, detail, _ := strings.Cut(text, "\n")
			content = []any{map[string]any{"type": "text", "text": "pending"}, map[string]any{"type": "text", "text": detail}}
		}
		if s.muse != nil && p.Name == "send" && err == nil {
			// Keep the ID first for existing clients.
			id, detail, _ := strings.Cut(text, "\n")
			status := "전달됨"
			if strings.Contains(detail, `"duplicate":true`) {
				status = "중복: 같은 내용이 10분 안에 이미 전달되어 다시 보내지 않음"
			}
			content = []any{map[string]any{"type": "text", "text": id}, map[string]any{"type": "text", "text": status}}
			if detail != "" {
				content = append(content, map[string]any{"type": "text", "text": detail})
			}
		}
		reply["result"] = map[string]any{"content": content, "isError": err != nil}
	default:
		reply["error"] = map[string]any{"code": -32601, "message": "method not found"}
	}
	writeJSON(w, 200, reply)
}

func (t Tool) describe() map[string]any {
	props, required := map[string]any{}, []string{}
	for _, a := range t.Args {
		props[a.Name] = map[string]any{"type": "string", "description": a.Description, "maxLength": a.MaxLength}
		if a.Required {
			required = append(required, a.Name)
		}
	}
	return map[string]any{"name": t.Name, "description": t.Description,
		"inputSchema": map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false},
		"annotations": map[string]any{"readOnlyHint": t.Mode == "read", "destructiveHint": t.Name == "send", "openWorldHint": t.Name == "send" || t.Name == "read_reply"}}
}

func (s *Server) call(ctx context.Context, g grant, name string, args map[string]any) (string, error) {
	for _, t := range s.tools {
		if t.Name != name {
			continue
		}
		if g.ReadOnly && t.Mode != "read" {
			return "", errors.New("this connection was approved as read only")
		}
		if s.muse != nil {
			s.mu.Lock()
			sender := "Dot"
			if rec := s.st.Clients[g.Client]; rec != nil {
				sender = senderName(rec.Name)
			} else if name, ok := strings.CutPrefix(g.Client, "local:"); ok {
				sender = senderName(name)
			}
			s.mu.Unlock()
			return s.muse.call(t, g.Client, sender, args, s.now())
		}
		if !s.limiter.allow(t.Name, t.perMinute, t.perHour, s.now()) {
			return "", errors.New("this tool was called too often; try again later")
		}
		select {
		case s.runs <- struct{}{}:
			defer func() { <-s.runs }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
		logf("tool %s called by %s", t.Name, g.Client)
		return runTool(ctx, t, args)
	}
	return "", fmt.Errorf("unknown tool %q", name)
}
