package main

import (
	"net/http"
	"testing"
)

func TestControlNetworkEndpoint(t *testing.T) {
	app, _, _ := newTestApp(t)
	ctl := newControlServer(t, app)

	// A new network and its DNS wake a certificate request that waits.
	status, out := control(t, ctl, "secret", "POST", "/control/network",
		`{"ifaces":"wlan0=192.168.1.44/24","default_iface":"wlan0","dns":"164.124.101.2;2001:4860:4860::8888","online":true,"reason":"wifi"}`)
	if status != http.StatusOK || out["ok"] != true || out["online"] != true {
		t.Fatalf("network online: status=%d body=%v", status, out)
	}
	if gotDNS := androidDNS.currentSystemDNS(); len(gotDNS) != 2 || gotDNS[0] != "164.124.101.2:53" {
		t.Fatalf("control/network did not update system DNS: %v", gotDNS)
	}
	select {
	case <-app.net.certWakeCh():
	default:
		t.Fatal("a new network must wake a waiting certificate request")
	}

	// Offline wakes nothing; coming back does.
	if status, out = control(t, ctl, "secret", "POST", "/control/network", `{"online":false,"reason":"lost"}`); status != http.StatusOK || out["online"] != false {
		t.Fatalf("network offline: status=%d body=%v", status, out)
	}
	select {
	case <-app.net.certWakeCh():
		t.Fatal("no network: nothing to retry with")
	default:
	}
	control(t, ctl, "secret", "POST", "/control/network", `{"online":true}`)
	select {
	case <-app.net.certWakeCh():
	default:
		t.Fatal("coming back online must wake a waiting certificate request")
	}

	if status, _ := control(t, ctl, "secret", "POST", "/control/network", "{bad"); status != http.StatusBadRequest {
		t.Fatalf("bad json: status=%d, want 400", status)
	}
}
