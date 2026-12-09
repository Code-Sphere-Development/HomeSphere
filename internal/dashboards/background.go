package dashboards

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Background kinds.
const (
	BackgroundNone   = "none"
	BackgroundPreset = "preset"
	BackgroundImage  = "image"
)

// DefaultDim is the darkening of a background image in percent.
const DefaultDim = 40

// MaxBackgroundBytes is the size limit of a background image.
const MaxBackgroundBytes = 5 * 1024 * 1024

// Errors of the background image.
var (
	// ErrImageTooLarge: the image exceeds MaxBackgroundBytes.
	ErrImageTooLarge = errors.New("dashboards: background image too large")
	// ErrImageType: the content is no JPEG, PNG or WebP image.
	ErrImageType = errors.New("dashboards: background image must be JPEG, PNG or WebP")
)

// BackgroundPresets are the ids of the colour and gradient presets.
var BackgroundPresets = []string{"sand", "mist", "sage", "dusk", "ocean", "ember", "forest", "night", "aurora"}

// Background is the background of a dashboard. Preset is set for kind
// "preset", Dim (0..80 in steps of 10) for kind "image".
type Background struct {
	Kind   string
	Preset string
	Dim    int
}

type backgroundJSON struct {
	Kind   string `json:"kind"`
	Preset string `json:"preset,omitempty"`
	Dim    *int   `json:"dim,omitempty"`
}

// JSON is the stored form of b.
func (b Background) JSON() string {
	j := backgroundJSON{Kind: b.Kind}
	switch b.Kind {
	case BackgroundPreset:
		j.Preset = b.Preset
	case BackgroundImage:
		dim := b.Dim
		j.Dim = &dim
	default:
		j.Kind = BackgroundNone
	}
	raw, _ := json.Marshal(j)
	return string(raw)
}

// ParseBackground reads the stored form of a background (JSON, "{}" is
// none); anything unreadable is "none".
func ParseBackground(raw string) Background {
	var j backgroundJSON
	if json.Unmarshal([]byte(raw), &j) != nil {
		return Background{Kind: BackgroundNone}
	}
	switch j.Kind {
	case BackgroundPreset:
		return Background{Kind: BackgroundPreset, Preset: j.Preset}
	case BackgroundImage:
		b := Background{Kind: BackgroundImage, Dim: DefaultDim}
		if j.Dim != nil {
			b.Dim = *j.Dim
		}
		return b
	}
	return Background{Kind: BackgroundNone}
}

// ValidateBackground checks b; hasImage tells whether the dashboard has an
// image (kind "image" needs one).
func ValidateBackground(b Background, hasImage bool) error {
	switch b.Kind {
	case BackgroundNone:
		return nil
	case BackgroundPreset:
		for _, p := range BackgroundPresets {
			if p == b.Preset {
				return nil
			}
		}
	case BackgroundImage:
		if hasImage && b.Dim >= 0 && b.Dim <= 80 && b.Dim%10 == 0 {
			return nil
		}
	}
	return ErrInvalid
}

// SetBackgroundDir sets the directory of the background images (created on
// the first image). Call before serving.
func (s *Service) SetBackgroundDir(dir string) { s.bgDir = dir }

var bgIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (s *Service) bgPath(id string) (string, error) {
	p, ok := bgFile(s.bgDir, id)
	if !ok {
		return "", ErrNotFound
	}
	return p, nil
}

func bgFile(dir, id string) (string, bool) {
	if dir == "" || !bgIDRe.MatchString(id) {
		return "", false
	}
	return filepath.Join(dir, id), true
}

