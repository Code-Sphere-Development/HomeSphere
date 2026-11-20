package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// Core user of an isolated installation (started as root, see
// internal/launcher).
const (
	coreUID = 10000
	coreGID = 10000
)

// hardenDataDir makes the data directory private to the core user: dir
// itself gets mode (0700, or 0711 when plugins must traverse it) and
// <data>/backups 0700. dir must be a real directory owned by the current
// user.
func hardenDataDir(dir string, mode os.FileMode) error {
	if err := checkOwnDir(dir); err != nil {
		return err
	}
	if err := os.Chmod(dir, mode); err != nil {
		return fmt.Errorf("data directory: %w", err)
	}
	backups := filepath.Join(dir, "backups")
	if err := os.Mkdir(backups, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("backups directory: %w", err)
	}
	if err := checkOwnDir(backups); err != nil {
		return err
	}
	return os.Chmod(backups, 0o700)
}

func checkOwnDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() { // also a symlink
		return fmt.Errorf("%s is not a directory (symlinks are not accepted)", dir)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("%s is owned by uid %d, not by the user the core runs as (%d); run: chown %d %s",
			dir, st.Uid, os.Geteuid(), os.Geteuid(), dir)
	}
	return nil
}

// hardenDBFiles sets the database and its WAL files to 0600; missing
// files are skipped.
func hardenDBFiles(dbPath string) error {
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Chmod(p, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("database file: %w", err)
		}
	}
	return nil
}

// chownForCore hands the core's files, left by an earlier run as root, to
// the core user before the core drops to it. It runs as root on a
// directory the core controls, so it only touches direct entries, through
// a descriptor of the data directory and without following symlinks.
// run/ is not touched: the core creates it after dropping privileges (a
// nested path would let a symlinked run/ redirect root's chown), and the
// launcher's own entries (launcher/, plugins/) are left alone.
func chownForCore(dataDir string) error {
	fd, err := unix.Open(dataDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open data directory %s: %w", dataDir, err)
	}
	defer unix.Close(fd)
	if err := unix.Fchown(fd, coreUID, coreGID); err != nil {
		return fmt.Errorf("chown %s: %w", dataDir, err)
	}
	for _, name := range []string{"smarthome.db", "smarthome.db-wal", "smarthome.db-shm", "secret.key", "backups"} {
		err := unix.Fchownat(fd, name, coreUID, coreGID, unix.AT_SYMLINK_NOFOLLOW)
		if err != nil && !errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("chown %s: %w", filepath.Join(dataDir, name), err)
		}
	}
	return nil
}

// stringList is a repeatable string flag.
type stringList []string

func (l *stringList) String() string     { return fmt.Sprint(*l) }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

func (l stringList) abs() ([]string, error) {
	out := make([]string, len(l))
	for i, d := range l {
		a, err := filepath.Abs(d)
		if err != nil {
			return nil, err
		}
		out[i] = a
	}
	return out, nil
}
