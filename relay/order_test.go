package relay_test

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mholt/acmez/v3"
	"github.com/mholt/acmez/v3/acme"
	"github.com/sweetheart-dev/secondphone/relay/client"
	"github.com/sweetheart-dev/secondphone/relay/internal/acmetest"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
	"github.com/sweetheart-dev/secondphone/relay/server"
)

const (
	testEABKey = "zWNDZM6eQGHWpSRTPal5eIUYFTu7EajVIoguysqZ9wG44nMEtx3MUAsUDkMTQ12W"
	testEABID  = "secret-key-id"
)

// orderHarness is a relay that orders at an authority which checks names the
// way a real one does: through the relay.
type orderHarness struct {
	*harness
	authority *acmetest.CA
	log       logLines
	state     string
	secrets   atomic.Int32 // account secrets asked for
	fail      atomic.Bool
}

func startOrderRelay(t *testing.T, cfg server.SecondCA) *orderHarness {
	t.Helper()
	b := &orderHarness{authority: acmetest.New(t)}
	cfg.Directory = b.authority.Directory()
	cfg.NewEAB = func(context.Context) (acme.EAB, error) {
		b.secrets.Add(1)
		if b.fail.Load() {
			return acme.EAB{}, errors.New("HTTP 403")
		}
		return acme.EAB{KeyID: testEABID, MACKey: testEABKey}, nil
	}
	if cfg.StateDir == "" {
		cfg.StateDir = t.TempDir()
	}
	b.state = cfg.StateDir
	b.harness = startRelayWith(t, server.Config{Logf: b.log.logf, SecondCA: &cfg, HelloTimeout: 2 * time.Second})
	b.authority.Check = func(name, keyAuth string) error {
		c, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", b.relayAddr,
			&tls.Config{ServerName: name, NextProtos: []string{proto.ACMETLSALPN}, InsecureSkipVerify: true})
		if err != nil {
			return err
		}
		defer c.Close()
		return acmetest.Proves(c.ConnectionState().PeerCertificates[0], name, keyAuth)
	}
	if err := b.switchTo(t, "google\n"); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *orderHarness) switchTo(t *testing.T, contents string) error {
	t.Helper()
	path := filepath.Join(t.TempDir(), "second-ca")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return b.srv.LoadSecondCAFile(path)
}

// orderPhone is a phone that answers checks with proof.
type orderPhone struct {
	b     *orderHarness
	opts  client.Options
	host  string
	key   *ecdsa.PrivateKey // the certificate's
	proof atomic.Pointer[tls.Certificate]
}

func (b *orderHarness) phone(t *testing.T, key ed25519.PrivateKey) *orderPhone {
	t.Helper()
	p := &orderPhone{b: b, opts: client.Options{RelayAddr: b.relayAddr, ControlHost: control, Key: key, TLS: &tls.Config{RootCAs: b.ca.pool}}}
	p.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	host, l := online(t, p.opts)
	p.host = host
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			tc := tls.Server(c, &tls.Config{NextProtos: []string{proto.ACMETLSALPN}, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
				if cert := p.proof.Load(); cert != nil {
					return cert, nil
				}
				return nil, errors.New("nothing to prove")
			}})
			go func() { tc.Handshake(); tc.Close() }()
		}
	}()
	return p
}

func (p *orderPhone) prove(keyAuth string) error {
	cert, err := acmez.TLSALPN01ChallengeCert(acme.Challenge{Identifier: acme.Identifier{Type: "dns", Value: p.host}, KeyAuthorization: keyAuth})
	p.proof.Store(cert)
	return err
}

func csrFor(t *testing.T, key crypto.Signer, tpl x509.CertificateRequest) []byte {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &tpl, key)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func (p *orderPhone) order(t *testing.T) ([][]byte, error) {
	t.Helper()
	return client.OrderCertificate(context.Background(), p.opts, proto.GoogleCA, csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{p.host}}), p.prove)
}

func refusal(t *testing.T, err error) *client.OrderError {
	t.Helper()
	var refused *client.OrderError
	if !errors.As(err, &refused) {
		t.Fatalf("got %v, want a refusal", err)
	}
	return refused
}

