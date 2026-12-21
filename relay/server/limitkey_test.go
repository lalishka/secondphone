package server

import (
	"net/netip"
	"testing"
)

// One IPv6 /64 is one subscriber: counting each address apart would let it
// step around every per-IP limit.
func TestLimitKeyGroupsIPv6By64(t *testing.T) {
	a := limitKey(netip.MustParseAddr("2001:db8:1:2::1"))
	b := limitKey(netip.MustParseAddr("2001:db8:1:2:ffff:ffff:ffff:fffe"))
	if a != b {
		t.Fatalf("same /64 counted apart: %v %v", a, b)
	}
	if c := limitKey(netip.MustParseAddr("2001:db8:1:3::1")); c == a {
		t.Fatal("another /64 counted together")
	}
	v4 := netip.MustParseAddr("192.0.2.7")
	if limitKey(v4) != v4 {
		t.Fatal("IPv4 must stay one address")
	}
	if limitKey(netip.MustParseAddr("::ffff:192.0.2.7")) != v4 {
		t.Fatal("mapped IPv4 must count as IPv4")
	}
}
