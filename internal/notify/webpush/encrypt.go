// Package webpush delivers notifications as Web Push messages (RFC 8030):
// the payload is encrypted for the browser (RFC 8291, aes128gcm), the
// request is authorized with a VAPID JWT (RFC 8292), and every push
// service address is checked against SSRF (Guard).
package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	// RecordSize is the record size of the single record of a message
	// (RFC 8188); push services accept bodies up to 4096 bytes.
	RecordSize = 4096
	// MaxPayload is the longest plaintext that fits the single record:
	// the record minus the 86-byte header, the delimiter and the GCM tag.
	MaxPayload = RecordSize - headerLen - 1 - 16

	authLen   = 16
	saltLen   = 16
	pubKeyLen = 65 // uncompressed P-256 point
	headerLen = saltLen + 4 + 1 + pubKeyLen
)

// ErrPayloadTooLarge is returned by Encrypt for a payload over MaxPayload.
var ErrPayloadTooLarge = errors.New("webpush: payload too large")

// Encrypt encrypts payload for the browser subscription with the public
// key p256dh (uncompressed P-256 point, 65 bytes) and the authentication
// secret auth (16 bytes) per RFC 8291 and returns the request body
// (aes128gcm: header, one record). A fresh ephemeral key and salt are used
// for every message.
func Encrypt(payload, p256dh, auth []byte) ([]byte, error) {
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	return encrypt(payload, p256dh, auth, eph, salt)
}

// encrypt is Encrypt with the sender key and the salt given (the RFC's test
// vector fixes both).
func encrypt(payload, p256dh, auth []byte, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, ErrPayloadTooLarge
	}
	if len(auth) != authLen {
		return nil, fmt.Errorf("webpush: auth secret must be %d bytes", authLen)
	}
	ua, err := ecdh.P256().NewPublicKey(p256dh) // also validates the point is on the curve
	if err != nil {
		return nil, fmt.Errorf("webpush: invalid p256dh: %w", err)
	}
	secret, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()

	// PRK_key = HKDF-Extract(auth_secret, ecdh_secret);
	// IKM = HKDF-Expand(PRK_key, "WebPush: info" 0x00 ua_public as_public, 32)
	prkKey, err := hkdf.Extract(sha256.New, secret, auth)
	if err != nil {
		return nil, err
	}
	keyInfo := append([]byte("WebPush: info\x00"), p256dh...)
	keyInfo = append(keyInfo, asPub...)
	ikm, err := hkdf.Expand(sha256.New, prkKey, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher([]byte(cek))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// Single (last) record: the data followed by the delimiter 0x02.
	record := append(append(make([]byte, 0, len(payload)+1), payload...), 0x02)

	out := make([]byte, 0, headerLen+len(record)+gcm.Overhead())
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, RecordSize)
	out = append(out, byte(len(asPub)))
	out = append(out, asPub...)
	return gcm.Seal(out, []byte(nonce), record, nil), nil
}

// DecodeKey decodes a base64url value of a browser subscription (the
// browser omits the padding; padded input is accepted too).
func DecodeKey(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// ValidateKeys checks the keys of a browser subscription: p256dh must be a
// valid uncompressed P-256 point, auth 16 bytes.
func ValidateKeys(p256dh, auth string) error {
	pk, err := DecodeKey(p256dh)
	if err != nil {
		return errors.New("p256dh is not base64url")
	}
	if _, err := ecdh.P256().NewPublicKey(pk); err != nil {
		return errors.New("p256dh is not a P-256 public key")
	}
	a, err := DecodeKey(auth)
	if err != nil || len(a) != authLen {
		return errors.New("auth must be 16 bytes, base64url")
	}
	return nil
}
