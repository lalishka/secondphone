package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
	"github.com/sweetheart-dev/secondphone/relay/server"
)

// fakeRelays stands in for the world: open gives the host and becomes ready
// when the test says so.
type fakeRelays struct {
	host  string
	err   error
	ready chan struct{}
	ended chan struct{}
}

func (r *fakeRelays) open(ctx context.Context, _ string, onHost func(string) error, onReady func()) error {
	defer close(r.ended)
	if r.err != nil {
		return r.err
	}
	if err := onHost(r.host); err != nil {
		return err
	}
	select {
	case <-r.ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	onReady()
	<-ctx.Done()
	return ctx.Err()
}

const oldRelayHost, newRelayHost = "phoneid.old.example", "phoneid.new.example"

func newTrialFixture(t *testing.T) (*settingFixture, *fakeRelays) {
	t.Helper()
	f := newSettingFixture(t)
	r := &fakeRelays{host: newRelayHost, ready: make(chan struct{}), ended: make(chan struct{})}
	f.app.publicBase = "https://" + oldRelayHost
	f.app.setRelay("relay.old.example:443", "relay.new.example:443", r.open)
	return f, r
}

func trialOf(f *settingFixture, t *testing.T) map[string]any {
	t.Helper()
	relay := f.must(t, asCaller(fullCaller), map[string]any{"action": "get"})["relay"].(map[string]any)
	trial, _ := relay["trial"].(map[string]any)
	return trial
}

func waitTrial(t *testing.T, f *settingFixture, state string) map[string]any {
	t.Helper()
	for range 500 {
		if trial := trialOf(f, t); trial != nil && trial["state"] == state {
			return trial
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the trial never became %s: %v", state, trialOf(f, t))
	return nil
}

func waitClosed(t *testing.T, ch chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("the new relay stayed connected")
	}
}

var tryNew = map[string]any{"action": "relay_try", "relay": "relay.new.example" + ":443"}
var confirmNew = map[string]any{"action": "relay_confirm"}

func TestTheRelayMovesOnlyAfterACallThroughTheNewOne(t *testing.T) {
	f, r := newTrialFixture(t)
	ai := asCaller(fullCaller)
	f.refused(t, ai, confirmNew, "relay_no_trial")
	f.must(t, ai, tryNew)
	waitTrial(t, f, relayStateCertificate)
	there := withBaseURL(ai, "https://"+newRelayHost)
	f.refused(t, there, confirmNew, "relay_not_ready")
	close(r.ready)
	if trial := waitTrial(t, f, relayStateReady); trial["mcp_url"] != "https://"+newRelayHost+"/mcp" {
		t.Fatalf("trial = %v", trial)
	}
	f.refused(t, ai, confirmNew, "relay_not_through")
	f.refused(t, withBaseURL(ai, "https://"+oldRelayHost), confirmNew, "relay_not_through")
	f.must(t, ai, map[string]any{"action": "get"})
	f.refused(t, ai, confirmNew, "relay_not_through")
	f.refused(t, ai, tryNew, "relay_trial_running")
	if len(f.seen()) != 0 {
		t.Fatal("the app was told before the proof")
	}
	out := f.must(t, there, confirmNew)
	if out["moved"] != true || out["mcp_url"] != "https://"+newRelayHost+"/mcp" {
		t.Fatalf("confirm = %v", out)
	}
	n := f.seen()
	if len(n) != 1 || n[0].Params["setting"] != "relay" || n[0].Params["value"] != "relay.new.example:443" {
		t.Fatalf("the app got %+v", n)
	}
	if e := logged(f.app, activityRelayChanged); len(e) != 1 || e[0].By != "Driver" {
		t.Fatalf("activity = %+v", e)
	}
	if strings.Contains(mustJSON(f.app.activity.list()), "new.example") {
		t.Fatal("the log holds an address")
	}
}

func TestARelayThatFailsLeavesThePhoneWhereItWas(t *testing.T) {
	for want, err := range map[string]error{"relay_unreachable": errRelayUnreachable, "relay_no_certificate": errRelayNoCert} {
		f, r := newTrialFixture(t)
		r.err = err
		f.must(t, asCaller(fullCaller), tryNew)
		if trial := waitTrial(t, f, relayStateFailed); trial["error_code"] != want || trial["mcp_url"] != nil {
			t.Fatalf("trial = %v, want %s", trial, want)
		}
		if len(f.seen()) != 0 || f.app.relay.addr != "relay.old.example:443" {
			t.Fatal("something changed")
		}
		// A failed one does not block the next.
		r.ended = make(chan struct{})
		f.must(t, asCaller(fullCaller), tryNew)
	}
}

func TestATrialRunsOut(t *testing.T) {
	f, r := newTrialFixture(t)
	f.app.relay.confirmWindow = 30 * time.Millisecond
	close(r.ready)
	f.must(t, asCaller(fullCaller), tryNew)
	waitTrial(t, f, relayStateExpired)
	waitClosed(t, r.ended)
	f.refused(t, withBaseURL(asCaller(fullCaller), "https://"+newRelayHost), confirmNew, "relay_no_trial")

	f, r = newTrialFixture(t)
	f.app.relay.readyLimit = 30 * time.Millisecond
	f.must(t, asCaller(fullCaller), tryNew)
	if trial := waitTrial(t, f, relayStateFailed); trial["error_code"] != "relay_no_certificate" {
		t.Fatalf("trial = %v", trial)
	}
	waitClosed(t, r.ended)
}

func TestPauseRevokeAllAndCancelEndATrial(t *testing.T) {
	for name, end := range map[string]func(f *settingFixture){
		"pause":      func(f *settingFixture) { f.app.setPaused(true); f.app.setPaused(false) },
		"revoke all": func(f *settingFixture) { _, _, _ = f.app.revokeAll() },
		"cancel": func(f *settingFixture) {
			if out := f.must(t, asCaller(fullCaller), map[string]any{"action": "relay_cancel"}); out["cancelled"] != true {
				t.Fatalf("cancel = %v", out)
			}
		},
	} {
		f, r := newTrialFixture(t)
		close(r.ready)
		f.must(t, asCaller(fullCaller), tryNew)
		waitTrial(t, f, relayStateReady)
		end(f)
		waitClosed(t, r.ended)
		if trialOf(f, t) != nil {
			t.Errorf("%s: the trial is still there", name)
		}
	}
}

func TestTheRelayItIsOnIsNotTried(t *testing.T) {
	f, _ := newTrialFixture(t)
	for _, same := range []string{"relay.old.example:443", "relay.old.example:8443", "other.old.example:443", "old.example:443"} {
		f.refused(t, asCaller(fullCaller), map[string]any{"action": "relay_try", "relay": same}, "relay_same_address")
	}
	f.app.setRelay("", "", nil)
	f.refused(t, asCaller(fullCaller), tryNew, "relay_unavailable")
}

// An AI moves the phone only between the public relay and those its owner has
// set on it. Whatever looks like one of them but is not, is refused.
func TestOnlyRelaysTheOwnerHasSet(t *testing.T) {
	f, _ := newTrialFixture(t)
	ai := asCaller(fullCaller)
	f.app.setRelay("relay.old.example:443", "relay.new.example:443, Own.Example:8443,not an address,,https://x.example", f.app.relay.open)
	for _, bad := range []string{
		"relay.evil.example:443", "relay.new.example:8443", "own.example:443", "evil.relay.new.example:443", "new.example:443",
		"relay.new.example.evil.example:443", "relay-new.example:443", "xn--rlay-new-9fg.example:443", "x.example:443", "relay.sp.log8.kr.evil.example:443",
		"sp.log8.kr:443", "relay.sp.log8.kr:8443",
	} {
		f.refused(t, ai, map[string]any{"action": "relay_try", "relay": bad}, "relay_not_allowed")
	}
	for _, bad := range []string{
		"relay.new.example.:443", "relay.new.example@evil.example:443", "evil.example/relay.new.example:443", "relay.new.example:443@evil.example",
		"relay.new.example:443/x", "relay.new.example:443:443", "rel\u0430y.new.example:443", "relay\u3002new.example:443", "relay.new.example\x00.evil.example:443",
		"relay.new.example", "[relay.new.example]:443:1", "relay.new.example:https",
	} {
		f.refused(t, ai, map[string]any{"action": "relay_try", "relay": bad}, "invalid_args")
	}
	if len(f.app.relay.allowed) != 3 {
		t.Fatalf("allowed = %v", f.app.relay.allowed)
	}
	for _, good := range []string{" RELAY.New.Example:443 ", "relay.new.example:0443", "relay.sp.log8.kr:443", "own.example:8443"} {
		f, _ := newTrialFixture(t)
		f.app.setRelay("relay.old.example:443", "relay.new.example:443,own.example:8443", f.app.relay.open)
		f.must(t, ai, map[string]any{"action": "relay_try", "relay": good})
	}
	relay := f.must(t, ai, map[string]any{"action": "get"})["relay"].(map[string]any)
	if got := mustJSON(relay["choices"]); got != `["relay.sp.log8.kr:443","relay.new.example:443","own.example:8443"]` {
		t.Fatalf("choices = %s", got)
	}
}

// What answers at the new address cannot send the check somewhere else.
func TestTheHealthCheckFollowsNoRedirect(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	here := httptest.NewTLSServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer here.Close()
	if err := probeStagingHealth(context.Background(), strings.TrimPrefix(here.URL, "https://")); err != nil || elsewhere.Load() != 0 {
		t.Fatalf("err=%v, followed %d times", err, elsewhere.Load())
	}
}

func TestAMoveTheAppDoesNotSaveIsNoMove(t *testing.T) {
	f, r := newTrialFixture(t)
	close(r.ready)
	f.must(t, asCaller(fullCaller), tryNew)
	waitTrial(t, f, relayStateReady)
	f.refuse = map[string]any{"ok": false}
	there := withBaseURL(asCaller(fullCaller), "https://"+newRelayHost)
	f.refused(t, there, confirmNew, "setting_not_saved")
	if e := logged(f.app, activityRelayChanged); len(e) != 0 {
		t.Fatal("the log says it moved")
	}
	f.refuse = nil
	f.must(t, there, confirmNew) // the trial goes on, so it can be done again
}

func TestTheAddressBeingTriedIsThePhonesOwnToo(t *testing.T) {
	f, r := newTrialFixture(t)
	if f.app.isSelfHostURL("https://" + newRelayHost + "/oauth/authorize") {
		t.Fatal("own before the trial")
	}
	f.must(t, asCaller(fullCaller), tryNew)
	waitTrial(t, f, relayStateCertificate)
	if !f.app.isSelfHostURL("https://" + strings.ToUpper(newRelayHost) + "/oauth/authorize") {
		t.Fatal("an AI could open the phone's own pages at the new address")
	}
	close(r.ready)
}

// ---- A phone behind a hub

// hubTrial is a target with a trial, reached by the hub at the old and the new
// host as through two relays.
func hubTrial(t *testing.T) (*hubFixture, string, *fakeRelays) {
	t.Helper()
	f := newHubFixture(t, true)
	label, _, _ := strings.Cut(f.targetHost, ".")
	next := label + ".new.example"
	r := &fakeRelays{host: next, ready: make(chan struct{}), ended: make(chan struct{})}
	close(r.ready)
	f.target.setRelay("relay.sp.example.net:443", "relay.new.example:443", r.open)
	there := serveAt(t, f.target, "https://"+next)
	f.hub.hubURL = func(host string) string {
		if host == next {
			return there
		}
		return f.targetURL
	}
	return f, next, r
}

func (f *hubFixture) settings(t *testing.T, args map[string]any) (map[string]any, bool) {
	t.Helper()
	args["device"] = "mp1"
	text, isErr := callTool(t, f.hub, asCaller(fullCaller), "phone_settings", args)
	return decode(t, text), isErr
}

func (f *hubFixture) startTrial(t *testing.T) {
	t.Helper()
	if out, isErr := f.settings(t, map[string]any{"action": "relay_try", "relay": "relay.new.example:443"}); isErr {
		t.Fatalf("relay_try: %v", out)
	}
	for range 500 {
		out, _ := f.settings(t, map[string]any{"action": "get"})
		if strings.Contains(mustJSON(out), `"state":"ready"`) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the trial never became ready")
}

func appOK(req bridgeRequest) any { return map[string]any{"ok": true, "changed": true} }

func TestAHubMovesAPhoneBehindIt(t *testing.T) {
	f, next, _ := hubTrial(t)
	useBridge(t, f.target, appOK)
	saved := hubScript{Host: f.targetHost, Name: "job", Hashes: []string{"h"}}
	f.hub.state.HubScripts = map[string][]hubScript{"client_full": {saved}}
	f.startTrial(t)
	out, isErr := f.settings(t, map[string]any{"action": "relay_confirm"})
	if isErr || out["moved"] != true {
		t.Fatalf("confirm = %v", out)
	}
	r := f.hub.state.Hub.Remotes[0]
	if r.Host != next || r.NextHost != "" || f.hub.state.HubScripts["client_full"][0].Host != next {
		t.Fatalf("the hub still knows the old address: %+v %+v", r, f.hub.state.HubScripts)
	}
}

// The phone moved but its answer was lost: asking again finds it.
func TestAHubFindsAPhoneThatMovedWithoutAnAnswer(t *testing.T) {
	f, next, _ := hubTrial(t)
	useBridge(t, f.target, appOK)
	f.hub.state.Hub.Remotes[0].NextHost = next
	base := f.hub.hubURL
	f.hub.hubURL = func(host string) string {
		if host != next {
			return "http://127.0.0.1:1"
		}
		return base(host)
	}
	if out, isErr := f.settings(t, map[string]any{"action": "relay_confirm"}); !isErr || out["error_code"] != "relay_not_ready" {
		t.Fatalf("adopted before the phone was there: %v", out)
	}
	f.target.publicBase = "https://" + next
	if out, isErr := f.settings(t, map[string]any{"action": "relay_confirm"}); isErr || out["moved"] != true {
		t.Fatalf("confirm again = %v", out)
	}
	if f.hub.state.Hub.Remotes[0].Host != next {
		t.Fatal("not adopted")
	}
}

func TestAHubTakesNoAddressOfAnotherPhone(t *testing.T) {
	f, _, r := hubTrial(t)
	r.host = "otherphone.new.example"
	f.startTrial(t)
	if out, isErr := f.settings(t, map[string]any{"action": "relay_confirm"}); !isErr || out["error_code"] != "device_error" {
		t.Fatalf("confirm = %v", out)
	}
	if h := f.hub.state.Hub.Remotes[0]; h.Host != f.targetHost || h.NextHost != "" {
		t.Fatalf("the hub took it: %+v", h)
	}
}

// ---- Two real relays

type testRelay struct {
	addr, control, domain string
}

func issue(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, host string) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	parent, signer := ca, caKey
	if ca == nil {
		tpl.IsCA, tpl.BasicConstraintsValid, tpl.KeyUsage = true, true, x509.KeyUsageCertSign
		parent, signer = tpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// Both addresses answer during a trial, each as itself, and the new one alone
// can confirm: tokens, OAuth metadata and TLS included.
func TestATrialServesBothRelaysAtOnce(t *testing.T) {
	root := issue(t, nil, nil, "test ca")
	ca, _ := x509.ParseCertificate(root.Certificate[0])
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	leaf := func(host string) tls.Certificate { return issue(t, ca, root.PrivateKey.(*ecdsa.PrivateKey), host) }
	relay := func(domain string) testRelay {
		control := "relay." + domain
		srv := server.New(server.Config{Domain: domain, ControlHost: control, AbuseEmail: "a@" + domain, PhoneWait: -1, Logf: func(string, ...any) {},
			TLS: &tls.Config{Certificates: []tls.Certificate{leaf(control)}, NextProtos: []string{"http/1.1"}}})
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go srv.Serve(ln)
		return testRelay{ln.Addr().String(), control, domain}
	}
	first, second := relay("one.test"), relay("two.test")
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	oldHost, newHost := client.Host(pub, first.domain), client.Host(pub, second.domain)
	dial := func(ctx context.Context, _, addr string) (net.Conn, error) {
		for _, r := range []testRelay{first, second} {
			if strings.HasSuffix(strings.Split(addr, ":")[0], r.domain) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", r.addr)
			}
		}
		return nil, errors.New("no such relay")
	}
	web := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: dial, TLSClientConfig: &tls.Config{RootCAs: pool}, DisableKeepAlives: true}}

	f := newSettingFixture(t)
	f.app.publicBase = "https://" + oldHost
	tok := "tok_ai"
	f.app.state.Clients["ai"] = OAuthClient{ClientID: "ai", ClientName: "Claude", CreatedAt: 1}
	f.app.state.Tokens[tokenHash(tok)] = TokenRecord{ClientID: "ai", Scope: scopeFull, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}
	parts := relayTrialServer{
		listen: func(addr string, onState func(string)) (*client.Listener, error) {
			return client.Listen(client.Options{RelayAddr: addr, Key: key, OnState: onState, Dial: dial, TLS: &tls.Config{RootCAs: pool}})
		},
		tls: func(host string) *tls.Config {
			c := leaf(host)
			return &tls.Config{GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &c, nil }}
		},
		check: func(ctx context.Context, host string) error {
			res, err := web.Get("https://" + host + "/health")
			if err != nil {
				return err
			}
			return res.Body.Close()
		},
		retry: 20 * time.Millisecond,
	}
	// The phone's own relay, as serveRelay has it.
	l, err := parts.listen(first.control+":443", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	online, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := l.WaitOnline(online); err != nil {
		t.Fatal(err)
	}
	go func() { _ = newPublicServer(f.app).Serve(tls.NewListener(l, parts.tls(oldHost))) }()
	f.app.setRelay(first.control+":443", second.control+":443,relay.three.test:443", f.app.relayTrialOpener(pub, parts))

	settings := func(host string, args map[string]any) map[string]any {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "phone_settings", "arguments": args}})
		req, _ := http.NewRequest(http.MethodPost, "https://"+host+"/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		res, err := web.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		var answer struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &answer) != nil || len(answer.Result.Content) == 0 {
			t.Fatalf("%s: %d %s", host, res.StatusCode, raw)
		}
		return decode(t, answer.Result.Content[0].Text)
	}
	resource := func(host string) string {
		t.Helper()
		res, err := web.Get("https://" + host + "/.well-known/oauth-protected-resource")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(res.Body).Decode(&m)
		s, _ := m["resource"].(string)
		return s
	}
	if out := settings(oldHost, map[string]any{"action": "relay_try", "relay": second.control + ":443"}); out["outcome"] != outcomeSent {
		t.Fatalf("relay_try = %v", out)
	}
	waitTrial(t, f, relayStateReady)
	if a, b := resource(oldHost), resource(newHost); a != "https://"+oldHost+"/mcp" || b != "https://"+newHost+"/mcp" {
		t.Fatalf("resources = %s, %s", a, b)
	}
	if out := settings(oldHost, confirmNew); out["error_code"] != "relay_not_through" {
		t.Fatalf("confirmed through the old relay: %v", out)
	}
	if out := settings(newHost, confirmNew); out["moved"] != true {
		t.Fatalf("confirm = %v", out)
	}
	if out := settings(oldHost, map[string]any{"action": "get"}); out["relay"] == nil {
		t.Fatal("the old address was cut before the app restarted")
	}
	// A relay that is not there: said so, and the old address goes on.
	settings(oldHost, map[string]any{"action": "relay_try", "relay": "relay.three.test:443"})
	settings(oldHost, map[string]any{"action": "relay_cancel"})
	if resource(oldHost) == "" {
		t.Fatal("the old address stopped")
	}
}

