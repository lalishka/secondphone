package relay_test

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/client"
	"github.com/sweetheart-dev/secondphone/relay/server"
)

// These tests replay a deploy: systemd holds the listening socket, the old
// relay drains and exits, the new one starts on the same socket.

// dup gives a relay its own descriptor for the shared socket, as systemd
// passes one to each process it starts. Closing it leaves the socket open.
func dup(t *testing.T, ln net.Listener) net.Listener {
	t.Helper()
	f, err := ln.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := net.FileListener(f)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func newRelay(t *testing.T, ca *testCA, wait time.Duration) *server.Server {
	return server.New(server.Config{
		Domain: domain, ControlHost: control, PhoneWait: wait, Logf: quietAfter(t),
		// The load below stands for many clients but comes from one address.
		MaxStreamsPerIP: 64,
		TLS:             &tls.Config{Certificates: []tls.Certificate{ca.leaf(t, control), ca.leaf(t, domain)}},
	})
}

// phoneHandler answers /slow after a second and keeps /stream open like GET /mcp.
func phoneHandler(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/slow":
		time.Sleep(time.Second)
		io.WriteString(w, "slow")
	case "/stream":
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	default:
		io.WriteString(w, "ok")
	}
}

func servePhone(t *testing.T, ca *testCA, l *client.Listener, host string) {
	cfg := &tls.Config{Certificates: []tls.Certificate{ca.leaf(t, host)}}
	go http.Serve(tls.NewListener(l, cfg), http.HandlerFunc(phoneHandler))
}

func connectPhone(t *testing.T, ca *testCA, addr string) (string, *client.Listener) {
	t.Helper()
	l, err := client.Listen(client.Options{RelayAddr: addr, ControlHost: control, Key: newKey(t), TLS: &tls.Config{RootCAs: ca.pool}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	host, err := l.WaitOnline(ctx)
	if err != nil {
		t.Fatal(err)
	}
	servePhone(t, ca, l, host)
	return host, l
}

// fresh opens a new connection for every request, as a client does after a reset.
func fresh(ca *testCA, addr string, timeout time.Duration) *http.Client {
	tr := &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{RootCAs: ca.pool},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		},
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

func TestShutdownLetsCallInFlightFinish(t *testing.T) {
	ca := newCA(t)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	srv := newRelay(t, ca, 0)
	go srv.Serve(ln)
	host, _ := connectPhone(t, ca, ln.Addr().String())
	got := make(chan error, 1)
	go func() {
		resp, err := fresh(ca, ln.Addr().String(), 5*time.Second).Get("https://" + host + "/slow")
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			resp.Body.Close()
		}
		got <- err
	}()
	time.Sleep(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	srv.Shutdown(ctx)
	if err := <-got; err != nil {
		t.Fatalf("call in flight failed: %v", err)
	}
	if d := time.Since(start); d < 500*time.Millisecond || d > 3*time.Second {
		t.Fatalf("shutdown took %v, want it to wait for the call and no longer", d)
	}
	if srv.Online(hostID(host)) {
		t.Fatal("phone still online after shutdown")
	}
}

func TestShutdownDoesNotWaitForIdleEventStream(t *testing.T) {
	ca := newCA(t)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	srv := newRelay(t, ca, 0)
	go srv.Serve(ln)
	host, _ := connectPhone(t, ca, ln.Addr().String())
	resp, err := fresh(ca, ln.Addr().String(), 0).Get("https://" + host + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 16)
	if _, err := resp.Body.Read(buf); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	srv.Shutdown(ctx)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("shutdown waited %v for an idle event stream", d)
	}
}

func TestRestartOnSharedSocketLosesNoCall(t *testing.T) {
	ca := newCA(t)
	sock, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sock.Close()
	addr := sock.Addr().String()
	old := newRelay(t, ca, 10*time.Second)
	go old.Serve(dup(t, sock))
	host, _ := connectPhone(t, ca, addr)

	var failed, ok atomic.Int32
	var maxLatency atomic.Int64
	call := func(path string) {
		start := time.Now()
		resp, err := fresh(ca, addr, 20*time.Second).Get("https://" + host + path)
		if err == nil {
			_, err = io.ReadAll(resp.Body)
			resp.Body.Close()
		}
		if err != nil {
			failed.Add(1)
			t.Logf("%s failed after %v: %v", path, time.Since(start), err)
			return
		}
		ok.Add(1)
		if d := int64(time.Since(start)); d > maxLatency.Load() {
			maxLatency.Store(d)
		}
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
			wg.Add(1)
			go func() { defer wg.Done(); call("/fast") }()
		}
	}()
	time.Sleep(300 * time.Millisecond)
	wg.Add(1)
	go func() { defer wg.Done(); call("/slow") }() // in flight across the restart
	time.Sleep(200 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	old.Shutdown(ctx)
	cancel()
	next := newRelay(t, ca, 10*time.Second)
	go next.Serve(dup(t, sock))
	t.Cleanup(func() { c, cl := context.WithTimeout(context.Background(), time.Second); next.Shutdown(c); cl() })

	time.Sleep(3 * time.Second)
	close(stop)
	wg.Wait()
	t.Logf("calls ok=%d failed=%d max latency=%v", ok.Load(), failed.Load(), time.Duration(maxLatency.Load()))
	if failed.Load() != 0 {
		t.Fatalf("%d calls failed across the restart", failed.Load())
	}
}

func TestUnknownPhoneIsNotHeldAfterStartup(t *testing.T) {
	ca := newCA(t)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	srv := server.New(server.Config{
		Domain: domain, ControlHost: control, PhoneWait: 5 * time.Second, StartGrace: time.Nanosecond, Logf: quietAfter(t),
		TLS: &tls.Config{Certificates: []tls.Certificate{ca.leaf(t, control)}},
	})
	go srv.Serve(ln)
	time.Sleep(10 * time.Millisecond)
	start := time.Now()
	if _, err := fresh(ca, ln.Addr().String(), 5*time.Second).Get("https://zzzzzzzzzzzzzzzzzzzzzzzzzz." + domain + "/"); err == nil {
		t.Fatal("unknown phone answered")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("unknown phone held for %v", d)
	}
}

func hostID(host string) string { return host[:26] }

func TestShutdownServesConnectionAcceptedBeforeIt(t *testing.T) {
	ca := newCA(t)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	srv := newRelay(t, ca, 0)
	go srv.Serve(ln)
	host, _ := connectPhone(t, ca, ln.Addr().String())
	raw, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // accepted, ClientHello not sent yet
	done := make(chan struct{})
	start := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	tc := tls.Client(raw, &tls.Config{RootCAs: ca.pool, ServerName: host})
	defer tc.Close()
	req, _ := http.NewRequest("GET", "https://"+host+"/fast", nil)
	if err := req.Write(tc); err != nil {
		t.Fatalf("request: %v", err)
	}
	b := make([]byte, 64)
	if _, err := tc.Read(b); err != nil {
		t.Fatalf("connection accepted before shutdown was dropped: %v", err)
	}
	<-done
	// The phone's own tunnel (control host, under the same domain) must not count as a call.
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("shutdown took %v", d)
	}
}
