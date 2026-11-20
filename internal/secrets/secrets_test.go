package secrets

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newBox(t *testing.T) (*Box, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "secret.key")
	b, err := LoadOrCreate(p)
	if err != nil {
		t.Fatal(err)
	}
	return b, p
}

func TestSecretsRoundTrip(t *testing.T) {
	b, _ := newBox(t)
	x := []byte("hunter2")
	s1, err := b.Seal(x)
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := b.Seal(x)
	if s1 == s2 {
		t.Fatal("two seals identical")
	}
	if !strings.HasPrefix(s1, "v1:") {
		t.Fatalf("format: %s", s1)
	}
	got, err := b.Open(s1)
	if err != nil || !bytes.Equal(got, x) {
		t.Fatalf("open = %q, %v", got, err)
	}
}

func TestSecretsKeyFileMode(t *testing.T) {
	b, p := newBox(t)
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode().Perm())
	}
	if fi.Size() != 32 {
		t.Fatalf("size = %d", fi.Size())
	}
	s, _ := b.Seal([]byte("a"))
	b2, err := LoadOrCreate(p)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := b2.Open(s); err != nil || string(got) != "a" {
		t.Fatalf("second load differs: %v", err)
	}
}

func TestSecretsRejectsTampered(t *testing.T) {
	b, _ := newBox(t)
	s, _ := b.Seal([]byte("secret"))
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, "v1:"))
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0x01 // flip one bit in the GCM tag
	tampered := "v1:" + base64.StdEncoding.EncodeToString(raw)
	if _, err := b.Open(tampered); err == nil {
		t.Fatal("expected error for tampered input")
	}
	if _, err := b.Open("v2:abcd"); err == nil {
		t.Fatal("expected error for bad version")
	}
}

func TestReadKeyFile(t *testing.T) {
	_, p := newBox(t)
	key, err := ReadKeyFile(p)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if !bytes.Equal(key, raw) || len(key) != keySize {
		t.Fatal("key differs from the key file")
	}
	if _, err := ReadKeyFile(filepath.Join(t.TempDir(), "missing.key")); err == nil {
		t.Fatal("missing key file accepted")
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKeyFile(p); err == nil {
		t.Fatal("world-readable key file accepted")
	}
}
