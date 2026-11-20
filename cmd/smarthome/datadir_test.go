package main

import (
	"os"
	"path/filepath"
	"testing"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode()
}

func TestHardenDataDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := hardenDataDir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, dir); m != os.ModeDir|0o700 {
		t.Fatalf("data dir mode %v", m)
	}
	if m := mode(t, filepath.Join(dir, "backups")); m != os.ModeDir|0o700 {
		t.Fatalf("backups mode %v", m)
	}
	if err := hardenDataDir(dir, 0o711); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, dir); m != os.ModeDir|0o711 {
		t.Fatalf("data dir mode %v", m)
	}
}

func TestHardenDataDirCreatesBackups(t *testing.T) {
	dir := t.TempDir()
	if err := hardenDataDir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, filepath.Join(dir, "backups")); m != os.ModeDir|0o700 {
		t.Fatalf("backups mode %v", m)
	}
}

func TestHardenDataDirRefusesSymlink(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "data")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := hardenDataDir(link, 0o700); err == nil {
		t.Fatal("symlinked data dir accepted")
	}
}

func TestHardenDBFiles(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "smarthome.db")
	for _, p := range []string{db, db + "-wal"} { // no -shm: missing files are fine
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := hardenDBFiles(db); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{db, db + "-wal"} {
		if m := mode(t, p); m != 0o600 {
			t.Fatalf("%s mode %v", p, m)
		}
	}
}
