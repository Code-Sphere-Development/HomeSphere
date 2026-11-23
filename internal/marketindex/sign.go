// Package marketindex holds the signed package index format of the marketplace:
// keys, signatures and index validation. It is a leaf package (standard
// library plus internal/launcher and internal/version) so that the app
// supervisor can verify indexes without pulling in the core.
package marketindex

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	publicKeyPrefix = "smarthome-market-v1:"
	secretKeyPrefix = "smarthome-market-secret-v1:"
)

// ErrBadSignature is returned by Verify for every kind of invalid signature.
var ErrBadSignature = errors.New("market: ungültige Signatur")

// PublicKey is the Ed25519 key a source is verified with.
type PublicKey struct{ Key ed25519.PublicKey }

// SecretKey is the publisher's Ed25519 key; it never leaves the publisher.
type SecretKey struct{ Key ed25519.PrivateKey }

// ParsePublicKey parses "smarthome-market-v1:<base64 of 32 bytes>".
func ParsePublicKey(s string) (PublicKey, error) {
	raw, err := decodeKey(strings.TrimSpace(s), publicKeyPrefix, ed25519.PublicKeySize)
	if err != nil {
		return PublicKey{}, fmt.Errorf("öffentlicher Schlüssel: %w", err)
	}
	return PublicKey{Key: ed25519.PublicKey(raw)}, nil
}

// String returns the text form of the key.
func (k PublicKey) String() string {
	return publicKeyPrefix + base64.StdEncoding.EncodeToString(k.Key)
}

// ID is the key ID shown in the UI: the first 8 bytes of SHA-256 over the
// public key, lower hex.
func (k PublicKey) ID() string {
	sum := sha256.Sum256(k.Key)
	return hex.EncodeToString(sum[:8])
}

// ParseSecretKey parses "smarthome-market-secret-v1:<base64 of 64 bytes>".
func ParseSecretKey(s string) (SecretKey, error) {
	raw, err := decodeKey(strings.TrimSpace(s), secretKeyPrefix, ed25519.PrivateKeySize)
	if err != nil {
		return SecretKey{}, fmt.Errorf("privater Schlüssel: %w", err)
	}
	key := ed25519.PrivateKey(raw)
	// The last 32 bytes must be the public half of the seed; a mismatch would
	// sign with a key nobody can verify.
	if !key.Public().(ed25519.PublicKey).Equal(ed25519.NewKeyFromSeed(key.Seed()).Public()) {
		return SecretKey{}, errors.New("privater Schlüssel: Seed und öffentlicher Teil passen nicht zusammen")
	}
	return SecretKey{Key: key}, nil
}

// String returns the text form of the key.
func (k SecretKey) String() string {
	return secretKeyPrefix + base64.StdEncoding.EncodeToString(k.Key)
}

// Public returns the matching public key.
func (k SecretKey) Public() PublicKey {
	return PublicKey{Key: k.Key.Public().(ed25519.PublicKey)}
}

// GenerateKey creates a new key pair.
func GenerateKey() (SecretKey, PublicKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return SecretKey{}, PublicKey{}, err
	}
	return SecretKey{Key: priv}, PublicKey{Key: pub}, nil
}

func decodeKey(s, prefix string, size int) ([]byte, error) {
	rest, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return nil, fmt.Errorf("Präfix %q fehlt", prefix)
	}
	raw, err := base64.StdEncoding.DecodeString(rest)
	if err != nil {
		return nil, fmt.Errorf("kein gültiges Base64: %w", err)
	}
	if len(raw) != size {
		return nil, fmt.Errorf("falsche Länge: %d Byte statt %d", len(raw), size)
	}
	return raw, nil
}

// Sign signs the exact bytes of data and returns the one-line base64 form
// stored in index.json.sig.
func Sign(sk SecretKey, data []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(sk.Key, data))
}

// Verify checks sig (std base64, one trailing newline allowed) over the exact
// bytes of data. Every failure wraps ErrBadSignature.
func Verify(pk PublicKey, data []byte, sig string) error {
	if len(pk.Key) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: kein Schlüssel", ErrBadSignature)
	}
	sig = strings.TrimSuffix(strings.TrimSuffix(sig, "\n"), "\r")
	raw, err := base64.StdEncoding.DecodeString(sig)
	// The decoder skips CR/LF inside the text; the format is exactly one line.
	if err != nil || strings.ContainsAny(sig, "\r\n") || len(raw) != ed25519.SignatureSize {
		return fmt.Errorf("%w: Format", ErrBadSignature)
	}
	if !ed25519.Verify(pk.Key, data, raw) {
		return ErrBadSignature
	}
	return nil
}

// OfficialKey is the public key of the official source (spec §4.4), shared by
// the core and the app supervisor's trust root. Empty while there is none.
var OfficialKey string
