package main

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
	"golang.org/x/crypto/acme"
)

// Moving to another relay from far away. The relay is the only way in, so a
// wrong address would leave a phone nobody can reach. Therefore the phone does
// not switch and hope: it connects to the new relay next to the old one, with
// the same key, and serves both addresses. It moves only on relay_confirm, and
// only once a connected AI has called phone_settings through the new address,
// which proves the whole way in: DNS, relay, certificate, sign-in and tool call.
// The new sign-in may be one that an AI approved, which changes no settings, so
// relay_confirm may then come by the old address. Anything else, a failure, 30
// minutes without that, Pause, Revoke All or a restart, ends the trial, and the
// phone is where it was because it never left.
//
// Whoever runs a relay can get a certificate for the phone's address there and
// read what passes. So an AI chooses only between the public relay and those
// the owner has set on the phone before.
//
// This holds for a hub too. Its AIs cannot lose every phone behind it to a bad
// address, so moving a hub is allowed rather than refused.

const (
	relayReadyLimit    = 5 * time.Minute
	relayConfirmWindow = 30 * time.Minute
	relayOnlineLimit   = 45 * time.Second
	relayRetryEvery    = 5 * time.Second
)

const (
	relayStateConnecting  = "connecting"
	relayStateCertificate = "certificate"
	relayStateReady       = "ready"
	relayStateFailed      = "failed"
	relayStateExpired     = "expired"
)

var (
	errRelayUnreachable = errors.New("relay unreachable")
	errRelaySameAddress = errors.New("relay serves the same address")
	errRelayNoCert      = errors.New("no certificate for the address at the relay")
)

type relayTrial struct {
	addr, host  string
	state, code string
	endsAt      time.Time
	by          rpcCaller
	stop        context.CancelFunc
	// moving: a relay_confirm is being saved, so nothing may end the trial.
	moving bool
	// reached: a connected AI with control has called through the new address.
	reached bool
}

func (t *relayTrial) live() bool {
	return t != nil && (t.state == relayStateConnecting || t.state == relayStateCertificate || t.state == relayStateReady)
}

// relayOpener connects to the relay at addr and serves the phone there until
// ctx ends. It calls onHost with the address it got and onReady once calls
// come through; an error from onHost ends it.
type relayOpener func(ctx context.Context, addr string, onHost func(host string) error, onReady func()) error

// relayRuntime is the relay this process uses and the one it tries. Its lock
// is taken last: nothing below it takes another.
type relayRuntime struct {
	mu   sync.Mutex
	addr string
	// allowed are the relays an AI may choose: the public one and those the
	// owner has set on this phone (Prefs.ownerRelays in the app, which checks
	// again before it saves).
	allowed []string
	open    relayOpener
	trial   *relayTrial
	// Shorter in tests.
	readyLimit, confirmWindow time.Duration
}

// setRelay is called once the phone knows its relay. owner is the list of
// addresses the owner has set, separated by commas.
func (a *App) setRelay(addr, owner string, open relayOpener) {
	allowed := []string{defaultRelayAddr}
	for _, raw := range strings.Split(owner, ",") {
		// "" would read as the default, which is there already.
		if own, err := normalizeRelayAddr(raw); err == nil && !slices.Contains(allowed, own) {
			allowed = append(allowed, own)
		}
	}
	a.relay.mu.Lock()
	defer a.relay.mu.Unlock()
	a.relay.addr, a.relay.allowed, a.relay.open = addr, allowed, open
	if a.relay.readyLimit == 0 {
		a.relay.readyLimit, a.relay.confirmWindow = relayReadyLimit, relayConfirmWindow
	}
}

// relaySettings is what action "get" says about the relay.
func (a *App) relaySettings() map[string]any {
	a.relay.mu.Lock()
	defer a.relay.mu.Unlock()
	out := map[string]any{"address": a.relay.addr, "mcp_url": a.publicBase + "/mcp", "choices": a.relay.allowed}
	if t := a.relay.trial; t != nil {
		out["trial"] = a.trialRowLocked(t)
	}
	return out
}

func (a *App) trialRowLocked(t *relayTrial) map[string]any {
	row := map[string]any{"relay": t.addr, "state": t.state}
	if t.live() {
		row["expires_in_ms"] = max(t.endsAt.Sub(a.now()), 0).Milliseconds()
		if t.host != "" {
			row["mcp_url"] = "https://" + t.host + "/mcp"
		}
		if t.state == relayStateReady {
			row["reached"] = t.reached
		}
	}
	if t.code != "" {
		row["error_code"], row["hint"] = t.code, errorHints[t.code]
	}
	return row
}

