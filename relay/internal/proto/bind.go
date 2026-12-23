package proto

import (
	"crypto/sha256"
	"encoding/json"
	"strings"
)

// A phone whose first certificate authority has reached a limit may ask the
// relay to vouch for it at a second one that only takes accounts bound to a
// customer (RFC 8555 section 7.3.4). Over a TLS connection to the control host
// with ALPN BindALPN:
//
//	phone -> relay  Hello{V:1, Pub}
//	relay -> phone  Challenge{Nonce}
//	phone -> relay  BindRequest{CA, Key, Sig: ed25519(BindMessage(...))}
//	relay -> phone  BindAnswer{Binding} or BindAnswer{Error, RetryAfter}
//
// Key is the public half of the ACME account key the phone made. Binding is
// signed for that key alone, so it is of no use to anyone else, and the secret
// it was signed with never leaves the relay.

// BindALPN is the ALPN protocol for asking for an account binding. A relay that
// does not know it ends the TLS handshake.
const BindALPN = "secondphone-eab/1"

// Second certificate authorities by the name used on the wire.
const (
	GoogleCA        = "google"
	GoogleStagingCA = "google-staging"
)

// SecondCADirectories are the ACME directories of the second authorities. Both
// sides take the address from here, never from each other.
var SecondCADirectories = map[string]string{
	GoogleCA:        "https://dv.acme-v02.api.pki.goog/directory",
	GoogleStagingCA: "https://dv.acme-v02.test-api.pki.goog/directory",
}

// Reasons in BindAnswer.Error.
const (
	BindOff       = "off"        // this relay does not offer the authority now
	BindNotOnline = "not_online" // the phone has no tunnel open
	BindLimit     = "limit"      // one of the relay's own limits is used up
	BindFailed    = "failed"     // the authority did not give an account
	BindBad       = "bad_request"
)

type BindRequest struct {
	CA  string `json:"ca"`
	Key []byte `json:"key"` // PKIX, ECDSA P-256
	Sig []byte `json:"sig"`
}

type BindAnswer struct {
	Binding    json.RawMessage `json:"binding,omitempty"`
	Error      string          `json:"error,omitempty"`
	RetryAfter int             `json:"retry_after,omitempty"` // seconds
}

// BindMessage is what the phone signs. It differs from SignedMessage in its
// first bytes, so neither proof can stand in for the other, and it names the
// account key, so nobody in between can put another one in its place.
func BindMessage(nonce []byte, controlHost, ca string, accountKey []byte) []byte {
	sum := sha256.Sum256(accountKey)
	m := []byte("secondphone-eab-v1\x00" + strings.ToLower(controlHost) + "\x00" + ca + "\x00")
	return append(append(m, sum[:]...), nonce...)
}
