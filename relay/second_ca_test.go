package relay_test

import (
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/mholt/acmez/v3/acme"
	"github.com/miekg/dns"
	"github.com/sweetheart-dev/secondphone/relay/client"
	"github.com/sweetheart-dev/secondphone/relay/internal/googleca"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
	"github.com/sweetheart-dev/secondphone/relay/server"
)

// fullCA is a first authority whose limit is reached.
func fullCA(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	answer := func(status int, v any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Replay-Nonce", fmt.Sprint(time.Now().UnixNano()))
			w.Header().Set("Content-Type", "application/json")
			if status >= 400 {
				w.Header().Set("Content-Type", "application/problem+json")
			}
			w.Header().Set("Location", srv.URL+"/1")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(v)
		}
	}
	mux.HandleFunc("/directory", answer(200, map[string]string{"newNonce": srv.URL + "/nonce", "newAccount": srv.URL + "/account", "newOrder": srv.URL + "/order"}))
	mux.HandleFunc("/nonce", answer(200, nil))
	mux.HandleFunc("/account", answer(201, map[string]string{"status": "valid"}))
	mux.HandleFunc("/order", answer(429, map[string]any{"type": acme.ProblemTypeRateLimited, "status": 429, "detail": "too many certificates"}))
	return srv.URL + "/directory"
}

// serveWith answers on l with the certificate certs gets, and returns the
// chain the phone ends up with.
func serveWith(t *testing.T, l net.Listener, host string, certs client.CertOptions) []*x509.Certificate {
	t.Helper()
	cfg := client.CertManager(certs)
	go http.Serve(tls.NewListener(l, cfg), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok") }))
	cert, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: host, SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
		SupportedCurves: []tls.CurveID{tls.CurveP256}, CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256}})
	if err != nil {
		t.Fatal(err, errors.Unwrap(err))
	}
	var chain []*x509.Certificate
	for _, der := range cert.Certificate {
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		chain = append(chain, c)
	}
	if err := chain[0].VerifyHostname(host); err != nil {
		t.Fatal(err)
	}
	return chain
}