func (a *App) tryRelay(raw string, caller rpcCaller) (map[string]any, time.Duration, *phoneError) {
	addr, err := normalizeRelayAddr(raw)
	if err != nil {
		return nil, 0, &phoneError{outcomeNotSent, "invalid_args", "relay must be a DNS name and a port."}
	}
	name, _, _ := net.SplitHostPort(addr)
	_, domain, _ := strings.Cut(a.ownHost(), ".")
	a.mu.Lock() // for spendChangeLocked
	defer a.mu.Unlock()
	a.relay.mu.Lock()
	defer a.relay.mu.Unlock()
	r := &a.relay
	if r.open == nil || domain == "" {
		return nil, 0, &phoneError{outcomeNotSent, "relay_unavailable", "This phone has no relay connection to compare with."}
	}
	// A second tunnel to the relay it is on would push the first one out.
	if addr == r.addr || name == domain || strings.HasSuffix(name, "."+domain) {
		return nil, 0, &phoneError{outcomeNotSent, "relay_same_address", "The phone is already on that relay."}
	}
	// The whole normalized name and port must be equal: a relay can read what
	// passes, so which ones there are is the owner's choice.
	if !slices.Contains(r.allowed, addr) {
		return nil, 0, &phoneError{outcomeNotSent, "relay_not_allowed", "The owner has not used that relay on this phone."}
	}
	if r.trial.live() {
		return nil, 0, &phoneError{outcomeNotSent, "relay_trial_running", "Another relay is being tried."}
	}
	// Each move cuts the other AIs off, so it counts like revoking one.
	if wait := a.spendChangeLocked(caller); wait > 0 {
		return nil, wait, nil
	}
	ctx, stop := context.WithCancel(context.Background())
	t := &relayTrial{addr: addr, state: relayStateConnecting, endsAt: a.now().Add(r.readyLimit), by: caller, stop: stop}
	r.trial = t
	timer := time.AfterFunc(r.readyLimit, func() { a.endTrial(t, relayStateFailed, "") })
	open, window := r.open, r.confirmWindow
	go func() {
		err := open(ctx, addr, func(host string) error {
			if host == a.ownHost() {
				return errRelaySameAddress
			}
			a.relay.mu.Lock()
			defer a.relay.mu.Unlock()
			t.host, t.state = host, relayStateCertificate
			return ctx.Err()
		}, func() {
			a.relay.mu.Lock()
			defer a.relay.mu.Unlock()
			if t.live() {
				t.state, t.endsAt = relayStateReady, a.now().Add(window)
				timer.Stop()
				timer = time.AfterFunc(window, func() { a.endTrial(t, relayStateExpired, "") })
			}
		})
		code := "relay_unreachable"
		switch {
		case errors.Is(err, errRelaySameAddress):
			code = "relay_same_address"
		case errors.Is(err, errRelayNoCert):
			code = "relay_no_certificate"
		}
		a.endTrial(t, relayStateFailed, code)
	}()
	log.Printf("[Settings] an AI tries another relay")
	return map[string]any{"relay": a.trialRowLocked(t),
		"next": "The old address goes on working. Call get until relay.trial.state is ready (up to a few minutes), then call get through relay.trial.mcp_url once, and relay_confirm."}, 0, nil
}

// endTrial closes the connection to the relay that was tried. Without a code
// it says how far the trial had come.
func (a *App) endTrial(t *relayTrial, state, code string) {
	a.relay.mu.Lock()
	defer a.relay.mu.Unlock()
	if !t.live() || t.moving {
		return
	}
	if code == "" && state == relayStateFailed {
		code = "relay_unreachable"
		if t.state == relayStateCertificate {
			code = "relay_no_certificate"
		}
	}
	t.state, t.code = state, code
	t.stop()
	log.Printf("[Settings] the relay trial ended (%s)", state)
}

// dropRelayTrial ends a trial and forgets it (Pause, Revoke All, relay_cancel).
func (a *App) dropRelayTrial() bool {
	a.relay.mu.Lock()
	defer a.relay.mu.Unlock()
	t := a.relay.trial
	if t == nil || t.moving {
		return false
	}
	live := t.live()
	t.state = relayStateExpired
	t.stop()
	a.relay.trial = nil
	return live
}

// dropRelayTrialOf ends the trial that client, or an AI behind the hub client,
// started: its access is gone, so the phone does not stay on a relay it chose.
func (a *App) dropRelayTrialOf(client string) {
	a.relay.mu.Lock()
	t := a.relay.trial
	theirs := t != nil && client != "" && (t.by.ClientID == client || t.by.HubID == client)
	a.relay.mu.Unlock()
	if theirs {
		a.dropRelayTrial()
	}
}

func (a *App) cancelRelay() (map[string]any, *phoneError) {
	return map[string]any{"cancelled": a.dropRelayTrial()}, nil
}

// noteRelayReached remembers that a call of a connected AI came in through the
// relay being tried.
func (a *App) noteRelayReached(ctx context.Context) {
	a.relay.mu.Lock()
	defer a.relay.mu.Unlock()
	if t := a.relay.trial; t.live() && t.state == relayStateReady && baseURLFromContext(ctx) == "https://"+t.host {
		t.reached = true
	}
}

