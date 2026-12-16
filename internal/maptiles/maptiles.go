// Package maptiles serves the map tiles of the Karte dashboard. The web
// interface may only load its own origin (Content-Security-Policy), so the
// core fetches each tile from the tile server the administrator configured,
// keeps it on disk and hands it to signed-in users.
//
// The target URL is built from the administrator's template and three
// integers only, so a user cannot steer the core to another address. The
// fetch goes through a client that never reaches private addresses, follows
// redirects only within the tile server's host, is bounded in time and
// size, and accepts images only. The usage rules of OpenStreetMap's tile
// server are kept: an identifying User-Agent, a cache of at least seven
// days, no prefetching, at most two requests at a time and a rate limit per
// user.
//
// Besides the image tiles the package serves the vector map (see vector.go):
// vector tiles, TileJSON, glyphs and sprites of OpenStreetMap's Shortbread
// service, from fixed upstream addresses and through the same hardening.
package maptiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"smarthome/internal/settings"
)

// Settings of the map.
const (
	SettingEnabled     = "map.enabled"
	SettingTileURL     = "map.tile_url"
	SettingAttribution = "map.attribution"
)

// Defaults.
const (
	DefaultTileURL     = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"
	DefaultAttribution = "© OpenStreetMap-Mitwirkende"
	// MaxZoom is the deepest zoom level served.
	MaxZoom = 19
	// MaxTileBytes bounds a tile (bytes read from the tile server).
	MaxTileBytes = 1 << 20
	// TTL is how long a cached tile counts as fresh (the minimum OSM asks for).
	TTL = 7 * 24 * time.Hour
	// DefaultMaxCacheBytes bounds the cache directory.
	DefaultMaxCacheBytes = 200 << 20

	maxTemplateLen    = 300
	maxAttributionLen = 200
	fetchTimeout      = 10 * time.Second
	maxRedirects      = 3
	parallelFetches   = 2
	userBurst         = 100.0 // fetches a user may start at once ...
	userPerSecond     = 4.0   // ... and per second afterwards
)

var (
	// ErrInvalid: z, x or y is out of range.
	ErrInvalid = errors.New("invalid tile coordinates")
	// ErrDisabled: the map is switched off.
	ErrDisabled = errors.New("the map is switched off")
	// ErrRateLimited: the user fetched too many new tiles.
	ErrRateLimited = errors.New("too many tiles requested")
	// ErrUpstream: the tile server could not be reached or answered badly.
	ErrUpstream = errors.New("the tile server is not available")
)

// RegisterSettings declares the map settings.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingEnabled, true)
	s.Register(SettingTileURL, DefaultTileURL, func(v any) error { return ValidateTemplate(v.(string)) })
	s.Register(SettingAttribution, DefaultAttribution, func(v any) error {
		a := strings.TrimSpace(v.(string))
		if a == "" || utf8.RuneCountInString(a) > maxAttributionLen {
			return fmt.Errorf("must be text of 1 to %d characters", maxAttributionLen)
		}
		return nil
	})
}

// ValidateTemplate checks a tile URL template: https, a fixed host without
// credentials (the placeholders may only stand in the path or the query)
// and each of {z}, {x} and {y} at least once.
func ValidateTemplate(t string) error {
	if t != strings.TrimSpace(t) || t == "" || len(t) > maxTemplateLen {
		return fmt.Errorf("must be an address of at most %d characters", maxTemplateLen)
	}
	for _, p := range []string{"{z}", "{x}", "{y}"} {
		if !strings.Contains(t, p) {
			return fmt.Errorf("must contain %s", p)
		}
	}
	for _, r := range t {
		if r <= ' ' || r == 0x7f {
			return errors.New("must not contain spaces or control characters")
		}
	}
	u, err := url.Parse(fill(t, 1, 1, 1))
	if err != nil || u.Hostname() == "" {
		return errors.New("must be a valid address")
	}
	if u.Scheme != "https" {
		return errors.New("must start with https://")
	}
	if u.User != nil {
		return errors.New("must not contain credentials")
	}
	// The host is fixed: no placeholder (or any brace) before the path.
	rest := t[strings.Index(t, "://")+3:]
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if strings.ContainsAny(rest, "{}") {
		return errors.New("the host must not contain placeholders")
	}
	return nil
}

