package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func usb(t *testing.T, app *App, body map[string]string) (int, map[string]any) {
	t.Helper()
	ctl := newControlServer(t, app)
	raw, _ := json.Marshal(body)
	return control(t, ctl, "secret", "POST", "/control/usb-approval", string(raw))
}

func TestUsbApprovalApprovesTheOneRequestAfterArm(t *testing.T) {
	app, _, srv := newTestApp(t)
	ctl := newControlServer(t, app)
	if status, out := usb(t, app, map[string]string{"action": "arm"}); status != http.StatusOK || out["ok"] != true {
		t.Fatalf("arm: status %d body %v", status, out)
	} else if out["expires_in_ms"] != float64(30*time.Minute/time.Millisecond) {
		// Adding a connector in a web app (Muse and others) can take longer than 10 minutes.
		t.Fatalf("arm lasts %v ms, want 30 minutes", out["expires_in_ms"])
	}
	client := registerClient(t, srv, testRedirect)
	waitID, _ := askPhone(t, srv.URL, client)
	status, pending := usb(t, app, map[string]string{"action": "pending"})
	if status != http.StatusOK || pending["ref"] == nil || pending["client_name"] != "Test Client" {
		t.Fatalf("pending: status %d body %v", status, pending)
	}
	if strings.Contains(mustJSON(pending), waitID) {
		t.Fatal("pending leaks the browser's wait id")
	}
	status, out := usb(t, app, map[string]string{"action": "approve", "ref": pending["ref"].(string), "client_name": "Test Client"})
	if status != http.StatusOK || out["approved"] != true {
		t.Fatalf("approve: status %d body %v", status, out)
	}
	if pendingOnPhone(t, ctl) != nil {
		t.Fatal("an approved request is still shown on the phone")
	}
	resp, _ := getWait(t, srv.URL, waitID)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("wait after USB approval: status %d, want 302", resp.StatusCode)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if code, body := exchange(t, srv, url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"code_verifier": {testVerifier}, "client_id": {client}, "redirect_uri": {testRedirect}}); code != http.StatusOK {
		t.Fatalf("token exchange: status %d body %v", code, body)
	}
	// One arm approves one request.
	client2 := registerClient(t, srv, testRedirect)
	askPhone(t, srv.URL, client2)
	_, p2 := usb(t, app, map[string]string{"action": "pending"})
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p2), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("a used arm approved a second request")
	}
}

func refOf(p map[string]any) string {
	s, _ := p["ref"].(string)
	return s
}

func TestUsbApprovalRefused(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string
	}{
		{"no pending request", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			app.mu.Lock()
			app.phoneApproval = nil
			app.mu.Unlock()
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"wrong ref", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			return map[string]string{"action": "approve", "ref": ref + "x", "client_name": "Test Client"}
		}},
		{"wrong client name", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Someone Else"}
		}},
		{"request expired", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			clock.t = clock.t.Add(phoneApprovalTTL + time.Second)
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"arm expired", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			app.mu.Lock()
			app.usbArmedUntil = clock.t
			app.mu.Unlock()
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"window closed", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			app.pairingCode = func() (string, error) { return "", errors.New("closed") }
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"paused", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			app.setPaused(true)
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"revoked all", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			app.revokeAll()
			return map[string]string{"action": "approve", "ref": ref, "client_name": "Test Client"}
		}},
		{"missing ref", func(t *testing.T, app *App, clock *fakeClock, ref string) map[string]string {
			return map[string]string{"action": "approve", "client_name": "Test Client"}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			app, clock, srv := newTestApp(t)
			usb(t, app, map[string]string{"action": "arm"})
			client := registerClient(t, srv, testRedirect)
			waitID, _ := askPhone(t, srv.URL, client)
			_, p := usb(t, app, map[string]string{"action": "pending"})
			status, out := usb(t, app, c.run(t, app, clock, refOf(p)))
			if status == http.StatusOK || out["approved"] == true {
				t.Fatalf("approved: status %d body %v", status, out)
			}
			if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
				t.Fatal("a refused USB approval issued a code")
			}
		})
	}
}

