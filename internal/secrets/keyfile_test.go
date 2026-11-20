package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// existingKey creates a valid key file and returns its path.
func existingKey(t *testing.T) string {
	t.Helper()
	_, p := newBox(t)
	return p
}

func wantRefused(t *testing.T, path, hint string) {
	t.Helper()
	_, err := LoadOrCreate(path)
	if err == nil {
		t.Fatalf("LoadOrCreate(%s) accepted the key file", path)
	}
	if !strings.Contains(err.Error(), hint) {
		t.Fatalf("error %q does not mention %q", err, hint)
	}
}

func TestKeyFileRefusesSymlink(t *testing.T) {
	real := existingKey(t)
	link := filepath.Join(t.TempDir(), "secret.key")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, link, "symlink")
}

func TestKeyFileRefusesDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "secret.key")
	if err := os.Symlink(filepath.Join(dir, "planted"), link); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, link, "symlink")
	if _, err := os.Lstat(filepath.Join(dir, "planted")); err == nil {
		t.Fatal("key written through a dangling symlink")
	}
}

func TestKeyFileRefusesNonRegular(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secret.key")
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	wantRefused(t, p, "regular file")
}

func TestKeyFileRefusesWideMode(t *testing.T) {
	for _, mode := range []os.FileMode{0o644, 0o640, 0o604, 0o700} {
		p := existingKey(t)
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		wantRefused(t, p, "chmod 600")
	}
}

func TestKeyFileAcceptsReadOnly(t *testing.T) {
	p := existingKey(t)
	if err := os.Chmod(p, 0o400); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(p); err != nil {
		t.Fatal(err)
	}
}
