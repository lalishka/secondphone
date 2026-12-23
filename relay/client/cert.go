package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/mholt/acmez/v3/acme"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
	"go.uber.org/zap"
)

// challengePort is a loopback port CertMagic may bind while presenting a
// TLS-ALPN-01 challenge. Nothing reaches it: the real challenge arrives through
// the relay and is answered by GetCertificate on the phone's own listener.
const challengePort = 19789

// CertOptions says whose certificate to get and where from.
type CertOptions struct {
	Host string
	// CacheDir must be private app storage.
	CacheDir string
	// Email is optional; when empty "certs@<parent domain of Host>" is used.
	Email string
	// Directory, if set, replaces Let's Encrypt's production directory (staging, tests).
	Directory string
	// Second is asked when the first authority's limit is reached; nil: nobody.
	Second *SecondAuthority
}

// CertManager returns a TLS config that obtains and renews a certificate for
// o.Host on the phone itself, using TLS-ALPN-01 through the relay, so the
// private key never leaves the phone. It uses CertMagic (Caddy's certificate
// engine) with Let's Encrypt. The first handshake for the host (or a warm-up
// GetCertificate call) triggers issuance.
//
// When Let's Encrypt says a limit is used up, the phone goes to o.Second. When
// that gives nothing either, GetCertificate returns a *RateLimitError and asks
// neither again before its time; a certificate the phone already has is still
// served. A certificate is renewed by whoever issued it, because the other one
// would count it as a new name. Only in its last days, when that has not
// worked, may the other one replace it.
func CertManager(o CertOptions) *tls.Config {
	o.Host = strings.ToLower(o.Host)
	if o.Email == "" {
		if i := strings.Index(o.Host, "."); i >= 0 {
			o.Email = "certs@" + o.Host[i+1:]
		}
	}
	if o.Directory == "" {
		o.Directory = certmagic.LetsEncryptProductionCA
	}
	c := &certs{host: o.Host, first: newAuthority(o, &certmagic.FileStorage{Path: o.CacheDir}, &limitGate{}, acmeIssuer(o))}
	if o.Second != nil {
		c.second, c.relayed = newSecondAuthority(o)
		c.onlySecond = o.Second.Only
	}
	t := c.first.magic.TLSConfig()
	t.MinVersion = tls.VersionTLS12
	// Serve HTTP/1.1 and answer TLS-ALPN-01 challenges (acme-tls/1).
	t.NextProtos = []string{"http/1.1", proto.ACMETLSALPN}
	t.GetCertificate = c.get
	return t
}

// authority is one certificate authority with a CertMagic of its own. Two
// issuers in one CertMagic would not do: it goes to the next one after any
// error, and starts with the first one at every renewal.
type authority struct {
	host   string
	magic  *certmagic.Config
	issuer certmagic.Issuer
	gate   *limitGate

	mu      sync.Mutex
	expires time.Time // of the certificate this authority gave; zero: none
}

// acmeIssuer asks o.Directory for certificates, with an account of the phone's own.
func acmeIssuer(o CertOptions) func(*certmagic.Config) certmagic.Issuer {
	return func(magic *certmagic.Config) certmagic.Issuer {
		return certmagic.NewACMEIssuer(magic, certmagic.ACMEIssuer{
			CA:                   o.Directory,
			Email:                o.Email,
			Agreed:               true,
			DisableHTTPChallenge: true, // no port 80 on a phone
			ListenHost:           "127.0.0.1",
			AltTLSALPNPort:       challengePort,
			Logger:               zap.NewNop(),
		})
	}
}

func newAuthority(o CertOptions, storage certmagic.Storage, gate *limitGate, issuer func(*certmagic.Config) certmagic.Issuer) *authority {
	a := &authority{host: o.Host, gate: gate}
	cache := certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) { return a.magic, nil },
		Logger:           zap.NewNop(),
	})
	a.magic = certmagic.New(cache, certmagic.Config{
		Storage: storage,
		Logger:  zap.NewNop(),
		OnEvent: gate.onEvent,
		OnDemand: &certmagic.OnDemandConfig{
			DecisionFunc: func(_ context.Context, name string) error {
				if strings.ToLower(name) != o.Host {
					return fmt.Errorf("not this phone's name: %s", name)
				}
				return nil
			},
		},
	})
	a.issuer = issuer(a.magic)
	a.magic.Issuers = []certmagic.Issuer{a.issuer}
	a.readExpiry()
	return a
}

