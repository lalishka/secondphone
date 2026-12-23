package proto

import (
	"crypto/sha256"
	"strings"
)

// A phone whose first certificate authority has reached a limit may ask the
// relay to order its certificate from a second one, with the relay's own
// account there. Over a TLS connection to the control host with ALPN CertALPN:
//
//	phone -> relay  Hello{V:1, Pub}
//	relay -> phone  Challenge{Nonce}
//	phone -> relay  CertRequest{CA, CSR, Sig: ed25519(CertMessage(...))}
//	relay -> phone  CertAnswer{KeyAuth}: answer the authority's check with this
//	phone -> relay  CertReady{}
//	relay -> phone  CertAnswer{Chain} or, at any point, CertAnswer{Error, RetryAfter}
//
// KeyAuth and CertReady are left out when the authority asks for no check. The
// check (TLS-ALPN-01, RFC 8737) goes through the phone's tunnel. The relay
// orders the phone's own name and no other. The certificate's key stays on the
// phone: CSR holds its public half.

// CertALPN is the ALPN protocol for asking for a certificate. A relay that does
// not know it ends the TLS handshake.
const CertALPN = "secondphone-cert/1"

// ACMETLSALPN is what an authority's check offers (RFC 8737 section 6.2).
const ACMETLSALPN = "acme-tls/1"

// GoogleCA is Google Trust Services, by the name used on the wire, and
// GoogleDirectory its ACME directory. Its test servers are named in tests only.
const (
	GoogleCA        = "google"
	GoogleDirectory = "https://dv.acme-v02.api.pki.goog/directory"
)

// Reasons in CertAnswer.Error.
const (
	CertOff       = "off"        // this relay does not order there now
	CertNotOnline = "not_online" // the phone has no tunnel open
	CertBusy      = "busy"       // the phone's last request is still being worked on
	CertLimit     = "limit"      // one of the relay's own limits is used up
	CertFailed    = "failed"     // the authority gave no certificate
	CertBad       = "bad_request"
)

type CertRequest struct {
	CA  string `json:"ca"`
	CSR []byte `json:"csr"` // PKCS #10, ECDSA P-256, for the phone's name alone
	Sig []byte `json:"sig"`
}

type CertReady struct{}

type CertAnswer struct {
	KeyAuth    string   `json:"key_auth,omitempty"`
	Chain      [][]byte `json:"chain,omitempty"` // DER, the phone's certificate first
	Error      string   `json:"error,omitempty"`
	RetryAfter int      `json:"retry_after,omitempty"` // seconds
}

// MaxCertAnswer bounds a CertAnswer: a chain does not fit in MaxLine.
const MaxCertAnswer = 32 << 10

// CertMessage is what the phone signs. It differs from SignedMessage in its
// first bytes, so neither proof can stand in for the other, and it names the
// request, so nobody in between can put another one in its place.
func CertMessage(nonce []byte, controlHost, ca string, csr []byte) []byte {
	sum := sha256.Sum256(csr)
	m := []byte("secondphone-cert-v1\x00" + strings.ToLower(controlHost) + "\x00" + ca + "\x00")
	return append(append(m, sum[:]...), nonce...)
}
