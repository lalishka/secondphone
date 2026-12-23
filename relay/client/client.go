// Package client lets the phone's Go server receive public connections through a
// SecondPhone relay. Listen returns a net.Listener whose connections carry raw
// TLS from MCP clients; wrap it with tls.NewListener and a certificate the phone
// owns (see CertManager) so the relay never sees plaintext.
package client

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
	"github.com/sweetheart-dev/secondphone/relay/internal/proto"
)

type Options struct {
	// RelayAddr is host:port of the relay, e.g. "relay.sp.log8.kr:443".
	RelayAddr string
	// ControlHost is the relay's TLS name; defaults to the host part of RelayAddr.
	ControlHost string
	// Key identifies this phone. Keep it in app storage; losing it changes the URL.
	Key ed25519.PrivateKey
	// TLS for the control connection (RootCAs etc). ServerName and NextProtos are set here.
	TLS *tls.Config
	// OnState is called with "connecting", "online <host>" or "offline <reason>".
	OnState func(state string)
	// Dial overrides the TCP dialer (tests).
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Listener reconnects to the relay until closed and yields one net.Conn per public connection.
type Listener struct {
	opts   Options
	conns  chan net.Conn
	ctx    context.Context
	cancel context.CancelFunc

	mu   sync.Mutex
	host string
	addr net.Addr
	up   chan struct{} // closed once the first tunnel is up
}

// Host derives the public hostname for key under domain without contacting the relay.
func Host(key ed25519.PublicKey, domain string) string {
	return proto.DeviceID(key) + "." + domain
}

// Listen starts the tunnel loop in the background.
func Listen(opts Options) (*Listener, error) {
	opts, err := opts.withDefaults()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &Listener{opts: opts, conns: make(chan net.Conn), ctx: ctx, cancel: cancel, up: make(chan struct{})}
	go l.loop()
	return l, nil
}

func (opts Options) withDefaults() (Options, error) {
	if len(opts.Key) != ed25519.PrivateKeySize {
		return opts, errors.New("client: ed25519 private key required")
	}
	if opts.ControlHost == "" {
		h, _, err := net.SplitHostPort(opts.RelayAddr)
		if err != nil {
			return opts, err
		}
		opts.ControlHost = h
	}
	if opts.OnState == nil {
		opts.OnState = func(string) {}
	}
	if opts.Dial == nil {
		d := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
		opts.Dial = d.DialContext
	}
	return opts, nil
}

// dialControl opens a TLS connection to the relay's control host that speaks alpn.
func (opts Options) dialControl(ctx context.Context, alpn string) (*tls.Conn, error) {
	dial, cancel := context.WithTimeout(ctx, 20*time.Second)
	raw, err := opts.Dial(dial, "tcp", opts.RelayAddr)
	cancel()
	if err != nil {
		return nil, err
	}
	tcfg := &tls.Config{}
	if opts.TLS != nil {
		tcfg = opts.TLS.Clone()
	}
	tcfg.ServerName = opts.ControlHost
	tcfg.NextProtos = []string{alpn}
	tcfg.MinVersion = tls.VersionTLS12
	tc := tls.Client(raw, tcfg)
	_ = tc.SetDeadline(time.Now().Add(20 * time.Second))
	if err := tc.Handshake(); err != nil {
		tc.Close()
		return nil, err
	}
	if tc.ConnectionState().NegotiatedProtocol != alpn {
		tc.Close()
		return nil, errors.New("relay does not speak " + alpn)
	}
	return tc, nil
}

// WaitOnline blocks until the first tunnel is up and returns the public host.
func (l *Listener) WaitOnline(ctx context.Context) (string, error) {
	select {
	case <-l.up:
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.host, nil
	case <-ctx.Done():
		return "", ctx.Err()
	case <-l.ctx.Done():
		return "", net.ErrClosed
	}
}

func (l *Listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.ctx.Done():
		return nil, net.ErrClosed
	}
}

func (l *Listener) Close() error { l.cancel(); return nil }

