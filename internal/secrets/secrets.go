// Package secrets encrypts small secrets at rest with AES-256-GCM.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	keySize = 32
	prefix  = "v1:"
)

// Box seals and opens secrets with a key loaded from a key file.
type Box struct {
	aead cipher.AEAD
}

// LoadOrCreate loads the 32-byte key at path, creating it (mode 0600) if
// absent. An existing key file must be a regular file (not a symlink),
// owned by the current user and not accessible to anyone else (mode 0600
// or 0400); otherwise LoadOrCreate refuses it and says how to fix it.
func LoadOrCreate(path string) (*Box, error) {
	key, err := readKey(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, keySize)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		// O_EXCL also fails on a (dangling) symlink: never write through one.
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, 0o600)
		if err != nil {
			if errors.Is(err, os.ErrExist) { // lost a creation race, or a symlink: check what is there
				key, err = readKey(path)
				if err != nil {
					return nil, err
				}
				return boxFromKey(path, key)
			}
			return nil, fmt.Errorf("secrets: create key: %w", err)
		}
		_, werr := f.Write(key)
		cerr := f.Close()
		if werr != nil || cerr != nil {
			os.Remove(path)
			return nil, fmt.Errorf("secrets: write key: %w", errors.Join(werr, cerr))
		}
	} else if err != nil {
		return nil, err
	}
	return boxFromKey(path, key)
}

// ReadKeyFile returns the key of the key file at path, checked like
// LoadOrCreate does (it never creates one). It is the recovery key an
// administrator keeps to read sealed secrets of a restored database on
// another installation; never log it.
func ReadKeyFile(path string) ([]byte, error) {
	key, err := readKey(path)
	if err != nil {
		return nil, err
	}
	if len(key) != keySize {
		return nil, fmt.Errorf("secrets: key file %s has %d bytes, want %d", path, len(key), keySize)
	}
	return key, nil
}

// readKey checks the key file (see LoadOrCreate) and reads it without
// following a symlink. A missing file yields an error wrapping
// os.ErrNotExist.
func readKey(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("secrets: key file: %w", err)
	}
	if err := checkKeyFile(path, fi); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|oNoFollow, 0)
	if err != nil {
		return nil, fmt.Errorf("secrets: read key: %w", err)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("secrets: read key: %w", err)
	}
	if !os.SameFile(fi, opened) {
		return nil, fmt.Errorf("secrets: key file %s was replaced while being read", path)
	}
	key, err := io.ReadAll(io.LimitReader(f, keySize+1))
	if err != nil {
		return nil, fmt.Errorf("secrets: read key: %w", err)
	}
	return key, nil
}

func checkKeyFile(path string, fi os.FileInfo) error {
	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("secrets: key file %s is a symlink; replace it with the key file itself", path)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("secrets: key file %s is not a regular file", path)
	}
	if err := checkOwner(path, fi); err != nil {
		return err
	}
	if fi.Mode().Perm()&^0o600 != 0 {
		return fmt.Errorf("secrets: key file %s has mode %04o, readable by others; run: chmod 600 %s",
			path, fi.Mode().Perm(), path)
	}
	return nil
}

func boxFromKey(path string, key []byte) (*Box, error) {
	if len(key) != keySize {
		return nil, fmt.Errorf("secrets: key file %s has %d bytes, want %d", path, len(key), keySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plaintext and returns "v1:<base64(nonce|ciphertext)>".
func (b *Box) Seal(plaintext []byte) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.aead.Seal(nonce, nonce, plaintext, nil)
	return prefix + base64.StdEncoding.EncodeToString(out), nil
}

// Open decrypts a value produced by Seal; tampered input yields an error.
func (b *Box) Open(sealed string) ([]byte, error) {
	rest, ok := strings.CutPrefix(sealed, prefix)
	if !ok {
		return nil, errors.New("secrets: unsupported format")
	}
	raw, err := base64.StdEncoding.DecodeString(rest)
	if err != nil {
		return nil, fmt.Errorf("secrets: decode: %w", err)
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns+b.aead.Overhead() {
		return nil, errors.New("secrets: ciphertext too short")
	}
	pt, err := b.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return nil, errors.New("secrets: decryption failed")
	}
	return pt, nil
}
