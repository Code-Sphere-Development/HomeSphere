package backup

import (
	"bufio"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

// Encrypted backups (copies to a remote target): the database file sealed
// with a key derived from the installation's secret key, so the remote
// side never sees the data and the recovery key the administrator keeps
// anyway also opens these copies.
//
// Format: magic, 32-byte salt, then chunks of [4-byte length][24-byte
// nonce][ciphertext of up to chunkSize bytes]. The key is HKDF-SHA256 of
// the secret key with the salt; every chunk is XChaCha20-Poly1305 with its
// index and a final flag as additional data, so chunks cannot be dropped,
// reordered or the file cut short unnoticed.

// EncryptedMagic starts every encrypted backup.
const EncryptedMagic = "HSBACKUP1\n"

// EncryptedSuffix is the file name suffix of encrypted backups.
const EncryptedSuffix = ".enc"

const (
	chunkSize  = 64 << 10
	saltSize   = 32
	hkdfInfo   = "homesphere backup v1"
	maxChunkCT = chunkSize + chacha20poly1305.Overhead
)

// ErrNotEncrypted: the data does not start with EncryptedMagic.
var ErrNotEncrypted = errors.New("backup: not an encrypted backup")

// ErrDecrypt: wrong key, or the file was changed or cut short.
var ErrDecrypt = errors.New("backup: cannot decrypt (wrong key, or the file is damaged)")

func backupKey(secret, salt []byte) ([]byte, error) {
	return hkdf.Key(sha256.New, secret, salt, hkdfInfo, chacha20poly1305.KeySize)
}

func chunkAD(index uint64, final bool) []byte {
	ad := make([]byte, 9)
	binary.BigEndian.PutUint64(ad, index)
	if final {
		ad[8] = 1
	}
	return ad
}

// Encrypt writes src encrypted with a key derived from secret to dst.
func Encrypt(dst io.Writer, src io.Reader, secret []byte) error {
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	key, err := backupKey(secret, salt)
	if err != nil {
		return err
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(dst, EncryptedMagic); err != nil {
		return err
	}
	if _, err := dst.Write(salt); err != nil {
		return err
	}
	r := bufio.NewReaderSize(src, chunkSize)
	buf := make([]byte, chunkSize)
	for index := uint64(0); ; index++ {
		n, err := io.ReadFull(r, buf)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return err
		}
		// Final when this chunk is not full or nothing follows.
		final := n < chunkSize
		if !final {
			if _, perr := r.Peek(1); perr != nil {
				if !errors.Is(perr, io.EOF) {
					return perr
				}
				final = true
			}
		}
		nonce := make([]byte, chacha20poly1305.NonceSizeX)
		if _, err := rand.Read(nonce); err != nil {
			return err
		}
		ct := aead.Seal(nil, nonce, buf[:n], chunkAD(index, final))
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(ct)))
		for _, part := range [][]byte{hdr[:], nonce, ct} {
			if _, err := dst.Write(part); err != nil {
				return err
			}
		}
		if final {
			return nil
		}
	}
}

// Decrypt writes the plaintext of an encrypted backup src to dst.
// ErrNotEncrypted if src is no encrypted backup, ErrDecrypt for a wrong
// key or a changed or truncated file.
func Decrypt(dst io.Writer, src io.Reader, secret []byte) error {
	r := bufio.NewReader(src)
	magic := make([]byte, len(EncryptedMagic))
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != EncryptedMagic {
		return ErrNotEncrypted
	}
	salt := make([]byte, saltSize)
	if _, err := io.ReadFull(r, salt); err != nil {
		return ErrDecrypt
	}
	key, err := backupKey(secret, salt)
	if err != nil {
		return err
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return err
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	for index := uint64(0); ; index++ {
		var hdr [4]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return ErrDecrypt // ended before the final chunk
		}
		n := binary.BigEndian.Uint32(hdr[:])
		if n < chacha20poly1305.Overhead || n > maxChunkCT {
			return ErrDecrypt
		}
		if _, err := io.ReadFull(r, nonce); err != nil {
			return ErrDecrypt
		}
		ct := make([]byte, n)
		if _, err := io.ReadFull(r, ct); err != nil {
			return ErrDecrypt
		}
		_, peekErr := r.Peek(1)
		final := errors.Is(peekErr, io.EOF)
		pt, err := aead.Open(nil, nonce, ct, chunkAD(index, final))
		if err != nil {
			return ErrDecrypt
		}
		if _, err := dst.Write(pt); err != nil {
			return fmt.Errorf("backup: write decrypted: %w", err)
		}
		if final {
			return nil
		}
	}
}
