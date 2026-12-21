package relay_test

import (
	"crypto/ed25519"
	"crypto/tls"
	"net"
	"testing"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
	"github.com/sweetheart-dev/secondphone/relay/server"
)

// Register once without the production client's automatic reconnect loop.
func (h *harness) register(t *testing.T, key ed25519.PrivateKey) (*tls.Conn, proto.Welcome) {
	t.Helper()
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp", h.relayAddr,
		&tls.Config{RootCAs: h.ca.pool, ServerName: control, NextProtos: []string{proto.TunnelALPN}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(2 * time.Second))
	pub := key.Public().(ed25519.PublicKey)
	if err := proto.WriteMsg(c, proto.Hello{V: proto.Version, Pub: pub}); err != nil {
		t.Fatal(err)
	}
	var ch proto.Challenge
	if err := proto.ReadMsg(c, &ch); err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(key, proto.SignedMessage(ch.Nonce, control))
	if err := proto.WriteMsg(c, proto.Proof{Sig: sig}); err != nil {
		t.Fatal(err)
	}
	var w proto.Welcome
	if err := proto.ReadMsg(c, &w); err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Time{})
	if w.Error == "" && w.Host != proto.DeviceID(pub)+"."+domain {
		t.Fatalf("unexpected welcome: %+v", w)
	}
	return c, w
}

func TestPhoneInitiatedStreamClosesSession(t *testing.T) {
	h := startRelay(t)
	c, w := h.register(t, newKey(t))
	if w.Error != "" {
		t.Fatal(w.Error)
	}
	sess, err := yamux.Server(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	_, err = sess.OpenStream()
	select {
	case <-sess.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatalf("session survived a phone-initiated stream (open error %v)", err)
	}
}

func TestRegistrationRateCountsDistinctKeysPerIP(t *testing.T) {
	h := startRelay(t)
	first := newKey(t)
	c, w := h.register(t, first)
	if w.Error != "" {
		t.Fatal(w.Error)
	}
	c.Close()
	for range 9 {
		c, w := h.register(t, newKey(t))
		if w.Error != "" {
			t.Fatal(w.Error)
		}
		c.Close()
	}
	extra := newKey(t)
	if _, w := h.register(t, extra); w.Error == "" || w.Host != "" {
		t.Errorf("eleventh key accepted: %+v", w)
	}
	if _, w := h.register(t, first); w.Error != "" {
		t.Fatalf("reconnect consumed another registration: %s", w.Error)
	}
	other := h.listen(t, "[::1]:0")
	if _, w := other.register(t, extra); w.Error != "" {
		t.Fatalf("independent IP blocked: %s", w.Error)
	}
}

func TestPhoneLimitAllowsReplacementAndReleasesOnClose(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxPhones: 1, RegistrationsPerIPHour: 2})
	first, next := newKey(t), newKey(t)
	c, w := h.register(t, first)
	if w.Error != "" {
		t.Fatal(w.Error)
	}
	if _, w := h.register(t, newKey(t)); w.Error == "" || w.Host != "" {
		t.Fatalf("second phone accepted at capacity: %+v", w)
	}
	replacement, w := h.register(t, first)
	if w.Error != "" {
		t.Fatalf("same key blocked at capacity: %s", w.Error)
	}
	expectClosed(t, c, 2*time.Second)
	replacement.Close()
	id := proto.DeviceID(first.Public().(ed25519.PublicKey))
	for end := time.Now().Add(2 * time.Second); h.srv.Online(id) && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if _, w := h.register(t, next); w.Error != "" {
		t.Fatalf("phone capacity not released or refused key charged: %s", w.Error)
	}
}

// F7: when strangers fill the relay with new keys, a phone that was online
// before still gets back in.
func TestKnownPhoneReconnectsWhenNewKeysFillTheRelay(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxPhones: 10, RegistrationsPerIPHour: 100, StartGrace: time.Nanosecond})
	first := newKey(t)
	c, w := h.register(t, first)
	if w.Error != "" {
		t.Fatal(w.Error)
	}
	c.Close()
	id := proto.DeviceID(first.Public().(ed25519.PublicKey))
	for end := time.Now().Add(2 * time.Second); h.srv.Online(id) && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	for i := range 9 {
		if _, w := h.register(t, newKey(t)); w.Error != "" {
			t.Fatalf("new key %d refused early: %s", i, w.Error)
		}
	}
	if _, w := h.register(t, newKey(t)); w.Error == "" {
		t.Fatal("a new key took the room kept for known phones")
	}
	if _, w := h.register(t, first); w.Error != "" {
		t.Fatalf("known phone refused: %s", w.Error)
	}
}

// F7: new keys are limited relay-wide, whatever addresses they come from.
func TestNewKeysAreRateLimitedRelayWide(t *testing.T) {
	h := startRelayWith(t, server.Config{NewKeysPerHour: 2, StartGrace: time.Nanosecond})
	time.Sleep(10 * time.Millisecond)
	known := newKey(t)
	if _, w := h.register(t, known); w.Error != "" {
		t.Fatal(w.Error)
	}
	if _, w := h.register(t, newKey(t)); w.Error != "" {
		t.Fatal(w.Error)
	}
	other := h.listen(t, "[::1]:0")
	if _, w := other.register(t, newKey(t)); w.Error == "" {
		t.Fatal("third new key in an hour accepted from another IP")
	}
	if _, w := other.register(t, known); w.Error != "" {
		t.Fatalf("known key charged against the new-key limit: %s", w.Error)
	}
}
