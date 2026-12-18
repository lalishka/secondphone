package proto

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"time"
)

var errStop = errors.New("stop after client hello")

// PeekClientHello reads a TLS ClientHello from c without completing a handshake.
// It returns the server name, the offered ALPN protocols and the raw bytes read,
// which the caller must replay to whoever terminates TLS.
func PeekClientHello(c net.Conn, timeout time.Duration) (sni string, alpn []string, raw []byte, err error) {
	var buf bytes.Buffer
	if timeout > 0 {
		_ = c.SetReadDeadline(time.Now().Add(timeout))
		defer c.SetReadDeadline(time.Time{})
	}
	var hello *tls.ClientHelloInfo
	err = tls.Server(readOnlyConn{r: io.TeeReader(c, &buf)}, &tls.Config{
		GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
			hello = h
			return nil, errStop
		},
	}).Handshake()
	if hello == nil {
		if err == nil {
			err = errors.New("no client hello")
		}
		return "", nil, buf.Bytes(), err
	}
	return hello.ServerName, hello.SupportedProtos, buf.Bytes(), nil
}

// readOnlyConn lets crypto/tls read the hello but drops anything it tries to write.
type readOnlyConn struct{ r io.Reader }

func (c readOnlyConn) Read(p []byte) (int, error)       { return c.r.Read(p) }
func (readOnlyConn) Write(p []byte) (int, error)        { return 0, io.ErrClosedPipe }
func (readOnlyConn) Close() error                       { return nil }
func (readOnlyConn) LocalAddr() net.Addr                { return nil }
func (readOnlyConn) RemoteAddr() net.Addr               { return nil }
func (readOnlyConn) SetDeadline(time.Time) error        { return nil }
func (readOnlyConn) SetReadDeadline(time.Time) error    { return nil }
func (readOnlyConn) SetWriteDeadline(time.Time) error   { return nil }

// PrefixConn replays prefix before reading from the underlying connection.
type PrefixConn struct {
	net.Conn
	prefix []byte
}

func NewPrefixConn(c net.Conn, prefix []byte) *PrefixConn {
	return &PrefixConn{Conn: c, prefix: prefix}
}

func (p *PrefixConn) Read(b []byte) (int, error) {
	if len(p.prefix) > 0 {
		n := copy(b, p.prefix)
		p.prefix = p.prefix[n:]
		return n, nil
	}
	return p.Conn.Read(b)
}
