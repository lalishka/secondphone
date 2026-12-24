package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type hookCall struct {
	path   string
	header http.Header
	body   []byte
}

// hookRig is an App whose webhooks land on a local receiver. The receiver is
// on loopback, which the sender refuses to dial, so the test stands in for
// DNS and for the network instead of switching the guard off: public names
// resolve to documentation addresses and every permitted dial is rerouted.
type hookRig struct {
	app      *App
	ctl      *httptest.Server
	receiver string

	mu      sync.Mutex
	calls   []hookCall
	direct  []string // addresses dialed
	got     chan hookCall
	respond func(w http.ResponseWriter, r *http.Request)
}

func newHookRig(t *testing.T) *hookRig {
	t.Helper()
	app, clock, _ := newTestApp(t)
	rig := &hookRig{app: app, ctl: newControlServer(t, app), got: make(chan hookCall, 256)}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		call := hookCall{path: r.URL.RequestURI(), header: r.Header.Clone(), body: body}
		rig.mu.Lock()
		rig.calls = append(rig.calls, call)
		respond := rig.respond
		rig.mu.Unlock()
		if respond != nil {
			respond(w, r)
		}
		rig.got <- call
	}))
	t.Cleanup(receiver.Close)
	rig.receiver = receiver.Listener.Addr().String()
	app.webhooks.now = clock.now
	app.webhooks.directDial = rig.dialer(&rig.direct)
	app.webhooks.resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "hooks.example":
			return []netip.Addr{netip.MustParseAddr("203.0.113.10")}, nil
		case "rebind.example":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		case "mixed.example":
			return []netip.Addr{netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("::1")}, nil
		case "mapped.example":
			return []netip.Addr{netip.MustParseAddr("::ffff:127.0.0.1")}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	rig.app.webhooks.client.Transport.(*http.Transport).DisableKeepAlives = true
	return rig
}

// dialer records the address it was asked for in seen and connects to the
// receiver instead.
func (r *hookRig) dialer(seen *[]string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		r.mu.Lock()
		*seen = append(*seen, addr)
		r.mu.Unlock()
		var d net.Dialer
		return d.DialContext(ctx, "tcp", r.receiver)
	}
}

func (r *hookRig) post(t *testing.T, body map[string]any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	return control(t, r.ctl, "secret", "POST", "/control/webhook", string(raw))
}

func (r *hookRig) wait(t *testing.T) hookCall {
	t.Helper()
	select {
	case c := <-r.got:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("the webhook was not delivered")
		return hookCall{}
	}
}

func (r *hookRig) counts() (calls int, direct []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls), append([]string(nil), r.direct...)
}

func wantSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func sampleNotification() map[string]any {
	return map[string]any{
		"id":        "0|com.example.chat|7|null|10123",
		"package":   "com.example.chat",
		"app":       "Example Chat",
		"title":     "Ada",
		"text":      "Lunch at noon?",
		"timestamp": 1_800_000_123,
		"replyable": true,
		"reply_key": "0|com.example.chat|7|null|10123~1a2b3c4d",
	}
}