// Two phones get certificates for their own names and keys through one account,
// whose key and secret stay on the relay.
func TestTheRelayOrdersForItsPhonesWithOneAccount(t *testing.T) {
	b := startOrderRelay(t, server.SecondCA{})
	var hosts []string
	for range 2 {
		p := b.phone(t, newKey(t))
		chain, err := p.order(t)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(chain[0])
		if err != nil || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != p.host || !p.key.PublicKey.Equal(leaf.PublicKey) {
			t.Fatalf("certificate for %v, %v", leaf.DNSNames, err)
		}
		if len(chain) != 2 || string(chain[1]) != string(b.authority.Cert.Raw) {
			t.Fatal("the chain is not whole")
		}
		hosts = append(hosts, p.host)
	}
	if got := b.authority.Names(); strings.Join(got, " ") != strings.Join(hosts, " ") {
		t.Fatalf("ordered %v, want %v", got, hosts)
	}
	if len(b.authority.Bindings) != 1 || b.secrets.Load() != 1 {
		t.Fatalf("%d accounts and %d secrets, want one", len(b.authority.Bindings), b.secrets.Load())
	}

	// The account is bound with the secret (RFC 8555 section 7.3.4).
	var jws struct{ Protected, Payload, Signature string }
	if err := json.Unmarshal(b.authority.Bindings[0], &jws); err != nil {
		t.Fatal(err)
	}
	secret, _ := base64.RawURLEncoding.DecodeString(testEABKey)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(jws.Protected + "." + jws.Payload))
	if base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) != jws.Signature {
		t.Fatal("the account is not bound with the secret")
	}

	var kept string
	files, _ := filepath.Glob(filepath.Join(b.state, "*"))
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", path, info.Mode())
		}
		kept += string(data)
	}
	if len(files) != 2 {
		t.Fatalf("files: %v", files)
	}
	b.log.mu.Lock()
	logged := strings.Join(b.log.lines, "\n")
	b.log.mu.Unlock()
	for name, secret := range map[string]string{"account secret": testEABKey, "key ID": testEABID} {
		if strings.Contains(kept+logged, secret) {
			t.Errorf("the %s is in the log or a file", name)
		}
	}
	counts, _ := os.ReadFile(filepath.Join(b.state, "second-ca-orders.json"))
	if strings.Contains(logged+string(counts), "127.0.0.1") {
		t.Error("the phone's address is in the log or the counts")
	}
	id := strings.TrimSuffix(hosts[0], "."+domain)
	if strings.Contains(logged, id) || !strings.Contains(logged, "second CA certificate given to phone "+id[:6]) {
		t.Errorf("log:\n%s", logged)
	}
}

// A phone gets its own name and nothing else, whatever it asks for.
func TestOnlyThePhonesOwnNameIsOrdered(t *testing.T) {
	b := startOrderRelay(t, server.SecondCA{})
	p, victim := b.phone(t, newKey(t)), b.phone(t, newKey(t))
	san := func(names ...asn1.RawValue) []pkix.Extension {
		value, err := asn1.Marshal(names)
		if err != nil {
			t.Fatal(err)
		}
		return []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 17}, Value: value}}
	}
	own := asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 2, Bytes: []byte(p.host)}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	broken := csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{p.host}})
	broken[len(broken)-1] ^= 1
	for name, csr := range map[string][]byte{
		"a name of someone else":    csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{"shop.attacker.example"}}),
		"another phone's name":      csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{victim.host}}),
		"the relay's name":          csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{control}}),
		"a name below":              csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{"a." + p.host}}),
		"a wildcard":                csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{"*." + domain}}),
		"one more name":             csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{p.host, "shop.attacker.example"}}),
		"one more address":          csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{p.host}, IPAddresses: []net.IP{{192, 0, 2, 1}}}),
		"a name of an unknown kind": csrFor(t, p.key, x509.CertificateRequest{ExtraExtensions: san(own, asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 8, Bytes: []byte{42, 3}})}),
		"a name in the subject":     csrFor(t, p.key, x509.CertificateRequest{Subject: pkix.Name{CommonName: "shop.attacker.example"}, DNSNames: []string{p.host}}),
		"one more extension":        csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{p.host}, ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 1, 24}, Value: []byte{0x30, 3, 2, 1, 5}}}}),
		"no name":                   csrFor(t, p.key, x509.CertificateRequest{}),
		"another kind of key":       csrFor(t, rsaKey, x509.CertificateRequest{DNSNames: []string{p.host}}),
		"a broken signature":        broken,
		"nothing":                   nil,
	} {
		_, err := client.OrderCertificate(context.Background(), p.opts, proto.GoogleCA, csr, p.prove)
		if r := refusal(t, err); r.Code != proto.CertBad {
			t.Errorf("%s: %v", name, r)
		}
	}
	if names := b.authority.Names(); len(names) != 0 {
		t.Fatalf("ordered %v", names)
	}
}

