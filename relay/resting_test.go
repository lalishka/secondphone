package relay_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sweetheart-dev/secondphone/relay/server"
)

const resting = 400 * time.Millisecond

// aiClient is one AI: it keeps its connection between calls and opens another
// when that one is gone. It does not repeat a call that failed.
type aiClient struct {
	http  *http.Client
	host  string
	dials atomic.Int32
}

func (h *harness) ai(host string) *aiClient {
	c := &aiClient{host: host}
	c.http = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		c.dials.Add(1)
		conn, err := h.dialTLS(host)
		if err != nil {
			return nil, err
		}
		return conn, conn.HandshakeContext(ctx)
	}}}
	return c
}

func (c *aiClient) send(path string, body io.Reader) error {
	resp, err := c.http.Post("https://"+c.host+path, "application/json", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}

func (c *aiClient) call() error { return c.send("/mcp", strings.NewReader("{}")) }

func (h *harness) ais(t *testing.T, host string, n int) []*aiClient {
	t.Helper()
	var all []*aiClient
	for i := range n {
		all = append(all, h.ai(host))
		if err := all[i].call(); err != nil {
			t.Fatalf("client %d of %d: %v", i+1, n, err)
		}
	}
	return all
}

// slowPhone answers /mcp at once, /wait when the test says so, and /stream
// in pieces until then.
func (h *harness) slowPhone(t *testing.T) (host string, answer func()) {
	done := make(chan struct{})
	host, _ = h.startPhoneWith(t, newKey(t), func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		switch r.URL.Path {
		case "/wait":
			<-done
		case "/stream":
			for {
				io.WriteString(w, "data: x\n\n")
				_ = http.NewResponseController(w).Flush()
				select {
				case <-done:
					return
				case <-time.After(resting / 8):
				}
			}
		}
		io.WriteString(w, "ok")
	})
	return host, func() { close(done) }
}

// With the real limits: whoever was refused, or lost its connection while it
// rested, is back with its next call as long as any connection rests.
func TestNextCallGetsBackIn(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxConnectionsPerIP: 200, RestingAfter: resting})
	host, _ := h.startPhone(t, newKey(t), "ok")
	clients := h.ais(t, host, server.DefaultMaxStreamsPerIP)
	// Everything was used just now, so nothing makes room.
	late := h.ai(host)
	if late.call() == nil {
		t.Fatal("a connection that was just used was closed for a new one")
	}
	time.Sleep(resting + 100*time.Millisecond)
	if err := late.call(); err != nil {
		t.Fatalf("the refused client's next call: %v", err)
	}
	// Another address fills the phone, and takes one more from the busiest.
	other := h.listen(t, "[::1]:0")
	clients = append(clients, late)
	others := other.ais(t, host, server.DefaultMaxStreamsPerPhone-server.DefaultMaxStreamsPerIP+1)
	time.Sleep(resting + 100*time.Millisecond)
	again := 0
	for i, c := range clients {
		before := c.dials.Load()
		if err := c.call(); err != nil {
			t.Fatalf("client %d's next call: %v", i+1, err)
		}
		again += int(c.dials.Load() - before)
		time.Sleep(5 * time.Millisecond) // the one that made room hears of it
	}
	if again == 0 {
		t.Fatal("no client had lost its connection: this shows nothing")
	}
	for i, c := range others {
		if err := c.call(); err != nil || c.dials.Load() != 1 {
			t.Fatalf("client %d of the other address: %v, %d connections", i+1, err, c.dials.Load())
		}
	}
}

