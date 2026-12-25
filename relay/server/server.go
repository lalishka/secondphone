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
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

const (
	DefaultMaxPhones              = 2000
	DefaultRegistrationsPerIPHour = 10
	DefaultIdleTimeout            = 120 * time.Second
	DefaultMaxStreamsPerPhone     = 64
	// One address is often many clients: an office or a school behind one
	// NAT, or one computer with a dozen AI sessions, each holding a connection
	// or more. It stays below DefaultMaxStreamsPerPhone, so one
	// address cannot fill a phone, and below DefaultMaxConnectionsPerIP, so
	// using one phone to the full leaves that address room for others.
	DefaultMaxStreamsPerIP     = 48
	DefaultMaxConnections      = 4096
	DefaultMaxConnectionsPerIP = 64
	DefaultPhoneWait           = 10 * time.Second
	DefaultStartGrace          = time.Minute
	// DefaultRestingAfter is well above the moment between two calls of a
	// client at work, and well below the two minutes until it is closed anyway.
	DefaultRestingAfter   = 10 * time.Second
	DefaultNewKeysPerHour = 200
	// seenTTL is how long a key that was online counts as known.
	seenTTL = 30 * 24 * time.Hour
	// drainQuiet is how long every forwarded connection must stay idle
	// before Shutdown considers the calls finished.
	drainQuiet = 500 * time.Millisecond
	// tunnelRoomHello is how long a connection in the tunnel room may take
	// to say which name it wants.
	tunnelRoomHello = 2 * time.Second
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
	// NewKeysPerHour bounds keys the relay has not seen online before,
	// relay-wide, whatever addresses they come from.
	NewKeysPerHour int
	HelloTimeout   time.Duration
	// PhoneWait holds a public connection for a phone that is not online yet,
	// so a call made while the phone reconnects (after a relay restart, for
	// one) waits instead of failing. Only phones seen offline in the last
	// StartGrace, or any phone during the first StartGrace after start, are
	// waited for. Negative disables.
	PhoneWait  time.Duration
	StartGrace time.Duration
	// RestingAfter: a forwarded connection that has rested this long may be
	// closed for a new one from the same address.
	RestingAfter time.Duration
	Logf         func(format string, args ...any)
	// Contacts shown on the info pages and in security.txt.
	AbuseEmail    string
	SecurityEmail string
	// SecondCA orders phones' certificates at a second authority; nil: never.
	SecondCA *SecondCA
	// FilesOffFile: while this file, or the one with ".month" added, exists,
	// phones start no file transfer through this relay. "": never. Nothing
	// else looks at it, and the relay cuts nothing off: phones ask at /files.
	FilesOffFile string
}

type Server struct {
	cfg Config

	mu          sync.Mutex
	phones      map[string]*phone
	connections slots
	// tunnelRoom takes a connection when connections is full; it may only
	// open a phone tunnel, so public traffic cannot keep phones out.
	tunnelRoom    slots
	registrations registrations
	denied        map[string]struct{}
	lns           []net.Listener
	draining      bool
	started       time.Time
	onlineCh      chan struct{}        // closed and replaced whenever a phone comes online
	offline       map[string]time.Time // when each phone last went offline
	seen          map[string]time.Time // keys that got in, and when last
	newKeys       registrations        // new keys in the last hour, relay-wide
	conns         map[*activity]struct{}
	limits        limitLog
	filesWarned   atomic.Int64 // when warnFilesOff last spoke, in Unix seconds
	desk          *certDesk    // nil without Config.SecondCA
}

// activity records the last byte in each direction on a forwarded connection.
type activity struct{ up, down atomic.Int64 } // unix nanoseconds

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

