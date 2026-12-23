package client

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/mholt/acmez/v3/acme"
)

// fakeCA is an ACME server that takes every name as proven. It checks no
// signatures: ../pebble_test.go does the whole exchange with a real one.
type fakeCA struct {
	t    *testing.T
	host string
	srv  *httptest.Server
	key  *ecdsa.PrivateKey
	crt  *x509.Certificate

	mu       sync.Mutex
	retryAt  func() time.Time // refuse orders as Let's Encrypt does at its limit
	broken   bool             // answer orders with a server error
	eab      bool             // refuse accounts without a binding
	noAnswer int              // this many new accounts are opened without saying so
	accounts []string         // account keys, as sent
	orders   int
	issued   [][]byte
}

func newFakeCA(t *testing.T) *fakeCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: t.Name()}, NotBefore: time.Now().Add(-1000 * time.Hour),
		NotAfter: time.Now().Add(10000 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	crt, _ := x509.ParseCertificate(der)
	ca := &fakeCA{t: t, host: testHost, key: key, crt: crt}
	mux := http.NewServeMux()
	ca.srv = httptest.NewServer(mux)
	t.Cleanup(ca.srv.Close)
	base := ca.srv.URL
	mux.HandleFunc("/directory", func(w http.ResponseWriter, _ *http.Request) {
		ca.answer(w, 200, map[string]string{"newNonce": base + "/nonce", "newAccount": base + "/account", "newOrder": base + "/order"})
	})
	mux.HandleFunc("/nonce", func(w http.ResponseWriter, _ *http.Request) { ca.nonce(w) })
	mux.HandleFunc("/account", ca.account)
	mux.HandleFunc("/order", ca.order)
	mux.HandleFunc("/order/1", func(w http.ResponseWriter, _ *http.Request) { ca.answer(w, 200, ca.orderObject("valid")) })
	mux.HandleFunc("/authz/1", func(w http.ResponseWriter, _ *http.Request) {
		ca.answer(w, 200, map[string]any{"status": "valid", "identifier": map[string]string{"type": "dns", "value": ca.host}, "challenges": []any{}})
	})
	mux.HandleFunc("/finalize/1", ca.finalize)
	mux.HandleFunc("/cert/1", func(w http.ResponseWriter, _ *http.Request) {
		ca.nonce(w)
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		ca.mu.Lock()
		defer ca.mu.Unlock()
		pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: ca.issued[len(ca.issued)-1]})
		pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: ca.crt.Raw})
	})
	return ca
}

func (ca *fakeCA) directory() string { return ca.srv.URL + "/directory" }

// count returns how many orders arrived.
func (ca *fakeCA) count() int {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	return ca.orders
}

func (ca *fakeCA) set(change func()) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	change()
}

func (ca *fakeCA) nonce(w http.ResponseWriter) {
	w.Header().Set("Replay-Nonce", fmt.Sprint(time.Now().UnixNano()))
}

func (ca *fakeCA) answer(w http.ResponseWriter, status int, v any) {
	ca.nonce(w)
	w.Header().Set("Content-Type", "application/json")
	if status >= 400 {
		w.Header().Set("Content-Type", "application/problem+json")
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (ca *fakeCA) problem(w http.ResponseWriter, status int, kind, detail string) {
	ca.answer(w, status, map[string]any{"type": kind, "status": status, "detail": detail})
}

func (ca *fakeCA) orderObject(status string) map[string]any {
	base := ca.srv.URL
	return map[string]any{"status": status, "identifiers": []any{map[string]string{"type": "dns", "value": ca.host}},
		"authorizations": []string{base + "/authz/1"}, "finalize": base + "/finalize/1", "certificate": base + "/cert/1"}
}

// payload reads the inside of a signed request.
func payload(r *http.Request, protected, v any) {
	var jws struct{ Protected, Payload string }
	json.NewDecoder(r.Body).Decode(&jws)
	for part, out := range map[string]any{jws.Protected: protected, jws.Payload: v} {
		b, _ := base64.RawURLEncoding.DecodeString(part)
		if out != nil {
			json.Unmarshal(b, out)
		}
	}
}

func (ca *fakeCA) account(w http.ResponseWriter, r *http.Request) {
	var head struct{ JWK json.RawMessage }
	var body struct{ ExternalAccountBinding json.RawMessage }
	payload(r, &head, &body)
	ca.mu.Lock()
	ca.accounts = append(ca.accounts, string(head.JWK))
	lost, eab := ca.noAnswer > 0, ca.eab
	if lost {
		ca.noAnswer--
	}
	ca.mu.Unlock()
	if eab && len(body.ExternalAccountBinding) == 0 {
		ca.problem(w, 403, acme.ProblemTypeExternalAccountRequired, "no binding")
		return
	}
	if lost {
		panic(http.ErrAbortHandler)
	}
	w.Header().Set("Location", ca.srv.URL+"/account/1")
	ca.answer(w, 201, map[string]string{"status": "valid"})
}

func (ca *fakeCA) order(w http.ResponseWriter, _ *http.Request) {
	ca.mu.Lock()
	ca.orders++
	retryAt, broken := ca.retryAt, ca.broken
	ca.mu.Unlock()
	switch {
	case retryAt != nil:
		ca.problem(w, 429, acme.ProblemTypeRateLimited, `too many certificates (50) already issued for "example.com" in the last 168h0m0s, retry after `+
			retryAt().UTC().Format(time.DateTime)+" UTC: see https://letsencrypt.org/docs/rate-limits/")
	case broken:
		ca.problem(w, 403, acme.ProblemTypeUnauthorized, "secret-key-id is not welcome")
	default:
		w.Header().Set("Location", ca.srv.URL+"/order/1")
		ca.answer(w, 201, ca.orderObject("ready"))
	}
}

func (ca *fakeCA) finalize(w http.ResponseWriter, r *http.Request) {
	var body struct{ CSR string }
	payload(r, nil, &body)
	der, _ := base64.RawURLEncoding.DecodeString(body.CSR)
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		ca.problem(w, 400, acme.ProblemTypeBadCSR, err.Error())
		return
	}
	cert := ca.sign(csr.PublicKey, 0, 90*24*time.Hour)
	ca.set(func() { ca.issued = append(ca.issued, cert) })
	w.Header().Set("Location", ca.srv.URL+"/order/1")
	ca.answer(w, 200, ca.orderObject("valid"))
}

// sign makes a certificate for ca.host that started age ago and has left to go.
func (ca *fakeCA) sign(pub any, age, left time.Duration) []byte {
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), DNSNames: []string{ca.host}, NotBefore: time.Now().Add(-age - time.Minute),
		NotAfter: time.Now().Add(left), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.crt, pub, ca.key)
	if err != nil {
		ca.t.Error(err)
	}
	return der
}

// issuedBy says which of the authorities signed cert.
func issuedBy(cert *tls.Certificate, cas ...*fakeCA) int {
	leaf, _ := x509.ParseCertificate(cert.Certificate[0])
	for i, ca := range cas {
		if leaf.CheckSignatureFrom(ca.crt) == nil {
			return i
		}
	}
	return -1
}