// Calls that take long, answers that come in pieces and files on their way
// are not resting, however many connections someone opens.
func TestWorkingConnectionsAreNotClosedForNewOnes(t *testing.T) {
	const most = 6
	h := startRelayWith(t, server.Config{MaxStreamsPerIP: most, MaxConnectionsPerIP: 200, RestingAfter: resting})
	host, answer := h.slowPhone(t)
	file, sending := io.Pipe()
	stop := make(chan struct{})
	go func() {
		defer sending.Close()
		for {
			select {
			case <-stop:
				return
			case <-time.After(resting / 8):
				_, _ = sending.Write([]byte("bytes"))
			}
		}
	}()
	results := make(chan error, most)
	work := func(path string, body io.Reader) {
		go func() { results <- h.ai(host).send(path, body) }()
	}
	work("/wait", strings.NewReader("{}")) // the first thing on a new connection
	work("/stream", strings.NewReader("{}"))
	work("/file", file)
	used := h.ai(host) // a long call on a connection that was used before
	if err := used.call(); err != nil {
		t.Fatal(err)
	}
	go func() { results <- used.send("/wait", strings.NewReader("{}")) }()
	h.ais(t, host, 2)
	time.Sleep(3 * resting)
	// Two rest. New clients take turns on those, and only on those.
	for i := range 4 {
		if err := h.ai(host).call(); err != nil {
			t.Fatalf("new client %d: %v", i+1, err)
		}
		if i%2 == 1 {
			time.Sleep(resting + 100*time.Millisecond)
		}
	}
	// With those at work too there is no room, and nobody is cut off for it.
	for range 2 {
		work("/wait", strings.NewReader("{}"))
	}
	time.Sleep(2 * resting)
	if h.ai(host).call() == nil {
		t.Fatal("a working connection was closed for a new one")
	}
	close(stop)
	answer()
	for range most {
		if err := <-results; err != nil {
			t.Errorf("work was cut off: %v", err)
		}
	}
}

// An address that keeps opening connections only replaces its own.
func TestOpeningManyTakesNothingFromOthers(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxStreamsPerPhone: 8, MaxStreamsPerIP: 6, MaxConnectionsPerIP: 200, RestingAfter: resting})
	host, _ := h.startPhone(t, newKey(t), "ok")
	other := h.listen(t, "[::1]:0")
	owner := other.ais(t, host, 4)
	greedy := h.ais(t, host, 4)
	time.Sleep(resting + 100*time.Millisecond)
	for range 30 {
		_ = h.ai(host).call()
	}
	if greedy[0].call() == nil && greedy[0].dials.Load() == 1 {
		t.Fatal("the many connections did not replace the address's own: this shows nothing")
	}
	for i, c := range owner {
		if err := c.call(); err != nil || c.dials.Load() != 1 {
			t.Fatalf("connection %d of the other address: %v, opened %d times", i+1, err, c.dials.Load())
		}
	}
}

// A full phone makes room for another address too. What goes is a connection
// that rests, not the call that has waited longest for its answer.
func TestNewAddressTakesARestingConnectionFirst(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxStreamsPerPhone: 8, MaxStreamsPerIP: 6, MaxConnectionsPerIP: 200, RestingAfter: resting})
	host, answer := h.slowPhone(t)
	waiting := make(chan error, 1)
	go func() { waiting <- h.ai(host).send("/wait", strings.NewReader("{}")) }()
	time.Sleep(resting / 4) // it is the one that has been quiet longest
	h.ais(t, host, 5)
	other := h.listen(t, "[::1]:0")
	other.ais(t, host, 3) // the third needs a place
	select {
	case err := <-waiting:
		t.Fatalf("a call that waited for its answer was cut off: %v", err)
	case <-time.After(resting / 2):
	}
	answer()
	if err := <-waiting; err != nil {
		t.Fatal(err)
	}
}

// With nothing resting, a new address still gets in: no one address can keep
// an owner out by holding calls open.
func TestNewAddressGetsInWhenNothingRests(t *testing.T) {
	h := startRelayWith(t, server.Config{MaxStreamsPerPhone: 4, MaxStreamsPerIP: 4, MaxConnectionsPerIP: 200, RestingAfter: resting})
	host, answer := h.slowPhone(t)
	defer answer()
	for range 4 {
		go func() { _ = h.ai(host).send("/wait", strings.NewReader("{}")) }()
	}
	time.Sleep(resting / 2)
	other := h.listen(t, "[::1]:0")
	if err := other.ai(host).call(); err != nil {
		t.Fatalf("a newcomer was locked out: %v", err)
	}
}
