package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
)

// The owner's policy lets this Mac approve connections without a person. It
// lives in the private state directory, never in the repository. Without the
// file, or with autoApprove false, every approval needs the code from the Mac.
type ownerPolicy struct {
	AutoApprove bool `json:"autoApprove"`
	// Reconnect lets a client that was approved before authorize again by itself.
	Reconnect bool `json:"reconnect,omitempty"`
	// Local accepts tokens signed with this Mac's device key.
	Local          bool  `json:"local,omitempty"`
	LocalNotBefore int64 `json:"localNotBefore,omitempty"` // Unix seconds
	// LinkHash is the hash of the owner link key. A new client is approved only
	// when it registered through that link and also matches a rule in Allow.
	LinkHash string      `json:"linkHash,omitempty"`
	Allow    []allowRule `json:"allow,omitempty"`
	// Longer refresh lifetimes for unattended use. Zero keeps the defaults.
	RefreshDays         int `json:"refreshDays,omitempty"`
	RefreshGraceMinutes int `json:"refreshGraceMinutes,omitempty"`
}

type allowRule struct {
	Name          string   `json:"name"`
	RedirectHosts []string `json:"redirectHosts"`
	ReadOnly      bool     `json:"readOnly,omitempty"`
}

const (
	localTokenMaxTTL  = 30 * 24 * time.Hour
	localTokenContext = "secondphone/mac-agent/local-token/v1\n"
	maxApprovalLog    = 1 << 20
)

var (
	linkPath      = regexp.MustCompile(`^/k/([A-Za-z0-9_-]{20,64})(/.*)$`)
	wellKnownLink = regexp.MustCompile(`^(/\.well-known/[a-z-]+)/k/([A-Za-z0-9_-]{20,64})(?:/mcp)?$`)
)

// loadPolicy reads the owner's policy. A missing file is an empty policy. A
// file others can read, or one that does not parse exactly, is an error.
func loadPolicy(path string) (ownerPolicy, error) {
	var p ownerPolicy
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return p, errors.New("owner policy must be a private file (0600)")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return ownerPolicy{}, fmt.Errorf("owner policy: %w", err)
	}
	if dec.More() {
		return ownerPolicy{}, errors.New("owner policy: text after the object")
	}
	return p, nil
}

// policy returns what the owner switched on. Any problem means manual approval.
func (s *Server) policy() ownerPolicy {
	p, err := loadPolicy(s.policyPath)
	problem := ""
	if err != nil {
		problem = err.Error()
	}
	s.logMu.Lock()
	if problem != s.policyProblem {
		s.policyProblem = problem
		if problem != "" {
			logf("owner policy ignored, approvals stay manual: %s", problem)
		}
	}
	s.logMu.Unlock()
	if err != nil || !p.AutoApprove {
		return ownerPolicy{}
	}
	return p
}

func (p ownerPolicy) refreshTTL() time.Duration {
	if p.RefreshDays <= 0 {
		return refreshTokenTTL
	}
	return time.Duration(min(p.RefreshDays, 3650)) * 24 * time.Hour
}

func (p ownerPolicy) refreshGrace() time.Duration {
	if p.RefreshGraceMinutes <= 0 {
		return refreshReuseGrace
	}
	return time.Duration(min(p.RefreshGraceMinutes, 24*60)) * time.Minute
}

func redirectHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// autoDecision says whether the owner's policy approves this request, under
// which rule, and with what access.
func (s *Server) autoDecision(p ownerPolicy, a authRequest) (rule string, readOnly, ok bool) {
	if !p.AutoApprove {
		return "", false, false
	}
	if p.Reconnect {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, g := range s.st.Grants {
			if g.Client == a.client {
				return "reconnect", g.ReadOnly, true
			}
		}
	}
	// The name and the redirect host are whatever the client says they are.
	// The link key is the part only the owner can hand out.
	if p.LinkHash == "" || subtle.ConstantTimeCompare([]byte(a.rec.Link), []byte(p.LinkHash)) != 1 {
		return "", false, false
	}
	host := redirectHost(a.redirect)
	for _, r := range p.Allow {
		if r.Name == "" || r.Name != a.rec.Name {
			continue
		}
		for _, h := range r.RedirectHosts {
			if host != "" && strings.ToLower(h) == host {
				return "allow:" + r.Name, r.ReadOnly, true
			}
		}
	}
	return "", false, false
}

