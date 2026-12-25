package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
	"github.com/sweetheart-dev/secondphone/relay/server"
)

// behindRelay puts p behind a real relay with its real limits and returns how
// to connect to the phone through it.
func (p *filePhone) behindRelay(t *testing.T) (dial func() (net.Conn, error)) {
	t.Helper()
	root := issue(t, nil, nil, "test ca")
	ca, _ := x509.ParseCertificate(root.Certificate[0])
	caKey := root.PrivateKey.(*ecdsa.PrivateKey)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	const control, domain = "relay.one.test", "one.test"
	srv := server.New(server.Config{Domain: domain, ControlHost: control, AbuseEmail: "a@" + domain, PhoneWait: -1, Logf: func(string, ...any) {},
		TLS: &tls.Config{Certificates: []tls.Certificate{issue(t, ca, caKey, control)}, NextProtos: []string{"http/1.1"}}})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go srv.Serve(ln)
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	host := client.Host(pub, domain)
	l, err := client.Listen(client.Options{RelayAddr: control + ":443", Key: key, TLS: &tls.Config{RootCAs: pool},
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	online, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := l.WaitOnline(online); err != nil {
		t.Fatal(err)
	}
	p.app.publicBase = "https://" + host
	public := publicListener(p.app, l, &tls.Config{Certificates: []tls.Certificate{issue(t, ca, caKey, host)}})
	web := newPublicServer(p.app)
	t.Cleanup(func() { // a request that was cut still writes the day's count
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = web.Shutdown(ctx)
	})
	go func() { _ = web.Serve(public) }()
	return func() (net.Conn, error) {
		c, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", ln.Addr().String(), &tls.Config{RootCAs: pool, ServerName: host})
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { c.Close() })
		_ = c.SetDeadline(time.Now().Add(30 * time.Second))
		return c, nil
	}
}

// One computer may hold 48 connections to a phone at the relay. Those that
// work the phone get all of them: files give theirs up before it comes to that,
// while bytes move and also while the app saves what arrived.
func TestFilesLeaveTheRelaysConnectionsToTheRest(t *testing.T) {
	for _, saving := range []bool{false, true} {
		for files := 1; files <= fileMaxMoving; files++ {
			t.Run(fmt.Sprintf("saving=%v files=%d", saving, files), func(t *testing.T) { filesLeaveRoom(t, saving, files) })
		}
	}
}

func filesLeaveRoom(t *testing.T, saving bool, files int) {
	p := newFilePhone(t)
	dial := p.behindRelay(t)
	content := strings.Repeat("x", 1000)
	first, state := 100, fileMoving
	if saving {
		first, state = 1000, fileSaving
		p.say("file_save", map[string]any{"saved": false}) // still at it
		p.mu.Lock()
		p.seen = func(r bridgeRequest) {
			if r.Action == "file_save" {
				time.Sleep(5 * time.Millisecond)
			}
		}
		p.mu.Unlock()
	}
	status := func(id string) map[string]any { return p.file(map[string]any{"action": "status", "id": id}) }
	put := func(addr string, n int) *bufio.Reader {
		t.Helper()
		u, _ := url.Parse(addr)
		c, err := dial()
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(c, "PUT %s HTTP/1.1\r\nHost: %s\r\nContent-Length: 1000\r\n\r\n%s", u.Path, u.Host, content[:n])
		return bufio.NewReader(c)
	}
	var ids, addrs []string
	for range files {
		id, addr := p.send("a.mp4", content)
		put(addr, first)
		ids, addrs = append(ids, id), append(addrs, addr)
	}
	for _, id := range ids {
		eventually(t, "bytes arrive", func() bool {
			st := status(id)
			return st["state"] == state && st["received"] == float64(first)
		})
	}
	host := hostOnly(p.app.publicBase)
	var held []*bufio.ReadWriter
	ask := func(c *bufio.ReadWriter) error {
		fmt.Fprintf(c, "GET /health HTTP/1.1\r\nHost: %s\r\n\r\n", host)
		_ = c.Flush()
		resp, err := http.ReadResponse(c.Reader, nil)
		if err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}
	for i := range server.DefaultMaxStreamsPerIP {
		c, err := dial()
		if err == nil {
			held = append(held, bufio.NewReadWriter(bufio.NewReader(c), bufio.NewWriter(c)))
			err = ask(held[i])
		}
		if err != nil {
			t.Fatalf("connection %d of %d: %v", i+1, server.DefaultMaxStreamsPerIP, err)
		}
	}
	for i, c := range held {
		if err := ask(c); err != nil {
			t.Fatalf("connection %d was cut: %v", i+1, err)
		}
	}
	for i, id := range ids {
		if !saving { // it waits where it stopped
			if st := status(id); st["state"] != fileInterrupted || st["received"] != float64(100) {
				t.Fatalf("a file that gave way: %v", st)
			}
			continue
		}
		// It is saved all the same, though its command could not hear of it.
		if st := status(id); st["state"] != fileSaving || st["command"] != nil {
			t.Fatalf("a file that is being saved: %v", st)
		}
		if code, _, _ := p.do(http.MethodPut, p.srv.URL+filePrefix+addrs[i][strings.LastIndex(addrs[i], "/")+1:], content); code != 409 {
			t.Fatalf("sent again meanwhile: %d, want 409", code)
		}
	}
	if !saving {
		return
	}
	var saves atomic.Int32
	p.mu.Lock()
	delete(p.answer, "file_save")
	p.seen = func(r bridgeRequest) {
		if r.Action == "file_save" {
			saves.Add(1)
		}
	}
	p.mu.Unlock()
	for i, id := range ids {
		eventually(t, "it is saved", func() bool { return status(id)["state"] == fileSaved })
		// What the command does after ||: the same bytes to the same address.
		if code, _, _ := p.do(http.MethodPut, p.srv.URL+filePrefix+addrs[i][strings.LastIndex(addrs[i], "/")+1:], content); code != 404 {
			t.Fatalf("sent again afterwards: %d, want 404", code)
		}
	}
	if n := saves.Load(); n != int32(files) {
		t.Fatalf("%d files were saved %d times", files, n)
	}
}

// A refused upload does not hold its connection until the client sends the rest.
func TestRefusedUploadLetsGoOfItsConnection(t *testing.T) {
	p := newFilePhone(t)
	c := p.upload(p.srv.URL+filePrefix+strings.Repeat("A", 43), strings.Repeat("x", 100), 1)
	_ = c.SetReadDeadline(time.Now().Add(6 * time.Second))
	if _, err := io.Copy(io.Discard, c); err != nil {
		t.Fatalf("still open: %v", err)
	}
}

// Another network: the door on the old Wi-Fi closes, and the next command is for the new one.
func TestWifiDoorFollowsTheNetwork(t *testing.T) {
	p := newFilePhone(t)
	cert := httptest.NewTLSServer(http.NotFoundHandler())
	defer cert.Close()
	p.app.files.setTLS(hostOnly(p.srv.URL), &tls.Config{Certificates: cert.TLS.Certificates})
	p.say("file_prepare", map[string]any{"sdk": 35, "wifi_ip": "127.0.0.1"})
	id, _ := p.send("a.jpg", "x")
	command := func() string {
		s, _ := p.file(map[string]any{"action": "status", "id": id})["command"].(string)
		return s
	}
	door := func() *wifiDoor {
		p.app.files.mu.Lock()
		defer p.app.files.mu.Unlock()
		return p.app.files.door
	}
	if !strings.Contains(command(), "--resolve") || door() == nil {
		t.Fatal("no door on the Wi-Fi")
	}
	network := p.app.net
	const home = "wlan0=192.168.0.7/24"
	network.applyUpdate(home, "wlan0", "", true, "test")
	command()
	old := door()
	// One more IPv6 address, or one less, is no other network.
	network.applyUpdate(home+";wlan0=2001:db8::7/64", "wlan0", "", true, "test")
	network.applyUpdate("wlan0=2001:db8::8/64;"+home, "wlan0", "", true, "test")
	if old == nil || door() != old {
		t.Fatal("the door closed though the phone is where it was")
	}
	for name, to := range map[string]struct {
		ifaces, iface string
		online        bool
	}{
		"another Wi-Fi": {"wlan0=192.168.1.9/24", "wlan0", true},
		"mobile data":   {"rmnet0=10.0.0.2/30", "rmnet0", true},
		"no network":    {"", "", false},
	} {
		network.applyUpdate(home, "wlan0", "", true, "test")
		command()
		if door() == nil {
			t.Fatalf("%s: no door before", name)
		}
		network.applyUpdate(to.ifaces, to.iface, "", to.online, "test")
		if door() != nil {
			t.Fatalf("%s: the door of the old network is open", name)
		}
	}
	p.say("file_prepare", map[string]any{"sdk": 35, "metered": true})
	if s := command(); strings.Contains(s, "--resolve") || s == "" {
		t.Fatalf("off the Wi-Fi: %q", s)
	}
}
