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
// exist and belong to the current user; the lock file is opened without
// following symlinks and must be a regular file owned by the current user.
func acquireServeLock(l paths.Layout) (release func(), err error) {
	if err := checkOwnDir(l.Core()); err != nil {
		return nil, fmt.Errorf("serve lock: %w", err)
	}
	f, err := os.OpenFile(l.ServeLock(), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("serve lock: %s is a symlink; remove it", l.ServeLock())
	}
	if err != nil {
		return nil, fmt.Errorf("serve lock: %w", err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("serve lock: %w", err)
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("serve lock: %s is not a regular file; remove it", l.ServeLock())
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		f.Close()
		return nil, fmt.Errorf("serve lock: %s is owned by uid %d, not by the user the core runs as (%d); run: chown %d %s",
			l.ServeLock(), st.Uid, os.Geteuid(), os.Geteuid(), l.ServeLock())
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