// record appends one line to the approval log. It holds no code and no token.
func (s *Server) record(event, client, name, redirect, rule string) {
	entry := map[string]string{"time": s.now().UTC().Format(time.RFC3339), "event": event, "client": client}
	for k, v := range map[string]string{"name": name, "redirectHost": redirectHost(redirect), "rule": rule} {
		if v != "" {
			entry[k] = v
		}
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	s.logMu.Lock()
	defer s.logMu.Unlock()
	if info, err := os.Stat(s.approvalsPath); err == nil && info.Size() > maxApprovalLog {
		os.Rename(s.approvalsPath, s.approvalsPath+".1")
	}
	f, err := os.OpenFile(s.approvalsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(append(line, '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		logf("approval not recorded: %v", err)
	}
}

// recordHeld notes, once per client, a request the policy left for a person.
func (s *Server) recordHeld(a authRequest) {
	s.mu.Lock()
	seen := s.held[a.client]
	if !seen {
		if len(s.held) >= 4*maxUnpairedClients {
			s.held = map[string]bool{}
		}
		s.held[a.client] = true
	}
	s.mu.Unlock()
	if !seen {
		s.record("held", a.client, a.rec.Name, a.redirect, "")
	}
}

// revoke forgets one client and everything issued to it.
func (s *Server) revoke(client string) bool {
	s.mu.Lock()
	rec, known := s.st.Clients[client]
	kept := s.st.Grants[:0]
	for _, g := range s.st.Grants {
		if g.Client != client {
			kept = append(kept, g)
		}
	}
	known = known || len(kept) != len(s.st.Grants)
	s.st.Grants = kept
	delete(s.st.Clients, client)
	for h, p := range s.codes {
		if p.client == client {
			delete(s.codes, h)
		}
	}
	if known {
		s.saveLocked()
	}
	s.mu.Unlock()
	if known {
		name := ""
		if rec != nil {
			name = rec.Name
		}
		s.record("revoked", client, name, "", "")
	}
	return known
}

type localClaims struct {
	Name     string `json:"n"`
	ReadOnly bool   `json:"ro,omitempty"`
	Issued   int64  `json:"iat"`
	Expires  int64  `json:"exp"`
}

// mintLocalToken signs a short-lived token with the device key. Whoever can
// read that key is already the owner of this Mac account.
func mintLocalToken(key ed25519.PrivateKey, name string, readOnly bool, now time.Time, ttl time.Duration) string {
	raw, _ := json.Marshal(localClaims{Name: name, ReadOnly: readOnly, Issued: now.Unix(), Expires: now.Add(ttl).Unix()})
	body := "lt_" + base64.RawURLEncoding.EncodeToString(raw)
	return body + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, []byte(localTokenContext+body)))
}

func (s *Server) localGrant(token string) (grant, bool) {
	body, sig, ok := strings.Cut(token, ".")
	if !ok || !strings.HasPrefix(body, "lt_") || len(s.localKey) != ed25519.PublicKeySize {
		return grant{}, false
	}
	rawSig, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !ed25519.Verify(s.localKey, []byte(localTokenContext+body), rawSig) {
		return grant{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(body, "lt_"))
	var c localClaims
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return grant{}, false
	}
	p, now := s.policy(), s.now().Unix()
	if !p.Local || !safeName.MatchString(c.Name) || c.Issued > now+60 || c.Expires <= now ||
		c.Expires-c.Issued > int64(localTokenMaxTTL/time.Second) || c.Issued < p.LocalNotBefore {
		return grant{}, false
	}
	return grant{Client: "local:" + c.Name, ReadOnly: c.ReadOnly}, true
}

type ownerClient struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	RedirectHosts []string `json:"redirectHosts"`
	Approved      bool     `json:"approved"`
	ReadOnly      bool     `json:"readOnly"`
	Linked        bool     `json:"linked"`
	LastRefresh   string   `json:"lastRefresh,omitempty"`
}

