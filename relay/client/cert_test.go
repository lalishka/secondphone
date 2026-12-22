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

func TestRateLimitTime(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	problem := func(status int, detail string) error {
		return fmt.Errorf("wrapped: %w", acme.Problem{Status: status, Detail: detail})
	}
	for _, c := range []struct {
		name string
		err  error
		want time.Time // zero: not a rate limit
	}{
		{"time in the answer", problem(429, "x, retry after 2026-12-22 14:30:05 UTC: see"), time.Date(2026, 12, 22, 14, 30, 5, 0, time.UTC)},
		{"no time", problem(429, "slow down"), now.Add(time.Hour)},
		{"a time that has passed", problem(429, "retry after 2020-01-01 00:00:00 UTC"), now.Add(minLimitWait)},
		{"a time that cannot be", problem(429, "retry after 2026-99-99 00:00:00 UTC"), now.Add(time.Hour)},
		{"type without status", fmt.Errorf("x: %w", acme.Problem{Type: acme.ProblemTypeRateLimited}), now.Add(time.Hour)},
		{"another refusal", problem(403, "retry after 2026-12-22 14:30:05 UTC"), time.Time{}},
		{"no problem document", errors.New("dial tcp: i/o timeout"), time.Time{}},
		{"nil", nil, time.Time{}},
	} {
		got := rateLimit(c.err, now)
		if c.want.IsZero() != (got == nil) || got != nil && !got.RetryAt.Equal(c.want) {
			t.Errorf("%s: got %+v, want %s", c.name, got, c.want)
		}
	}
}
