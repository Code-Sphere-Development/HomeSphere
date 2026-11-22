package supervisor

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestSocketPermissions(t *testing.T) {
	base, err := os.MkdirTemp("", "sv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	dir := filepath.Join(base, "run")
	sock := filepath.Join(dir, "s.sock")

	ln, err := ListenSocket(sock, os.Getegid())
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(sock); fi.Mode().Perm() != 0o660 || fi.Mode()&os.ModeSocket == 0 {
		t.Errorf("socket mode = %v", fi.Mode())
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o750 {
		t.Errorf("dir mode = %v", fi.Mode())
	}
	if os.Geteuid() == 0 {
		st := mustStat(t, sock)
		if st.Gid != uint32(os.Getegid()) {
			t.Errorf("socket gid = %d", st.Gid)
		}
	}
	// A live socket is not taken over.
	if _, err := ListenSocket(sock, os.Getegid()); err == nil {
		t.Error("a live socket was replaced")
	}
	// A stale socket (listener gone, file left) is replaced.
	ul := ln.(interface{ SetUnlinkOnClose(bool) })
	ul.SetUnlinkOnClose(false)
	ln.Close()
	if _, err := os.Lstat(sock); err != nil {
		t.Fatal("expected a stale socket file")
	}
	ln2, err := ListenSocket(sock, os.Getegid())
	if err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	ln2.Close()
}

func TestSocketRefusesNonSocket(t *testing.T) {
	base, err := os.MkdirTemp("", "sv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ListenSocket(file, os.Getegid()); err == nil {
		t.Error("regular file accepted")
	}
	if b, _ := os.ReadFile(file); string(b) != "x" {
		t.Error("regular file was touched")
	}
	sub := filepath.Join(base, "dirsock")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ListenSocket(sub, os.Getegid()); err == nil {
		t.Error("directory accepted")
	}
	if fi, err := os.Stat(sub); err != nil || !fi.IsDir() {
		t.Error("directory was touched")
	}
}

func mustStat(t *testing.T, p string) *syscall.Stat_t {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t)
}
