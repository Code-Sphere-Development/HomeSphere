package backup

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"
)

func TestEncryptRoundTrip(t *testing.T) {
	secret := bytes.Repeat([]byte{7}, 32)
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3*chunkSize + 17} {
		plain := make([]byte, size)
		_, _ = rand.Read(plain)
		var enc, dec bytes.Buffer
		if err := Encrypt(&enc, bytes.NewReader(plain), secret); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(enc.Bytes(), plain[:min(size, 64)]) && size >= 16 {
			t.Fatalf("size %d: plaintext visible", size)
		}
		if err := Decrypt(&dec, bytes.NewReader(enc.Bytes()), secret); err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		if !bytes.Equal(dec.Bytes(), plain) {
			t.Fatalf("size %d: round trip differs", size)
		}
	}
}

func TestDecryptRefusesTampering(t *testing.T) {
	secret := bytes.Repeat([]byte{7}, 32)
	plain := bytes.Repeat([]byte("homesphere "), 3*chunkSize/10)
	var enc bytes.Buffer
	if err := Encrypt(&enc, bytes.NewReader(plain), secret); err != nil {
		t.Fatal(err)
	}
	e := enc.Bytes()
	chunk := 4 + 24 + chunkSize + 16
	start := len(EncryptedMagic) + saltSize
	cases := map[string][]byte{
		"wrong key":       nil,
		"flipped byte":    append(append([]byte{}, e[:len(e)-5]...), append([]byte{e[len(e)-5] ^ 1}, e[len(e)-4:]...)...),
		"cut after chunk": e[:start+chunk],
		"cut mid chunk":   e[:start+chunk/2],
		"dropped chunk":   append(append([]byte{}, e[:start]...), e[start+chunk:]...),
	}
	for name, data := range cases {
		key := secret
		if data == nil {
			data, key = e, bytes.Repeat([]byte{8}, 32)
		}
		if err := Decrypt(&bytes.Buffer{}, bytes.NewReader(data), key); !errors.Is(err, ErrDecrypt) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := Decrypt(&bytes.Buffer{}, bytes.NewReader([]byte("SQLite format 3\x00")), secret); !errors.Is(err, ErrNotEncrypted) {
		t.Errorf("plain database: %v", err)
	}
}
