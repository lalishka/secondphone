package client

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mholt/acmez/v3/acme"
)

const testHost = "phone.sp.example.com"

// limitedCA is an ACME directory that registers accounts and refuses every
// order with the answer Let's Encrypt gives when a limit is used up.
func limitedCA(t *testing.T, retryAt func() time.Time) (directory string, orders *atomic.Int32) {
	t.Helper()
	orders = new(atomic.Int32)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	nonce := func(w http.ResponseWriter) { w.Header().Set("Replay-Nonce", fmt.Sprint(time.Now().UnixNano())) }
	mux.HandleFunc("/directory", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"newNonce": srv.URL + "/nonce", "newAccount": srv.URL + "/account", "newOrder": srv.URL + "/order",
		})
	})
	mux.HandleFunc("/nonce", func(w http.ResponseWriter, r *http.Request) { nonce(w) })
	mux.HandleFunc("/account", func(w http.ResponseWriter, r *http.Request) {
		nonce(w)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", srv.URL+"/account/1")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"status":"valid"}`)
	})
	mux.HandleFunc("/order", func(w http.ResponseWriter, r *http.Request) {
		orders.Add(1)
		nonce(w)
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]any{
			"type":   acme.ProblemTypeRateLimited,
			"status": http.StatusTooManyRequests,
			"detail": `too many certificates (50) already issued for "example.com" in the last 168h0m0s, retry after ` +
				retryAt().UTC().Format("2006-01-02 15:04:05") + " UTC: see https://letsencrypt.org/docs/rate-limits/",
		})
	})
	return srv.URL + "/directory", orders
}

func helloFor(host string) *tls.ClientHelloInfo {
	return &tls.ClientHelloInfo{
		ServerName:       host,
		SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
		SupportedCurves:  []tls.CurveID{tls.CurveP256},
		CipherSuites:     []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
	}
}

func TestRateLimitIsReportedAtOnceAndNotAskedAgain(t *testing.T) {
	retryAt := time.Now().Add(4 * time.Hour).Truncate(time.Second)
	directory, orders := limitedCA(t, func() time.Time { return retryAt })
	cfg := CertManager(testHost, t.TempDir(), "", directory)
	for i := range 3 {
		start := time.Now()
		_, err := cfg.GetCertificate(helloFor(testHost))
		var limited *RateLimitError
		if !errors.As(err, &limited) || !limited.RetryAt.Equal(retryAt) {
			t.Fatalf("call %d: got %v, want a rate limit until %s", i, err, retryAt)
		}
		if took := time.Since(start); took > 20*time.Second {
			t.Fatalf("call %d: told only after %s", i, took)
		}
		if strings.Contains(err.Error(), testHost) {
			t.Fatalf("the message names the phone: %s", err)
		}
	}
	if n := orders.Load(); n != 1 {
		t.Fatalf("asked the CA %d times while limited, want 1", n)
	}
}

func TestAsksAgainOnceTheLimitHasPassed(t *testing.T) {
	directory, orders := limitedCA(t, func() time.Time { return time.Now().Add(2 * time.Second) })
	old := minLimitWait
	minLimitWait = 0
	defer func() { minLimitWait = old }()
	cfg := CertManager(testHost, t.TempDir(), "", directory)
	cfg.GetCertificate(helloFor(testHost))
	time.Sleep(3 * time.Second)
	cfg.GetCertificate(helloFor(testHost))
	if n := orders.Load(); n != 2 {
		t.Fatalf("asked the CA %d times, want 2", n)
	}
}