// TestSecondAuthorityWithPebble goes the whole way against a real ACME server
// that insists on account binding: limit, binding, TLS-ALPN-01 through the
// relay, certificate, call. It needs pebble (go install
// github.com/letsencrypt/pebble/v2/cmd/pebble@v2.10.3) in $PEBBLE.
func TestSecondAuthorityWithPebble(t *testing.T) {
	pebble := os.Getenv("PEBBLE")
	if pebble == "" {
		t.Skip("PEBBLE is not set")
	}
	dir := t.TempDir()
	free := func() string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		return ln.Addr().String()
	}
	acmeAddr := free()
	_, acmePort, _ := net.SplitHostPort(acmeAddr)
	directory := "https://localhost:" + acmePort + "/dir"

	state := filepath.Join(dir, "second-ca.json")
	h := startRelayWith(t, server.Config{SecondCA: &server.SecondCA{
		Directories: map[string]string{proto.GoogleCA: directory},
		StateFile:   state,
		NewEAB: func(context.Context, string) (acme.EAB, error) {
			return acme.EAB{KeyID: testEABID, MACKey: testEABKey}, nil
		},
	}})
	on := filepath.Join(dir, "on")
	if err := os.WriteFile(on, []byte(proto.GoogleCA), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.srv.LoadSecondCAFile(on); err != nil {
		t.Fatal(err)
	}

	// Every name leads to the relay.
	nameLn, err := net.Listen("tcp", "127.0.0.1:0") // pebble asks over TCP
	if err != nil {
		t.Fatal(err)
	}
	names := &dns.Server{Listener: nameLn, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		a := new(dns.Msg)
		a.SetReply(q)
		if q.Question[0].Qtype == dns.TypeA {
			a.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 1}, A: net.IPv4(127, 0, 0, 1)}}
		}
		w.WriteMsg(a)
	})}
	go names.ActivateAndServe()
	t.Cleanup(func() { names.Shutdown() })

	leaf := h.ca.leaf(t, "localhost")
	leafKey, err := x509.MarshalPKCS8PrivateKey(leaf.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	_, relayPort, _ := net.SplitHostPort(h.relayAddr)
	config := fmt.Sprintf(`{"pebble":{"listenAddress":%q,"managementListenAddress":%q,"certificate":%q,"privateKey":%q,"httpPort":1,"tlsPort":%s,
		"externalAccountBindingRequired":true,"externalAccountMACKeys":{%q:%q}}}`,
		acmeAddr, free(), filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), relayPort, testEABID, testEABKey)
	for name, data := range map[string][]byte{
		"cert.pem":    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Certificate[0]}),
		"key.pem":     pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: leafKey}),
		"config.json": []byte(config),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(pebble, "-config", filepath.Join(dir, "config.json"), "-dnsserver", nameLn.Addr().String())
	cmd.Env = append(os.Environ(), "PEBBLE_VA_NOSLEEP=1", "PEBBLE_WFE_NONCEREJECT=0")
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		if t.Failed() {
			t.Log(out.String())
		}
	})
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if c, err := net.Dial("tcp", acmeAddr); err == nil {
			c.Close()
			break
		}
		if time.Now().After(end) {
			t.Fatal("pebble does not answer")
		}
	}
	trustForThisTest(t, h.ca.pool)

	key := newKey(t)
	opts := client.Options{RelayAddr: h.relayAddr, ControlHost: control, Key: key, TLS: &tls.Config{RootCAs: h.ca.pool}}
	host, l := online(t, opts)
	chain := serveWith(t, l, host, client.CertOptions{Host: host, CacheDir: filepath.Join(dir, "certs"), Directory: fullCA(t),
		Second: &client.SecondAuthority{Directory: directory, Bind: func(ctx context.Context, account crypto.PublicKey) (json.RawMessage, error) {
			return client.BindAccount(ctx, opts, proto.GoogleCA, account)
		}}})
	if !strings.Contains(chain[0].Issuer.CommonName, "Pebble") {
		t.Fatalf("issued by %s", chain[0].Issuer)
	}
	pool := x509.NewCertPool()
	pool.AddCert(chain[len(chain)-1])
	h.ca.pool = pool
	if body, _, err := h.get(host); err != nil || body != "ok" {
		t.Fatalf("call through the relay: %q, %v", body, err)
	}
}

// trustForThisTest lets the ACME clients of the relay (Go's default transport)
// and of the phone (CertMagic's own) trust pebble's address.
func trustForThisTest(t *testing.T, pool *x509.CertPool) {
	tr := http.DefaultTransport.(*http.Transport)
	old := tr.TLSClientConfig
	tr.TLSClientConfig = &tls.Config{RootCAs: pool}
	oldRoots := certmagic.DefaultACME.TrustedRoots
	certmagic.DefaultACME.TrustedRoots = pool
	t.Cleanup(func() { tr.TLSClientConfig, certmagic.DefaultACME.TrustedRoots = old, oldRoots })
}

