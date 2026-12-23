package client

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

// ErrBindUnsupported says that the relay is older than account binding or has
// no second certificate authority set up.
var ErrBindUnsupported = errors.New("the relay offers no second certificate authority")

// BindError is a relay's refusal to vouch for this phone at a second authority.
type BindError struct {
	Code       string        // a reason from internal/proto
	RetryAfter time.Duration // 0 when the relay did not say
}

func (e *BindError) Error() string { return "relay refused an account binding: " + e.Code }

// BindAccount asks the relay to vouch for this phone at the authority named ca
// and returns the externalAccountBinding (RFC 8555 section 7.3.4) for account,
// the public half of an ACME account key made on the phone. The phone's tunnel
// has to be up.
func BindAccount(ctx context.Context, opts Options, ca string, account crypto.PublicKey) (json.RawMessage, error) {
	key, err := x509.MarshalPKIXPublicKey(account)
	if err != nil {
		return nil, err
	}
	if opts, err = opts.withDefaults(); err != nil {
		return nil, err
	}
	tc, err := opts.dialControl(ctx, proto.BindALPN)
	if err != nil {
		// How a TLS server says that it knows none of the protocols it was
		// offered (RFC 7301 section 3.2); crypto/tls has no type for it.
		var remote *net.OpError
		if errors.As(err, &remote) && remote.Op == "remote error" && strings.Contains(remote.Err.Error(), "no application protocol") {
			return nil, ErrBindUnsupported
		}
		return nil, err
	}
	defer tc.Close()
	stop := context.AfterFunc(ctx, func() { tc.Close() })
	defer stop()
	_ = tc.SetDeadline(time.Now().Add(45 * time.Second)) // the relay asks the authority meanwhile
	nonce, err := hello(tc, opts.Key.Public().(ed25519.PublicKey))
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(opts.Key, proto.BindMessage(nonce, opts.ControlHost, ca, key))
	if err := proto.WriteMsg(tc, proto.BindRequest{CA: ca, Key: key, Sig: sig}); err != nil {
		return nil, err
	}
	var a proto.BindAnswer
	if err := proto.ReadMsg(tc, &a); err != nil {
		return nil, fmt.Errorf("binding: %w", err)
	}
	if a.Error != "" || len(a.Binding) == 0 {
		return nil, &BindError{Code: a.Error, RetryAfter: time.Duration(a.RetryAfter) * time.Second}
	}
	return a.Binding, nil
}
