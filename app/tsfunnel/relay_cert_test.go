package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
)

func TestRelayCertFailureWaitsForTheLimit(t *testing.T) {
	const host = "abc.sp.example.com"
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	limited := func(d time.Duration) error {
		return fmt.Errorf("[%s] Obtain: %w", host, &client.RateLimitError{RetryAt: now.Add(d), Err: errors.New("429")})
	}
	for _, c := range []struct {
		name, text string
		err        error
		wait       time.Duration
	}{
		// Told again every half hour, so that the hours shown on the phone stay right.
		{"hours to go", "certificate authority rate limit reached; retry after 2026-12-22T14:00:00Z", limited(4 * time.Hour), 30 * time.Minute},
		{"minutes to go", "certificate authority rate limit reached; retry after 2026-12-22T10:05:00Z", limited(5 * time.Minute), 5*time.Minute + time.Second},
		{"already over", "certificate authority rate limit reached; retry after 2026-12-22T09:00:00Z", limited(-time.Hour), time.Second},
		{"another failure", "[this phone] Obtain: dial tcp: i/o timeout", fmt.Errorf("[%s] Obtain: dial tcp: i/o timeout", host), 40 * time.Second},
	} {
		text, wait := relayCertFailure(c.err, host, 40*time.Second, now)
		if text != c.text || wait != c.wait {
			t.Errorf("%s: got %q after %s, want %q after %s", c.name, text, wait, c.text, c.wait)
		}
		if strings.Contains(text, host) {
			t.Errorf("%s: names the phone", c.name)
		}
	}
}

func TestRelayACMEDirectory(t *testing.T) {
	for _, c := range []struct{ linked, env, want string }{
		{"", "", ""},
		{"", "staging", stagingACMEURL},
		{"", "https://evil.example/directory", ""},
		{stagingACMEURL, "", stagingACMEURL},
	} {
		if got := acmeDirectory(c.linked, c.env); got != c.want {
			t.Errorf("linked %q, env %q: got %q, want %q", c.linked, c.env, got, c.want)
		}
	}
}
