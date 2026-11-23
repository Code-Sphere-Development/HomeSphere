package market

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestKeyRoundTrip(t *testing.T) {
	sk, pk, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	pk2, err := ParsePublicKey(pk.String())
	if err != nil || pk2.ID() != pk.ID() || !pk2.Key.Equal(pk.Key) {
		t.Fatalf("public key round trip: %v", err)
	}
	sk2, err := ParseSecretKey(sk.String())
	if err != nil || !sk2.Public().Key.Equal(pk.Key) {
		t.Fatalf("secret key round trip: %v", err)
	}
	if len(pk.ID()) != 16 {
		t.Fatalf("ID length = %d", len(pk.ID()))
	}
}

func TestKeyIDKnownVector(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	pk, err := ParsePublicKey("smarthome-market-v1:" + base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if want := hex.EncodeToString(sum[:8]); pk.ID() != want {
		t.Fatalf("ID = %s, want %s", pk.ID(), want)
	}
}

func TestParseKeyRejects(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(make([]byte, 32))
	for _, s := range []string{"", good, "smarthome-market-v1:", "smarthome-market-v1:!!!",
		"smarthome-market-v1:" + base64.StdEncoding.EncodeToString(make([]byte, 31)),
		"smarthome-market-secret-v1:" + good} {
		if _, err := ParsePublicKey(s); err == nil {
			t.Errorf("ParsePublicKey(%q) accepted", s)
		}
	}
	// Secret key whose public half does not belong to the seed.
	bad := make([]byte, 64)
	if _, err := ParseSecretKey("smarthome-market-secret-v1:" + base64.StdEncoding.EncodeToString(bad)); err == nil {
		t.Error("inconsistent secret key accepted")
	}
	if _, err := ParseSecretKey("smarthome-market-secret-v1:" + good); err == nil {
		t.Error("32-byte secret key accepted")
	}
}

func TestVerifyRejects(t *testing.T) {
	sk, pk, _ := GenerateKey()
	_, other, _ := GenerateKey()
	data := []byte(`{"format":1}`)
	sig := Sign(sk, data)
	if err := Verify(pk, data, sig); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	flipped := append([]byte(nil), data...)
	flipped[2] ^= 1
	cases := map[string]error{
		"wrong key":   Verify(other, data, sig),
		"flipped":     Verify(pk, flipped, sig),
		"truncated":   Verify(pk, data, sig[:len(sig)-8]),
		"not base64":  Verify(pk, data, "***not base64***"),
		"empty":       Verify(pk, data, ""),
		"empty key":   Verify(PublicKey{}, data, sig),
		"long sig":    Verify(pk, data, base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize+1))),
		"two newline": Verify(pk, data, sig+"\n\n"),
	}
	for name, err := range cases {
		if !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: err = %v, want ErrBadSignature", name, err)
		}
	}
}

func TestSigTrailingNewline(t *testing.T) {
	sk, pk, _ := GenerateKey()
	data := []byte("x")
	sig := Sign(sk, data)
	if strings.Contains(sig, "\n") {
		t.Fatal("Sign output must be a single line without newline")
	}
	if err := Verify(pk, data, sig+"\n"); err != nil {
		t.Fatalf("trailing newline rejected: %v", err)
	}
}