func (s *Server) ownerClients() []ownerClient {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []ownerClient{}
	for id, rec := range s.st.Clients {
		c := ownerClient{ID: id, Name: rec.Name, Linked: rec.Link != "", RedirectHosts: []string{}}
		for _, r := range rec.Redirects {
			c.RedirectHosts = append(c.RedirectHosts, redirectHost(r))
		}
		for _, g := range s.st.Grants {
			if g.Client == id {
				c.Approved, c.ReadOnly = true, g.ReadOnly
				c.LastRefresh = time.Unix(0, g.Rotated).UTC().Format(time.RFC3339)
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// serveOwner listens on a socket inside the private state directory. Reaching
// it takes the owner's file permissions, so it asks for nothing else.
func (s *Server) serveOwner(path string) (stop func(), err error) {
	if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
		conn.Close()
		return nil, errors.New("owner socket is already in use")
	}
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /clients", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.ownerClients()) })
	mux.HandleFunc("POST /revoke", func(w http.ResponseWriter, r *http.Request) {
		if !s.revoke(r.URL.Query().Get("client")) {
			writeJSON(w, 404, map[string]any{"ok": false})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(l)
	return func() { srv.Close() }, nil
}

func ownerRequest(dir, method, path string) (*http.Response, error) {
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, "owner.sock"))
		}}}
	req, err := http.NewRequest(method, "http://owner"+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the agent is not running with this state directory: %w", err)
	}
	return res, nil
}

const ownerUsage = `usage:
  mac-agent token [-name label] [-ttl 1h] [-read-only]   print a local token signed with the device key
  mac-agent owner clients                                list registered clients
  mac-agent owner revoke <client_id>                     revoke one client
  mac-agent owner log [-n 50]                            show the approval log
  mac-agent owner link [-domain example.org] [-rotate]   create the owner link for new clients
  mac-agent owner phone-key -phone <host>                pin this Mac's key on a phone; the six digits come on standard input
  mac-agent owner phone-policy -phone <host> [-days 365] sign the policy and send it to a pinned phone
each takes -state <private state directory>`

// ownerCLI runs the owner's commands. They work through files and a socket
// that only the owner's account can reach.
func ownerCLI(args []string, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cmd := args[0]
	if cmd == "owner" {
		if len(args) < 2 {
			return errors.New(ownerUsage)
		}
		cmd, args = "owner "+args[1], args[1:]
	}
	f := flag.NewFlagSet(cmd, flag.ContinueOnError)
	dir := f.String("state", filepath.Join(home, "Library", "Application Support", "SecondPhoneMac"), "private state directory")
	name := f.String("name", "local", "label for a local token")
	ttl := f.Duration("ttl", time.Hour, "lifetime of a local token")
	readOnly := f.Bool("read-only", false, "local token without tools that write")
	lines := f.Int("n", 50, "approval records to show")
	domain := f.String("domain", "", "relay parent domain, to print the whole link")
	rotate := f.Bool("rotate", false, "replace the owner link")
	phone := f.String("phone", "", "host name of the owner's phone connector")
	days := f.Int("days", 365, "days until a policy sent to a phone expires")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	switch cmd {
	case "token":
		if *ttl <= 0 || *ttl > localTokenMaxTTL || !safeName.MatchString(*name) || f.NArg() != 0 {
			return errors.New("token needs a plain -name and a -ttl of at most 720h")
		}
		key, err := existingDeviceKey(*dir)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, mintLocalToken(key, *name, *readOnly, time.Now(), *ttl))
	case "owner clients":
		res, err := ownerRequest(*dir, "GET", "/clients")
		if err != nil {
			return err
		}
		defer res.Body.Close()
		var list []ownerClient
		if err := json.NewDecoder(res.Body).Decode(&list); err != nil {
			return err
		}
		for _, c := range list {
			state := "not approved"
			if c.Approved {
				state = "approved, last refresh " + c.LastRefresh
				if c.ReadOnly {
					state += ", read only"
				}
			}
			if c.Linked {
				state += ", owner link"
			}
			fmt.Fprintf(out, "%s\t%q\t%s\t%s\n", c.ID, c.Name, strings.Join(c.RedirectHosts, ","), state)
		}
	case "owner revoke":
		if f.NArg() != 1 {
			return errors.New(ownerUsage)
		}
		res, err := ownerRequest(*dir, "POST", "/revoke?client="+url.QueryEscape(f.Arg(0)))
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			return errors.New("no such client")
		}
		fmt.Fprintln(out, "revoked", f.Arg(0))
	case "owner log":
		raw, err := os.ReadFile(filepath.Join(*dir, "approvals.jsonl"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		all := strings.Split(strings.TrimSpace(string(raw)), "\n")
		fmt.Fprintln(out, strings.Join(all[max(0, len(all)-max(*lines, 1)):], "\n"))
	case "owner link":
		path := filepath.Join(*dir, "owner.json")
		p, err := loadPolicy(path)
		if err != nil {
			return err
		}
		if p.LinkHash != "" && !*rotate {
			return errors.New("an owner link exists; -rotate replaces it and stops new clients from using the old one")
		}
		key := randomToken("")
		link := "/k/" + key + "/mcp"
		if *domain != "" {
			device, err := existingDeviceKey(*dir)
			if err != nil {
				return err
			}
			link = "https://" + client.Host(device.Public().(ed25519.PublicKey), *domain) + link
		}
		p.LinkHash = hashOf(key)
		raw, err := json.MarshalIndent(&p, "", " ")
		if err == nil {
			err = writePrivate(path, append(raw, '\n'))
		}
		if err != nil {
			return err
		}
		fmt.Fprintln(out, link) // shown once; only its hash is kept
	case "owner phone-key", "owner phone-policy":
		if !phoneHost.MatchString(*phone) || f.NArg() != 0 {
			return errors.New("-phone needs the phone connector's host name")
		}
		if cmd == "owner phone-key" {
			prefix, err := pinPhone(*dir, *phone)
			if err != nil {
				return err
			}
			fmt.Fprintf(out, "the phone pinned this Mac's key; its settings should show %s\n", prefix)
			return nil
		}
		if err := pushPhonePolicy(*dir, *phone, *days); err != nil {
			return err
		}
		fmt.Fprintln(out, "the phone accepted the policy")
	default:
		return errors.New(ownerUsage)
	}
	return nil
}

func existingDeviceKey(dir string) (ed25519.PrivateKey, error) {
	path := filepath.Join(dir, "device.key")
	if _, err := os.Lstat(path); err != nil {
		return nil, err
	}
	return deviceKey(path)
}
