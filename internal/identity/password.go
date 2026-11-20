// Package identity manages users, roles and credentials.
package identity

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory  = 64 * 1024 // KiB = 64 MiB
	argonTime    = 3
	argonThreads = 2
	argonKeyLen  = 32
	argonSaltLen = 16
)

var b64 = base64.RawStdEncoding

// weakHashing: see UseWeakHashingForTests. Only honoured inside a test
// binary (testing.Testing).
var weakHashing atomic.Bool

// UseWeakHashingForTests makes new password, PIN and recovery-code hashes
// cheap (Argon2id with 64 KiB, t=1, p=1), so test suites that create and
// sign in many users run quickly, notably under -race. Call it only from a
// TestMain: outside a test binary it panics, and hashArgon2id ignores the
// switch there anyway, so a production binary always hashes with the full
// parameters. VerifyPassword checks a hash with the parameters stored in
// it, so a weak hash would verify anywhere; weak hashes exist only in the
// throwaway databases of tests and never reach a real installation.
func UseWeakHashingForTests() {
	if !testing.Testing() {
		panic("identity: UseWeakHashingForTests called outside a test binary")
	}
	weakHashing.Store(true)
}

// HashPassword returns an Argon2id hash in PHC format.
func HashPassword(pw string) (string, error) {
	return hashArgon2id(pw, argonMemory, argonTime, argonThreads)
}

// hashArgon2id hashes pw with the given Argon2id parameters (PHC format;
// VerifyPassword reads the parameters from the hash).
func hashArgon2id(pw string, memory, time uint32, threads uint8) (string, error) {
	if weakHashing.Load() && testing.Testing() {
		memory, time, threads = 64, 1, 1
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("identity: salt: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, time, memory, threads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, memory, time, threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword checks pw against a PHC Argon2id hash in constant time.
// A malformed hash yields an error; a mismatch yields (false, nil).
func VerifyPassword(hash, pw string) (bool, error) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false, errors.New("identity: malformed password hash")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("identity: unsupported argon2 version")
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m == 0 || t == 0 || p == 0 {
		return false, errors.New("identity: malformed argon2 parameters")
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, errors.New("identity: malformed salt")
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false, errors.New("identity: malformed hash")
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