func TestOrdersAreRefused(t *testing.T) {
	t.Run("without a tunnel", func(t *testing.T) {
		b := startOrderRelay(t, server.SecondCA{})
		p := b.phone(t, newKey(t))
		p.opts.Key = newKey(t)
		p.host = client.Host(p.opts.Key.Public().(ed25519.PublicKey), domain)
		_, err := p.order(t)
		if r := refusal(t, err); r.Code != proto.CertNotOnline {
			t.Fatal(r)
		}
	})
	t.Run("signed by another key", func(t *testing.T) {
		b := startOrderRelay(t, server.SecondCA{})
		p := b.phone(t, newKey(t))
		forged := append(ed25519.PrivateKey(nil), newKey(t)...)
		copy(forged[32:], p.opts.Key[32:])
		p.opts.Key = forged
		_, err := p.order(t)
		if r := refusal(t, err); r.Code != proto.CertBad {
			t.Fatal(r)
		}
	})
	t.Run("by a relay without a second authority", func(t *testing.T) {
		b := &orderHarness{harness: startRelay(t)}
		if _, err := b.phone(t, newKey(t)).order(t); !errors.Is(err, client.ErrOrderUnsupported) {
			t.Fatalf("got %v", err)
		}
	})
}

// Whatever is in the switch file but the authority's name stops every order at
// once, a renewal or a phone with an earlier certificate included.
func TestTheSwitchStopsEveryOrder(t *testing.T) {
	b := startOrderRelay(t, server.SecondCA{OrdersPerIPHour: 100, OrdersPerPhoneDay: 100})
	p := b.phone(t, newKey(t))
	works := func(when string) {
		t.Helper()
		if _, err := p.order(t); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
	}
	stopped := func(when string) {
		t.Helper()
		orders := b.authority.Count()
		_, err := p.order(t)
		if r := refusal(t, err); r.Code != proto.CertOff || b.authority.Count() != orders {
			t.Fatalf("%s: %v", when, r)
		}
	}
	works("on")
	for contents, mistake := range map[string]bool{"": false, "# google\n": false, " \n": false, "off\n": true, "google\noff\n": true, "Google\n": true, strings.Repeat("#", 5000): true} {
		if err := b.switchTo(t, contents); (err != nil) != mistake {
			t.Errorf("%.20q: %v", contents, err)
		}
		stopped(contents)
		if err := b.switchTo(t, "google\n"); err != nil {
			t.Fatal(err)
		}
	}
	works("on again")
	if err := b.srv.LoadSecondCAFile(filepath.Join(t.TempDir(), "gone")); err != nil {
		t.Fatal(err)
	}
	stopped("no file")
	b.switchTo(t, "google")
	if err := b.srv.LoadSecondCAFile(t.TempDir()); err == nil {
		t.Fatal("a folder can be read")
	}
	stopped("a file that cannot be read")
}

func TestTheLogSaysWhenTheSecondAuthorityIsSwitched(t *testing.T) {
	b := startOrderRelay(t, server.SecondCA{})
	for _, contents := range []string{"google\n", "# later\n", "", "google", "off"} {
		b.switchTo(t, contents)
	}
	b.log.mu.Lock()
	defer b.log.mu.Unlock()
	if got := strings.Join(b.log.lines, "|"); got != "second CA: google|second CA: off|second CA: google|second CA: off" {
		t.Fatalf("log: %s", got)
	}
}

