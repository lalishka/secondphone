package server

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLimitLogGroupsRepeats(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	l := &limitLog{every: 100 * time.Millisecond, logf: func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, fmt.Sprintf(f, a...))
	}}
	got := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), lines...)
	}
	for range 300 {
		l.hit(limitStreamsPerIP, "abcdefghijklmnopqrstuvwxyz")
	}
	if g := got(); len(g) != 1 || g[0] != "limit reached -max-streams-per-ip phone abcdef…" {
		t.Fatalf("want one line at once, got %q", g)
	}
	l.hit(limitConnsPerIP, "")
	if g := got(); len(g) != 2 || g[1] != "limit reached -max-conns-per-ip" {
		t.Fatalf("another limit must get its own line, got %q", g)
	}
	time.Sleep(350 * time.Millisecond)
	g := got()
	if len(g) != 3 || !strings.HasSuffix(g[2], ": 299 more in the last 100ms") {
		t.Fatalf("want one summary and then silence, got %q", g)
	}
	l.mu.Lock()
	left := len(l.more)
	l.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d quiet keys kept", left)
	}
	l.hit(limitStreamsPerIP, "abcdefghijklmnopqrstuvwxyz")
	if g := got(); len(g) != 4 {
		t.Fatalf("a hit after a quiet window must be logged at once, got %q", g)
	}
}
