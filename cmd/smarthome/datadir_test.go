package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"smarthome/internal/paths"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode()
}

func TestPrepareOwnDataDirAndCore(t *testing.T) {
	l := paths.New(filepath.Join(t.TempDir(), "data"))
	if err := os.MkdirAll(l.Backups(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(l.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := prepareOwnDataDir(l); err != nil {
		t.Fatal(err)
	}
	if err := hardenCoreDir(l); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{l.Root, l.Core(), l.Backups()} {
		if m := mode(t, p); m != os.ModeDir|0o700 {
			t.Fatalf("%s mode %v", p, m)
		}
	}
}

func TestHardenCoreDirCreates(t *testing.T) {
	l := paths.New(t.TempDir())
	if err := hardenCoreDir(l); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, l.Backups()); m != os.ModeDir|0o700 {
		t.Fatalf("backups mode %v", m)
	}
}

func TestDataDirRefusesSymlinks(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(real, "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "data")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := prepareOwnDataDir(paths.New(link)); err == nil {
		t.Fatal("symlinked data dir accepted")
	}
	l := paths.New(filepath.Join(base, "data2"))
	if err := os.Mkdir(l.Root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(real, "inner"), l.Core()); err != nil {
		t.Fatal(err)
	}
	if err := hardenCoreDir(l); err == nil {
		t.Fatal("symlinked core dir accepted")
	}
}

func TestRefuseLegacyLayout(t *testing.T) {
	l := paths.New(t.TempDir())
	if err := refuseLegacyLayout(l); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(l.Root, "smarthome.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := refuseLegacyLayout(l); err == nil {
		t.Fatal("old smarthome.db location accepted")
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

func TestCheckDBOwner(t *testing.T) {
	p := filepath.Join(t.TempDir(), "smarthome.db")
	if err := checkDBOwner(p); err == nil {
		t.Fatal("missing database accepted")
	}
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkDBOwner(p); err != nil {
		t.Fatalf("own database refused: %v", err)
	}
}

func TestParseUnlockArgsBothOrders(t *testing.T) {
	for _, args := range [][]string{
		{"--data-dir", "/srv/data", "anna"},
		{"anna", "--data-dir", "/srv/data"},
		{"anna", "--data-dir=/srv/data"},
	} {
		dir, user, err := parseUnlockArgs(args)
		if err != nil || dir != "/srv/data" || user != "anna" {
			t.Errorf("%v: %q %q %v", args, dir, user, err)
		}
	}
	if dir, user, err := parseUnlockArgs([]string{"anna"}); err != nil || dir != "./data" || user != "anna" {
		t.Errorf("default dir: %q %q %v", dir, user, err)
	}
	for _, args := range [][]string{{}, {"anna", "berta"}, {"anna", "--data-dir", "/d", "berta"}, {"--nope", "anna"}} {
		if _, _, err := parseUnlockArgs(args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestParseOfflineArgsAnyOrder(t *testing.T) {
	for _, args := range [][]string{
		{"--data-dir", "/srv/data", "--dry-run", "--plugin-dir", "/p1", "/tmp/cfg", "--plugin-dir=/p2"},
		{"/tmp/cfg", "--dry-run", "--plugin-dir", "/p1", "--data-dir", "/srv/data", "--plugin-dir", "/p2"},
		{"--dry-run", "--plugin-dir=/p1", "--plugin-dir=/p2", "/tmp/cfg", "--data-dir=/srv/data"},
	} {
		o, err := parseOfflineArgs("import", args, true, true)
		if err != nil || o.dataDir != "/srv/data" || o.arg != "/tmp/cfg" || !o.dryRun || fmt.Sprint(o.pluginDirs) != "[/p1 /p2]" {
			t.Errorf("%v: %+v %v", args, o, err)
		}
	}
	o, err := parseOfflineArgs("export", []string{"/tmp/out"}, false, true)
	wantPlugins, _ := filepath.Abs("./plugins")
	if err != nil || o.dataDir != "./data" || o.arg != "/tmp/out" || o.dryRun || fmt.Sprint(o.pluginDirs) != "["+wantPlugins+"]" {
		t.Errorf("defaults: %+v %v", o, err)
	}
	for _, args := range [][]string{{}, {"a", "b"}, {"--nope", "a"}} {
		if _, err := parseOfflineArgs("import", args, true, true); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if _, err := parseOfflineArgs("export", []string{"--dry-run", "/tmp/out"}, false, true); err == nil {
		t.Error("--dry-run accepted by export")
	}
	if _, err := parseOfflineArgs("restore", []string{"--plugin-dir", "/p", "/tmp/x.db"}, false, false); err == nil {
		t.Error("--plugin-dir accepted by restore")
	}
}