func TestOrderLimits(t *testing.T) {
	for _, c := range []struct {
		name          string
		cfg           server.SecondCA
		others, again int // orders before: by other phones, and by the same one
	}{
		{"for one phone", server.SecondCA{OrdersPerPhoneDay: 2, OrdersPerIPHour: 100}, 0, 2},
		{"for one address", server.SecondCA{OrdersPerIPHour: 2}, 2, 0},
		{"for an hour", server.SecondCA{OrdersPerHour: 2, OrdersPerIPHour: 100}, 2, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.cfg.StateDir = t.TempDir()
			b := startOrderRelay(t, c.cfg)
			key := newKey(t)
			last := b.phone(t, key)
			for range c.others {
				if _, err := b.phone(t, newKey(t)).order(t); err != nil {
					t.Fatal(err)
				}
			}
			for range c.again {
				if _, err := last.order(t); err != nil {
					t.Fatal(err)
				}
			}
			_, err := last.order(t)
			if r := refusal(t, err); r.Code != proto.CertLimit || r.RetryAfter <= 0 {
				t.Fatalf("%+v", r)
			}
			if n := b.authority.Count(); n != 2 {
				t.Fatalf("%d orders, want 2", n)
			}
			if len(b.log.limits()) == 0 {
				t.Fatal("the limit is not in the log")
			}
			if c.cfg.OrdersPerIPHour == 2 {
				return // counted by address, which is never written down
			}
			again := startOrderRelay(t, c.cfg) // a restart
			_, err = again.phone(t, key).order(t)
			if r := refusal(t, err); r.Code != proto.CertLimit {
				t.Fatalf("after a restart: %+v", r)
			}
		})
	}
}

// Asked at the same moment, the relay orders once.
func TestOnePhoneHasOneOrderAtATime(t *testing.T) {
	b := startOrderRelay(t, server.SecondCA{OrdersPerIPHour: 100})
	p := b.phone(t, newKey(t))
	hold, under := make(chan struct{}), make(chan struct{})
	check := b.authority.Check
	b.authority.Check = func(name, keyAuth string) error { close(under); <-hold; return check(name, keyAuth) }
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := p.order(t); err != nil {
			t.Error(err)
		}
	})
	<-under
	for range 3 {
		_, err := p.order(t)
		if r := refusal(t, err); r.Code != proto.CertBusy {
			t.Error(r)
		}
	}
	close(hold)
	wg.Wait()
	if n := b.authority.Count(); n != 1 {
		t.Fatalf("%d orders, want 1", n)
	}
}

// An outage at the authority must not use up a phone's share. What the phone
// itself gets wrong does.
func TestWhoseFaultAFailedOrderIs(t *testing.T) {
	at := func(path string, status int, kind string) func(*orderHarness, *orderPhone) {
		return func(b *orderHarness, _ *orderPhone) {
			b.authority.Set(func() {
				b.authority.Problem = func(asked string) (int, string) {
					if strings.HasPrefix(asked, path) {
						return status, kind
					}
					return 0, ""
				}
			})
		}
	}
	const urn = "urn:ietf:params:acme:error:"
	for _, c := range []struct {
		name, why string
		phones    bool
		breakIt   func(*orderHarness, *orderPhone)
	}{
		{"no account secret", "account: HTTP 403", false, func(b *orderHarness, _ *orderPhone) { b.fail.Store(true) }},
		{"account refused", "account: externalAccountRequired (HTTP 403)", false, at("/account", 403, urn+"externalAccountRequired")},
		{"orders down", "order: serverInternal (HTTP 503)", false, at("/order", 503, urn+"serverInternal")},
		{"orders limited", "order: rateLimited (HTTP 429)", false, at("/order", 429, urn+"rateLimited")},
		{"checks down", "check: serverInternal (HTTP 500)", false, at("/check/", 500, urn+"serverInternal")},
		{"finalize down", "finalize: refused (HTTP 500)", false, at("/finalize/", 500, "<script>")},
		{"download down", "download: serverInternal (HTTP 500)", false, at("/cert/", 500, urn+"serverInternal")},
		{"the phone does not answer the check", "check: unauthorized (HTTP 403)", true, func(b *orderHarness, _ *orderPhone) {
			b.authority.Check = func(string, string) error { return errors.New("no") }
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := startOrderRelay(t, server.SecondCA{OrdersPerPhoneDay: 1, OrdersPerIPHour: 100})
			p := b.phone(t, newKey(t))
			check := b.authority.Check
			c.breakIt(b, p)
			_, err := p.order(t)
			if r := refusal(t, err); r.Code != proto.CertFailed || r.RetryAfter <= 0 {
				t.Fatalf("%+v", r)
			}
			b.log.mu.Lock()
			logged := b.log.lines[len(b.log.lines)-1]
			b.log.mu.Unlock()
			if want := "second CA gave no certificate to phone " + p.host[:6] + "…: " + c.why; logged != want {
				t.Fatalf("log: %s\nwant %s", logged, want)
			}
			b.fail.Store(false)
			b.authority.Set(func() { b.authority.Problem, b.authority.Check = nil, check })
			_, err = p.order(t)
			if c.phones {
				if r := refusal(t, err); r.Code != proto.CertLimit {
					t.Fatal(r)
				}
			} else if err != nil {
				t.Fatalf("after the outage: %v", err)
			}
		})
	}
}

