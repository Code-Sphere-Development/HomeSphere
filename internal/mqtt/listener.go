package mqtt

import (
	"net"
	"time"

	"github.com/mochi-mqtt/server/v2/listeners"
)

const (
	// maxKeepalive caps the keepalive (seconds) a client may choose.
	maxKeepalive = 300
	// writeTimeout bounds every write to a client. mochi writes packets
	// (SUBACK, PUBACK, retained messages …) synchronously, so a client that
	// stops reading must fail its own writes instead of stalling the
	// goroutine that serves it.
	writeTimeout = 10 * time.Second
)

// deadlineConn sets a write deadline before every write.
type deadlineConn struct{ net.Conn }

func (c deadlineConn) Write(p []byte) (int, error) {
	_ = c.Conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	return c.Conn.Write(p)
}

// tcpListener is mochi's TCP listener handing out connections with write
// deadlines.
type tcpListener struct{ *listeners.TCP }

func newListener(id, addr string) *tcpListener {
	return &tcpListener{listeners.NewTCP(listeners.Config{ID: id, Address: addr})}
}

func (l *tcpListener) Serve(establish listeners.EstablishFn) {
	l.TCP.Serve(func(id string, c net.Conn) error { return establish(id, deadlineConn{c}) })
}
