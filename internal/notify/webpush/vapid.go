package webpush

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"
)

// MaxJWTLifetime is how long a VAPID JWT is valid (RFC 8292 allows at
// most 24 hours; shorter is safer).
const MaxJWTLifetime = 12 * time.Hour

// Keys is the VAPID key pair (P-256) that identifies this core to push
// services; browsers bind a subscription to its public key.
type Keys struct{ priv *ecdsa.PrivateKey }

// GenerateKeys creates a new key pair.
func GenerateKeys() (*Keys, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Keys{k}, nil
}

// ParseKeys restores a key pair from the 32-byte private scalar (Marshal).
func ParseKeys(d []byte) (*Keys, error) {
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), d)
	if err != nil {
		return nil, fmt.Errorf("webpush: invalid VAPID private key: %w", err)
	}
	return &Keys{k}, nil
}

// Marshal returns the 32-byte private scalar. It is a secret: seal it
// before storing, never log it.
func (k *Keys) Marshal() ([]byte, error) { return k.priv.Bytes() }

// PublicKey is the application server key as browsers want it for
// pushManager.subscribe: the uncompressed point, base64url without padding.
func (k *Keys) PublicKey() string {
	b, _ := k.priv.PublicKey.Bytes()
	return base64.RawURLEncoding.EncodeToString(b)
}

// JWT returns the ES256 JWT for pushes to endpoint: aud is the endpoint's
// origin, exp at most MaxJWTLifetime after now, sub the contact (mailto: or
// https: URL).
func (k *Keys) JWT(endpoint, subject string, now time.Time, lifetime time.Duration) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("webpush: invalid endpoint")
	}
	if lifetime <= 0 || lifetime > MaxJWTLifetime {
		lifetime = MaxJWTLifetime
	}
	hdr, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	claims, _ := json.Marshal(map[string]any{
		"aud": u.Scheme + "://" + u.Host,
		"exp": now.Add(lifetime).Unix(),
		"sub": subject,
	})
	enc := base64.RawURLEncoding
	signing := enc.EncodeToString(hdr) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	der, err := ecdsa.SignASN1(rand.Reader, k.priv, sum[:])
	if err != nil {
		return "", err
	}
	var sig struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &sig); err != nil {
		return "", err
	}
	raw := make([]byte, 64) // R||S, 32 bytes each (JWS ES256)
	sig.R.FillBytes(raw[:32])
	sig.S.FillBytes(raw[32:])
	return signing + "." + enc.EncodeToString(raw), nil
}

// Authorization is the Authorization header value of RFC 8292.
func (k *Keys) Authorization(endpoint, subject string, now time.Time) (string, error) {
	jwt, err := k.JWT(endpoint, subject, now, MaxJWTLifetime)
	if err != nil {
		return "", err
	}
	return "vapid t=" + jwt + ", k=" + k.PublicKey(), nil
}

// VerifyJWT checks the signature of an ES256 JWT with the public key pub
// (as PublicKey returns it) and returns its claims; for tests and tooling.
func VerifyJWT(jwt string, pub *ecdsa.PublicKey) (map[string]any, error) {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("webpush: malformed JWT")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return nil, fmt.Errorf("webpush: malformed JWT signature")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return nil, fmt.Errorf("webpush: bad JWT signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	var claims map[string]any
	return claims, json.Unmarshal(raw, &claims)
}
