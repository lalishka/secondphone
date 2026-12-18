// Package server is the SecondPhone pass-through relay.
//
// It accepts TCP on one port and routes by TLS SNI without terminating TLS for
// phone traffic:
//
//   - SNI == ControlHost: the relay terminates TLS itself. ALPN TunnelALPN opens a
//     phone tunnel; anything else gets a short info page.
//   - SNI == Domain: the relay terminates TLS and serves the abuse/info page and
//     /.well-known/security.txt. No tunnels here.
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
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

const (
	DefaultMaxPhones              = 2000
	DefaultRegistrationsPerIPHour = 10
	DefaultIdleTimeout            = 120 * time.Second
	DefaultMaxStreamsPerPhone     = 64
	DefaultMaxStreamsPerIP        = 8
	DefaultMaxConnections         = 4096
	DefaultMaxConnectionsPerIP    = 64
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
	MaxPhones              int
	RegistrationsPerIPHour int
	IdleTimeout            time.Duration // no bytes in either direction on a forwarded connection
	MaxStreamsPerIP        int           // per destination phone
	MaxConnections         int
	MaxConnectionsPerIP    int
	MaxStreamsPerPhone     int
	HelloTimeout           time.Duration
	Logf                   func(format string, args ...any)
	// Contacts shown on the info pages and in security.txt.
	AbuseEmail    string
	SecurityEmail string
}

type Server struct {
	cfg Config

	mu            sync.Mutex
	phones        map[string]*phone
	connections   slots
	registrations registrations
	denied        map[string]struct{}
}

// slots is protected by Server.mu. Remove IPs as soon as their last slot is free.
type slots struct {
	total int
	byIP  map[netip.Addr]int
}

func (l *slots) acquire(ip netip.Addr, total, perIP int) bool {
	if l.total >= total || l.byIP[ip] >= perIP {
		return false
	}
	if l.byIP == nil {
		l.byIP = make(map[netip.Addr]int)
	}
	l.total++
	l.byIP[ip]++
	return true
}

func (l *slots) release(ip netip.Addr) {
	l.total--
	l.byIP[ip]--
	if l.byIP[ip] == 0 {
		delete(l.byIP, ip)
	}
}

func remoteIP(c net.Conn) netip.Addr {
	addr, _ := netip.ParseAddrPort(c.RemoteAddr().String())
	return addr.Addr().Unmap()
}

type phone struct {
	sess    *yamux.Session // nil while reserved, before Welcome
	streams slots
}

func New(cfg Config) *Server {
	cfg.Domain = strings.ToLower(strings.TrimSuffix(cfg.Domain, "."))
	cfg.ControlHost = strings.ToLower(strings.TrimSuffix(cfg.ControlHost, "."))
	if cfg.MaxPhones <= 0 {
		cfg.MaxPhones = DefaultMaxPhones
	}
	if cfg.RegistrationsPerIPHour <= 0 {
		cfg.RegistrationsPerIPHour = DefaultRegistrationsPerIPHour
	}
	if cfg.MaxConnections <= 0 {
		cfg.MaxConnections = DefaultMaxConnections
	}
	if cfg.MaxConnectionsPerIP <= 0 {
		cfg.MaxConnectionsPerIP = DefaultMaxConnectionsPerIP
	}
	if cfg.MaxStreamsPerIP <= 0 {
		cfg.MaxStreamsPerIP = DefaultMaxStreamsPerIP
	}
	if cfg.MaxStreamsPerPhone <= 0 {
		cfg.MaxStreamsPerPhone = DefaultMaxStreamsPerPhone
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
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
		ip := remoteIP(c)
		s.mu.Lock()
		ok := s.connections.acquire(ip, s.cfg.MaxConnections, s.cfg.MaxConnectionsPerIP)
		s.mu.Unlock()
		if !ok {
			c.Close()
			continue
		}
		go func() {
			defer func() {
				s.mu.Lock()
				s.connections.release(ip)
				s.mu.Unlock()
			}()
			s.handle(c, ip)
		}()
	}
}

// Online reports whether a phone with this id has a live tunnel.
func (s *Server) Online(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.phones[id]
	return p != nil && p.sess != nil && !p.sess.IsClosed()
}

func (s *Server) handle(c net.Conn, ip netip.Addr) {
	sni, _, raw, err := proto.PeekClientHello(c, s.cfg.HelloTimeout)
	if err != nil {
		c.Close()
		return
	}
	sni = strings.ToLower(strings.TrimSuffix(sni, "."))
	pc := proto.NewPrefixConn(c, raw)
	switch {
	case sni == s.cfg.ControlHost:
		s.handleControl(pc, ip, true)
	case sni == s.cfg.Domain:
		s.handleControl(pc, ip, false)
	case strings.HasSuffix(sni, "."+s.cfg.Domain):
		id := strings.TrimSuffix(sni, "."+s.cfg.Domain)
		if strings.Contains(id, ".") {
			c.Close()
			return
		}
		s.forward(id, pc, ip)
	default:
		c.Close()
	}
}

func (s *Server) forward(id string, c net.Conn, ip netip.Addr) {
	s.mu.Lock()
	p := s.phones[id]
	_, denied := s.denied[id]
	ok := !denied && p != nil && p.sess != nil && !p.sess.IsClosed() && p.streams.acquire(ip, s.cfg.MaxStreamsPerPhone, s.cfg.MaxStreamsPerIP)
	s.mu.Unlock()
	if !ok {
		c.Close()
		return
	}
	defer func() {
		s.mu.Lock()
		p.streams.release(ip)
		s.mu.Unlock()
	}()
	st, err := p.sess.OpenStream()
	if err != nil {
		c.Close()
		return
	}
	pipe(c, st, s.cfg.IdleTimeout)
}

