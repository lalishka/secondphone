package client

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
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
	ca := newFakeCA(t)
	ca.retryAt = func() time.Time { return retryAt }
	cfg := CertManager(CertOptions{Host: testHost, CacheDir: t.TempDir(), Directory: ca.directory()})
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
	if n := ca.count(); n != 1 {
		t.Fatalf("asked the CA %d times while limited, want 1", n)
	}
}

func TestAsksAgainOnceTheLimitHasPassed(t *testing.T) {
	ca := newFakeCA(t)
	ca.retryAt = func() time.Time { return time.Now().Add(2 * time.Second) }
	old := minLimitWait
	minLimitWait = 0
	defer func() { minLimitWait = old }()
	cfg := CertManager(CertOptions{Host: testHost, CacheDir: t.TempDir(), Directory: ca.directory()})
	cfg.GetCertificate(helloFor(testHost))
	time.Sleep(3 * time.Second)
	cfg.GetCertificate(helloFor(testHost))
	if n := ca.count(); n != 2 {
		t.Fatalf("asked the CA %d times, want 2", n)
	}
}

var phones atomic.Int32

// twoCAs is a phone's certificate directory with both authorities.
type twoCAs struct {
	t             *testing.T
	dir, host     string
	first, second *fakeCA
	keys          []crypto.PublicKey // asked to be bound
	refuse        error
}

func newTwoCAs(t *testing.T) *twoCAs {
	// Not t.TempDir: CertMagic may still be putting its locks away when the
	// test ends.
	dir, err := os.MkdirTemp("", "certs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { time.Sleep(50 * time.Millisecond); os.RemoveAll(dir) })
	c := &twoCAs{t: t, dir: dir, first: newFakeCA(t), second: newFakeCA(t)}
	// CertMagic lets one request for a name wait for another one, anywhere in
	// the process, so every test is a phone of its own.
	c.host = fmt.Sprintf("phone%d.sp.example.com", phones.Add(1))
	c.first.host, c.second.host = c.host, c.host
	c.second.eab = true
	return c
}

func (c *twoCAs) limitFirst(d time.Duration) time.Time {
	at := time.Now().Add(d).Truncate(time.Second)
	c.first.set(func() { c.first.retryAt = func() time.Time { return at } })
	return at
}

// open is a start of the app with what is on disk.
func (c *twoCAs) open() *tls.Config {
	return CertManager(CertOptions{Host: c.host, CacheDir: c.dir, Directory: c.first.directory(), Second: &SecondAuthority{
		Directory: c.second.directory(),
		Bind: func(_ context.Context, account crypto.PublicKey) (json.RawMessage, error) {
			c.keys = append(c.keys, account)
			return json.RawMessage(`{"protected":"","payload":"","signature":""}`), c.refuse
		},
	}})
}

// store puts a certificate where ca's are kept, with its age and time left.
func (c *twoCAs) store(ca *fakeCA, directory string, age, left time.Duration) {
	c.t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		c.t.Fatal(err)
	}
	// Spelled out as versions up to 0.4.12 wrote it, not asked of CertMagic.
	folder := strings.NewReplacer("https://", "", "http://", "", ":", "-", "/", "-").Replace(directory)
	base := filepath.Join(c.dir, "certificates", folder, c.host, c.host)
	if err := os.MkdirAll(filepath.Dir(base), 0o700); err != nil {
		c.t.Fatal(err)
	}
	for ext, data := range map[string][]byte{
		".crt":  append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.sign(key.Public(), age, left)}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.crt.Raw})...),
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
	if got := issuedBy(cert, c.first, c.second); got != ca {
		c.t.Fatalf("certificate from authority %d, want %d", got, ca)
	}
}

