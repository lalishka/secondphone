package client

import (
	"errors"
	"net"
	"os"

	"github.com/hashicorp/yamux"
)

// streamConn adapts a yamux stream to what crypto/tls and net/http expect.
//
// yamux reports a passed deadline as a net.Error whose Temporary() is false.
// crypto/tls treats any non-temporary read error as permanent, and net/http
// uses a deadline in the past to cancel its background read after each
// response, so without this every keep-alive connection died after one request.
// os.ErrDeadlineExceeded is what a TCP conn returns, and both packages handle it.
type streamConn struct{ net.Conn }

func (c streamConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	return n, mapTimeout(err)
}

func (c streamConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	return n, mapTimeout(err)
}

func mapTimeout(err error) error {
	if errors.Is(err, yamux.ErrTimeout) {
		return os.ErrDeadlineExceeded
	}
	return err
}
