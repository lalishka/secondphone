package client

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/mholt/acmez/v3/acme"
	"go.uber.org/zap"
)

// challengePort is a loopback port CertMagic may bind while presenting a
// TLS-ALPN-01 challenge. Nothing reaches it: the real challenge arrives through
// the relay and is answered by GetCertificate on the phone's own listener.
const challengePort = 19789

// CertManager returns a TLS config that obtains and renews a certificate for
// host on the phone itself, using TLS-ALPN-01 through the relay, so the private
// key never leaves the phone. It uses CertMagic (Caddy's certificate engine)
// with Let's Encrypt. The first handshake for host (or a warm-up GetCertificate
// call) triggers issuance.
//
// There is no second CA to fall back to: on 2026-12-22 no other public CA gave
// certificates over TLS-ALPN-01 without an account made in advance. ZeroSSL
// wants external account binding and offers only HTTP-01 and DNS-01, which a
// phone behind the relay cannot answer. When Let's Encrypt says a limit is used
// up, GetCertificate returns a *RateLimitError and does not ask again before
// its RetryAt; a certificate the phone already has is still served.
//
// cacheDir must be private app storage. email is optional; when empty
// "certs@<parent domain of host>" is used. directoryURL, if set, replaces
// Let's Encrypt's production directory (staging, tests).
func CertManager(host, cacheDir, email, directoryURL string) *tls.Config {
	host = strings.ToLower(host)
	if email == "" {
		if i := strings.Index(host, "."); i >= 0 {
			email = "certs@" + host[i+1:]
		}
	}
	if directoryURL == "" {
		directoryURL = certmagic.LetsEncryptProductionCA
	}
	gate := &limitGate{}
	var magic *certmagic.Config
	cache := certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) { return magic, nil },
		Logger:           zap.NewNop(),
	})
	magic = certmagic.New(cache, certmagic.Config{
		Storage: &certmagic.FileStorage{Path: cacheDir},
		Logger:  zap.NewNop(),
		OnEvent: gate.onEvent,
		OnDemand: &certmagic.OnDemandConfig{
			DecisionFunc: func(_ context.Context, name string) error {
				if strings.ToLower(name) != host {
					return fmt.Errorf("not this phone's name: %s", name)
				}
				return nil
			},
		},
	})
	magic.Issuers = []certmagic.Issuer{certmagic.NewACMEIssuer(magic, certmagic.ACMEIssuer{
		CA:                   directoryURL,
		Email:                email,
		Agreed:               true,
		DisableHTTPChallenge: true, // no port 80 on a phone
		ListenHost:           "127.0.0.1",
		AltTLSALPNPort:       challengePort,
		Logger:               zap.NewNop(),
	})}
	t := magic.TLSConfig()
	t.MinVersion = tls.VersionTLS12
	// Serve HTTP/1.1 and answer TLS-ALPN-01 challenges (acme-tls/1).
	t.NextProtos = []string{"http/1.1", "acme-tls/1"}
	t.GetCertificate = gate.wrap(magic.GetCertificateWithContext)
	return t
}

// RateLimitError says the certificate authority refused because one of its
// limits is used up. Asking again before RetryAt is pointless.
type RateLimitError struct {
	RetryAt time.Time
	Err     error // what the CA answered
}

func (e *RateLimitError) Error() string {
	return "certificate authority rate limit reached; retry after " + e.RetryAt.UTC().Format(time.RFC3339)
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

func (g *limitGate) onEvent(ctx context.Context, event string, data map[string]any) error {
	switch event {
	case "cert_obtaining":
		if err, holds := g.failure(); holds {
			return certmagic.ErrNoRetry{Err: err}
		}
	case "cert_failed":
		err, _ := data["error"].(error)
		limited := rateLimit(err, time.Now())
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