// A request that was already waiting before the cable armed approval is not
// the one the person at the computer asked for.
func TestUsbApprovalIgnoresARequestFromBeforeTheArm(t *testing.T) {
	app, clock, srv := newTestApp(t)
	client := registerClient(t, srv, testRedirect)
	waitID, _ := askPhone(t, srv.URL, client)
	clock.t = clock.t.Add(time.Second)
	usb(t, app, map[string]string{"action": "arm"})
	_, p := usb(t, app, map[string]string{"action": "pending"})
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("a request from before the arm was approved")
	}
	if resp, _ := getWait(t, srv.URL, waitID); resp.StatusCode == http.StatusFound {
		t.Fatal("a request from before the arm got a code")
	}
}

func TestUsbApprovalWithoutArmIsRefused(t *testing.T) {
	app, _, srv := newTestApp(t)
	client := registerClient(t, srv, testRedirect)
	askPhone(t, srv.URL, client)
	_, p := usb(t, app, map[string]string{"action": "pending"})
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("approved without an arm")
	}
}

func TestUsbApprovalArmRefusedWhilePaused(t *testing.T) {
	app, _, _ := newTestApp(t)
	app.setPaused(true)
	if status, _ := usb(t, app, map[string]string{"action": "arm"}); status == http.StatusOK {
		t.Fatal("armed while paused")
	}
}

// Remote callers never reach the endpoint: it is on the sealed loopback
// control API only, and no MCP tool or public route names it.
func TestUsbApprovalIsNotReachableRemotely(t *testing.T) {
	app, _, srv := newTestApp(t)
	for _, method := range []string{"GET", "POST"} {
		req, _ := http.NewRequest(method, srv.URL+"/control/usb-approval", strings.NewReader(`{"action":"arm"}`))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("public %s /control/usb-approval answered 200", method)
		}
	}
	// Without the local secret the control link refuses it too.
	ctl := newControlServer(t, app)
	if status, _ := control(t, ctl, "wrong-secret", "POST", "/control/usb-approval", `{"action":"arm"}`); status == http.StatusOK {
		t.Fatal("control link accepted a wrong secret")
	}
	app.mu.Lock()
	armed := !app.usbArmedUntil.IsZero()
	app.mu.Unlock()
	if armed {
		t.Fatal("a remote call armed USB approval")
	}
	for _, tool := range mcpToolNames() {
		if strings.Contains(tool, "usb") || strings.Contains(tool, "approv") || strings.Contains(tool, "shell") {
			t.Fatalf("MCP tool %q could reach approval", tool)
		}
	}
}

func mcpToolNames() []string {
	var names []string
	for _, t := range mcpTools {
		if n, ok := t["name"].(string); ok {
			names = append(names, n)
		}
	}
	return names
}

// Pause ends the arm: resuming does not bring it back.
func TestUsbApprovalPauseEndsTheArm(t *testing.T) {
	app, _, srv := newTestApp(t)
	usb(t, app, map[string]string{"action": "arm"})
	app.setPaused(true)
	app.setPaused(false)
	client := registerClient(t, srv, testRedirect)
	askPhone(t, srv.URL, client)
	_, p := usb(t, app, map[string]string{"action": "pending"})
	if p["armed"] == true {
		t.Fatal("still armed after Pause")
	}
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("approved with an arm from before Pause")
	}
}

// secondphone approve --off ends an arm early, also while paused.
func TestUsbApprovalDisarm(t *testing.T) {
	app, _, srv := newTestApp(t)
	if status, _ := usb(t, app, map[string]string{"action": "arm"}); status != http.StatusOK {
		t.Fatal("arm refused")
	}
	app.setPaused(true)
	if status, out := usb(t, app, map[string]string{"action": "disarm"}); status != http.StatusOK || out["ok"] != true {
		t.Fatalf("disarm while paused: %d %v", status, out)
	}
	app.setPaused(false)
	client := registerClient(t, srv, testRedirect)
	askPhone(t, srv.URL, client)
	_, p := usb(t, app, map[string]string{"action": "pending"})
	if p["armed"] != false {
		t.Fatalf("still armed after disarm: %v", p)
	}
	if status, _ := usb(t, app, map[string]string{"action": "approve", "ref": refOf(p), "client_name": "Test Client"}); status == http.StatusOK {
		t.Fatal("approved after disarm")
	}
}
