package mqtt

import (
	"net"
	"sync/atomic"
	"time"

	"github.com/mochi-mqtt/server/v2/listeners"
)

const (
	// maxKeepalive caps the keepalive (seconds) a client may choose.
	maxKeepalive = 300
)

// writeTimeout bounds every write to a client. mochi writes packets
// (SUBACK, PUBACK, retained messages …) synchronously under the client's
// lock, so a client that stops reading must fail its own writes instead of
// stalling whoever publishes to it. A variable for tests.
var writeTimeout atomic.Int64 // nanoseconds

// connectTimeout bounds how long a new connection may take to send its
// CONNECT packet: an unauthenticated client must not hold a connection
// slot by sending nothing (or one byte at a time). mochi replaces the
// deadline with the keepalive-based one once CONNECT is read. A variable
// for tests.
var connectTimeout atomic.Int64 // nanoseconds

func init() {
	writeTimeout.Store(int64(10 * time.Second))
	connectTimeout.Store(int64(10 * time.Second))
}

// deadlineConn sets a write deadline before every write and closes the
// connection when a write fails: a timed-out write may have sent half a
// packet, the stream is unusable, and later writes must fail at once
// instead of each waiting for a fresh deadline (the read loop then ends the
// session).
type deadlineConn struct{ net.Conn }

func (c deadlineConn) Write(p []byte) (int, error) {
	_ = c.Conn.SetWriteDeadline(time.Now().Add(time.Duration(writeTimeout.Load())))
	n, err := c.Conn.Write(p)
	if err != nil {
		_ = c.Conn.Close()
	}
	return n, err
}

// tcpListener is mochi's TCP listener handing out connections with write
// deadlines and a read deadline for the CONNECT packet.
type tcpListener struct{ *listeners.TCP }

func newListener(id, addr string) *tcpListener {
	return &tcpListener{listeners.NewTCP(listeners.Config{ID: id, Address: addr})}
}

func (l *tcpListener) Serve(establish listeners.EstablishFn) {
	l.TCP.Serve(func(id string, c net.Conn) error {
		_ = c.SetReadDeadline(time.Now().Add(time.Duration(connectTimeout.Load())))
		return establish(id, deadlineConn{c})
	})
}
