package market

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
)

// allowedImages are the sniffed types the cache serves; SVG is not among
// them (it can carry script).
var allowedImages = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true}

// sniffImage returns the content type of data if it is a permitted image.
func sniffImage(data []byte) (string, bool) {
	ct := http.DetectContentType(data)
	return ct, allowedImages[ct]
}

// mediaOf lists the icons and screenshots of an index.
func mediaOf(idx Index) []Media {
	var out []Media
	for _, p := range idx.Packages {
		if p.Icon != nil {
			out = append(out, *p.Icon)
		}
		out = append(out, p.Screenshots...)
	}
	return out
}

// prefetchMedia downloads the images of idx into mediaDir/<sha256>. A
// failing image is logged and skipped.
func (s *Sources) prefetchMedia(ctx context.Context, src Source, idx Index) {
	if s.mediaDir == "" {
		return
	}
	if err := os.MkdirAll(s.mediaDir, 0o755); err != nil {
		slog.Warn("market: media dir", "err", err)
		return
	}
	client, err := s.ContentClient(src)
	if err != nil {
		slog.Warn("market: images skipped", "source", src.ID, "err", err)
		return
	}
	defer client.CloseIdleConnections()
	for _, m := range mediaOf(idx) {
		path := filepath.Join(s.mediaDir, m.SHA256)
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if err := s.fetchMedia(ctx, client, m, path); err != nil {
			slog.Warn("market: image skipped", "url", redactURL(m.URL), "err", err)
		}
	}
}

// fetchMedia downloads one image, checks size, hash and sniffed type, and
// stores it atomically.
func (s *Sources) fetchMedia(ctx context.Context, client *http.Client, m Media, path string) error {
	data, err := s.getWith(ctx, client, m.URL, MaxMediaSize)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != m.SHA256 {
		return errors.New("Hash stimmt nicht")
	}
	if _, ok := sniffImage(data); !ok {
		return errors.New("kein PNG, JPEG oder WebP")
	}
	tmp, err := os.CreateTemp(s.mediaDir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Media returns the cached image with the given hash, if the source's index
// lists it. The content type is sniffed again from the file.
func (s *Sources) Media(sourceID, sha string) (path, contentType string, err error) {
	if !sha256Pattern.MatchString(sha) {
		return "", "", ErrNotFound
	}
	idx, _, _, err := s.Index(context.Background(), sourceID)
	if err != nil {
		return "", "", err
	}
	known := false
	for _, m := range mediaOf(idx) {
		if m.SHA256 == sha {
			known = true
			break
		}
	}
	if !known {
		return "", "", ErrNotFound
	}
	path = filepath.Join(s.mediaDir, sha)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := f.Read(head)
	ct, ok := sniffImage(head[:n])
	if !ok {
		return "", "", fmt.Errorf("market: Bild %s im Cache ist kein erlaubter Typ", sha)
	}
	return path, ct, nil
}
