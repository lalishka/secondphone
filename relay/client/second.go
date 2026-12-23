package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/mholt/acmez/v3"
	"github.com/mholt/acmez/v3/acme"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

// SecondAuthority is a certificate authority where the relay orders for the phone.
type SecondAuthority struct {
	// Order gets a certificate for csr (DER) and returns the chain (DER).
	// Before the authority checks the phone it calls prove with the key
	// authorization to answer with.
	Order func(ctx context.Context, csr []byte, prove func(keyAuth string) error) ([][]byte, error)
	// Directory is where the authority says when to renew (RFC 9773). Nothing
	// is ordered there.
	Directory string
	// Only leaves the first authority out, to try this one on a phone.
	Only bool
}

// Google is Google Trust Services, through the relay in opts.
func Google(opts Options) *SecondAuthority {
	return &SecondAuthority{
		Directory: proto.GoogleDirectory,
		Order: func(ctx context.Context, csr []byte, prove func(string) error) ([][]byte, error) {
			return OrderCertificate(ctx, opts, proto.GoogleCA, csr, prove)
		},
	}
}

// The wait after a failure at the second authority doubles from min to max.
// All phones on a relay share its limits there. Vars for tests.
var (
	secondRetryMin = 5 * time.Minute
	secondRetryMax = time.Hour
)

// secondAuthority is the CertMagic issuer that orders through the relay.
type secondAuthority struct {
	SecondAuthority
	host string

	mu       sync.Mutex
	proof    *tls.Certificate // answers the authority's check while one is on
	failures int
}

// ownLocks keeps this authority from waiting for a request to the other one:
// CertMagic locks a name, whoever is asked, and holds on to it while it
// waits to try again.
type ownLocks struct{ *certmagic.FileStorage }

func (s ownLocks) Lock(ctx context.Context, name string) error {
	return s.FileStorage.Lock(ctx, "second-"+name)
}
func (s ownLocks) TryLock(ctx context.Context, name string) (bool, error) {
	return s.FileStorage.TryLock(ctx, "second-"+name)
}
func (s ownLocks) Unlock(ctx context.Context, name string) error {
	return s.FileStorage.Unlock(ctx, "second-"+name)
}

func newSecondAuthority(o CertOptions) (*authority, *secondAuthority) {
	s := &secondAuthority{SecondAuthority: *o.Second, host: o.Host}
	return newAuthority(o, ownLocks{&certmagic.FileStorage{Path: o.CacheDir}}, &limitGate{hold: s.wait},
		func(*certmagic.Config) certmagic.Issuer { return s }), s
}

// IssuerKey names the folder its certificates are kept in.
func (s *secondAuthority) IssuerKey() string { return "second-authority" }

func (s *secondAuthority) Issue(ctx context.Context, csr *x509.CertificateRequest) (*certmagic.IssuedCertificate, error) {
	defer s.answer(nil)
	chain, err := s.Order(ctx, csr.Raw, func(keyAuth string) error {
		proof, err := acmez.TLSALPN01ChallengeCert(acme.Challenge{
			Identifier: acme.Identifier{Type: "dns", Value: s.host}, KeyAuthorization: keyAuth})
		if err == nil {
			s.answer(proof)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	// Checked before CertMagic puts it in the place of the one the phone has.
	leaf, err := x509.ParseCertificate(chain[0])
	if err != nil {
		return nil, fmt.Errorf("certificate from the relay: %w", err)
	}
	if !bytes.Equal(leaf.RawSubjectPublicKeyInfo, csr.RawSubjectPublicKeyInfo) || leaf.VerifyHostname(s.host) != nil || !time.Now().Before(leaf.NotAfter) {
		return nil, errors.New("certificate from the relay: not the one this phone asked for")
	}
	var out bytes.Buffer
	for _, der := range chain {
		_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	s.mu.Lock()
	s.failures = 0
	s.mu.Unlock()
	// CertMagic goes on asking when to renew only if it got a first answer here.
	var meta acme.Certificate
	ask, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if when, err := s.renewalInfo(ask, leaf); err == nil {
		meta.RenewalInfo = &when
	}
	return &certmagic.IssuedCertificate{Certificate: out.Bytes(), Metadata: meta}, nil
}

// GetRenewalInfo is how CertMagic asks when to renew.
func (s *secondAuthority) GetRenewalInfo(ctx context.Context, cert certmagic.Certificate) (acme.RenewalInfo, error) {
	return s.renewalInfo(ctx, cert.Leaf)
}

func (s *secondAuthority) renewalInfo(ctx context.Context, leaf *x509.Certificate) (acme.RenewalInfo, error) {
	return (&acme.Client{Directory: s.Directory}).GetRenewalInfo(ctx, leaf)
}

func (s *secondAuthority) answer(proof *tls.Certificate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.proof = proof
}

// openProof is the answer to the authority's check, or nil when none is on.
func (s *secondAuthority) openProof() *tls.Certificate {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proof
}

// wait decides when to try again after err, whatever it is.
func (s *secondAuthority) wait(err error) *RateLimitError {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures++
	pause := min(secondRetryMin<<min(s.failures-1, 10), secondRetryMax)
	var refused *OrderError
	switch {
	case errors.Is(err, ErrOrderUnsupported):
		pause = secondRetryMax // it takes a new relay or its operator
	case errors.As(err, &refused):
		pause = secondRetryMax
		if refused.RetryAfter > 0 {
			pause = max(refused.RetryAfter, secondRetryMin)
		}
	}
	return &RateLimitError{RetryAt: time.Now().Add(pause), Second: secondReason(err), Err: err}
}

// secondReason names a failure for the phone's log. What the relay wrote is
// left out unless it is one of the known reasons.
func secondReason(err error) string {
	var refused *OrderError
	switch {
	case errors.Is(err, ErrOrderUnsupported):
		return "not offered"
	case errors.As(err, &refused):
		switch refused.Code {
		case proto.CertOff, proto.CertNotOnline, proto.CertBusy, proto.CertLimit, proto.CertFailed, proto.CertBad:
			return "relay: " + strings.ReplaceAll(refused.Code, "_", " ")
		}
		return "relay: refused"
	}
	return "no answer"
}