func online(t *testing.T, opts client.Options) (string, *client.Listener) {
	t.Helper()
	l, err := client.Listen(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	host, err := l.WaitOnline(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return host, l
}

// Google's test servers. Only tests may name them: see TestShippedCodeKnowsNoGoogleTestServer.
const (
	stagingDirectory = "https://dv.acme-v02.test-api.pki.goog/directory"
	stagingAPI       = "https://preprod-publicca.googleapis.com"
)

func TestShippedCodeKnowsNoGoogleTestServer(t *testing.T) {
	files := 0
	for _, root := range []string{".", "../app/tsfunnel", "../app/android-app/src", "../app/android-app/res", "../lib", "../bin"} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(path, "_test.go") {
				return err
			}
			switch filepath.Ext(path) {
			case ".go", ".java", ".xml", ".js", ".json", ".sh", ".conf", ".socket":
			default:
				return nil // binaries, pictures
			}
			data, err := os.ReadFile(path)
			files++
			for _, name := range []string{"test-api.pki.goog", "preprod-publicca"} {
				if strings.Contains(string(data), name) {
					t.Errorf("%s names Google's test server", path)
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 50 {
		t.Fatalf("looked at %d files only", files)
	}
}

// closeAccounts ends the ACME accounts a test opened. Their keys and
// certificates go with the test's directory.
func closeAccounts(t *testing.T, cacheDir string) {
	regs, _ := filepath.Glob(filepath.Join(cacheDir, "acme", "*goog*", "users", "*", "*.json"))
	for _, path := range regs {
		var a acme.Account
		reg, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(reg, &a)
		}
		key, keyErr := os.ReadFile(strings.TrimSuffix(path, ".json") + ".key")
		if err != nil || keyErr != nil {
			t.Error("cannot read the test account")
			continue
		}
		if a.PrivateKey, err = certmagic.PEMDecodePrivateKey(key); err != nil {
			t.Error("cannot read the test account's key")
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		a.Status, a.ExternalAccountBinding = "deactivated", nil
		a, err = (&acme.Client{Directory: stagingDirectory}).UpdateAccount(ctx, a)
		cancel()
		t.Logf("test account closed: %q, %v", a.Status, err)
	}
	if len(regs) == 0 {
		t.Log("no test account to close")
	}
}

// TestSecondAuthorityWithGoogleStaging gets a certificate from Google's test
// servers. A relay started here vouches for the phone, with the service account
// key in $GOOGLE_STAGING_KEY_FILE. The authority has to reach the phone's name
// from outside, so the phone is also online, as any phone would be, at the
// public relay $GOOGLE_STAGING_RELAY (host:port), which stays as it is.
func TestSecondAuthorityWithGoogleStaging(t *testing.T) {
	keyFile, public := os.Getenv("GOOGLE_STAGING_KEY_FILE"), os.Getenv("GOOGLE_STAGING_RELAY")
	if keyFile == "" || public == "" {
		t.Skip("GOOGLE_STAGING_KEY_FILE and GOOGLE_STAGING_RELAY are not set")
	}
	dir := t.TempDir()
	var log logLines
	h := startRelayWith(t, server.Config{Logf: log.logf, SecondCA: &server.SecondCA{
		Directories: map[string]string{proto.GoogleCA: stagingDirectory},
		StateFile:   filepath.Join(dir, "second-ca.json"),
		NewEAB:      (&googleca.Source{KeyFile: keyFile, Endpoint: stagingAPI}).NewEAB,
	}})
	on := filepath.Join(dir, "on")
	if err := os.WriteFile(on, []byte(proto.GoogleCA), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.srv.LoadSecondCAFile(on); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		log.mu.Lock()
		defer log.mu.Unlock()
		t.Log("vouching relay:", strings.Join(log.lines, " | "))
	})
	key := newKey(t)
	vouching := client.Options{RelayAddr: h.relayAddr, ControlHost: control, Key: key, TLS: &tls.Config{RootCAs: h.ca.pool}}
	online(t, vouching)
	host, l := online(t, client.Options{RelayAddr: public, Key: key})
	certs := client.CertOptions{Host: host, CacheDir: filepath.Join(dir, "certs"), Directory: fullCA(t), Second: &client.SecondAuthority{Directory: stagingDirectory,
		Bind: func(ctx context.Context, account crypto.PublicKey) (json.RawMessage, error) {
			return client.BindAccount(ctx, vouching, proto.GoogleCA, account)
		}}}
	t.Cleanup(func() { closeAccounts(t, certs.CacheDir) })
	chain := serveWith(t, l, host, certs)
	for _, c := range chain {
		t.Logf("%s, issued by %s, %s, until %s", c.PublicKeyAlgorithm, c.Issuer, c.SignatureAlgorithm, c.NotAfter.Format(time.DateOnly))
	}
	if !strings.Contains(chain[0].Issuer.String(), "Google") {
		t.Fatalf("issued by %s", chain[0].Issuer)
	}
	// From outside: what a client is served is that certificate.
	c, err := tls.Dial("tcp", net.JoinHostPort(host, "443"), &tls.Config{ServerName: host, InsecureSkipVerify: true}) // a staging root
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !c.ConnectionState().PeerCertificates[0].Equal(chain[0]) {
		t.Fatal("another certificate is served")
	}
}
