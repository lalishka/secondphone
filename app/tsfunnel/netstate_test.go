package main

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestControlNetworkEndpoint(t *testing.T) {
	app, clock, _ := newTestApp(t)
	ctl := newControlServer(t, app)

	rebindErr := error(nil)
	rebinds := 0
	app.net.setRebind(func(context.Context) error {
		rebinds++
		return rebindErr
	})

	status, out := control(t, ctl, "secret", "POST", "/control/network",
		`{"ifaces":"wlan0=192.168.1.44/24","default_iface":"wlan0","dns":"164.124.101.2;2001:4860:4860::8888","online":true,"reason":"wifi"}`)
	if status != http.StatusOK || out["ok"] != true || out["rebound"] != true || out["online"] != true || rebinds != 1 {
		t.Fatalf("network online: status=%d body=%v rebinds=%d", status, out, rebinds)
	}
	if gotDNS := androidDNS.currentSystemDNS(); len(gotDNS) != 2 || gotDNS[0] != "164.124.101.2:53" {
		t.Fatalf("control/network did not update system DNS: %v", gotDNS)
	}

	// Offline skips rebind and marks host offline.
	status, out = control(t, ctl, "secret", "POST", "/control/network", `{"online":false,"reason":"lost"}`)
	if status != http.StatusOK || out["ok"] != true || out["rebound"] != false || out["online"] != false || app.net.isOnline() {
		t.Fatalf("network offline: status=%d body=%v online=%v", status, out, app.net.isOnline())
	}

	// Rebind errors surface as 502 while preserving the updated online state.
	clock.t = clock.t.Add(rebindCooldown + time.Second)
	rebindErr = errors.New("boom")
	status, out = control(t, ctl, "secret", "POST", "/control/network", `{"ifaces":"rmnet0=10.1.2.3/32","online":true}`)
	if status != http.StatusBadGateway || out["ok"] != false || out["rebound"] != true || !app.net.isOnline() {
		t.Fatalf("network rebind failure: status=%d body=%v", status, out)
	}

	// Malformed JSON is rejected with 400.
	if status, _ := control(t, ctl, "secret", "POST", "/control/network", "{bad"); status != http.StatusBadRequest {
		t.Fatalf("bad json: status=%d, want 400", status)
	}
}
