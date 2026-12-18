// Package server is the SecondPhone pass-through relay.
//
// It accepts TCP on one port and routes by TLS SNI without terminating TLS for
// phone traffic:
//
//   - SNI == ControlHost: the relay terminates TLS itself. ALPN TunnelALPN opens a
//     phone tunnel; anything else gets a short info page.
//   - SNI == <device-id>.<Domain>: the raw TLS bytes are piped into that phone's
//     tunnel. The phone holds the certificate and private key for its own name.
//   - anything else: closed.
package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

type Config struct {
	// Domain is the parent zone for phone names, e.g. "sp.log8.kr".
	Domain string
	// ControlHost is where phones connect, e.g. "relay.sp.log8.kr".
	ControlHost string
	// TLS serves ControlHost. Must include proto.TunnelALPN in NextProtos
	// (Server adds it if missing). In production this comes from autocert.
	TLS *tls.Config
	// Limits (zero means default).
	MaxStreamsPerPhone int
	HelloTimeout       time.Duration
	Logf               func(format string, args ...any)
}

type Server struct {
	cfg Config

	mu     sync.Mutex
	phones map[string]*phone
}

type phone struct {
	id      string
	sess    *yamux.Session
	streams chan struct{} // semaphore
}

func New(cfg Config) *Server {
	cfg.Domain = strings.ToLower(strings.TrimSuffix(cfg.Domain, "."))
	cfg.ControlHost = strings.ToLower(strings.TrimSuffix(cfg.ControlHost, "."))
	if cfg.MaxStreamsPerPhone == 0 {
		cfg.MaxStreamsPerPhone = 64
	}
	if cfg.HelloTimeout == 0 {
		cfg.HelloTimeout = 10 * time.Second
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.TLS != nil {
		t := cfg.TLS.Clone()
		// The info page is served over HTTP/1.1 only; drop h2 so clients don't pick it.
		protos := []string{proto.TunnelALPN}
		for _, p := range t.NextProtos {
			if p != "h2" && p != proto.TunnelALPN {
				protos = append(protos, p)
			}
		}
		t.NextProtos = protos
		cfg.TLS = t
	}
	return &Server{cfg: cfg, phones: map[string]*phone{}}
}

// Serve accepts connections until ln is closed.
func (s *Server) Serve(ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.handle(c)
	}
}

// Online reports whether a phone with this id has a live tunnel.
func (s *Server) Online(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.phones[id]
	return p != nil && !p.sess.IsClosed()
}

func (s *Server) handle(c net.Conn) {
	sni, _, raw, err := proto.PeekClientHello(c, s.cfg.HelloTimeout)
	if err != nil {
		c.Close()
		return
	}
	sni = strings.ToLower(strings.TrimSuffix(sni, "."))
	pc := proto.NewPrefixConn(c, raw)
	switch {
	case sni == s.cfg.ControlHost:
		s.handleControl(pc)
	case strings.HasSuffix(sni, "."+s.cfg.Domain):
		id := strings.TrimSuffix(sni, "."+s.cfg.Domain)
		if strings.Contains(id, ".") {
			c.Close()
			return
		}
		s.forward(id, pc)
	default:
		c.Close()
	}
}

func (s *Server) forward(id string, c net.Conn) {
	s.mu.Lock()
	p := s.phones[id]
	s.mu.Unlock()
	if p == nil || p.sess.IsClosed() {
		c.Close()
		return
	}
	select {
	case p.streams <- struct{}{}:
	default:
		c.Close() // phone is at its connection limit
		return
	}
	defer func() { <-p.streams }()
	st, err := p.sess.OpenStream()
	if err != nil {
		c.Close()
		return
	}
	pipe(c, st)
}

