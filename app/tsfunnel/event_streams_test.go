package main

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// openTestStream opens GET /mcp and waits for the first comment, so the stream is
// registered on the phone when it returns.
func openTestStream(t *testing.T, url, token string) (*http.Response, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ": connected") {
		cancel()
		t.Fatalf("first line %q, err %v", line, err)
	}
	return resp, cancel
}

// ended reports whether the phone closed the stream within a second.
func ended(resp *http.Response) bool {
	done := make(chan struct{})
	go func() {
		buf := make([]byte, 64)
		for {
			if _, err := resp.Body.Read(buf); err != nil {
				close(done)
				return
			}
		}
	}()
	select {
	case <-done:
		return true
	case <-time.After(time.Second):
		return false
	}
}

// A client that opens a new event stream every few seconds and never closes
// the old ones used up every public connection on sp1 (2026-12-21): the relay
// still saw the phone, but no new connection got a TLS handshake. Each client
// keeps only its newest streams, and all clients together stay far below the
// connection limit.
func TestEventStreamsAreBoundedPerClient(t *testing.T) {
	_, _, srv := newTestApp(t)
	token, _ := issueToken(t, srv, registerClient(t, srv, testRedirect))

	var opened []*http.Response
	for range maxStreamsPerClient + 1 {
		resp, cancel := openTestStream(t, srv.URL, token)
		t.Cleanup(cancel)
		opened = append(opened, resp)
	}
	if !ended(opened[0]) {
		t.Fatal("the oldest stream of the client was not closed")
	}
	for i, resp := range opened[1:] {
		if ended(resp) {
			t.Fatalf("stream %d of the newest %d was closed", i+1, maxStreamsPerClient)
		}
	}
}

func TestEventStreamsAreBoundedInTotal(t *testing.T) {
	if maxEventStreams*2 > maxPublicConns {
		t.Fatalf("event streams (%d) may take more than half the public connections (%d)", maxEventStreams, maxPublicConns)
	}
	r := newStreamRegistry()
	var closed []int
	for i := range maxEventStreams + 1 {
		i := i
		r.add("client-"+string(rune('a'+i%26))+string(rune('a'+i/26)), func() { closed = append(closed, i) })
	}
	if len(closed) != 1 || closed[0] != 0 {
		t.Fatalf("over the total, the oldest stream should close, closed %v", closed)
	}
}
