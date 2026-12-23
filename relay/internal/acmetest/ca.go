// Package acmetest is an ACME server for tests. It checks no signatures:
// TestSecondAuthorityWithPebble does the whole exchange with a real one.
package acmetest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/mholt/acmez/v3/acme"
)

// CA is one authority. Change its fields with Set once it is in use.
type CA struct {
	t    *testing.T
	srv  *httptest.Server
	key  *ecdsa.PrivateKey
	Cert *x509.Certificate

	mu      sync.Mutex
	RetryAt func() time.Time // refuse orders as Let's Encrypt does at its limit
	// Problem answers a request in the authority's stead when it returns a status.
	Problem func(path string) (status int, kind string)
	// Check looks at a name the way the authority does, with the key
	// authorization to expect. Without it every name is taken as proven.
	Check    func(name, keyAuth string) error
	Bindings []json.RawMessage // one for each account opened
	thumb    string            // of the last account's key
	orders   []*order
}

type order struct {
	name, status string // status: of the check
	cert         []byte
}

// New starts an authority that lasts as long as the test.
func New(t *testing.T) *CA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: t.Name()}, NotBefore: time.Now().Add(-1000 * time.Hour),
		NotAfter: time.Now().Add(10000 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	crt, _ := x509.ParseCertificate(der)
	ca := &CA{t: t, key: key, Cert: crt}
	mux := http.NewServeMux()
	ca.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ca.mu.Lock()
		problem := ca.Problem
		ca.mu.Unlock()
		if problem != nil {
			if status, kind := problem(r.URL.Path); status != 0 {
				if r.URL.Path == "/order" {
					ca.Set(func() { ca.orders = append(ca.orders, &order{}) }) // it was asked
				}
				ca.problem(w, status, kind, "secret-detail "+r.URL.Path)
				return
			}
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(ca.srv.Close)
	base := ca.srv.URL
	mux.HandleFunc("/directory", func(w http.ResponseWriter, _ *http.Request) {
		ca.answer(w, 200, map[string]string{"newNonce": base + "/nonce", "newAccount": base + "/account", "newOrder": base + "/order"})
	})
	mux.HandleFunc("/nonce", func(w http.ResponseWriter, _ *http.Request) { nonce(w) })
	mux.HandleFunc("/account", ca.account)
	mux.HandleFunc("/order", ca.order)
	mux.HandleFunc("/order/{n}", func(w http.ResponseWriter, r *http.Request) { ca.answer(w, 200, ca.orderObject(r)) })
	mux.HandleFunc("/authz/{n}", func(w http.ResponseWriter, r *http.Request) { ca.answer(w, 200, ca.authzObject(r)) })
	mux.HandleFunc("/check/{n}", ca.check)
	mux.HandleFunc("/finalize/{n}", ca.finalize)
	mux.HandleFunc("/cert/{n}", func(w http.ResponseWriter, r *http.Request) {
		nonce(w)
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		ca.mu.Lock()
		defer ca.mu.Unlock()
		pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: ca.find(r).cert})
		pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: ca.Cert.Raw})
	})
	return ca
}

func (ca *CA) Directory() string { return ca.srv.URL + "/directory" }

// Names returns the name each order was for.
func (ca *CA) Names() []string {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	var out []string
	for _, o := range ca.orders {
		out = append(out, o.name)
	}
	return out
}

// Count returns how many orders arrived.
func (ca *CA) Count() int { return len(ca.Names()) }

func (ca *CA) Set(change func()) {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	change()
}

// Issued says whether this authority signed cert.
func (ca *CA) Issued(cert *tls.Certificate) bool {
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	return err == nil && leaf.CheckSignatureFrom(ca.Cert) == nil
}

func nonce(w http.ResponseWriter) {
	w.Header().Set("Replay-Nonce", fmt.Sprint(time.Now().UnixNano()))
}