func (s *Server) handleControl(c net.Conn, ip netip.Addr, tunnels bool) {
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
	if !tunnels || tc.ConnectionState().NegotiatedProtocol != proto.TunnelALPN {
		_ = tc.SetDeadline(time.Time{})
		serveInfoPage(tc, s.page())
		return
	}
	id, err := s.authenticate(tc)
	var p *phone
	if err == nil {
		p, err = s.reserve(ip, id)
	}
	if err != nil {
		_ = proto.WriteMsg(tc, proto.Welcome{Error: err.Error()})
		tc.Close()
		return
	}
	defer s.unregister(id, p)
	host := id + "." + s.cfg.Domain
	if err := proto.WriteMsg(tc, proto.Welcome{Host: host}); err != nil {
		tc.Close()
		return
	}
	_ = tc.SetDeadline(time.Time{})
	sess, err := yamux.Client(tc, tunnelConfig())
	if err != nil {
		tc.Close()
		return
	}
	s.mu.Lock()
	if s.phones[id] != p {
		s.mu.Unlock()
		sess.Close()
		return
	}
	p.sess = sess
	s.mu.Unlock()
	s.cfg.Logf("phone online %s", short(id))
	// Only the relay may initiate streams. Accept also unblocks on shutdown.
	_, _ = sess.AcceptStream()
	sess.Close()
	s.cfg.Logf("phone offline %s", short(id))
}

func tunnelConfig() *yamux.Config {
	ycfg := yamux.DefaultConfig()
	ycfg.LogOutput = io.Discard
	ycfg.EnableKeepAlive = true
	ycfg.KeepAliveInterval = 20 * time.Second
	// AcceptBacklog also bounds simultaneous outbound opens awaiting an ACK.
	ycfg.AcceptBacklog = 4
	ycfg.MaxStreamWindowSize = 256 * 1024 // yamux protocol minimum
	return ycfg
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

const (
	repoURL     = "https://github.com/sweetheart-dev/secondphone"
	advisoryURL = repoURL + "/security/advisories/new"
)

// infoPage is what the relay itself serves on the control host and the domain root.
type infoPage struct {
	abuse, security, canonical string
}

func (s *Server) page() infoPage {
	return infoPage{abuse: s.cfg.AbuseEmail, security: s.cfg.SecurityEmail, canonical: "https://" + s.cfg.Domain}
}

func (p infoPage) root() string {
	var b strings.Builder
	b.WriteString("SecondPhone relay. Pass-through only: phone traffic stays encrypted end to end.\n")
	b.WriteString(repoURL + "\n\n")
	b.WriteString("Each name under this domain belongs to one user's phone. The phone holds its own\n")
	b.WriteString("certificate and key; this relay only forwards encrypted bytes and cannot read them.\n\n")
	b.WriteString("Report abuse (phishing, malware, spam) hosted under this domain:\n")
	if p.abuse != "" {
		b.WriteString("  email: " + p.abuse + "\n")
	}
	b.WriteString("  web:   " + advisoryURL + "\n")
	b.WriteString("Include the full host name. Reported names are blocked at the relay.\n")
	if p.security != "" {
		b.WriteString("\nSecurity issues in SecondPhone itself: " + p.security + "\n")
	}
	return b.String()
}

func (p infoPage) securityTxt(now time.Time) string {
	var b strings.Builder
	if p.security != "" {
		b.WriteString("Contact: mailto:" + p.security + "\n")
	}
	if p.abuse != "" {
		b.WriteString("Contact: mailto:" + p.abuse + "\n")
	}
	b.WriteString("Contact: " + advisoryURL + "\n")
	b.WriteString("Expires: " + now.UTC().AddDate(1, 0, 0).Truncate(24*time.Hour).Format(time.RFC3339) + "\n")
	b.WriteString("Preferred-Languages: en, ko\n")
	b.WriteString("Canonical: " + p.canonical + "/.well-known/security.txt\n")
	b.WriteString("Policy: " + repoURL + "/blob/main/SECURITY.md\n")
	return b.String()
}

func serveInfo(c net.Conn) { serveInfoPage(c, infoPage{}) }

func serveInfoPage(c net.Conn, page infoPage) {
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			switch r.URL.Path {
			case "/.well-known/security.txt":
				io.WriteString(w, page.securityTxt(time.Now()))
			default:
				io.WriteString(w, page.root())
			}
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       15 * time.Second,
	}
	ln := &oneConnListener{c: c, done: make(chan struct{})}
	go func() { _ = srv.Serve(ln) }()
	<-ln.done
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// Both readers reset the same timer so a one-way stream can stay open.
type activityReader struct {
	io.Reader
	timer   *time.Timer
	timeout time.Duration
}

func (r activityReader) Read(buf []byte) (int, error) {
	n, err := r.Reader.Read(buf)
	if n > 0 {
		r.timer.Reset(r.timeout)
	}
	return n, err
}

func pipe(public, stream net.Conn, timeout time.Duration) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	done := make(chan struct{}, 2)
	copyTo := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, activityReader{src, timer, timeout})
		done <- struct{}{}
	}
	go copyTo(public, stream)
	go copyTo(stream, public)
	remaining := 2
	select {
	case <-timer.C:
	case <-done:
		remaining--
	}
	public.Close()
	// A local yamux Close only half-closes the stream. Wake a blocked read too.
	_ = stream.SetDeadline(time.Now())
	stream.Close()
	for range remaining {
		<-done
	}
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
