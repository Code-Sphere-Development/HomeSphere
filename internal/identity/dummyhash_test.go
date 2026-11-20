package identity

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestDummyHashFallsBackOnError: if hashing fails, the timing dummy is
// the precomputed hash, which verifies with the production parameters.
func TestDummyHashFallsBackOnError(t *testing.T) {
	h := newDummyHash(func(string) (string, error) { return "", errors.New("no entropy") })
	if h != fallbackDummyHash {
		t.Fatalf("got %q, want the fallback", h)
	}
	want := fmt.Sprintf("$m=%d,t=%d,p=%d$", argonMemory, argonTime, argonThreads)
	if !strings.Contains(h, want) {
		t.Fatalf("fallback %q lacks production parameters %s", h, want)
	}
	if ok, err := VerifyPassword(h, "dummy-password-for-timing"); err != nil || !ok {
		t.Fatalf("fallback does not verify: %v %v", ok, err)
	}
}

// TestDummyHashLazy: the dummy is computed on first use (not at package
// init, which every process importing identity would pay for) and then
// reused.
func TestDummyHashLazy(t *testing.T) {
	calls := 0
	l := lazyHash{hash: func(pw string) (string, error) { calls++; return HashPassword(pw) }}
	if calls != 0 {
		t.Fatal("computed before use")
	}
	a, b := l.get(), l.get()
	if calls != 1 || a != b || a == fallbackDummyHash {
		t.Fatalf("calls=%d a=%q b=%q", calls, a, b)
	}
}

// TestWarmTimingDummy: warming computes the shared dummy, so a later
// sign-in finds it ready.
func TestWarmTimingDummy(t *testing.T) {
	WarmTimingDummy()
	if dummy.value == "" {
		t.Fatal("dummy not computed")
	}
}

// TestWeakHashingForTests: weak hashes are valid Argon2id with the cheap
// parameters and verify like any other.
func TestWeakHashingForTests(t *testing.T) {
	UseWeakHashingForTests()
	defer weakHashing.Store(false)
	h, err := HashPassword("pw")
	if err != nil || !strings.Contains(h, "$m=64,t=1,p=1$") {
		t.Fatalf("%q %v", h, err)
	}
	if ok, err := VerifyPassword(h, "pw"); !ok || err != nil {
		t.Fatalf("verify: %v %v", ok, err)
	}
}

// TestFullHashingByDefault: without the test switch, password hashes use
// the production parameters.
func TestFullHashingByDefault(t *testing.T) {
	weakHashing.Store(false)
	h, err := HashPassword("pw")
	want := fmt.Sprintf("$m=%d,t=%d,p=%d$", argonMemory, argonTime, argonThreads)
	if err != nil || want != "$m=65536,t=3,p=2$" || !strings.Contains(h, want) {
		t.Fatalf("%q %v, want %s", h, err, want)
	}
}