// serveAt serves app as the relay being tried does: requests carry
// the address they came in by.
func serveAt(t *testing.T, app *App, base string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newPublicServer(app)
	srv.BaseContext = func(net.Listener) context.Context {
		return context.WithValue(context.Background(), servedBaseKey{}, base)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { srv.Close() })
	return "http://" + ln.Addr().String()
}

// useBridge gives app another Android side.
func useBridge(t *testing.T, app *App, handle func(bridgeRequest) any) {
	t.Helper()
	bridge := linkedBridge("secret", func(w http.ResponseWriter, r *http.Request) {
		var req bridgeRequest
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &req)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": handle(req)})
	})
	t.Cleanup(bridge.Close)
	app.localRPCURL = bridge.URL
}

// The sign-in at the new address is often one that an AI approved. It proves
// that the address works; the connection the owner let in moves the phone.
func TestAnAIApprovedSignInProvesTheRelayButDoesNotMoveThePhone(t *testing.T) {
	f, r := newTrialFixture(t)
	owner := asCaller(fullCaller)
	letIn := fullCaller
	letIn.ClientID, letIn.ByAI = "client_letin", true
	f.must(t, owner, tryNew)
	close(r.ready)
	waitTrial(t, f, relayStateReady)
	there := withBaseURL(asCaller(letIn), "https://"+newRelayHost)
	f.refused(t, there, confirmNew, "approved_by_ai")
	if got := f.must(t, owner, map[string]any{"action": "get"}); got["relay"].(map[string]any)["trial"].(map[string]any)["reached"] != true {
		t.Fatalf("get = %v", got)
	}
	if out := f.must(t, owner, confirmNew); out["moved"] != true {
		t.Fatalf("confirm = %v", out)
	}
}