func TestAPhoneThatGoesAwayDuringTheCheck(t *testing.T) {
	b := startOrderRelay(t, server.SecondCA{OrdersPerPhoneDay: 1, OrdersPerIPHour: 100})
	p := b.phone(t, newKey(t))
	gone := errors.New("gone")
	_, err := client.OrderCertificate(context.Background(), p.opts, proto.GoogleCA, csrFor(t, p.key, x509.CertificateRequest{DNSNames: []string{p.host}}),
		func(string) error { return gone })
	if !errors.Is(err, gone) {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, err := p.order(t)
		if r := refusal(t, err); r.Code == proto.CertLimit {
			return
		} else if r.Code != proto.CertBusy || time.Now().After(end) {
			t.Fatal(r)
		}
	}
}

// Counts or an account that cannot be read or written must not turn into no
// limit at all, or into account after account.
func TestOrdersNeedTheRelaysFiles(t *testing.T) {
	for _, c := range []struct{ name, file string }{{"counts", "second-ca-orders.json"}, {"account", "second-ca-account.json"}, {"folder", ""}} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.file == "" {
				dir = filepath.Join(dir, "missing")
			} else if err := os.WriteFile(filepath.Join(dir, c.file), []byte("{broken"), 0o600); err != nil {
				t.Fatal(err)
			}
			b := startOrderRelay(t, server.SecondCA{StateDir: dir})
			_, err := b.phone(t, newKey(t)).order(t)
			if r := refusal(t, err); r.Code != proto.CertFailed {
				t.Fatal(r)
			}
			if b.secrets.Load() != 0 || b.authority.Count() != 0 {
				t.Fatal("asked the authority all the same")
			}
		})
	}
}

func TestTheAccountOutlivesARestart(t *testing.T) {
	dir := t.TempDir()
	b := startOrderRelay(t, server.SecondCA{StateDir: dir})
	if _, err := b.phone(t, newKey(t)).order(t); err != nil {
		t.Fatal(err)
	}
	account, err := os.ReadFile(filepath.Join(dir, "second-ca-account.json"))
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(server.Config{Domain: domain, ControlHost: control, Logf: b.log.logf,
		TLS: &tls.Config{Certificates: []tls.Certificate{b.ca.leaf(t, control)}},
		SecondCA: &server.SecondCA{StateDir: dir, Directory: b.authority.Directory(), NewEAB: func(context.Context) (acme.EAB, error) {
			t.Error("asked for another account")
			return acme.EAB{}, errors.New("no")
		}}})
	b.harness = (&harness{srv: srv, ca: b.ca}).listen(t, "127.0.0.1:0")
	b.switchTo(t, "google")
	if _, err := b.phone(t, newKey(t)).order(t); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(filepath.Join(dir, "second-ca-account.json")); string(again) != string(account) {
		t.Fatal("the account changed")
	}
}

// What is signed for the tunnel is no proof here, and the other way round.
func TestCertMessageIsItsOwn(t *testing.T) {
	nonce := make([]byte, 32)
	if strings.HasPrefix(string(proto.CertMessage(nonce, control, proto.GoogleCA, nil)), string(proto.SignedMessage(nil, control))) {
		t.Fatal("the two messages start alike")
	}
}