// limitKey is what the per-IP limits count by: an IPv4 address, or the /64
// an IPv6 address is in. One subscriber usually holds a whole /64, so counting
// IPv6 addresses one by one would let it step around every per-IP limit.
func limitKey(a netip.Addr) netip.Addr {
	a = a.Unmap()
	if a.Is4() || !a.IsValid() {
		return a
	}
	p, err := a.Prefix(64)
	if err != nil {
		return a
	}
	return p.Addr()
}

func remoteIP(c net.Conn) netip.Addr {
	addr, _ := netip.ParseAddrPort(c.RemoteAddr().String())
	return limitKey(addr.Addr())
}

type phone struct {
	sess    *yamux.Session // nil while reserved, before Welcome
	streams slots
	held    map[*stream]struct{}
}

// stream is one forwarded connection holding a slot of a phone. Server.mu.
type stream struct {
	ip      netip.Addr
	act     *activity
	conn    net.Conn
	evicted bool // its slot went to a newcomer; the slot is already released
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
	if cfg.PhoneWait == 0 {
		cfg.PhoneWait = DefaultPhoneWait
	}
	if cfg.NewKeysPerHour <= 0 {
		cfg.NewKeysPerHour = DefaultNewKeysPerHour
	}
	if cfg.StartGrace <= 0 {
		cfg.StartGrace = DefaultStartGrace
	}
	if cfg.RestingAfter <= 0 {
		cfg.RestingAfter = DefaultRestingAfter
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.TLS != nil {
		t := cfg.TLS.Clone()
		// The info page is served over HTTP/1.1 only; drop h2 so clients don't pick it.
		protos := []string{proto.TunnelALPN}
		if cfg.SecondCA != nil {
			protos = append(protos, proto.CertALPN)
		}
		for _, p := range t.NextProtos {
			if p != "h2" && p != proto.TunnelALPN && p != proto.CertALPN {
				protos = append(protos, p)
			}
		}
		t.NextProtos = protos
		cfg.TLS = t
	}
	var desk *certDesk
	if cfg.SecondCA != nil {
		desk = newCertDesk(cfg.SecondCA, cfg.Domain)
	}
	return &Server{cfg: cfg, desk: desk, limits: limitLog{logf: cfg.Logf, every: limitLogEvery}, phones: map[string]*phone{}, started: time.Now(),
		onlineCh: make(chan struct{}), offline: map[string]time.Time{}, seen: map[string]time.Time{}, conns: map[*activity]struct{}{}}
}

// Serve accepts connections until ln is closed.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	s.lns = append(s.lns, ln)
	s.mu.Unlock()
	for {
		c, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			draining := s.draining
			s.mu.Unlock()
			if draining {
				return nil
			}
			return err
		}
		ip := remoteIP(c)
		s.mu.Lock()
		ok := s.connections.acquire(ip, s.cfg.MaxConnections, s.cfg.MaxConnectionsPerIP)
		pool := &s.connections
		var over string // the limit that sent it to the tunnel room
		if !ok {
			over = limitConns
			if s.connections.byIP[ip] >= s.cfg.MaxConnectionsPerIP {
				over = limitConnsPerIP
			}
			ok = s.tunnelRoom.acquire(ip, s.cfg.MaxPhones, s.cfg.MaxConnectionsPerIP)
			pool = &s.tunnelRoom
		}
		s.mu.Unlock()
		if !ok {
			c.Close()
			s.limits.hit(over, "")
			continue
		}
		// Shutdown waits for it from here: it may be a call for a phone.
		act := &activity{}
		act.up.Store(time.Now().UnixNano())
		s.mu.Lock()
		s.conns[act] = struct{}{}
		s.mu.Unlock()
		go func() {
			defer func() {
				s.mu.Lock()
				pool.release(ip)
				delete(s.conns, act)
				s.mu.Unlock()
			}()
			s.handle(c, ip, act, over)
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

func (s *Server) handle(c net.Conn, ip netip.Addr, act *activity, over string) {
	tunnelOnly := over != ""
	wait := s.cfg.HelloTimeout
	if tunnelOnly {
		// Overflow room: a phone sends its hello at once; anyone else is
		// let go quickly.
		wait = min(wait, tunnelRoomHello)
	}
	sni, _, raw, err := proto.PeekClientHello(c, wait)
	if err != nil {
		c.Close()
		if tunnelOnly {
			s.limits.hit(over, "")
		}
		return
	}
	sni = strings.ToLower(strings.TrimSuffix(sni, "."))
	if tunnelOnly && sni != s.cfg.ControlHost {
		c.Close()
		id, _ := strings.CutSuffix(sni, "."+s.cfg.Domain)
		if !s.Online(id) {
			id = ""
		}
		s.limits.hit(over, id)
		return
	}
	pc := proto.NewPrefixConn(c, raw)
	id, phoneHost := strings.CutSuffix(sni, "."+s.cfg.Domain)
	phoneHost = phoneHost && sni != s.cfg.ControlHost && !strings.Contains(id, ".")
	if !phoneHost {
		// Tunnels and info pages do not hold up Shutdown.
		s.mu.Lock()
		delete(s.conns, act)
		s.mu.Unlock()
	}
	switch {
	case sni == s.cfg.ControlHost:
		s.handleControl(pc, ip, true)
	case sni == s.cfg.Domain:
		s.handleControl(pc, ip, false)
	case phoneHost:
		s.forward(id, pc, ip, act)
	default:
		c.Close()
	}
}

func (s *Server) forward(id string, c net.Conn, ip netip.Addr, act *activity) {
	me := &stream{ip: ip, act: act, conn: c}
	p := s.admit(id, me)
	if p == nil {
		c.Close()
		return
	}
	defer func() {
		s.mu.Lock()
		if !me.evicted {
			p.streams.release(ip)
			delete(p.held, me)
		}
		s.mu.Unlock()
	}()
	st, err := p.sess.OpenStream()
	if err != nil {
		c.Close()
		return
	}
	pipe(c, st, s.cfg.IdleTimeout, act)
}

// admit returns the phone with a stream slot taken, or nil. A phone that may be
// reconnecting is waited for, up to PhoneWait, unless the relay is shutting down.
func (s *Server) admit(id string, me *stream) *phone {
	ip := me.ip
	deadline := time.Now().Add(s.cfg.PhoneWait)
	for {
		s.mu.Lock()
		p := s.phones[id]
		_, denied := s.denied[id]
		if denied {
			s.mu.Unlock()
			return nil
		}
		if p != nil && p.sess != nil && !p.sess.IsClosed() {
			ok := p.streams.acquire(ip, s.cfg.MaxStreamsPerPhone, s.cfg.MaxStreamsPerIP)
			var over string // the limit that turns this one away
			if !ok {
				over = limitStreamsPerIP
			}
			var victim *stream
			if !ok && p.streams.byIP[ip] < s.cfg.MaxStreamsPerIP {
				over = limitStreams
				// The phone is full. Take the slot of the address holding the
				// most, if that is more than this one would then hold.
				victim = p.busiest(ip)
			}
			if !ok && victim == nil {
				// Nothing to take from others: one of its own that rests. Without
				// this, a client whose resting connection was closed could not come
				// back while the phone is full, as its address holds the most.
				victim = p.resting(ip, time.Now().Add(-s.cfg.RestingAfter))
			}
			if victim != nil {
				victim.evicted = true
				delete(p.held, victim)
				p.streams.release(victim.ip)
				ok = p.streams.acquire(ip, s.cfg.MaxStreamsPerPhone, s.cfg.MaxStreamsPerIP)
			}
			if ok {
				if p.held == nil {
					p.held = map[*stream]struct{}{}
				}
				p.held[me] = struct{}{}
			}
			s.mu.Unlock()
			if victim != nil {
				victim.conn.Close()
				s.limits.hit(limitMadeRoom, "")
			} else if over != "" {
				s.limits.hit(over, id)
			}
			if !ok {
				return nil
			}
			return p
		}
		left := time.Until(deadline)
		if left <= 0 || s.draining || !s.mayReturn(id) {
			s.mu.Unlock()
			return nil
		}
		ch := s.onlineCh
		s.mu.Unlock()
		t := time.NewTimer(left)
		select {
		case <-ch:
		case <-t.C:
		}
		t.Stop()
	}
}

// busiest is the stream to give up for a newcomer from ip: from the address
// holding the most streams of this phone, if that address holds at least two
// more than ip does. Of those it is the one quiet longest among the ones that
// wait for nothing (the phone sent last, see resting), and only when there is
// none, among all of them. Server.mu held.
func (p *phone) busiest(ip netip.Addr) *stream {
	top := 0
	for _, n := range p.streams.byIP {
		top = max(top, n)
	}
	if top < p.streams.byIP[ip]+2 {
		return nil
	}
	var pick *stream
	var pickLast int64
	var pickWaits bool
	for st := range p.held {
		if p.streams.byIP[st.ip] != top {
			continue
		}
		up, down := st.act.up.Load(), st.act.down.Load()
		waits, last := up >= down, max(up, down)
		if pick == nil || pickWaits && !waits || waits == pickWaits && last < pickLast {
			pick, pickLast, pickWaits = st, last, waits
		}
	}
	return pick
}

// resting is the connection of ip that has rested longest, since before at
// least; nil when there is none. Server.mu held.
//
// The relay cannot read what passes, only who sent last. The phone answers over
// HTTP/1.1, so a call that waits for its answer, however long, and a file on
// its way to the phone have the client's bytes last: not resting. An answer
// or a file on its way from the phone has the phone's bytes last, but new ones.
// What is left, the phone last and then nothing, is a connection kept for a
// next call; its client opens another one for that.
func (p *phone) resting(ip netip.Addr, before time.Time) *stream {
	var pick *stream
	pickLast := before.UnixNano()
	for st := range p.held {
		up, down := st.act.up.Load(), st.act.down.Load()
		if st.ip == ip && down > up && down < pickLast {
			pick, pickLast = st, down
		}
	}
	return pick
}

// mayReturn reports whether phone id is likely to come back soon. Server.mu held.
func (s *Server) mayReturn(id string) bool {
	now := time.Now()
	if now.Sub(s.started) < s.cfg.StartGrace || s.phones[id] != nil {
		return true
	}
	t, ok := s.offline[id]
	return ok && now.Sub(t) < s.cfg.StartGrace
}

// Shutdown stops accepting, lets calls in flight finish (until every forwarded
// connection is idle, or ctx ends), then closes every tunnel so phones
// reconnect to the next relay. Idle keep-alive connections and event streams
// do not hold it up. Use it with a listening socket that outlives the process
// (systemd socket activation): connections arriving meanwhile wait in the
// socket's queue for the next relay.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.draining = true
	lns := s.lns
	s.mu.Unlock()
	for _, ln := range lns {
		ln.Close()
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	err := ctx.Err()
	for err == nil && !s.idle(time.Now()) {
		select {
		case <-tick.C:
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	var drop []*yamux.Session
	s.mu.Lock()
	for id, p := range s.phones {
		delete(s.phones, id)
		if p.sess != nil {
			drop = append(drop, p.sess)
		}
	}
	s.mu.Unlock()
	for _, sess := range drop {
		sess.Close()
	}
	return err
}

// idle reports whether no forwarded connection is waiting for an answer
// (the client spoke last) or has carried bytes in the last drainQuiet.
func (s *Server) idle(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for a := range s.conns {
		up, down := a.up.Load(), a.down.Load()
		if up > down || now.UnixNano()-down < int64(drainQuiet) {
			return false
		}
	}
	return true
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
	if tunnels && s.desk != nil && tc.ConnectionState().NegotiatedProtocol == proto.CertALPN {
		s.serveCert(tc, ip)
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
	close(s.onlineCh)
	s.onlineCh = make(chan struct{})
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
	pub, nonce, err := challenge(c)
	if err != nil {
		return "", err
	}
	var pr proto.Proof
	if err := proto.ReadMsg(c, &pr); err != nil {
		return "", errors.New("bad proof")
	}
	if !ed25519.Verify(pub, proto.SignedMessage(nonce, s.cfg.ControlHost), pr.Sig) {
		return "", errors.New("signature check failed")
	}
	return proto.DeviceID(pub), nil
}

// challenge reads which key a phone says it has and sends the nonce to sign.
func challenge(c net.Conn) (pub ed25519.PublicKey, nonce []byte, err error) {
	var h proto.Hello
	if err := proto.ReadMsg(c, &h); err != nil {
		return nil, nil, errors.New("bad hello")
	}
	if h.V != proto.Version || len(h.Pub) != ed25519.PublicKeySize {
		return nil, nil, errors.New("unsupported version or key")
	}
	nonce = make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return h.Pub, nonce, proto.WriteMsg(c, proto.Challenge{Nonce: nonce})
}

const (
	repoURL     = "https://github.com/sweetheart-dev/secondphone"
	advisoryURL = repoURL + "/security/advisories/new"
)

// infoPage is what the relay itself serves on the control host and the domain root.
type infoPage struct {
	abuse, security, canonical string
	filesOff                   string
	warn                       func(error)
}

func (s *Server) page() infoPage {
	return infoPage{abuse: s.cfg.AbuseEmail, security: s.cfg.SecurityEmail, canonical: "https://" + s.cfg.Domain, filesOff: s.cfg.FilesOffFile, warn: s.warnFilesOff}
}

// warnFilesOff says at most once an hour that the switch cannot be looked at:
// files go on then, whatever it is meant to say.
func (s *Server) warnFilesOff(err error) {
	now := time.Now().Unix()
	last := s.filesWarned.Load()
	if now-last >= 3600 && s.filesWarned.CompareAndSwap(last, now) {
		s.cfg.Logf("cannot look for the files-off file, so file transfers stay on: %v", err)
	}
}

// files is what phones read before they start a file transfer.
func (p infoPage) files() string {
	if p.filesOff == "" {
		return "on\n"
	}
	for _, path := range []string{p.filesOff, p.filesOff + ".month"} {
		_, err := os.Stat(path)
		if err == nil {
			return "off\n"
		}
		if !errors.Is(err, fs.ErrNotExist) {
			p.warn(err)
		}
	}
	return "on\n"
}

func (p infoPage) root() string {
	var b strings.Builder
	b.WriteString("SecondPhone relay. Pass-through only: phone traffic stays encrypted end to end.\n")
	b.WriteString(repoURL + "\n\n")
	b.WriteString("Each name under this domain belongs to one user's phone. The phone holds its own\n")
	b.WriteString("certificate and key; this relay only forwards encrypted bytes and does not read them.\n\n")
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
			case "/files":
				w.Header().Set("Cache-Control", "no-store")
				io.WriteString(w, page.files())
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
	last    *atomic.Int64
}

func (r activityReader) Read(buf []byte) (int, error) {
	n, err := r.Reader.Read(buf)
	if n > 0 {
		r.timer.Reset(r.timeout)
		r.last.Store(time.Now().UnixNano())
	}
	return n, err
}

func pipe(public, stream net.Conn, timeout time.Duration, act *activity) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	done := make(chan struct{}, 2)
	copyTo := func(dst, src net.Conn, last *atomic.Int64) {
		_, _ = io.Copy(dst, activityReader{src, timer, timeout, last})
		done <- struct{}{}
	}
	go copyTo(public, stream, &act.down)
	go copyTo(stream, public, &act.up)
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
