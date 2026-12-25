package main

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"
)

// Limits for the listener that faces the internet. Everything
// here can be reached without a token, so each request is bounded in size and
// in how long it may take to arrive.
const (
	// maxTokenBody and maxAuthorizeBody are far above any real OAuth request.
	maxTokenBody     = 64 << 10
	maxAuthorizeBody = 64 << 10
	// maxMCPBody bounds one JSON-RPC request or batch. The largest real
	// payload is the text of phone_type.
	maxMCPBody = 1 << 20
	// publicBodyTimeout is how long a request body may take to arrive.
	publicBodyTimeout = 30 * time.Second
	// publicHeaderTimeout is how long the request line and headers may take.
	publicHeaderTimeout = 10 * time.Second
	// publicIdleTimeout closes keep-alive connections nobody is using. It is
	// longer than the idle timeout of the usual HTTP clients, so it is the
	// client that closes first and no request is lost to the race.
	publicIdleTimeout = 2 * time.Minute
	// maxPublicHeader bounds the request line and headers together.
	maxPublicHeader = 32 << 10
	// maxPublicConns bounds open connections, so that connections alone
	// cannot use up the memory of the phone. An MCP session holds one
	// or a few; this leaves room for far more than a phone serves.
	maxPublicConns = 256
)

// newPublicServer is the HTTP server for the public listener. It has no
// overall read or write timeout on purpose: a tool call can take as long as
// the phone needs. The time limits are on the parts a client controls: the
// headers (here) and the body (readBody).
func newPublicServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: publicHeaderTimeout,
		IdleTimeout:       publicIdleTimeout,
		MaxHeaderBytes:    maxPublicHeader,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, publicConnKey{}, c)
		},
	}
}

type publicConnKey struct{}

// dropConn closes the connection of a request at once. Go's server would end
// it with a goodbye and half a second of waiting, and the relay counts it for
// as long.
func dropConn(ctx context.Context) {
	c, _ := ctx.Value(publicConnKey{}).(net.Conn)
	for {
		switch x := c.(type) {
		case *limitedConn:
			c = x.Conn
		case *tls.Conn:
			c = x.NetConn()
		case nil:
			return
		default:
			_ = c.Close()
			return
		}
	}
}

// errBodyTooLarge and errBodyTimeout are the two ways readBody refuses.
var (
	errBodyTooLarge = errors.New("request body too large")
	errBodyTimeout  = errors.New("request body took too long")
)

// readBody reads a request body of at most limit bytes that has to arrive
// within timeout. Once the body is in, the deadline is taken off again: the
// server keeps reading the connection to notice a client that went away, and
// a deadline left in place would end a slow tool call as if the client had.
func readBody(w http.ResponseWriter, r *http.Request, limit int64, timeout time.Duration) ([]byte, error) {
	rc := http.NewResponseController(w)
	timed := timeout > 0 && rc.SetReadDeadline(time.Now().Add(timeout)) == nil
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err == nil {
		if timed {
			_ = rc.SetReadDeadline(time.Time{})
		}
		return raw, nil
	}
	// The connection is not reused after a body that failed to arrive. The
	// expired deadline stays, so the server cannot block again on the rest of
	// that body while it writes the refusal.
	w.Header().Set("Connection", "close")
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return nil, errBodyTooLarge
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return nil, errBodyTimeout
	}
	return nil, err
}

// bodyErrorStatus maps a readBody error to the HTTP status that reports it.
func bodyErrorStatus(err error) int {
	switch {
	case errors.Is(err, errBodyTooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, errBodyTimeout):
		return http.StatusRequestTimeout
	}
	return http.StatusBadRequest
}

// publicListener is what the relay's connections come in by. Files are told of
// each one, because they leave before the relay's limits are near.
func publicListener(a *App, ln net.Listener, cfg *tls.Config) net.Listener {
	return limitListener(countedListener{tls.NewListener(ln, cfg), a.files}, maxPublicConns)
}

type countedListener struct {
	net.Listener
	files *fileStore
}

func (l countedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.files.relayConn(1)
	return &limitedConn{Conn: c, release: func() { l.files.relayConn(-1) }}, nil
}

// limitListener lets at most n accepted connections be open at once. Further
// connections wait in the listen queue until one closes.
func limitListener(ln net.Listener, n int) net.Listener {
	return &limitedListener{Listener: ln, slots: make(chan struct{}, n), done: make(chan struct{})}
}

type limitedListener struct {
	net.Listener
	slots     chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

func (l *limitedListener) Accept() (net.Conn, error) {
	select {
	case l.slots <- struct{}{}:
	default:
		// Every slot is taken: new connections wait, and from outside the
		// phone looks online but never answers. Say so in the log.
		log.Printf("[NET] all %d public connections are in use; new ones wait", cap(l.slots))
		select {
		case l.slots <- struct{}{}:
		case <-l.done:
			return nil, net.ErrClosed
		}
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &limitedConn{Conn: c, release: func() { <-l.slots }}, nil
}

func (l *limitedListener) Close() error {
	l.closeOnce.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
