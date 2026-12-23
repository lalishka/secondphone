package client

import (
	"context"
	"crypto"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/mholt/acmez/v3/acme"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

// SecondAuthority is a certificate authority that only takes accounts bound to
// one of its customers (RFC 8555 section 7.3.4).
type SecondAuthority struct {
	Directory string
	// Bind returns the binding for the phone's new account key.
	Bind func(ctx context.Context, account crypto.PublicKey) (json.RawMessage, error)
	// Only leaves the first authority out, to try this one on a phone.
	Only bool
}

// Google is Google Trust Services, bound to the account of whoever runs the
// relay in opts. The phone makes the account key, and the relay vouches for its
// public half; the phone's certificate key stays out of it.
func Google(opts Options) *SecondAuthority {
	return &SecondAuthority{
		Directory: proto.GoogleDirectory,
		Bind: func(ctx context.Context, account crypto.PublicKey) (json.RawMessage, error) {
			return BindAccount(ctx, opts, proto.GoogleCA, account)
		},
	}
}

// The wait after a failure at the second authority doubles from min to max.
// All phones on a relay share its limits there. Vars for tests.
var (
	secondRetryMin = 5 * time.Minute
	secondRetryMax = time.Hour
)

// pendingAccountKey is where the account key waits until the authority has
// opened the account and CertMagic keeps it. The relay counts keys, so an
// answer lost on the way must not lead to another one.
func pendingAccountKey(host string) string { return "second-authority/" + host + ".key" }

type secondAuthority struct {
	bind func(context.Context, crypto.PublicKey) (json.RawMessage, error)

	mu       sync.Mutex
	storage  certmagic.Storage
	pending  string // pendingAccountKey
	bindErr  error  // CertMagic passes on only the text of an error from bind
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

func newSecondAuthority(o CertOptions) *authority {
	s := &secondAuthority{bind: o.Second.Bind, pending: pendingAccountKey(o.Host), storage: ownLocks{&certmagic.FileStorage{Path: o.CacheDir}}}
	a := newAuthority(o, o.Second.Directory, s.storage, &limitGate{hold: s.wait})
	a.issuer.NewAccountFunc = s.newAccount
	events := a.magic.OnEvent
	a.magic.OnEvent = func(ctx context.Context, event string, data map[string]any) error {
		if event == "cert_obtained" {
			s.mu.Lock()
			s.failures = 0
			s.mu.Unlock()
			_ = s.storage.Delete(context.Background(), s.pending)
		}
		return events(ctx, event, data)
	}
	return a
}

func (s *secondAuthority) newAccount(ctx context.Context, _ *certmagic.ACMEIssuer, a acme.Account) (acme.Account, error) {
	a, err := s.bindNew(ctx, a)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bindErr = err
	return a, err
}

func (s *secondAuthority) bindNew(ctx context.Context, a acme.Account) (acme.Account, error) {
	if data, err := s.storage.Load(ctx, s.pending); err == nil {
		if key, err := certmagic.PEMDecodePrivateKey(data); err == nil {
			a.PrivateKey = key
		}
	}
	data, err := certmagic.PEMEncodePrivateKey(a.PrivateKey)
	if err != nil {
		return a, err
	}
	if err := s.storage.Store(ctx, s.pending, data); err != nil {
		return a, err
	}
	a.ExternalAccountBinding, err = s.bind(ctx, a.PrivateKey.Public())
	return a, err
}

// wait decides when to try again after err, whatever it is.
func (s *secondAuthority) wait(err error) *RateLimitError {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bindErr != nil {
		err, s.bindErr = s.bindErr, nil
	}
	s.failures++
	pause := min(secondRetryMin<<min(s.failures-1, 10), secondRetryMax)
	limited := rateLimit(err, now)
	var refused *BindError
	switch {
	case limited != nil:
	case errors.Is(err, ErrBindUnsupported):
		pause = secondRetryMax // it takes a new relay or its operator
	case errors.As(err, &refused):
		pause = secondRetryMax
		if refused.RetryAfter > 0 {
			pause = max(refused.RetryAfter, secondRetryMin)
		}
	}
	if limited == nil {
		limited = &RateLimitError{RetryAt: now.Add(pause), Err: err}
	}
	limited.Second = secondReason(err)
	var problem acme.Problem
	if errors.As(err, &problem) && problem.Status != 429 {
		// Perhaps the binding or the key is what it does not like.
		_ = s.storage.Delete(context.Background(), s.pending)
	}
	return limited
}

var problemName = regexp.MustCompile(`^urn:ietf:params:acme:error:([A-Za-z]{1,40})$`)

// secondReason names a failure for the phone's log. What the relay and the
// authority wrote is left out: it can name the phone or the account.
func secondReason(err error) string {
	var refused *BindError
	var problem acme.Problem
	switch {
	case errors.Is(err, ErrBindUnsupported):
		return "not offered"
	case errors.As(err, &refused):
		switch refused.Code {
		case proto.BindOff, proto.BindNotOnline, proto.BindLimit, proto.BindFailed, proto.BindBad:
			return "relay: " + strings.ReplaceAll(refused.Code, "_", " ")
		}
		return "relay: refused"
	case errors.As(err, &problem):
		if m := problemName.FindStringSubmatch(problem.Type); m != nil {
			return m[1]
		}
		return "refused"
	}
	return "no answer"
}
