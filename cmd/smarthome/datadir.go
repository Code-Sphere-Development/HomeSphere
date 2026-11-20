package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"smarthome/internal/paths"
)

// Core user of an isolated installation (started as root, see
// internal/launcher).
const (
	coreUID = 10000
	coreGID = 10000
)

// refuseLegacyLayout stops serve while core files sit at their location
// before the core/ subdirectory (no migration: nothing was deployed).
func refuseLegacyLayout(l paths.Layout) error {
	for _, p := range l.LegacyFiles() {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("found %s at its old location; move it (and its -wal/-shm files) into %s", p, l.Core())
		}
	}
	return nil
}

// prepareOwnDataDir is the data directory without isolation: a real
// directory owned by the current user, mode 0700.
func prepareOwnDataDir(l paths.Layout) error {
	if err := os.MkdirAll(l.Root, 0o700); err != nil {
		return err
	}
	if err := checkOwnDir(l.Root); err != nil {
		return err
	}
	return os.Chmod(l.Root, 0o700)
}

// hardenCoreDir makes core/ and core/backups real directories of the
// current user with mode 0700, creating them if missing.
func hardenCoreDir(l paths.Layout) error {
	for _, dir := range []string{l.Core(), l.Backups()} {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := checkOwnDir(dir); err != nil {
			return err
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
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

// checkDBOwner refuses to open the database as a different user than its
// owner (as root it would leave root-owned -wal/-shm files the core cannot
// open).
func checkDBOwner(dbPath string) error {
	fi, err := os.Stat(dbPath)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("%s is owned by uid %d; run this command as that user (e.g. docker exec -u %d …)",
			dbPath, st.Uid, st.Uid)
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
