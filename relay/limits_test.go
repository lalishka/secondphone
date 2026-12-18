package relay_test

import (
	"crypto/tls"
	"github.com/sweetheart-dev/secondphone/relay/server"
	"net"
	"testing"
	"time"
)

func (h *harness) tcp(t *testing.T) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp", h.relayAddr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func expectClosed(t *testing.T, c net.Conn, within time.Duration) {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(within)); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Read(make([]byte, 1)); n != 0 || err == nil {
		t.Fatalf("received %d bytes instead of a close", n)
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatalf("connection still open after %s", within)
	}
}

func TestConnectionLimitPerIPBeforeHello(t *testing.T) {
	h := startRelay(t)
	for range 64 {
		h.tcp(t)
	}
	expectClosed(t, h.tcp(t), time.Second)
	other := h.listen(t, "[::1]:0")
	if _, _, err := other.get(control); err != nil {
		t.Fatalf("unrelated IP refused: %v", err)
	}
}

func (h *harness) dialTLS(host string) (*tls.Conn, error) {
	return tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", h.relayAddr,
		&tls.Config{ServerName: host, RootCAs: h.ca.pool})
}

func TestTotalConnectionLimitAndRelease(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxConnections: 1})
	other := h.listen(t, "[::1]:0")
	held, err := h.dialTLS(control)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	expectClosed(t, other.tcp(t), time.Second)
	held.Close()
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		if _, _, err := other.get(control); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("closing connection did not release capacity")
}

func TestOneIPCannotExhaustPhone(t *testing.T) {
	// Keep the relay-wide IP limit out of the way for all 65 attempts.
	h := startRelayWith(t, server.Config{MaxConnectionsPerIP: 100})
	host, _ := h.startPhone(t, newKey(t), "first")
	var accepted int
	for range 65 {
		c, err := h.dialTLS(host)
		if err == nil {
			accepted++
			defer c.Close()
		} else if e, ok := err.(net.Error); ok && e.Timeout() {
			t.Fatal("excess connection stalled instead of closing")
		}
	}
	if accepted != 8 {
		t.Errorf("accepted %d of 65 connections from one IP, want 8", accepted)
	}
	other := h.listen(t, "[::1]:0")
	if got, _, err := other.get(host); err != nil || got != "first" {
		t.Fatalf("other IP blocked on first phone: %q, %v", got, err)
	}
	second, _ := h.startPhone(t, newKey(t), "second")
	if got, _, err := h.get(second); err != nil || got != "second" {
		t.Fatalf("same IP blocked on second phone: %q, %v", got, err)
	}
}

func TestPhoneLimitAcrossIPs(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxStreamsPerPhone: 1})
	host, _ := h.startPhone(t, newKey(t), "ok")
	c, err := h.dialTLS(host)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	other := h.listen(t, "[::1]:0")
	if _, _, err := other.get(host); err == nil {
		t.Fatal("second IP bypassed the phone-wide limit")
	}
}

func TestForwardIdleTimeoutReleasesSlot(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxStreamsPerPhone: 1, IdleTimeout: 300 * time.Millisecond})
	host, _ := h.startPhone(t, newKey(t), "ok")
	c, err := h.dialTLS(host)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	expectClosed(t, c, 2*time.Second)
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		if got, _, err := h.get(host); err == nil && got == "ok" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("idle stream kept the only slot")
}