func (l *Listener) Addr() net.Addr {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.addr != nil {
		return l.addr
	}
	return relayAddr(l.opts.RelayAddr)
}

func (l *Listener) loop() {
	backoff := time.Second
	var once sync.Once
	for l.ctx.Err() == nil {
		l.opts.OnState("connecting")
		start := time.Now()
		err := l.session(func(host string) {
			l.mu.Lock()
			l.host = host
			l.mu.Unlock()
			once.Do(func() { close(l.up) })
			l.opts.OnState("online " + host)
		})
		if l.ctx.Err() != nil {
			return
		}
		l.opts.OnState("offline " + errString(err))
		var wait time.Duration
		wait, backoff = retryDelay(backoff, time.Since(start))
		select {
		case <-time.After(wait):
		case <-l.ctx.Done():
			return
		}
	}
}

// retryDelay is how long to wait before the next attempt, and the backoff
// after it. A session that stayed up for a while ended for an outside reason,
// such as the relay restarting: try again at once, then back off from 1s.
func retryDelay(backoff, lived time.Duration) (wait, next time.Duration) {
	if lived > time.Minute {
		return 0, time.Second
	}
	next = backoff
	if next < 30*time.Second {
		next *= 2
	}
	return backoff, next
}

func (l *Listener) session(online func(host string)) error {
	tc, err := l.opts.dialControl(l.ctx, proto.TunnelALPN)
	if err != nil {
		return err
	}
	host, err := handshake(tc, l.opts.Key, l.opts.ControlHost)
	if err != nil {
		tc.Close()
		return err
	}
	_ = tc.SetDeadline(time.Time{})
	ycfg := yamux.DefaultConfig()
	ycfg.LogOutput = io.Discard
	ycfg.EnableKeepAlive = true
	ycfg.KeepAliveInterval = 20 * time.Second
	sess, err := yamux.Server(tc, ycfg)
	if err != nil {
		tc.Close()
		return err
	}
	defer sess.Close()
	stop := context.AfterFunc(l.ctx, func() { sess.Close() })
	defer stop()
	l.mu.Lock()
	l.addr = tc.RemoteAddr()
	l.mu.Unlock()
	online(host)
	for {
		st, err := sess.AcceptStream()
		if err != nil {
			return err
		}
		select {
		case l.conns <- streamConn{st}:
		case <-l.ctx.Done():
			st.Close()
			return nil
		}
	}
}

func handshake(c net.Conn, key ed25519.PrivateKey, controlHost string) (string, error) {
	pub := key.Public().(ed25519.PublicKey)
	nonce, err := hello(c, pub)
	if err != nil {
		return "", err
	}
	sig := ed25519.Sign(key, proto.SignedMessage(nonce, controlHost))
	if err := proto.WriteMsg(c, proto.Proof{Sig: sig}); err != nil {
		return "", err
	}
	var w proto.Welcome
	if err := proto.ReadMsg(c, &w); err != nil {
		return "", fmt.Errorf("welcome: %w", err)
	}
	if w.Error != "" {
		return "", errors.New("relay refused: " + w.Error)
	}
	if !strings.HasPrefix(w.Host, proto.DeviceID(pub)+".") {
		return "", errors.New("relay assigned a host for a different key")
	}
	return w.Host, nil
}

// hello says which key this phone has and returns the nonce to sign.
func hello(c net.Conn, pub ed25519.PublicKey) ([]byte, error) {
	if err := proto.WriteMsg(c, proto.Hello{V: proto.Version, Pub: pub}); err != nil {
		return nil, err
	}
	var ch proto.Challenge
	if err := proto.ReadMsg(c, &ch); err != nil {
		return nil, fmt.Errorf("challenge: %w", err)
	}
	if len(ch.Nonce) < 16 {
		return nil, errors.New("short nonce")
	}
	return ch.Nonce, nil
}

type relayAddr string

func (a relayAddr) Network() string { return "relay" }
func (a relayAddr) String() string  { return string(a) }

func errString(err error) string {
	if err == nil {
		return "closed"
	}
	return err.Error()
}