func (c *twoCAs) orders(first, second int) {
	c.t.Helper()
	if a, b := c.first.count(), c.second.count(); a != first || b != second {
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
	if len(c.keys) != 1 {
		t.Fatalf("%d accounts were bound, want 1", len(c.keys))
	}
	// After a restart, with room again at the first authority.
	c.first.set(func() { c.first.retryAt = nil })
	c.want(c.open(), 1)
	c.orders(1, 1)
}

func TestOnlyALimitSendsThePhoneToTheSecondAuthority(t *testing.T) {
	c := newTwoCAs(t)
	c.first.broken = true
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
	if c.first.count() == 0 || c.second.count() != 0 || len(c.keys) != 0 {
		t.Fatal("asked the second authority")
	}
}

// What 0.4.12 left on the phone keeps working without a word to anyone.
func TestAnOlderVersionsCertificateIsServedAsItIs(t *testing.T) {
	c := newTwoCAs(t)
	c.store(c.first, certmagic.LetsEncryptProductionCA, 24*time.Hour, 80*24*time.Hour)
	cfg := CertManager(CertOptions{Host: c.host, CacheDir: c.dir, Second: &SecondAuthority{Directory: c.second.directory(),
		Bind: func(context.Context, crypto.PublicKey) (json.RawMessage, error) {
			t.Error("asked for a second account")
			return nil, errors.New("no")
		}}})
	c.want(cfg, 0)
	c.orders(0, 0)
}

func TestRenewalStaysWithTheAuthorityThatIssued(t *testing.T) {
	for holder, name := range []string{"first", "second"} {
		t.Run(name, func(t *testing.T) {
			c := newTwoCAs(t)
			cas := []*fakeCA{c.first, c.second}
			c.store(cas[holder], cas[holder].directory(), 70*24*time.Hour, 20*24*time.Hour)
			cfg := c.open()
			c.want(cfg, holder) // the old one is served while a new one comes
			c.until("the renewed certificate", func() bool {
				cert, err := cfg.GetCertificate(helloFor(c.host))
				return err == nil && time.Until(cert.Leaf.NotAfter) > 80*24*time.Hour
			})
			c.want(cfg, holder)
			if n := cas[holder].count(); n != 1 {
				t.Fatalf("%d orders, want 1", n)
			}
			if n := cas[1-holder].count(); n != 0 {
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
				cas := []*fakeCA{p.first, p.second}
				if holder == 0 {
					p.limitFirst(4 * time.Hour)
				} else {
					p.second.broken = true
				}
				p.store(cas[holder], cas[holder].directory(), 84*day, c.left)
				cfg := p.open()
				if c.left > 0 {
					p.want(cfg, holder)
				}
				if !c.moves {
					p.until("renewal", func() bool { return cas[holder].count() == 1 })
					time.Sleep(200 * time.Millisecond)
					p.want(cfg, holder)
					time.Sleep(200 * time.Millisecond)
					if n := cas[1-holder].count(); n != 0 {
						t.Fatalf("%d orders at the other authority", n)
					}
					return
				}
				p.until("the other authority", func() bool {
					cert, err := cfg.GetCertificate(helloFor(p.host))
					return err == nil && issuedBy(cert, cas...) == 1-holder
				})
				p.want(p.open(), 1-holder) // and after a restart
				if n := cas[1-holder].count(); n != 1 {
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
		broken       bool
		wait         time.Duration
	}{
		{"the relay is older", "not offered", ErrBindUnsupported, false, time.Hour},
		{"the relay's limit", "relay: limit", &BindError{Code: "limit", RetryAfter: 2 * time.Hour}, false, 2 * time.Hour},
		{"the relay says anything", "relay: refused", &BindError{Code: "<script>"}, false, time.Hour},
		{"the first one is sooner", "relay: limit", &BindError{Code: "limit", RetryAfter: 24 * time.Hour}, false, 4 * time.Hour},
		{"the authority refuses", "unauthorized", nil, true, secondRetryMin},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newTwoCAs(t)
			p.limitFirst(4 * time.Hour)
			p.refuse, p.second.broken = c.refuse, c.broken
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
				if !strings.HasSuffix(err.Error(), " (second authority: "+c.second+")") || strings.Contains(err.Error(), "secret-key-id") {
					t.Fatalf("message: %s", err)
				}
				if took := time.Since(start); took > 10*time.Second {
					t.Fatalf("told only after %s", took)
				}
			}
			if p.first.count() != 1 || p.second.count() > 1 || len(p.keys) != 1 {
				t.Fatalf("asked again while refused: %d, %d, %d", p.first.count(), p.second.count(), len(p.keys))
			}
		})
	}
}

// The relay counts account keys, so a lost answer must not cost a new one.
func TestTheAccountKeySurvivesALostAnswer(t *testing.T) {
	old := secondRetryMin
	secondRetryMin = 0
	defer func() { secondRetryMin = old }()
	c := newTwoCAs(t)
	c.limitFirst(4 * time.Hour)
	c.second.noAnswer = 100
	if _, err := c.open().GetCertificate(helloFor(c.host)); err == nil {
		t.Fatal("got a certificate")
	}
	c.second.set(func() { c.second.noAnswer = 0 })
	c.want(c.open(), 1) // even after a restart
	if len(c.keys) != 2 || !c.keys[0].(*ecdsa.PublicKey).Equal(c.keys[1]) {
		t.Fatalf("%d keys were bound, want the same one twice", len(c.keys))
	}
}