func TestWebhookTestEventIsSignedAndDelivered(t *testing.T) {
	rig := newHookRig(t)
	status, out := rig.post(t, map[string]any{
		"url": "http://hooks.example/in?source=phone", "secret": "s3cret", "event": "test", "wait": true,
	})
	if status != http.StatusOK || out["ok"] != true || out["delivered"] != true || out["status"] != float64(200) {
		t.Fatalf("test delivery: status %d body %v", status, out)
	}
	call := rig.wait(t)
	if string(call.body) != `{"event":"test","service":"droidpod","timestamp":1800000000}` {
		t.Errorf("test body = %s", call.body)
	}
	if call.path != "/in?source=phone" {
		t.Errorf("path = %q, want the path and query of the configured URL", call.path)
	}
	for name, want := range map[string]string{
		"Content-Type":         "application/json",
		"User-Agent":           "DroidPod/" + serverVersion,
		"X-DroidPod-Event":     "test",
		"X-DroidPod-Signature": wantSignature("s3cret", call.body),
	} {
		if got := call.header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if serverVersion == "" {
		t.Errorf("serverVersion is empty")
	}
	if _, direct := rig.counts(); len(direct) != 1 || direct[0] != "203.0.113.10:80" {
		t.Errorf("dialed %v, want the resolved public address", direct)
	}

	_, st := control(t, rig.ctl, "secret", "GET", "/control/status", "")
	hook, _ := st["webhook"].(map[string]any)
	last, _ := hook["last"].(map[string]any)
	if hook["sent"] != float64(1) || last["event"] != "test" || last["ok"] != true || last["status"] != float64(200) {
		t.Errorf("control status webhook = %v", hook)
	}
}

// The app's RPC server (127.0.0.1:19787) and this process's control API
// (127.0.0.1:19788) must be out of reach however the address is spelled.
func TestWebhookBlocksLoopbackAndNonHTTPSchemes(t *testing.T) {
	rig := newHookRig(t)
	for _, target := range []string{
		"",
		"hooks.example/no-scheme",
		"ftp://hooks.example/",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"gopher://hooks.example/",
		"ws://hooks.example/",
		"http://",
		"http:///rpc",
		"http://localhost:19787/rpc",
		"http://LOCALHOST:19787/rpc",
		"http://localhost.:19787/rpc",
		"http://app.localhost/",
		"http://127.0.0.1:19787/rpc",
		"http://127.0.0.1:19788/control/status",
		"https://127.0.0.1/",
		"http://127.9.8.7/",
		"http://[::1]:19788/control/revoke_all",
		"http://[0:0:0:0:0:0:0:1]/",
		"http://[::ffff:127.0.0.1]:19787/rpc",
		"http://0.0.0.0:19787/rpc",
		"http://0.1.2.3/",
		"http://[::]:19787/rpc",
		"http://[fe80::1%25lo0]/",
		"http://224.0.0.1/",
		"http://user:pass@127.0.0.1:19788/",
	} {
		for _, wait := range []bool{true, false} {
			status, out := rig.post(t, map[string]any{"url": target, "event": "test", "wait": wait})
			if status != http.StatusBadRequest || out["ok"] != false || out["error"] == "" {
				t.Errorf("%q (wait=%v): status %d body %v, want 400", target, wait, status, out)
			}
		}
	}

	// A name is only as good as what it resolves to, and one bad address
	// condemns the whole name.
	for _, host := range []string{"rebind.example", "mixed.example", "mapped.example"} {
		status, out := rig.post(t, map[string]any{"url": "http://" + host + ":19787/rpc", "event": "test", "wait": true})
		errText, _ := out["error"].(string)
		if status != http.StatusOK || out["ok"] != false || !strings.Contains(errText, "loopback") {
			t.Errorf("%s: status %d body %v, want a refused delivery", host, status, out)
		}
	}
	// Forms that only some resolvers read as an address never get that far.
	for _, target := range []string{"http://2130706433/", "http://0x7f000001/", "http://nosuchdevice/"} {
		if _, out := rig.post(t, map[string]any{"url": target, "event": "test", "wait": true}); out["ok"] != false {
			t.Errorf("%s: body %v, want a refused delivery", target, out)
		}
	}

	if calls, direct := rig.counts(); calls != 0 || len(direct) != 0 {
		t.Errorf("a blocked target was dialed: calls=%d direct=%v", calls, direct)
	}
}

func TestWebhookFailuresAreReportedWithoutLeaking(t *testing.T) {
	rig := newHookRig(t)
	var logs bytes.Buffer
	var logMu sync.Mutex
	prevLogOut := log.Writer()
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		logMu.Lock()
		defer logMu.Unlock()
		return logs.Write(p)
	}))
	t.Cleanup(func() { log.SetOutput(prevLogOut) })

	const secretURL = "http://hooks.example/T0KEN-in-path?key=T0KEN-in-query"
	n := sampleNotification()
	n["text"] = "PRIVATE-NOTIFICATION-TEXT"

	// The receiver answers with an error.
	rig.respond = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
	status, out := rig.post(t, map[string]any{"url": secretURL, "secret": "SIGNING-SECRET", "event": "test", "wait": true})
	if status != http.StatusOK || out["ok"] != false || out["status"] != float64(500) || out["error"] != "HTTP 500 Internal Server Error" {
		t.Errorf("HTTP 500: status %d body %v", status, out)
	}
	rig.wait(t)

	// A redirect is reported, not followed: its target was never checked.
	redirects := 0
	rig.respond = func(w http.ResponseWriter, r *http.Request) {
		redirects++
		http.Redirect(w, r, "http://127.0.0.1:19788/control/revoke_all", http.StatusFound)
	}
	_, out = rig.post(t, map[string]any{"url": secretURL, "event": "test", "wait": true})
	if out["ok"] != false || out["status"] != float64(302) || out["error"] != "HTTP 302 Found" || redirects != 1 {
		t.Errorf("redirect: body %v after %d requests, want one unfollowed 302", out, redirects)
	}
	rig.wait(t)

	// The receiver cannot be reached at all.
	rig.respond = nil
	rig.app.webhooks.directDial = func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}
	}
	_, out = rig.post(t, map[string]any{"url": secretURL, "secret": "SIGNING-SECRET", "event": "test", "wait": true})
	if errText, _ := out["error"].(string); out["ok"] != false || out["status"] != float64(0) || errText != "the server refused the connection" {
		t.Errorf("unreachable: body %v", out)
	}

	// The host does not resolve.
	_, out = rig.post(t, map[string]any{"url": "http://nowhere.example/T0KEN-in-path", "event": "test", "wait": true})
	if errText, _ := out["error"].(string); out["ok"] != false || errText != "the server name was not found" {
		t.Errorf("unresolvable: body %v", out)
	}

	// The receiver is too slow. A queued notification fails the same quiet way.
	rig.app.webhooks.client.Timeout = 50 * time.Millisecond
	rig.app.webhooks.directDial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	_, out = rig.post(t, map[string]any{"url": secretURL, "event": "test", "wait": true})
	if errText, _ := out["error"].(string); out["ok"] != false || !strings.Contains(errText, "timed out") {
		t.Errorf("timeout: body %v", out)
	}
	if status, _ := rig.post(t, map[string]any{"url": secretURL, "secret": "SIGNING-SECRET", "event": "notification", "notification": n}); status != http.StatusAccepted {
		t.Errorf("queued notification: status %d, want 202", status)
	}
	deadline := time.Now().Add(5 * time.Second)
	for rig.app.webhooks.snapshot().Failed < 6 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	st := rig.app.webhooks.snapshot()
	if st.Sent != 0 || st.Failed != 6 || st.Last == nil || st.Last.OK || st.Last.Event != "notification" {
		t.Errorf("status after failures = %+v (last %+v)", st, st.Last)
	}
	_, ctl := control(t, rig.ctl, "secret", "GET", "/control/status", "")
	raw, _ := json.Marshal(ctl)
	logMu.Lock()
	logged := logs.String()
	logMu.Unlock()
	for _, private := range []string{"T0KEN-in-path", "T0KEN-in-query", "SIGNING-SECRET", "PRIVATE-NOTIFICATION-TEXT", "Lunch at noon", "hooks.example", "nowhere.example"} {
		if strings.Contains(logged, private) {
			t.Errorf("the log leaks %q:\n%s", private, logged)
		}
		if strings.Contains(string(raw), private) {
			t.Errorf("control status leaks %q: %s", private, raw)
		}
	}
	if !strings.Contains(logged, "[Webhook] test failed: status=0 the server name was not found") {
		t.Errorf("failures should be logged by kind:\n%s", logged)
	}
}

