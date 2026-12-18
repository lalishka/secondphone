package server

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestInfoIdleConnectionClosedWithin20Seconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, relay := net.Pipe()
		defer client.Close()
		go serveInfo(relay)
		if _, err := io.WriteString(client, "GET / HTTP/1.1\r\nHost: relay.sp.test\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		r := bufio.NewReader(client)
		resp, err := http.ReadResponse(r, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || resp.Close {
			t.Fatalf("initial response: status %d, close %t, %v", resp.StatusCode, resp.Close, err)
		}
		time.Sleep(20 * time.Second)
		client.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := r.ReadByte(); err != io.EOF {
			t.Fatalf("expected server EOF after 20s idle, got %v", err)
		}
	})
}

func TestInfoReadTimeouts(t *testing.T) {
	for _, tt := range []struct {
		name, request string
		limit         time.Duration
	}{
		{"header", "GET / HTTP/1.1\r\n", 5 * time.Second},
		{"body", "POST / HTTP/1.1\r\nHost: relay.sp.test\r\nContent-Length: 20\r\n\r\nx", 10 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, relay := net.Pipe()
				defer client.Close()
				go serveInfo(relay)
				if _, err := io.WriteString(client, tt.request); err != nil {
					t.Fatal(err)
				}
				client.SetReadDeadline(time.Now().Add(tt.limit + time.Second))
				if _, err := io.Copy(io.Discard, client); err != nil {
					t.Fatalf("incomplete %s kept connection open: %v", tt.name, err)
				}
			})
		})
	}
}

func TestSecurityTxtHasContactsAndFutureExpiry(t *testing.T) {
	p := infoPage{abuse: "abuse@sp.test", security: "security@sp.test", canonical: "https://sp.test"}
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	got := p.securityTxt(now)
	for _, want := range []string{
		"Contact: mailto:security@sp.test\n",
		"Contact: mailto:abuse@sp.test\n",
		"Contact: https://github.com/sweetheart-dev/secondphone/security/advisories/new\n",
		"Expires: 2027-12-18T00:00:00Z\n",
		"Canonical: https://sp.test/.well-known/security.txt\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("security.txt missing %q:\n%s", want, got)
		}
	}
}