// ---- Limits (security review of 2026-12-23)

func TestATrialEndsWithTheAIThatStartedIt(t *testing.T) {
	f, r := newTrialFixture(t)
	f.app.state.Clients[fullCaller.ClientID] = OAuthClient{ClientID: fullCaller.ClientID, CreatedAt: 1}
	f.must(t, asCaller(fullCaller), map[string]any{"action": "relay_try", "relay": "relay.new.example:443"})
	f.app.state.Clients["client_other"] = OAuthClient{ClientID: "client_other", CreatedAt: 1}
	_, _, _ = f.app.revokeClient("client_other")
	if f.app.relay.trial == nil {
		t.Fatal("it ended with another AI")
	}
	_, _, _ = f.app.revokeClient(fullCaller.ClientID)
	if f.app.relay.trial != nil {
		t.Fatal("the phone stays on a relay that a revoked AI chose")
	}
	select {
	case <-r.ended:
	case <-time.After(5 * time.Second):
		t.Fatal("still connected there")
	}
}

func TestRelayTriesCountAgainstTheHourlyLimit(t *testing.T) {
	f, _ := newTrialFixture(t)
	f.app.setRelay("relay.old.example:443", "relay.new.example:443", func(context.Context, string, func(string) error, func()) error { return errRelayUnreachable })
	try := func(relay string) map[string]any {
		text, _ := callTool(t, f.app, asCaller(fullCaller), "phone_settings", map[string]any{"action": "relay_try", "relay": relay})
		return decode(t, text)
	}
	for range agentChangesPerCaller {
		if out := try("relay.none.example:443"); out["error_code"] != "relay_not_allowed" {
			t.Fatalf("a refused try = %v", out)
		}
	}
	for range agentChangesPerCaller {
		if out := try("relay.new.example:443"); out["outcome"] != outcomeSent {
			t.Fatalf("try = %v", out)
		}
		waitTrial(t, f, relayStateFailed)
	}
	wantCode(t, "one too many", try("relay.new.example:443"), "too_many_changes")
}
