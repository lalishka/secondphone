package client

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/mholt/acmez/v3"
	"github.com/mholt/acmez/v3/acme"
	"github.com/sweetheart-dev/secondphone/relay/internal/acmetest"
)

const testHost = "phone.sp.example.com"

func helloFor(host string) *tls.ClientHelloInfo {
	return &tls.ClientHelloInfo{
		ServerName:       host,
		SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
		SupportedCurves:  []tls.CurveID{tls.CurveP256},
		CipherSuites:     []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
	}
}

func TestRateLimitIsReportedAtOnceAndNotAskedAgain(t *testing.T) {
	retryAt := time.Now().Add(4 * time.Hour).Truncate(time.Second)
	ca := acmetest.New(t)
	ca.RetryAt = func() time.Time { return retryAt }
	cfg := CertManager(CertOptions{Host: testHost, CacheDir: t.TempDir(), Directory: ca.Directory()})
	for i := range 3 {
		start := time.Now()
		_, err := cfg.GetCertificate(helloFor(testHost))
		var limited *RateLimitError
		if !errors.As(err, &limited) || !limited.RetryAt.Equal(retryAt) {
			t.Fatalf("call %d: got %v, want a rate limit until %s", i, err, retryAt)
		}
		if took := time.Since(start); took > 20*time.Second {
			t.Fatalf("call %d: told only after %s", i, took)
		}
		if strings.Contains(err.Error(), testHost) {
			t.Fatalf("the message names the phone: %s", err)
		}
	}
	if n := ca.Count(); n != 1 {
		t.Fatalf("asked the CA %d times while limited, want 1", n)
	}
}

func TestAsksAgainOnceTheLimitHasPassed(t *testing.T) {
	ca := acmetest.New(t)
	ca.RetryAt = func() time.Time { return time.Now().Add(2 * time.Second) }
	old := minLimitWait
	minLimitWait = 0
	defer func() { minLimitWait = old }()
	cfg := CertManager(CertOptions{Host: testHost, CacheDir: t.TempDir(), Directory: ca.Directory()})
	cfg.GetCertificate(helloFor(testHost))
	time.Sleep(3 * time.Second)
	cfg.GetCertificate(helloFor(testHost))
	if n := ca.Count(); n != 2 {
		t.Fatalf("asked the CA %d times, want 2", n)
	}
}

var phones atomic.Int32

// twoCAs is a phone's certificate directory with both authorities.
type twoCAs struct {
	t             *testing.T
	dir, host     string
	first, second *acmetest.CA
	refuse        error // the relay's answer in place of an order
	asked         int   // how often the relay was
}

func newTwoCAs(t *testing.T) *twoCAs {
	// Not t.TempDir: CertMagic may still be putting its locks away when the
	// test ends.
	dir, err := os.MkdirTemp("", "certs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { time.Sleep(50 * time.Millisecond); os.RemoveAll(dir) })
	c := &twoCAs{t: t, dir: dir, first: acmetest.New(t), second: acmetest.New(t)}
	// CertMagic lets one request for a name wait for another one, anywhere in
	// the process, so every test is a phone of its own.
	c.host = fmt.Sprintf("phone%d.sp.example.com", phones.Add(1))
	return c
}

func (c *twoCAs) limitFirst(d time.Duration) time.Time {
	at := time.Now().Add(d).Truncate(time.Second)
	c.first.Set(func() { c.first.RetryAt = func() time.Time { return at } })
	return at
}

// open is a start of the app with what is on disk.
func (c *twoCAs) open() *tls.Config {
	var cfg *tls.Config
	cfg = CertManager(CertOptions{Host: c.host, CacheDir: c.dir, Directory: c.first.Directory(), Second: &SecondAuthority{
		Directory: c.second.Directory(),
		// The relay's part: ../order_test.go has the real one.
		Order: func(ctx context.Context, csr []byte, prove func(string) error) ([][]byte, error) {
			c.asked++
			if c.refuse != nil {
				return nil, c.refuse
			}
			client := acmez.Client{Client: &acme.Client{Directory: c.second.Directory()}}
			key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			account, err := client.NewAccount(ctx, acme.Account{PrivateKey: key})
			if err != nil {
				return nil, err
			}
			if err := prove("a.b"); err != nil {
				return nil, err
			}
			hello := helloFor(c.host)
			hello.SupportedProtos = []string{"acme-tls/1"}
			proof, err := cfg.GetCertificate(hello)
			if err != nil {
				return nil, err
			}
			leaf, _ := x509.ParseCertificate(proof.Certificate[0])
			if err := acmetest.Proves(leaf, c.host, "a.b"); err != nil {
				c.t.Error(err)
			}
			request, err := x509.ParseCertificateRequest(csr)
			if err != nil {
				return nil, err
			}
			params, err := acmez.OrderParametersFromCSR(account, request)
			if err != nil {
				return nil, err
			}
			certs, err := client.ObtainCertificate(ctx, params)
			if err != nil {
				return nil, &OrderError{Code: "failed", RetryAfter: 15 * time.Minute}
			}
			block, _ := pem.Decode(certs[0].ChainPEM)
			return [][]byte{block.Bytes, c.second.Cert.Raw}, nil
		},
	}})
	return cfg
}

// store puts a certificate where ca's are kept, with its age and time left.
func (c *twoCAs) store(ca *acmetest.CA, directory string, age, left time.Duration) {
	c.t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		c.t.Fatal(err)
	}
	// Spelled out as versions up to 0.4.12 wrote it, not asked of CertMagic.
	folder := "second-authority"
	if ca == c.first {
		folder = strings.NewReplacer("https://", "", "http://", "", ":", "-", "/", "-").Replace(directory)
	}
	base := filepath.Join(c.dir, "certificates", folder, c.host, c.host)
	if err := os.MkdirAll(filepath.Dir(base), 0o700); err != nil {
		c.t.Fatal(err)
	}
	for ext, data := range map[string][]byte{
		".crt":  append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Sign(c.host, key.Public(), age, left)}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Cert.Raw})...),
		".key":  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}),
		".json": []byte(`{"sans":["` + c.host + `"],"issuer_data":{}}`),
	} {
		if err := os.WriteFile(base+ext, data, 0o600); err != nil {
			c.t.Fatal(err)
		}
	}
}

