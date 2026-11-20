package main

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"smarthome/internal/paths"
)

// errServerRunning: the server holds the serve lock of the data directory.
var errServerRunning = errors.New("the server is running on this data directory; stop it first (a --dry-run is possible while it runs)")

// acquireServeLock takes the exclusive lock on core/serve.lock (flock,
// released by the kernel when the process ends, so a crashed server
// leaves no stale lock). serve holds it while running; import (not a dry
// run) holds it while applying, so neither runs alongside the other. It
// fails with errServerRunning if another process holds it. core/ must
// exist.
func acquireServeLock(l paths.Layout) (release func(), err error) {
	f, err := os.OpenFile(l.ServeLock(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("serve lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errServerRunning
		}
		return nil, fmt.Errorf("serve lock: %w", err)
	}
	return func() { f.Close() }, nil // closing the descriptor releases the lock
}