// BackgroundFileExists reports whether dir holds an image file for
// dashboard id (the same id rule as the Service).
func BackgroundFileExists(dir, id string) bool {
	p, ok := bgFile(dir, id)
	if !ok {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

func (s *Service) hasBackgroundImage(id string) bool { return BackgroundFileExists(s.bgDir, id) }

// HasBackgroundImage reports whether dashboard id has a stored image.
func (s *Service) HasBackgroundImage(id string) bool { return s.hasBackgroundImage(id) }

// ImageType returns the MIME type of data if it is a JPEG, PNG or WebP
// image (by content), else "".
func ImageType(data []byte) string {
	head := data
	if len(head) > 512 {
		head = head[:512]
	}
	switch t := http.DetectContentType(head); t {
	case "image/jpeg", "image/png", "image/webp":
		return t
	}
	return ""
}

// BackgroundImageData is a stored image with its content type and ETag (a hash
// of the content, without quotes).
type BackgroundImageData struct {
	Data        []byte
	ContentType string
	Hash        string
}

// BackgroundImage reads the image of dashboard id; ErrNotFound without one.
func (s *Service) BackgroundImage(_ context.Context, id string) (BackgroundImageData, error) {
	p, err := s.bgPath(id)
	if err != nil {
		return BackgroundImageData{}, err
	}
	// Generation before stat: a write in between bumps it and cacheHash
	// then refuses the (stale) entry.
	gen := s.bgGeneration(id)
	fi, statErr := os.Stat(p)
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return BackgroundImageData{}, ErrNotFound
	}
	if err != nil {
		return BackgroundImageData{}, err
	}
	t := ImageType(data)
	if t == "" {
		return BackgroundImageData{}, ErrNotFound
	}
	sum := sha256.Sum256(data)
	h := hex.EncodeToString(sum[:8])
	if statErr == nil {
		s.cacheHash(id, gen, fi, h)
	}
	return BackgroundImageData{Data: data, ContentType: t, Hash: h}, nil
}

type hashEntry struct {
	size int64
	mod  time.Time
	hash string
}

func (s *Service) bgGeneration(id string) uint64 {
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	return s.bgGen[id]
}

// cacheHash stores the hash unless the image was written or removed since
// generation gen was read.
func (s *Service) cacheHash(id string, gen uint64, fi os.FileInfo, hash string) {
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	if s.bgGen[id] != gen {
		return
	}
	if s.bgHash == nil {
		s.bgHash = map[string]hashEntry{}
	}
	s.bgHash[id] = hashEntry{fi.Size(), fi.ModTime(), hash}
}

// BackgroundImageHash returns the hash of the image of dashboard id ("" if
// there is none).
func (s *Service) BackgroundImageHash(ctx context.Context, id string) string {
	// The hash is cached by file size and modification time, so a page
	// load does not read and hash the image again.
	if p, err := s.bgPath(id); err == nil {
		if fi, err := os.Stat(p); err == nil {
			s.bgMu.Lock()
			e, ok := s.bgHash[id]
			s.bgMu.Unlock()
			if ok && e.size == fi.Size() && e.mod.Equal(fi.ModTime()) {
				return e.hash
			}
		}
	}
	img, err := s.BackgroundImage(ctx, id)
	if err != nil {
		return ""
	}
	return img.Hash
}

// SetBackgroundImage stores data as the image of dashboard id (replacing
// one) and returns the dashboard. A dashboard that did not show an image
// now does, darkened by DefaultDim. ErrImageTooLarge, ErrImageType,
// ErrNotFound.
func (s *Service) SetBackgroundImage(ctx context.Context, id string, data []byte) (Dashboard, error) {
	if len(data) > MaxBackgroundBytes {
		return Dashboard{}, ErrImageTooLarge
	}
	if ImageType(data) == "" {
		return Dashboard{}, ErrImageType
	}
	d, err := s.Get(ctx, id)
	if err != nil {
		return Dashboard{}, err
	}
	p, err := s.bgPath(id)
	if err != nil {
		return Dashboard{}, err
	}
	s.bgMu.Lock()
	err = writeFileAtomic(p, data)
	// The cache key (size, mtime) cannot tell a replacement of the same
	// size within the mtime granularity apart: drop the entry.
	s.invalidateHash(id)
	s.bgMu.Unlock()
	if err != nil {
		return Dashboard{}, err
	}
	if d.Background.Kind == BackgroundImage {
		return d, nil
	}
	return s.Update(ctx, id, Patch{Background: &Background{Kind: BackgroundImage, Dim: DefaultDim}})
}

// DeleteBackgroundImage removes the image of dashboard id; a dashboard that
// showed it falls back to "none". Without an image it does nothing;
// ErrNotFound for a missing dashboard.
func (s *Service) DeleteBackgroundImage(ctx context.Context, id string) (Dashboard, error) {
	d, err := s.Get(ctx, id)
	if err != nil {
		return Dashboard{}, err
	}
	if err := s.removeBackgroundFile(id); err != nil {
		return Dashboard{}, err
	}
	if d.Background.Kind != BackgroundImage {
		return d, nil
	}
	return s.Update(ctx, id, Patch{Background: &Background{Kind: BackgroundNone}})
}

func (s *Service) removeBackgroundFile(id string) error {
	p, err := s.bgPath(id)
	if err != nil {
		return nil // no store configured: nothing to remove
	}
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	s.invalidateHash(id)
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// writeFileAtomic writes data to path (mode 0600, directory 0700) through a
// temporary file in the same directory.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".put-*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// invalidateHash drops the cached hash and bumps the generation; bgMu held.
func (s *Service) invalidateHash(id string) {
	delete(s.bgHash, id)
	if s.bgGen == nil {
		s.bgGen = map[string]uint64{}
	}
	s.bgGen[id]++
}
