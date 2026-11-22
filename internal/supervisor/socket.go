package supervisor

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// ListenSocket creates the API socket: the directory gets 0750, the socket
// 0660, both owned by root:gid when running as root (otherwise the chown is
// skipped so local runs work). A stale socket is removed; a regular file, a
// directory or a socket that still answers is never touched.
func ListenSocket(path string, gid int) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		return nil, err
	}
	root := os.Geteuid() == 0
	if root {
		if err := os.Chown(dir, 0, gid); err != nil {
			return nil, err
		}
	} else {
		slog.Info("not running as root: skipping chown of the socket directory", "dir", dir)
	}

	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			_ = c.Close()
			return nil, fmt.Errorf("%s is in use by another process", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	// A restrictive umask keeps the socket closed between Listen and Chmod.
	old := syscall.Umask(0o117)
	ln, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o660); err != nil {
		_ = ln.Close()
		return nil, err
	}
	if root {
		if err := os.Chown(path, 0, gid); err != nil {
			_ = ln.Close()
			return nil, err
		}
	} else {
		slog.Info("not running as root: skipping chown of the socket", "socket", path)
	}
	return ln, nil
}