func (c *twoCAs) want(cfg *tls.Config, ca int) {
	c.t.Helper()
	cert, err := cfg.GetCertificate(helloFor(c.host))
	if err != nil {
		c.t.Fatal(err)
	}
	if ![]*acmetest.CA{c.first, c.second}[ca].Issued(cert) {
		c.t.Fatalf("the certificate is not from authority %d", ca)
	}
}

func (c *twoCAs) orders(first, second int) {
	c.t.Helper()
	if a, b := c.first.Count(), c.second.Count(); a != first || b != second {
		c.t.Fatalf("orders: %d at the first authority and %d at the second, want %d and %d", a, b, first, second)
	}
}

// until waits for work CertMagic does behind a handshake.
func (c *twoCAs) until(what string, ok func() bool) {
	c.t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			c.t.Fatal("still waiting: " + what)
		}
	}
}

func TestTheFirstAuthorityIsEnoughWhenItWorks(t *testing.T) {
	c := newTwoCAs(t)
	c.want(c.open(), 0)
	c.orders(1, 0)
}

func TestALimitSendsThePhoneToTheSecondAuthorityAndItStaysThere(t *testing.T) {
	c := newTwoCAs(t)
	c.limitFirst(4 * time.Hour)
	cfg := c.open()
	c.want(cfg, 1)
	c.want(cfg, 1)
	c.orders(1, 1)
	// After a restart, with room again at the first authority.
	c.first.Set(func() { c.first.RetryAt = nil })
	c.want(c.open(), 1)
	c.orders(1, 1)
}

func TestOnlyALimitSendsThePhoneToTheSecondAuthority(t *testing.T) {
	c := newTwoCAs(t)
	c.first.Problem = brokenOrders
	cfg := c.open()
	hello := helloFor(c.host)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := cfg.GetCertificate(hello); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("got a certificate")
		}
	case <-ctx.Done(): // CertMagic tries again by itself
	}
	if c.first.Count() == 0 || c.asked != 0 {
		t.Fatal("asked the second authority")
	}
}

// What 0.4.12 left on the phone keeps working without a word to anyone.
func TestAnOlderVersionsCertificateIsServedAsItIs(t *testing.T) {
	c := newTwoCAs(t)
	c.store(c.first, certmagic.LetsEncryptProductionCA, 24*time.Hour, 80*24*time.Hour)
	cfg := CertManager(CertOptions{Host: c.host, CacheDir: c.dir, Second: &SecondAuthority{Directory: c.second.Directory(),
		Order: func(context.Context, []byte, func(string) error) ([][]byte, error) {
			t.Error("asked the relay for a certificate")
			return nil, errors.New("no")
		}}})
	c.want(cfg, 0)
	c.orders(0, 0)
}

func TestRenewalStaysWithTheAuthorityThatIssued(t *testing.T) {
	for holder, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			c := newTwoCAs(t)
			cas := []*acmetest.CA{c.first, c.second}
			c.store(cas[holder], cas[holder].Directory(), 70*24*time.Hour, 20*24*time.Hour)
			cfg := c.open()
			c.want(cfg, holder) // the old one is served while a new one comes
			c.until("the renewed certificate", func() bool {
				cert, err := cfg.GetCertificate(helloFor(c.host))
				return err == nil && time.Until(cert.Leaf.NotAfter) > 80*24*time.Hour
			})
			c.want(cfg, holder)
			if n := cas[holder].Count(); n != 1 {
				t.Fatalf("%d orders, want 1", n)
			}
			if n := cas[1-holder].Count(); n != 0 {
				t.Fatalf("%d orders at the other authority", n)
			}
		})
	}
}