func (s *Server) handleControl(c net.Conn) {
	if s.cfg.TLS == nil {
		c.Close()
		return
	}
	tc := tls.Server(c, s.cfg.TLS)
	_ = tc.SetDeadline(time.Now().Add(s.cfg.HelloTimeout))
	if err := tc.Handshake(); err != nil {
		tc.Close()
		return
	}
	if tc.ConnectionState().NegotiatedProtocol != proto.TunnelALPN {
		_ = tc.SetDeadline(time.Time{})
		serveInfo(tc)
		return
	}
	id, err := s.authenticate(tc)
	if err != nil {
		_ = proto.WriteMsg(tc, proto.Welcome{Error: err.Error()})
		tc.Close()
		return
	}
	_ = tc.SetDeadline(time.Time{})
	host := id + "." + s.cfg.Domain
	if err := proto.WriteMsg(tc, proto.Welcome{Host: host}); err != nil {
		tc.Close()
		return
	}
	ycfg := yamux.DefaultConfig()
	ycfg.LogOutput = io.Discard
	ycfg.EnableKeepAlive = true
	ycfg.KeepAliveInterval = 20 * time.Second
	sess, err := yamux.Client(tc, ycfg)
	if err != nil {
		tc.Close()
		return
	}
	p := &phone{id: id, sess: sess, streams: make(chan struct{}, s.cfg.MaxStreamsPerPhone)}
	s.mu.Lock()
	old := s.phones[id]
	s.phones[id] = p
	s.mu.Unlock()
	if old != nil {
		old.sess.Close() // newest tunnel for a key wins
	}
	s.cfg.Logf("phone online %s", short(id))
	<-sess.CloseChan()
	s.mu.Lock()
	if s.phones[id] == p {
		delete(s.phones, id)
	}
	s.mu.Unlock()
	s.cfg.Logf("phone offline %s", short(id))
}

func (s *Server) authenticate(c net.Conn) (string, error) {
	var h proto.Hello
	if err := proto.ReadMsg(c, &h); err != nil {
		return "", errors.New("bad hello")
	}
	if h.V != proto.Version || len(h.Pub) != ed25519.PublicKeySize {
		return "", errors.New("unsupported version or key")
	}
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	if err := proto.WriteMsg(c, proto.Challenge{Nonce: nonce}); err != nil {
		return "", err
	}
	var pr proto.Proof
	if err := proto.ReadMsg(c, &pr); err != nil {
		return "", errors.New("bad proof")
	}
	if !ed25519.Verify(ed25519.PublicKey(h.Pub), proto.SignedMessage(nonce, s.cfg.ControlHost), pr.Sig) {
		return "", errors.New("signature check failed")
	}
	return proto.DeviceID(ed25519.PublicKey(h.Pub)), nil
}

func serveInfo(c net.Conn) {
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			io.WriteString(w, "SecondPhone relay. Pass-through only: phone traffic stays encrypted end to end.\nhttps://github.com/sweetheart-dev/secondphone\n")
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	ln := &oneConnListener{c: c, done: make(chan struct{})}
	go func() { _ = srv.Serve(ln) }()
	<-ln.done
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func pipe(a, b net.Conn) {
	var once sync.Once
	closeBoth := func() { a.Close(); b.Close() }
	done := make(chan struct{}, 2)
	go func() { io.Copy(a, b); once.Do(closeBoth); done <- struct{}{} }()
	go func() { io.Copy(b, a); once.Do(closeBoth); done <- struct{}{} }()
	<-done
	<-done
}

func short(id string) string {
	if len(id) > 6 {
		return id[:6] + "…"
	}
	return id
}

// oneConnListener serves exactly one connection to an http.Server.
type oneConnListener struct {
	c    net.Conn
	once sync.Once
	done chan struct{}
	used bool
	mu   sync.Mutex
}

func (l *oneConnListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used {
		<-l.done
		return nil, net.ErrClosed
	}
	l.used = true
	return &notifyConn{Conn: l.c, onClose: func() { l.once.Do(func() { close(l.done) }) }}, nil
}
func (l *oneConnListener) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *oneConnListener) Addr() net.Addr { return l.c.LocalAddr() }

type notifyConn struct {
	net.Conn
	onClose func()
}

func (n *notifyConn) Close() error { err := n.Conn.Close(); n.onClose(); return err }
