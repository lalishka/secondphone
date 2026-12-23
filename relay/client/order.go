package client

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

// ErrOrderUnsupported says that the relay is older than ordering certificates
// or has no second certificate authority set up.
var ErrOrderUnsupported = errors.New("the relay offers no second certificate authority")

// OrderError is a relay's answer that it got no certificate for this phone.
type OrderError struct {
	Code       string        // a reason from internal/proto
	RetryAfter time.Duration // 0 when the relay did not say
}

func (e *OrderError) Error() string { return "relay ordered no certificate: " + e.Code }

// orderTimeout is longer than the relay gives itself for one order.
const orderTimeout = 2 * time.Minute

// OrderCertificate asks the relay to order a certificate from the authority
// named ca and returns the chain, in DER. csr (DER) must be for this phone's own
// name alone. The authority checks the phone through its tunnel, which has to be
// up: before that, prove is called with the key authorization (RFC 8737) to
// answer the check with.
func OrderCertificate(ctx context.Context, opts Options, ca string, csr []byte, prove func(keyAuth string) error) ([][]byte, error) {
	opts, err := opts.withDefaults()
	if err != nil {
		return nil, err
	}
	tc, err := opts.dialControl(ctx, proto.CertALPN)
	if err != nil {
		// How a TLS server says that it knows none of the protocols it was
		// offered (RFC 7301 section 3.2); crypto/tls has no type for it.
		var remote *net.OpError
		if errors.As(err, &remote) && remote.Op == "remote error" && strings.Contains(remote.Err.Error(), "no application protocol") {
			return nil, ErrOrderUnsupported
		}
		return nil, err
	}
	defer tc.Close()
	stop := context.AfterFunc(ctx, func() { tc.Close() })
	defer stop()
	_ = tc.SetDeadline(time.Now().Add(orderTimeout))
	nonce, err := hello(tc, opts.Key.Public().(ed25519.PublicKey))
	if err != nil {
		return nil, err
	}
	sig := ed25519.Sign(opts.Key, proto.CertMessage(nonce, opts.ControlHost, ca, csr))
	if err := proto.WriteMsg(tc, proto.CertRequest{CA: ca, CSR: csr, Sig: sig}); err != nil {
		return nil, err
	}
	for {
		var a proto.CertAnswer
		if err := proto.ReadMsgMax(tc, &a, proto.MaxCertAnswer); err != nil {
			return nil, fmt.Errorf("certificate order: %w", err)
		}
		switch {
		case len(a.Chain) > 0:
			return a.Chain, nil
		case a.KeyAuth == "":
			return nil, &OrderError{Code: a.Error, RetryAfter: time.Duration(a.RetryAfter) * time.Second}
		}
		if err := prove(a.KeyAuth); err != nil {
			return nil, err
		}
		if err := proto.WriteMsg(tc, proto.CertReady{}); err != nil {
			return nil, err
		}
	}
}
