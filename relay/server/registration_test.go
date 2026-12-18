package server

import (
	"net/netip"
	"testing"
	"time"
)

func TestRegistrationRollingHour(t *testing.T) {
	var r registrations
	now := time.Now()
	ip := netip.MustParseAddr("192.0.2.1")
	if !r.allow(ip, "a", 2, now) || !r.allow(ip, "b", 2, now.Add(30*time.Minute)) {
		t.Fatal("early refusal")
	}
	if r.allow(ip, "c", 2, now.Add(time.Hour-time.Second)) {
		t.Fatal("expired too early")
	}
	if !r.allow(ip, "c", 2, now.Add(time.Hour)) || r.allow(ip, "d", 2, now.Add(time.Hour)) {
		t.Fatal("must expire only the oldest key")
	}
	other := netip.MustParseAddr("192.0.2.2")
	r.allow(other, "x", 2, now.Add(2*time.Hour))
	if len(r.byIP) != 1 {
		t.Fatal("expired IP retained")
	}
}