// The owner reads what kind of failure it was, and nothing of the address.
func TestWebhookErrorsNameTheirKind(t *testing.T) {
	// The test server's certificate names it, so that only the trust is wrong, whichever a system checks first.
	const host = "private.example.com"
	tlsServer := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsServer.Close()
	plainServer := httptest.NewServer(http.NotFoundHandler())
	defer plainServer.Close()
	tlsServer.Config.ErrorLog = log.New(io.Discard, "", 0)
	get := func(server string) error {
		dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server)
		}
		_, err := (&http.Client{Transport: &http.Transport{DialContext: dial, TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool()}}}).Get("https://" + host + "/T0KEN")
		return err
	}
	wrap := func(err error) error { return &url.Error{Op: "Post", URL: "https://" + host + "/T0KEN", Err: err} }
	dial := func(err error) error {
		return wrap(&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("203.0.113.9"), Port: 443}, Err: err})
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{wrap(&net.DNSError{Err: "no such host", Name: host, Server: "9.9.9.9", IsNotFound: true}), "the server name was not found"},
		{wrap(&net.DNSError{Err: "server misbehaving", Name: host}), "the server name could not be looked up"},
		{wrap(&net.DNSError{Err: "i/o timeout", Name: host, IsTimeout: true}), "timed out after 8s"},
		{wrap(context.DeadlineExceeded), "timed out after 8s"},
		{context.DeadlineExceeded, "timed out after 8s"},
		{dial(syscall.ECONNREFUSED), "the server refused the connection"},
		{dial(syscall.EHOSTUNREACH), "there is no route to the server"},
		{dial(syscall.ENETUNREACH), "there is no route to the server"},
		{dial(syscall.ECONNRESET), "the connection failed"},
		{wrap(errors.New("something about " + host)), "the connection failed"},
		{wrap(x509.HostnameError{Certificate: &x509.Certificate{DNSNames: []string{host}}, Host: host}), "the server's certificate is not valid for this address"},
		{get(tlsServer.Listener.Addr().String()), "the server's certificate is not trusted"},
		{get(plainServer.Listener.Addr().String()), "the server does not answer with HTTPS"},
		{wrap(errWebhookTailnet), errWebhookTailnet.Error()},
		{wrap(errWebhookTarget), errWebhookTarget.Error()},
		{wrap(errWebhookNotPublic), errWebhookNotPublic.Error()},
	} {
		if got := webhookErrText(c.err); got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
}

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestWebhookHoldsNotificationsWhilePaused(t *testing.T) {
	rig := newHookRig(t)
	rig.app.setPaused(true)

	status, out := rig.post(t, map[string]any{"url": "http://hooks.example/n", "event": "notification", "notification": sampleNotification()})
	if status != http.StatusConflict || out["ok"] != false || out["error"] != "paused" {
		t.Fatalf("notification while paused: status %d body %v, want 409 paused", status, out)
	}
	// One that was queued just before the switch is dropped by the worker.
	rig.app.webhooks.enqueue(webhookJob{url: "http://hooks.example/n", event: eventNotification, body: []byte(`{}`)})
	deadline := time.Now().Add(5 * time.Second)
	for rig.app.webhooks.snapshot().Dropped < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st := rig.app.webhooks.snapshot(); st.Dropped != 2 || st.Sent != 0 || st.Failed != 0 {
		t.Fatalf("status while paused = %+v, want 2 dropped and nothing sent", st)
	}
	if calls, direct := rig.counts(); calls != 0 || len(direct) != 0 {
		t.Fatalf("a notification left the phone while paused: calls=%d dials=%v", calls, direct)
	}

	// The test button is a local action with no phone content; it still works.
	if _, out := rig.post(t, map[string]any{"url": "http://hooks.example/n", "event": "test", "wait": true}); out["ok"] != true {
		t.Errorf("test event while paused: %v", out)
	}
	rig.wait(t)

	rig.app.setPaused(false)
	if status, _ := rig.post(t, map[string]any{"url": "http://hooks.example/n", "event": "notification", "notification": sampleNotification()}); status != http.StatusAccepted {
		t.Fatalf("notification after resume: status %d, want 202", status)
	}
	if call := rig.wait(t); call.header.Get("X-DroidPod-Event") != "notification" {
		t.Errorf("after resume got event %q", call.header.Get("X-DroidPod-Event"))
	}
}
