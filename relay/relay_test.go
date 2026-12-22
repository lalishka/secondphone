package relay_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
	"github.com/sweetheart-dev/secondphone/relay/server"
)

const domain = "sp.test"
const control = "relay.sp.test"

// testCA issues leaf certs so the test can check who terminates TLS.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pool *x509.CertPool
}

func newCA(t *testing.T) *testCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(c)
	return &testCA{cert: c, key: key, pool: pool}
}

func (ca *testCA) leaf(t *testing.T, host string) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// quietAfter logs through t until the test ends. The relay logs "phone offline"
// from its own goroutine after cleanup, and t.Logf panics once a test is done.
func quietAfter(t *testing.T) func(string, ...any) {
	var mu sync.Mutex
	var done bool
	t.Cleanup(func() {
		mu.Lock()
		done = true
		mu.Unlock()
	})
	return func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			t.Logf(format, args...)
		}
	}
}

type harness struct {
	relayAddr string
	srv       *server.Server
	ca        *testCA
}

func startRelay(t *testing.T) *harness {
	t.Helper()
	return startRelayWith(t, server.Config{})
}

func startRelayWith(t *testing.T, cfg server.Config) *harness {
	t.Helper()
	ca := newCA(t)
	cfg.Domain = domain
	cfg.ControlHost = control
	cfg.TLS = &tls.Config{Certificates: []tls.Certificate{ca.leaf(t, control), ca.leaf(t, domain)}, NextProtos: []string{"h2", "http/1.1"}}
	if cfg.AbuseEmail == "" {
		cfg.AbuseEmail = "abuse@" + domain
	}
	if cfg.Logf == nil {
		cfg.Logf = quietAfter(t)
	}
	if cfg.PhoneWait == 0 {
		cfg.PhoneWait = -1 // refuse at once; restart_test.go covers waiting
	}
	h := &harness{srv: server.New(cfg), ca: ca}
	return h.listen(t, "127.0.0.1:0")
}

// A second loopback listener reaches the same relay from a different IP.
func (h *harness) listen(t *testing.T, addr string) *harness {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go h.srv.Serve(ln)
	return &harness{relayAddr: ln.Addr().String(), srv: h.srv, ca: h.ca}
}

// startPhone runs an HTTPS server behind the relay, like the phone's Go server.
func (h *harness) startPhone(t *testing.T, key ed25519.PrivateKey, body string) (host string, l *client.Listener) {
	t.Helper()
	l, err := client.Listen(client.Options{
		RelayAddr:   h.relayAddr,
		ControlHost: control,
		Key:         key,
		TLS:         &tls.Config{RootCAs: h.ca.pool},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err = l.WaitOnline(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := client.Host(key.Public().(ed25519.PublicKey), domain); host != want {
		t.Fatalf("host = %q, want %q", host, want)
	}
	phoneTLS := &tls.Config{Certificates: []tls.Certificate{h.ca.leaf(t, host)}}
	go http.Serve(tls.NewListener(l, phoneTLS), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, body)
	}))
	return host, l
}

func (h *harness) get(host string) (string, *tls.ConnectionState, error) {
	tr := &http.Transport{ForceAttemptHTTP2: true,
		TLSClientConfig: &tls.Config{RootCAs: h.ca.pool},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", h.relayAddr)
		},
	}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	resp, err := c.Get("https://" + host + "/health")
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), resp.TLS, nil
}

func newKey(t *testing.T) ed25519.PrivateKey {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestEndToEndTLSTerminatesOnPhone(t *testing.T) {
	h := startRelay(t)
	host, _ := h.startPhone(t, newKey(t), `{"ok":true}`)
	body, st, err := h.get(host)
	if err != nil {
		t.Fatal(err)
	}
	if body != `{"ok":true}` {
		t.Fatalf("body = %q", body)
	}
	// The certificate the client saw is the phone's, for the phone's name.
	if got := st.PeerCertificates[0].DNSNames[0]; got != host {
		t.Fatalf("client saw cert for %q, want phone cert %q", got, host)
	}
}

func TestTwoPhonesAreIsolated(t *testing.T) {
	h := startRelay(t)
	a, _ := h.startPhone(t, newKey(t), "A")
	b, _ := h.startPhone(t, newKey(t), "B")
	if ga, _, _ := h.get(a); ga != "A" {
		t.Fatalf("phone A answered %q", ga)
	}
	if gb, _, _ := h.get(b); gb != "B" {
		t.Fatalf("phone B answered %q", gb)
	}
}

func TestUnknownHostIsRefused(t *testing.T) {
	h := startRelay(t)
	if _, _, err := h.get("zzzzzzzzzzzzzzzzzzzzzzzzzz." + domain); err == nil {
		t.Fatal("expected refusal for an unregistered phone")
	}
	if _, _, err := h.get("example.com"); err == nil {
		t.Fatal("expected refusal for a foreign host")
	}
}

func TestNewestTunnelForSameKeyWins(t *testing.T) {
	h := startRelay(t)
	k := newKey(t)
	host, first := h.startPhone(t, k, "old")
	first.Close()
	_, _ = h.startPhone(t, k, "new")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got, _, err := h.get(host); err == nil && got == "new" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("second tunnel for the same key did not take over")
}

func TestForgedProofIsRejected(t *testing.T) {
	h := startRelay(t)
	// A client that claims someone else's public key but signs with its own key.
	victim := newKey(t)
	attacker := newKey(t)
	forged := make(ed25519.PrivateKey, len(attacker))
	copy(forged, attacker)
	copy(forged[32:], victim.Public().(ed25519.PublicKey)) // public half swapped
	l, err := client.Listen(client.Options{
		RelayAddr: h.relayAddr, ControlHost: control, Key: forged,
		TLS: &tls.Config{RootCAs: h.ca.pool},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if _, err := l.WaitOnline(ctx); err == nil {
		t.Fatal("forged key went online")
	}
	if h.srv.Online(client.Host(victim.Public().(ed25519.PublicKey), domain)[:26]) {
		t.Fatal("victim id registered by attacker")
	}
}

func TestControlHostInfoPage(t *testing.T) {
	h := startRelay(t)
	body, _, err := h.get(control)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "SecondPhone relay") {
		t.Fatalf("info page = %q", body)
	}
}

func TestKeepAliveConnectionIsReused(t *testing.T) {
	h := startRelay(t)
	host, _ := h.startPhone(t, newKey(t), "ok")
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: h.ca.pool},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", h.relayAddr)
		},
	}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	reused := 0
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest("GET", "https://"+host+"/health", nil)
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				if info.Reused {
					reused++
				}
			},
		}))
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		time.Sleep(50 * time.Millisecond)
	}
	if reused != 2 {
		t.Fatalf("reused %d of 2 follow-up requests", reused)
	}
}

func TestDomainRootServesAbusePageAndSecurityTxtButNoTunnels(t *testing.T) {
	h := startRelay(t)
	body, _, err := h.get(domain)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "abuse@"+domain) || !strings.Contains(body, "Report abuse") || !strings.Contains(body, "/security/advisories/new") {
		t.Fatalf("root page = %q", body)
	}
	// A tunnel attempt on the root name must not register a phone.
	key := newKey(t)
	l, err := client.Listen(client.Options{RelayAddr: h.relayAddr, ControlHost: domain, Key: key, TLS: &tls.Config{RootCAs: h.ca.pool}})
	if err == nil {
		defer l.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		if _, err := l.WaitOnline(ctx); err == nil {
			t.Fatal("tunnel registered on the domain root")
		}
	}
}