// confirmRelay moves the phone, if this call or one before it came through the
// relay being tried. The app saves the address and starts this process again.
func (a *App) confirmRelay(ctx context.Context, caller rpcCaller) (map[string]any, *phoneError) {
	a.relay.mu.Lock()
	t := a.relay.trial
	var pe *phoneError
	switch {
	case !t.live() || t.moving:
		pe = &phoneError{outcomeNotSent, "relay_no_trial", "No relay is being tried."}
	case t.state != relayStateReady:
		pe = &phoneError{outcomeNotSent, "relay_not_ready", "The new relay is not ready yet."}
	case !t.reached:
		pe = &phoneError{outcomeNotSent, "relay_not_through", "No call has come through the new relay yet."}
	}
	if pe != nil {
		a.relay.mu.Unlock()
		return nil, pe
	}
	t.moving = true
	a.relay.mu.Unlock()

	a.mu.Lock()
	gone := a.clientGoneLocked(t.by)
	a.mu.Unlock()
	if !gone {
		_, pe = a.applySetting("relay", t.addr, "", caller)
	}
	a.relay.mu.Lock()
	t.moving = false
	if pe == nil && !gone {
		// The app starts this process again in a moment, on the new relay
		// alone. Until then both go on, so this answer gets out.
		a.relay.trial, a.relay.addr = nil, t.addr
	}
	a.relay.mu.Unlock()
	if gone || pe != nil && a.isPaused() {
		a.dropRelayTrial()
	} else if pe != nil && !a.now().Before(t.endsAt) {
		a.endTrial(t, relayStateExpired, "") // its time ran out while the app was asked
	}
	if gone {
		return nil, &phoneError{outcomeNotSent, "relay_no_trial", "The AI that started the trial has lost its access."}
	}
	if pe != nil {
		return nil, pe
	}
	a.activity.add(activityEntry{Kind: activityRelayChanged, By: caller.displayName()})
	log.Printf("[Settings] an AI moved the phone to another relay")
	return map[string]any{"moved": true, "relay": t.addr, "mcp_url": "https://" + t.host + "/mcp",
		"next": "The old address stops within a few seconds. Connect every other AI again at mcp_url."}, nil
}

// trialHost is the address of the relay being tried, or "".
func (a *App) trialHost() string {
	a.relay.mu.Lock()
	defer a.relay.mu.Unlock()
	if !a.relay.trial.live() {
		return ""
	}
	return a.relay.trial.host
}

type servedBaseKey struct{}

// servedBase is the address a request on the tried relay came in by, or "" for
// one that came by the phone's own.
func servedBase(ctx context.Context) string {
	s, _ := ctx.Value(servedBaseKey{}).(string)
	return s
}

// relayTrialServer is how a trial reaches the world; tests replace parts.
type relayTrialServer struct {
	listen func(addr string, onState func(string)) (*client.Listener, error)
	tls    func(addr, host string) *tls.Config
	check  func(ctx context.Context, host string) error
	retry  time.Duration
}

func (a *App) relayTrialOpener(pub ed25519.PublicKey, s relayTrialServer) relayOpener {
	return func(ctx context.Context, addr string, onHost func(string) error, onReady func()) error {
		l, err := s.listen(addr, func(string) {})
		if err != nil {
			return errRelayUnreachable
		}
		defer l.Close()
		wctx, cancel := context.WithTimeout(ctx, relayOnlineLimit)
		host, err := l.WaitOnline(wctx)
		cancel()
		if err != nil || !validRelayHost(pub, host) {
			return errRelayUnreachable
		}
		if err := onHost(host); err != nil {
			return err
		}
		cfg := s.tls(addr, host)
		cfg.NextProtos = []string{"http/1.1", acme.ALPNProto}
		public := limitListener(tls.NewListener(l, cfg), maxPublicConns)
		srv := newPublicServer(a)
		srv.BaseContext = func(net.Listener) context.Context {
			return context.WithValue(context.Background(), servedBaseKey{}, "https://"+host)
		}
		defer srv.Close()
		go func() { _ = srv.Serve(public) }()

		again := func(try func() error) error {
			for try() != nil {
				select {
				case <-ctx.Done():
					return errRelayNoCert
				case <-time.After(s.retry):
				}
			}
			return nil
		}
		hello := certHello(host)
		if err := again(func() error { _, err := cfg.GetCertificate(hello); return err }); err != nil {
			return err
		}
		// In from outside and back, as any client would come.
		if err := again(func() error {
			pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			return s.check(pctx, host)
		}); err != nil {
			return err
		}
		onReady()
		<-ctx.Done()
		return ctx.Err()
	}
}

// probeStagingHealth is probeOwnHealth for a debug build, whose certificate
// nobody trusts. It carries nothing and only sees whether an answer comes back.
func probeStagingHealth(ctx context.Context, host string) error {
	c := &http.Client{
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{ServerName: host, InsecureSkipVerify: true}, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/health", nil)
	if err != nil {
		return err
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	return res.Body.Close()
}
