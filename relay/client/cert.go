package client

import (
	"context"
	"crypto/tls"
	"fmt"
	"strings"

	"github.com/caddyserver/certmagic"
	"go.uber.org/zap"
)

// challengePort is a loopback port CertMagic may bind while presenting a
// TLS-ALPN-01 challenge. Nothing reaches it: the real challenge arrives through
// the relay and is answered by GetCertificate on the phone's own listener.
const challengePort = 19789

// CertManager returns a TLS config that obtains and renews a certificate for
// host on the phone itself, using TLS-ALPN-01 through the relay, so the private
// key never leaves the phone. It uses CertMagic (Caddy's certificate engine):
// Let's Encrypt first, then ZeroSSL if Let's Encrypt fails or is rate limited.
// The first handshake for host (or a warm-up GetCertificate call) triggers issuance.
//
// cacheDir must be private app storage. email is optional; ZeroSSL needs one
// for its account, so when empty "certs@<parent domain of host>" is used.
// directoryURL, if set, replaces both CAs with that single directory (staging, tests).
func CertManager(host, cacheDir, email, directoryURL string) *tls.Config {
	host = strings.ToLower(host)
	if email == "" {
		if i := strings.Index(host, "."); i >= 0 {
			email = "certs@" + host[i+1:]
		}
	}
	var magic *certmagic.Config
	cache := certmagic.NewCache(certmagic.CacheOptions{
		GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) { return magic, nil },
		Logger:           zap.NewNop(),
	})
	magic = certmagic.New(cache, certmagic.Config{
		Storage: &certmagic.FileStorage{Path: cacheDir},
		Logger:  zap.NewNop(),
		OnDemand: &certmagic.OnDemandConfig{
			DecisionFunc: func(_ context.Context, name string) error {
				if strings.ToLower(name) != host {
					return fmt.Errorf("not this phone's name: %s", name)
				}
				return nil
			},
		},
	})
	issuer := func(ca string) certmagic.Issuer {
		return certmagic.NewACMEIssuer(magic, certmagic.ACMEIssuer{
			CA:                   ca,
			Email:                email,
			Agreed:               true,
			DisableHTTPChallenge: true, // no port 80 on a phone
			ListenHost:           "127.0.0.1",
			AltTLSALPNPort:       challengePort,
			Logger:               zap.NewNop(),
		})
	}
	if directoryURL != "" {
		magic.Issuers = []certmagic.Issuer{issuer(directoryURL)}
	} else {
		// ZeroSSL issues its EAB credentials for the email automatically.
		magic.Issuers = []certmagic.Issuer{
			issuer(certmagic.LetsEncryptProductionCA),
			issuer(certmagic.ZeroSSLProductionCA),
		}
	}
	t := magic.TLSConfig()
	t.MinVersion = tls.VersionTLS12
	// Serve HTTP/1.1 and answer TLS-ALPN-01 challenges (acme-tls/1).
	t.NextProtos = []string{"http/1.1", "acme-tls/1"}
	return t
}
