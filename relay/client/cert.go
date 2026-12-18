package client

import (
	"crypto/tls"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// CertManager returns a TLS config that obtains and renews a Let's Encrypt
// certificate for host on the phone itself, using the TLS-ALPN-01 challenge.
// The challenge arrives through the relay like any other connection, so the
// private key never leaves the phone.
//
// cacheDir must be private app storage. directoryURL may be empty for the
// Let's Encrypt production directory.
func CertManager(host, cacheDir, email, directoryURL string) *tls.Config {
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Cache:      autocert.DirCache(cacheDir),
		HostPolicy: autocert.HostWhitelist(host),
		Email:      email,
	}
	if directoryURL != "" {
		m.Client = &acme.Client{DirectoryURL: directoryURL}
	}
	cfg := m.TLSConfig() // includes acme.ALPNProto for TLS-ALPN-01
	cfg.MinVersion = tls.VersionTLS12
	return cfg
}