func TestTheOtherAuthorityIsTheLastResortOfARenewal(t *testing.T) {
	const day = 24 * time.Hour
	for holder, name := range []string{"first", "second"} {
		for _, c := range []struct {
			name  string
			left  time.Duration
			moves bool
		}{{"eight days left", 8 * day, false}, {"six days left", 6 * day, true}, {"expired", -day, true}} {
			t.Run(name+", "+c.name, func(t *testing.T) {
				p := newTwoCAs(t)
				cas := []*acmetest.CA{p.first, p.second}
				if holder == 0 {
					p.limitFirst(4 * time.Hour)
				} else {
					p.second.Problem = brokenOrders
				}
				p.store(cas[holder], cas[holder].Directory(), 84*day, c.left)
				cfg := p.open()
				if c.left > 0 {
					p.want(cfg, holder)
				}
				if !c.moves {
					p.until("renewal", func() bool { return cas[holder].Count() == 1 })
					time.Sleep(200 * time.Millisecond)
					p.want(cfg, holder)
					time.Sleep(200 * time.Millisecond)
					if n := cas[1-holder].Count(); n != 0 {
						t.Fatalf("%d orders at the other authority", n)
					}
					return
				}
				p.until("the other authority", func() bool {
					cert, err := cfg.GetCertificate(helloFor(p.host))
					return err == nil && cas[1-holder].Issued(cert)
				})
				p.want(p.open(), 1-holder) // and after a restart
				if n := cas[1-holder].Count(); n != 1 {
					t.Fatalf("%d orders at the other authority, want 1", n)
				}
			})
		}
	}
}

func TestWhenBothRefuseThePhoneSaysWhenItTriesAgain(t *testing.T) {
	for _, c := range []struct {
		name, second string
		refuse       error
		wait         time.Duration
	}{
		{"the relay is older", "not offered", ErrOrderUnsupported, time.Hour},
		{"the relay's limit", "relay: limit", &OrderError{Code: "limit", RetryAfter: 2 * time.Hour}, 2 * time.Hour},
		{"the relay says anything", "relay: refused", &OrderError{Code: "<script>"}, time.Hour},
		{"the first one is sooner", "relay: limit", &OrderError{Code: "limit", RetryAfter: 24 * time.Hour}, 4 * time.Hour},
		{"the authority refuses", "relay: failed", &OrderError{Code: "failed", RetryAfter: 15 * time.Minute}, 15 * time.Minute},
		{"the relay cannot be reached", "no answer", errors.New("secret-detail"), secondRetryMin},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newTwoCAs(t)
			p.limitFirst(4 * time.Hour)
			p.refuse = c.refuse
			cfg := p.open()
			for range 3 {
				start := time.Now()
				_, err := cfg.GetCertificate(helloFor(p.host))
				var limited *RateLimitError
				if !errors.As(err, &limited) {
					t.Fatalf("got %v", err)
				}
				if d := time.Until(limited.RetryAt) - c.wait; d > time.Minute || d < -time.Minute {
					t.Fatalf("tries again in %s, want %s", time.Until(limited.RetryAt), c.wait)
				}
				if !strings.HasSuffix(err.Error(), " (second authority: "+c.second+")") || strings.Contains(err.Error(), "secret-detail") {
					t.Fatalf("message: %s", err)
				}
				if took := time.Since(start); took > 10*time.Second {
					t.Fatalf("told only after %s", took)
				}
			}
			if p.first.Count() != 1 || p.asked != 1 {
				t.Fatalf("asked again while refused: %d, %d", p.first.Count(), p.asked)
			}
		})
	}
}

// A relay must not be able to put anything but the phone's certificate in the
// place of the one the phone has.
func TestAWrongCertificateFromTheRelayIsNotKept(t *testing.T) {
	c := newTwoCAs(t)
	c.limitFirst(4 * time.Hour)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for name, make := range map[string]func(pub any) []byte{
		"another key":  func(any) []byte { return c.second.Sign(c.host, other.Public(), 0, 24*time.Hour) },
		"another name": func(pub any) []byte { return c.second.Sign("other.example.com", pub, 0, 24*time.Hour) },
		"run out":      func(pub any) []byte { return c.second.Sign(c.host, pub, 24*time.Hour, -time.Hour) },
		"no such":      func(any) []byte { return []byte("no certificate") },
	} {
		cfg := CertManager(CertOptions{Host: c.host, CacheDir: c.dir, Second: &SecondAuthority{Only: true,
			Order: func(_ context.Context, csr []byte, _ func(string) error) ([][]byte, error) {
				request, _ := x509.ParseCertificateRequest(csr)
				return [][]byte{make(request.PublicKey)}, nil
			}}})
		if _, err := cfg.GetCertificate(helloFor(c.host)); err == nil {
			t.Errorf("%s: served", name)
		}
	}
	if kept, _ := filepath.Glob(filepath.Join(c.dir, "certificates", "*", "*", "*.crt")); len(kept) != 0 {
		t.Fatalf("kept %v", kept)
	}
}

// brokenOrders is an authority that refuses every order, for no limit.
func brokenOrders(path string) (int, string) {
	if path == "/order" {
		return 403, acme.ProblemTypeUnauthorized
	}
	return 0, ""
}