func (ca *CA) answer(w http.ResponseWriter, status int, v any) {
	nonce(w)
	w.Header().Set("Content-Type", "application/json")
	if status >= 400 {
		w.Header().Set("Content-Type", "application/problem+json")
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (ca *CA) problem(w http.ResponseWriter, status int, kind, detail string) {
	ca.answer(w, status, map[string]any{"type": kind, "status": status, "detail": detail})
}

// find returns the order a request is about. ca.mu held.
func (ca *CA) find(r *http.Request) *order {
	n, _ := strconv.Atoi(r.PathValue("n"))
	return ca.orders[n-1]
}

func (ca *CA) orderObject(r *http.Request) map[string]any {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	o, n := ca.find(r), r.PathValue("n")
	status := map[string]string{"pending": "pending", "valid": "ready", "invalid": "invalid"}[o.status]
	if o.cert != nil {
		status = "valid"
	}
	return ca.describe(o, n, status)
}

func (ca *CA) describe(o *order, n, status string) map[string]any {
	base := ca.srv.URL
	return map[string]any{"status": status, "identifiers": []any{map[string]string{"type": "dns", "value": o.name}},
		"authorizations": []string{base + "/authz/" + n}, "finalize": base + "/finalize/" + n, "certificate": base + "/cert/" + n}
}

func (ca *CA) authzObject(r *http.Request) map[string]any {
	ca.mu.Lock()
	defer ca.mu.Unlock()
	o := ca.find(r)
	challenge := map[string]any{"type": "tls-alpn-01", "url": ca.srv.URL + "/check/" + r.PathValue("n"), "token": "token", "status": o.status}
	if o.status == "invalid" {
		challenge["error"] = map[string]any{"type": acme.ProblemTypeUnauthorized, "status": 403, "detail": "secret-detail"}
	}
	return map[string]any{"status": o.status, "identifier": map[string]string{"type": "dns", "value": o.name}, "challenges": []any{challenge}}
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

func (ca *CA) account(w http.ResponseWriter, r *http.Request) {
	var head struct {
		JWK struct{ Crv, Kty, X, Y string }
	}
	var body struct {
		Contact                []string
		ExternalAccountBinding json.RawMessage
	}
	payload(r, &head, &body)
	if len(body.ExternalAccountBinding) != 0 && len(body.Contact) == 0 {
		ca.problem(w, 400, acme.ProblemTypeMalformed, "no contact") // as Google does
		return
	}
	k := head.JWK
	sum := sha256.Sum256(fmt.Appendf(nil, `{"crv":%q,"kty":%q,"x":%q,"y":%q}`, k.Crv, k.Kty, k.X, k.Y))
	ca.Set(func() {
		ca.Bindings = append(ca.Bindings, body.ExternalAccountBinding)
		ca.thumb = base64.RawURLEncoding.EncodeToString(sum[:])
	})
	w.Header().Set("Location", ca.srv.URL+"/account/1")
	ca.answer(w, 201, map[string]string{"status": "valid"})
}

func (ca *CA) order(w http.ResponseWriter, r *http.Request) {
	var body struct{ Identifiers []acme.Identifier }
	payload(r, nil, &body)
	ca.mu.Lock()
	o := &order{name: body.Identifiers[0].Value, status: "valid"}
	ca.orders = append(ca.orders, o)
	n, retryAt := strconv.Itoa(len(ca.orders)), ca.RetryAt
	status := "ready"
	if ca.Check != nil {
		o.status, status = "pending", "pending"
	}
	ca.mu.Unlock()
	if len(body.Identifiers) != 1 {
		ca.t.Errorf("an order for %d names", len(body.Identifiers))
	}
	if retryAt != nil {
		ca.problem(w, 429, acme.ProblemTypeRateLimited, `too many certificates (50) already issued for "example.com" in the last 168h0m0s, retry after `+
			retryAt().UTC().Format(time.DateTime)+" UTC: see https://letsencrypt.org/docs/rate-limits/")
		return
	}
	w.Header().Set("Location", ca.srv.URL+"/order/"+n)
	ca.answer(w, 201, ca.describe(o, n, status))
}

func (ca *CA) check(w http.ResponseWriter, r *http.Request) {
	ca.mu.Lock()
	o, check, keyAuth := ca.find(r), ca.Check, "token."+ca.thumb
	ca.mu.Unlock()
	status := "valid"
	if err := check(o.name, keyAuth); err != nil {
		status = "invalid"
	}
	ca.Set(func() { o.status = status })
	ca.answer(w, 200, map[string]any{"type": "tls-alpn-01", "status": "processing", "url": ca.srv.URL + r.URL.Path, "token": "token"})
}

func (ca *CA) finalize(w http.ResponseWriter, r *http.Request) {
	var body struct{ CSR string }
	payload(r, nil, &body)
	der, _ := base64.RawURLEncoding.DecodeString(body.CSR)
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		ca.problem(w, 400, acme.ProblemTypeBadCSR, err.Error())
		return
	}
	ca.mu.Lock()
	o := ca.find(r)
	ca.mu.Unlock()
	cert := ca.Sign(o.name, csr.PublicKey, 0, 90*24*time.Hour)
	ca.Set(func() { o.cert = cert })
	w.Header().Set("Location", ca.srv.URL+"/order/"+r.PathValue("n"))
	ca.answer(w, 200, ca.orderObject(r))
}

// Sign makes a certificate for host that started age ago and has left to go.
func (ca *CA) Sign(host string, pub any, age, left time.Duration) []byte {
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), DNSNames: []string{host}, NotBefore: time.Now().Add(-age - time.Minute),
		NotAfter: time.Now().Add(left), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.Cert, pub, ca.key)
	if err != nil {
		ca.t.Error(err)
	}
	return der
}

// Proves reports whether leaf answers a TLS-ALPN-01 check (RFC 8737 section 3).
func Proves(leaf *x509.Certificate, name, keyAuth string) error {
	sum := sha256.Sum256([]byte(keyAuth))
	want, _ := asn1.Marshal(sum[:])
	i := slices.IndexFunc(leaf.Extensions, func(e pkix.Extension) bool {
		return e.Id.Equal(asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 1, 31})
	})
	if i < 0 || string(leaf.Extensions[i].Value) != string(want) || leaf.VerifyHostname(name) != nil {
		return errors.New("not the answer to this check")
	}
	return nil
}