func fill(t string, z, x, y int) string {
	return strings.NewReplacer("{z}", strconv.Itoa(z), "{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y)).Replace(t)
}

// Config is what the map needs of the settings.
type Config struct {
	Enabled     bool
	Template    string
	Attribution string
}

// Tile is an image ready to be sent.
type Tile struct {
	Data        []byte
	ContentType string
	ModTime     time.Time
}

// Service fetches and caches tiles.
type Service struct {
	// Settings holds the map settings (required).
	Settings *settings.Service
	// Dir is the cache directory (required).
	Dir string
	// Client returns the HTTP client for the tile server: it must refuse
	// private addresses (the core's public content client).
	Client func() (*http.Client, error)
	// UserAgent identifies HomeSphere to the tile server.
	UserAgent string
	// Now defaults to time.Now.
	Now func() time.Time
	// MaxCacheBytes defaults to DefaultMaxCacheBytes.
	MaxCacheBytes int64

	// VectorBase is the address of the vector tile service; only tests set
	// it (an administrator cannot), empty means DefaultVectorBase.
	VectorBase string

	initOnce sync.Once
	sem      chan struct{}
	vsem     chan struct{}

	mu       sync.Mutex
	inflight map[string]*flight
	buckets  map[string]*bucket
	size     int64
	sized    bool
}

type flight struct {
	done chan struct{}
	tile Tile
	err  error
}

type bucket struct {
	tokens float64
	last   time.Time
}

func (s *Service) init() {
	s.initOnce.Do(func() {
		s.sem = make(chan struct{}, parallelFetches)
		s.vsem = make(chan struct{}, parallelVectorFetches)
		s.inflight = map[string]*flight{}
		s.buckets = map[string]*bucket{}
		if s.Now == nil {
			s.Now = time.Now
		}
		if s.MaxCacheBytes <= 0 {
			s.MaxCacheBytes = DefaultMaxCacheBytes
		}
	})
}

// Config reads the settings.
func (s *Service) Config(ctx context.Context) (Config, error) {
	var c Config
	var err error
	if c.Enabled, err = s.Settings.GetBool(ctx, SettingEnabled); err != nil {
		return c, err
	}
	if c.Template, err = s.Settings.GetString(ctx, SettingTileURL); err != nil {
		return c, err
	}
	if c.Attribution, err = s.Settings.GetString(ctx, SettingAttribution); err != nil {
		return c, err
	}
	return c, nil
}

// Get returns tile z/x/y for the user (the key of the rate limit). A fresh
// cached tile is served as it is; otherwise it is fetched (a stale cached
// one is served if the tile server fails).
func (s *Service) Get(ctx context.Context, user string, z, x, y int) (Tile, error) {
	s.init()
	if z < 0 || z > MaxZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		return Tile{}, ErrInvalid
	}
	cfg, err := s.Config(ctx)
	if err != nil {
		return Tile{}, err
	}
	if !cfg.Enabled {
		return Tile{}, ErrDisabled
	}
	if err := ValidateTemplate(cfg.Template); err != nil {
		return Tile{}, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	sum := sha256.Sum256([]byte(cfg.Template))
	key := hex.EncodeToString(sum[:6])
	path := filepath.Join(s.Dir, key, strconv.Itoa(z), strconv.Itoa(x), strconv.Itoa(y))
	cached, haveCached := readCache(path)
	if haveCached && s.Now().Sub(cached.ModTime) < TTL {
		return cached, nil
	}
	if !s.take(user) {
		if haveCached {
			return cached, nil
		}
		return Tile{}, ErrRateLimited
	}
	t, err := s.once(ctx, path, func(ctx context.Context) (Tile, error) {
		return s.fetch(ctx, path, cfg.Template, z, x, y)
	})
	if err != nil {
		if haveCached {
			return cached, nil // better old than none
		}
		return Tile{}, err
	}
	return t, nil
}

// take spends one fetch of the user's bucket.
func (s *Service) take(user string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	b := s.buckets[user]
	if b == nil {
		if len(s.buckets) >= 10000 { // bounded memory: forget everybody (full buckets again)
			s.buckets = map[string]*bucket{}
		}
		b = &bucket{tokens: userBurst, last: now}
		s.buckets[user] = b
	}
	if d := now.Sub(b.last).Seconds(); d > 0 {
		b.tokens = min(userBurst, b.tokens+d*userPerSecond)
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// once lets one request per key go to the tile server; the others wait for
// its answer.
func (s *Service) once(ctx context.Context, key string, fn func(context.Context) (Tile, error)) (Tile, error) {
	s.mu.Lock()
	if f, ok := s.inflight[key]; ok {
		s.mu.Unlock()
		select {
		case <-f.done:
			return f.tile, f.err
		case <-ctx.Done():
			return Tile{}, ctx.Err()
		}
	}
	f := &flight{done: make(chan struct{})}
	s.inflight[key] = f
	s.mu.Unlock()
	// The fetch must not die with the first caller's request: the others wait for it.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout+2*time.Second)
	defer cancel()
	f.tile, f.err = fn(fctx)
	s.mu.Lock()
	delete(s.inflight, key)
	s.mu.Unlock()
	close(f.done)
	return f.tile, f.err
}

// download GETs rawURL with a slot of sem held and returns the status, the
// headers and, for status 200, the body (at most max bytes after decoding:
// Go undoes a gzip Content-Encoding itself, so the limit holds for the
// decompressed size). Nothing of the user's request is passed on: no
// cookies, no Authorization, no Referer, only what identifies HomeSphere.
// Redirects stay within the host of rawURL.
func (s *Service) download(ctx context.Context, sem chan struct{}, rawURL, accept string, max int64) (int, http.Header, []byte, error) {
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return 0, nil, nil, ctx.Err()
	}
	base, err := s.Client()
	if err != nil {
		return 0, nil, nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	req.Header.Set("User-Agent", s.UserAgent)
	req.Header.Set("Accept", accept)
	host := req.URL.Host
	client := *base
	client.Timeout = fetchTimeout
	client.Jar = nil
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return errors.New("too many redirects")
		}
		if r.URL.Host != host || r.URL.Scheme != "https" {
			return errors.New("redirect to another host")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("%w: %s", ErrUpstream, redact(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, resp.Header, nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return 0, nil, nil, fmt.Errorf("%w: %s", ErrUpstream, redact(err))
	}
	if int64(len(data)) > max {
		return 0, nil, nil, fmt.Errorf("%w: answer too large", ErrUpstream)
	}
	return resp.StatusCode, resp.Header, data, nil
}

func (s *Service) fetch(ctx context.Context, path, template string, z, x, y int) (Tile, error) {
	status, header, data, err := s.download(ctx, s.sem, fill(template, z, x, y), "image/png,image/*;q=0.8", MaxTileBytes)
	if err != nil {
		return Tile{}, err
	}
	if status != http.StatusOK {
		return Tile{}, fmt.Errorf("%w: HTTP %d", ErrUpstream, status)
	}
	if ct := header.Get("Content-Type"); !strings.HasPrefix(strings.ToLower(ct), "image/") {
		return Tile{}, fmt.Errorf("%w: not an image", ErrUpstream)
	}
	ct, ok := imageType(data)
	if !ok {
		return Tile{}, fmt.Errorf("%w: not an image", ErrUpstream)
	}
	now := s.Now()
	// Serving works without the cache; the next request tries again.
	_ = s.store(path, data, now)
	return Tile{Data: data, ContentType: ct, ModTime: now}, nil
}

// redact names a transport error without the request URL.
func redact(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return err.Error()
}

var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}

// imageType sniffs the content: the type the tile is served with, never the
// one the tile server claimed.
func imageType(data []byte) (string, bool) {
	ct := http.DetectContentType(data)
	return ct, imageTypes[ct]
}

func readCache(path string) (Tile, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxTileBytes {
		return Tile{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Tile{}, false
	}
	ct, ok := imageType(data)
	if !ok {
		return Tile{}, false
	}
	return Tile{Data: data, ContentType: ct, ModTime: fi.ModTime()}, true
}

// store writes a tile atomically and keeps the cache under its size limit.
func (s *Service) store(path string, data []byte, now time.Time) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tile-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	_ = os.Chtimes(tmp.Name(), now, now)
	old := int64(0)
	if fi, err := os.Stat(path); err == nil {
		old = fi.Size()
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	s.mu.Lock()
	if !s.sized {
		s.mu.Unlock()
		s.prune(0) // first write: measure the directory (and prune if needed)
		return nil
	}
	s.size += int64(len(data)) - old
	over := s.size > s.MaxCacheBytes
	s.mu.Unlock()
	if over {
		s.prune(s.MaxCacheBytes * 9 / 10)
	}
	return nil
}

// prune measures the cache and deletes the oldest tiles while more than
// target bytes remain; target 0 means the limit's 90 % if the cache exceeds
// the limit, else nothing is deleted.
func (s *Service) prune(target int64) {
	type file struct {
		path string
		size int64
		mod  time.Time
	}
	var files []file
	var total int64
	_ = filepath.WalkDir(s.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, file{p, fi.Size(), fi.ModTime()})
		total += fi.Size()
		return nil
	})
	if target == 0 {
		target = total
		if total > s.MaxCacheBytes {
			target = s.MaxCacheBytes * 9 / 10
		}
	}
	if total > target {
		sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
		for _, f := range files {
			if total <= target {
				break
			}
			if os.Remove(f.path) == nil {
				total -= f.size
			}
		}
	}
	s.mu.Lock()
	s.size, s.sized = total, true
	s.mu.Unlock()
}

var coord = regexp.MustCompile(`^[0-9]{1,8}$`)

// ParseCoord reads a path segment of digits (no sign, no spaces).
func ParseCoord(s string) (int, bool) {
	if !coord.MatchString(s) {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}