// readExpiry looks at the certificate on disk.
func (a *authority) readExpiry() {
	data, err := a.magic.Storage.Load(context.Background(), certmagic.StorageKeys.SiteCert(a.issuer.IssuerKey(), a.host))
	if err != nil {
		return
	}
	if block, _ := pem.Decode(data); block != nil {
		if leaf, err := x509.ParseCertificate(block.Bytes); err == nil {
			a.setExpiry(leaf.NotAfter)
		}
	}
}

func (a *authority) setExpiry(t time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expires = t
}

func (a *authority) expiry() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.expires
}

func (a *authority) get(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	cert, err := a.gate.wrap(a.magic.GetCertificateWithContext)(hello)
	if err != nil {
		return nil, err
	}
	if len(cert.Certificate) == 0 || cert.Leaf != nil && time.Now().After(cert.Leaf.NotAfter) {
		// CertMagic reports no error when the certificate it read from disk
		// has run out and could not be renewed.
		if err := a.gate.lastError(); err != nil {
			return nil, err
		}
		return nil, errors.New("the certificate has expired")
	}
	if cert.Leaf != nil {
		a.setExpiry(cert.Leaf.NotAfter)
	}
	return cert, nil
}

// replace gets a certificate here without a handshake waiting for it.
func (a *authority) replace() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	ctx = context.WithValue(ctx, stopKey{}, cancel)
	var err error
	if a.expiry().IsZero() {
		err = a.magic.ObtainCertAsync(ctx, a.host)
	} else {
		err = a.magic.RenewCertAsync(ctx, a.host, false)
	}
	if err == nil {
		a.readExpiry()
	}
}

const (
	// lastResort is the time left on a certificate from which on the other
	// authority may replace it.
	lastResort = 7 * 24 * time.Hour
	// lastResortEvery is the shortest time between two such attempts.
	lastResortEvery = time.Hour
)

// certs chooses the authority. second is nil when there is only one.
type certs struct {
	host          string
	first, second *authority
	relayed       *secondAuthority // what second orders with
	onlySecond    bool

	mu       sync.Mutex
	replaced time.Time // when the last attempt to replace a certificate began
}

func (c *certs) get(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if c.second == nil || !strings.EqualFold(hello.ServerName, c.host) {
		return c.first.get(hello)
	}
	if len(hello.SupportedProtos) == 1 && hello.SupportedProtos[0] == proto.ACMETLSALPN {
		if proof := c.relayed.openProof(); proof != nil {
			return proof, nil
		}
		return c.first.get(hello)
	}
	if c.onlySecond {
		return c.second.get(hello)
	}
	holder, other := c.first, c.second
	if c.second.expiry().After(c.first.expiry()) {
		holder, other = c.second, c.first
	}
	fresh := holder.expiry().IsZero()
	cert, err := holder.get(hello)
	if err == nil {
		if cert.Leaf != nil && time.Until(cert.Leaf.NotAfter) < lastResort && holder.gate.lastError() != nil {
			c.replaceSoon(other)
		}
		return cert, nil
	}
	limited := asLimit(err)
	if fresh && limited == nil {
		return nil, err
	}
	// A phone without a certificate met a limit, or its certificate ran out.
	cert, otherErr := other.get(hello)
	if otherErr == nil {
		return cert, nil
	}
	return nil, sooner(limited, asLimit(otherErr), err)
}

func (c *certs) replaceSoon(by *authority) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.replaced) < lastResortEvery {
		return
	}
	c.replaced = time.Now()
	go by.replace()
}

func asLimit(err error) *RateLimitError {
	var limited *RateLimitError
	errors.As(err, &limited)
	return limited
}

