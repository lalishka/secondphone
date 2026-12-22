package relay_test

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/server"
)

type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

// limits returns the lines about limits, waiting for the first.
func (l *logLines) limits() []string {
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var out []string
		l.mu.Lock()
		for _, s := range l.lines {
			if strings.HasPrefix(s, "limit reached") {
				out = append(out, s)
			}
		}
		l.mu.Unlock()
		if len(out) > 0 || time.Now().After(end) {
			return out
		}
	}
}

// Every refusal names the limit and the phone, once, and never the address.
func TestRefusalsAreLoggedOnceWithoutTheAddress(t *testing.T) {
	for _, c := range []struct {
		name, limit string
		cfg         server.Config
	}{
		{"streams per IP", "-max-streams-per-ip", server.Config{MaxStreamsPerIP: 2}},
		{"streams of the phone", "-max-streams", server.Config{MaxStreamsPerPhone: 2}},
		// The phone's own tunnel is one of these connections.
		{"connections per IP", "-max-conns-per-ip", server.Config{MaxConnectionsPerIP: 3}},
		{"connections in total", "-max-conns", server.Config{MaxConnections: 3}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var log logLines
			c.cfg.Logf = log.logf
			h := startRelayWith(t, c.cfg)
			host, _ := h.startPhone(t, newKey(t), "ok")
			for range 2 {
				held, err := h.dialTLS(host)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Close()
			}
			for range 20 {
				if x, err := h.dialTLS(host); err == nil {
					x.Close()
					t.Fatal("connection over the limit was accepted")
				}
			}
			want := "limit reached " + c.limit + " phone " + host[:6] + "…"
			if got := log.limits(); len(got) != 1 || got[0] != want {
				t.Fatalf("log = %q, want only %q", got, want)
			}
			log.mu.Lock()
			defer log.mu.Unlock()
			for _, s := range log.lines {
				if strings.Contains(s, "127.0.0.1") {
					t.Fatalf("address in the log: %q", s)
				}
			}
		})
	}
}

// Names a stranger makes up must not reach the log, or get lines of their own.
func TestRefusedUnknownNameIsNotLogged(t *testing.T) {
	var log logLines
	h := startRelayWith(t, server.Config{MaxConnections: 1, Logf: log.logf})
	h.tcp(t)
	for _, id := range []string{"aaaaaa", "bbbbbb", "cccccc"} {
		if c, err := h.dialTLS(id + "." + domain); err == nil {
			c.Close()
			t.Fatal("accepted")
		}
	}
	if got := log.limits(); len(got) != 1 || got[0] != "limit reached -max-conns" {
		t.Fatalf("log = %q", got)
	}
}
