package server

import (
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"
)

// Renewals have a share of their own, so new phones cannot use it up, and a
// phone cannot get into it by asking again and again.
func TestNewPhonesLeaveRoomForRenewals(t *testing.T) {
	d := newCertDesk(&SecondCA{StateDir: t.TempDir(), OrdersPerHour: 4, OrdersPerIPHour: 2, RenewalsPerHour: 2}, "sp.test")
	start := time.Now()
	const day = 24 * time.Hour
	address := 0
	order := func(id string, at time.Time, want string) {
		t.Helper()
		address++
		ip := netip.AddrFrom4([4]byte{192, 0, 2, byte(address)})
		limit, wait, err := d.take(ip, id, at)
		if err != nil || limit != want || (limit != "") != (wait > 0) {
			t.Fatalf("%s: limit %q for %v, %v; want %q", id, limit, wait, err, want)
		}
		if limit == "" {
			if err := d.settle(id, at, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, id := range []string{"a", "b", "c", "d"} {
		order(id, start.Add(time.Duration(i)*time.Second), "")
	}
	later := start.Add(60 * day)
	for i := range 4 {
		order(fmt.Sprint("new", i), later, "")
	}
	order("new4", later, limitOrders)
	order("a", later, "")
	order("b", later, "")
	order("c", later, limitRenewals)
	order("a", later.Add(time.Minute), limitOrders) // it has just renewed: this is no renewal
	order("c", later.Add(time.Hour), "")
	order("d", start.Add(200*day), "") // so long ago that it is new again
	c, err := d.load()
	if err != nil || len(c.Phones) != 1 || len(c.New) != 1 || len(c.Renewals) != 0 {
		t.Fatalf("kept %+v, %v", c, err)
	}
}

// Hours of an outage cost the phone nothing once it is over.
func TestAnOutageDoesNotUseUpThePhonesShare(t *testing.T) {
	d := newCertDesk(&SecondCA{StateDir: t.TempDir()}, "sp.test")
	ip, now := netip.MustParseAddr("192.0.2.1"), time.Now()
	try := func(result error) {
		t.Helper()
		if limit, _, err := d.take(ip, "phone", now); limit != "" || err != nil {
			t.Fatalf("limit %q, %v", limit, err)
		}
		if err := d.settle("phone", now, result); err != nil {
			t.Fatal(err)
		}
	}
	for range 48 {
		try(failure("order", errors.New("connection refused"), false))
		now = now.Add(30 * time.Minute)
	}
	try(nil)
}