// sooner is what to say when neither authority gave a certificate: the time of
// the first next try, or err when one of the two is not waiting for a time.
func sooner(a, b *RateLimitError, err error) error {
	if a == nil || b == nil {
		return err
	}
	out := &RateLimitError{RetryAt: a.RetryAt, Second: a.Second + b.Second, Err: errors.Join(a, b)}
	if b.RetryAt.Before(a.RetryAt) {
		out.RetryAt = b.RetryAt
	}
	return out
}

// RateLimitError says the certificate authority refused because one of its
// limits is used up. Asking again before RetryAt is pointless.
type RateLimitError struct {
	RetryAt time.Time
	// Second is why the second authority gave nothing, in a few words that
	// hold no name and no secret. Empty when it was not asked.
	Second string
	Err    error // what the CA answered
}

func (e *RateLimitError) Error() string {
	s := "certificate authority rate limit reached; retry after " + e.RetryAt.UTC().Format(time.RFC3339)
	if e.Second != "" {
		s += " (second authority: " + e.Second + ")"
	}
	return s
}

func (e *RateLimitError) Unwrap() error { return e.Err }

// minLimitWait is the shortest pause after a refusal; a var for tests.
var minLimitWait = time.Minute

// retryAfter matches the time in Let's Encrypt's rate limit messages
// (https://letsencrypt.org/docs/rate-limits/#retrying-after-hitting-rate-limits).
var retryAfter = regexp.MustCompile(`retry after (\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}) UTC`)

// rateLimit returns when err allows another try, or nil when err is not a rate limit.
func rateLimit(err error, now time.Time) *RateLimitError {
	var p acme.Problem
	if !errors.As(err, &p) || p.Status != http.StatusTooManyRequests && p.Type != acme.ProblemTypeRateLimited {
		return nil
	}
	at := now.Add(time.Hour)
	if m := retryAfter.FindStringSubmatch(p.Detail); m != nil {
		if t, err := time.Parse(time.DateTime, m[1]); err == nil {
			at = t
		}
	}
	if soonest := now.Add(minLimitWait); at.Before(soonest) {
		at = soonest
	}
	return &RateLimitError{RetryAt: at, Err: err}
}

// limitGate remembers why the last request for a certificate failed. CertMagic
// retries by itself and reports only "context canceled" when it gives up, so
// without this neither the owner nor the caller could tell a used-up limit
// from a broken network, and every retry would ask the CA again.
type limitGate struct {
	// hold, if set, turns a failure that is no limit into a wait as well.
	hold func(error) *RateLimitError

	mu   sync.Mutex
	last error
}

type stopKey struct{}

// failure returns the last reason, and whether it is a limit that still holds.
func (g *limitGate) failure() (error, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var limited *RateLimitError
	return g.last, errors.As(g.last, &limited) && time.Now().Before(limited.RetryAt)
}

// lastError is why the last request failed, or nil when one has worked since.
func (g *limitGate) lastError() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last
}

func (g *limitGate) onEvent(ctx context.Context, event string, data map[string]any) error {
	switch event {
	case "cert_obtaining":
		if err, holds := g.failure(); holds {
			return certmagic.ErrNoRetry{Err: err}
		}
	case "cert_failed":
		err, _ := data["error"].(error)
		limited := rateLimit(err, time.Now())
		if g.hold != nil {
			limited = g.hold(err)
		}
		if limited != nil {
			err = limited
		}
		g.mu.Lock()
		g.last = err
		g.mu.Unlock()
		if stop, ok := ctx.Value(stopKey{}).(context.CancelFunc); ok && limited != nil {
			stop() // answer the caller now, not after CertMagic's own retries
		}
	case "cert_obtained":
		g.mu.Lock()
		g.last = nil
		g.mu.Unlock()
	}
	return nil
}

type certGetter func(context.Context, *tls.ClientHelloInfo) (*tls.Certificate, error)

func (g *limitGate) wrap(get certGetter) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		parent := hello.Context()
		if parent == nil { // a hello made by hand, to warm the cache
			parent = context.Background()
		}
		ctx, stop := context.WithCancel(parent)
		defer stop()
		cert, err := get(context.WithValue(ctx, stopKey{}, stop), hello)
		if err == nil {
			return cert, nil
		}
		if last, holds := g.failure(); holds || last != nil && errors.Is(err, context.Canceled) {
			return nil, last
		}
		return nil, err
	}
}
