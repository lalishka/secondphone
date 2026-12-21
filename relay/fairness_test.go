package relay_test

import (
	"crypto/tls"
	"testing"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/server"
)

// F6: a few addresses holding every stream of a phone must not lock its owner
// out. A newcomer takes the slot of the address that holds the most.
func TestBusiestIPGivesWayToNewcomer(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxStreamsPerPhone: 4, MaxStreamsPerIP: 4})
	host, _ := h.startPhone(t, newKey(t), "ok")
	var held []*tls.Conn
	for range 4 {
		c, err := h.dialTLS(host)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		held = append(held, c)
	}
	other := h.listen(t, "[::1]:0")
	if got, _, err := other.get(host); err != nil || got != "ok" {
		t.Fatalf("newcomer locked out by one busy IP: %q, %v", got, err)
	}
	closed := 0
	for _, c := range held {
		c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); err != nil {
			if e, ok := err.(interface{ Timeout() bool }); !ok || !e.Timeout() {
				closed++
			}
		}
	}
	if closed == 0 {
		t.Fatal("no stream of the busy IP was closed")
	}
}

// Two addresses with one stream each: neither is the busiest, so the phone
// is full and the third is refused rather than evicting a peer.
func TestEqualShareIsNotEvicted(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxStreamsPerPhone: 1})
	host, _ := h.startPhone(t, newKey(t), "ok")
	c, err := h.dialTLS(host)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, _, err := h.get(host); err == nil {
		t.Fatal("same IP took a second slot of a full phone")
	}
}

// F-06: public connections filling the relay must not keep phones from
// opening their tunnels: tunnels have room of their own.
func TestTunnelsHaveRoomWhenPublicConnectionsFillTheRelay(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxConnections: 2, MaxConnectionsPerIP: 100})
	h.tcp(t)
	h.tcp(t)
	// A further public connection is refused...
	expectClosed(t, h.tcp(t), 3*time.Second)
	// ...but a phone still gets its tunnel.
	other := h.listen(t, "[::1]:0")
	if _, w := other.register(t, newKey(t)); w.Error != "" {
		t.Fatalf("tunnel refused while public connections fill the relay: %s", w.Error)
	}
}
