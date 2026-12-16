package maptiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The vector map: OpenStreetMap's Shortbread tiles are drawn in the browser
// (MapLibre) with a style built into the web interface. The browser loads
// four kinds of files, all from the core: vector tiles, the TileJSON that
// names them, the glyphs of the labels and the sprites of the symbols. The
// upstream is fixed in the code (an administrator cannot point it
// elsewhere); of the request only validated numbers and names reach it.

// Vector map constants.
const (
	// DefaultVectorBase is the vector tile service of OpenStreetMap.
	DefaultVectorBase = "https://vector.openstreetmap.org"
	// MaxVectorZoom is the deepest zoom level the tiles exist for (the
	// browser draws deeper levels from it).
	MaxVectorZoom = 14
	// VectorTilePath is the tile address the rewritten TileJSON names.
	VectorTilePath = "/api/v1/map/vector/{z}/{x}/{y}.mvt"
	// VectorAttribution is what the rewritten TileJSON says about the data.
	VectorAttribution = `<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap</a>`

	// Freshness of what is cached (an older entry is still served when the
	// upstream fails): tiles as OSM asks, glyphs and sprites change with the
	// style release only, the TileJSON is how a moved endpoint is announced.
	vectorTileTTL  = TTL
	vectorAssetTTL = 30 * 24 * time.Hour
	tileJSONTTL    = time.Hour

	maxVectorTileBytes = 4 << 20
	maxGlyphBytes      = 2 << 20
	maxSpriteBytes     = 2 << 20
	maxTileJSONBytes   = 256 << 10

	parallelVectorFetches = 6

	// cacheVersion separates the cache layout (and the TileJSON rewrite)
	// of this code from older ones.
	cacheVersion = "v1"
)

// Kind is a kind of vector map file.
type Kind uint8

// The kinds.
const (
	KindTile Kind = iota + 1
	KindTileJSON
	KindGlyphs
	KindSprite
)

// BrowserMaxAge is how long the browser may keep a file of the kind.
func (k Kind) BrowserMaxAge() time.Duration {
	switch k {
	case KindTile:
		return TTL
	case KindTileJSON:
		return 5 * time.Minute
	default:
		return vectorAssetTTL
	}
}

var (
	fontstackRe  = regexp.MustCompile(`^[A-Za-z0-9 _-]{1,64}(,[A-Za-z0-9 _-]{1,64}){0,7}$`)
	glyphRangeRe = regexp.MustCompile(`^[0-9]{1,5}-[0-9]{1,5}\.pbf$`)
	spriteNameRe = regexp.MustCompile(`^(base|extras|icons)(@2x)?\.(json|png)$`)
	pngMagic     = []byte("\x89PNG\r\n\x1a\n")
)

// ErrNotFound: the upstream has no such file.
var ErrNotFound = errors.New("not found")

// vectorRequest is one file: where it lives upstream, where it is cached.
type vectorRequest struct {
	kind     Kind
	key      string // below the cache directory
	upstream string // path at the vector service, with a leading slash
	accept   string
	ttl      time.Duration
	max      int64
}

// VectorEnabled reports whether the vector map is on: the map is not
// switched off and the administrator left the image tile address at its
// default (another address means that tile server is wanted, as an image
// map).
func (c Config) VectorEnabled() bool { return c.Enabled && c.Template == DefaultTileURL }

// VectorTile returns the vector tile z/x/y.
func (s *Service) VectorTile(ctx context.Context, user string, z, x, y int) (Tile, error) {
	if z < 0 || z > MaxVectorZoom || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
		return Tile{}, ErrInvalid
	}
	zs, xs, ys := strconv.Itoa(z), strconv.Itoa(x), strconv.Itoa(y)
	return s.vector(ctx, user, vectorRequest{
		kind:     KindTile,
		key:      filepath.Join("tiles", zs, xs, ys),
		upstream: "/shortbread_v1/" + zs + "/" + xs + "/" + ys + ".mvt",
		accept:   "application/vnd.mapbox-vector-tile,application/x-protobuf;q=0.8,*/*;q=0.1",
		ttl:      vectorTileTTL,
		max:      maxVectorTileBytes,
	})
}

// TileJSON returns the description of the vector tiles, rewritten so that
// it names the core's own tile address.
func (s *Service) TileJSON(ctx context.Context, user string) (Tile, error) {
	return s.vector(ctx, user, vectorRequest{
		kind:     KindTileJSON,
		key:      "tilejson.json",
		upstream: "/shortbread_v1/tilejson.json",
		accept:   "application/json",
		ttl:      tileJSONTTL,
		max:      maxTileJSONBytes,
	})
}

// ValidFontstack reports whether name is a list of one to eight font names
// (letters, digits, space, underscore, hyphen) separated by commas.
func ValidFontstack(name string) bool { return fontstackRe.MatchString(name) }

// ValidGlyphRange reports whether r looks like "0-255.pbf".
func ValidGlyphRange(r string) bool { return glyphRangeRe.MatchString(r) }

// ValidSpriteName reports whether name is one of the style's sprite files,
// like "base.json" or "base@2x.png".
func ValidSpriteName(name string) bool { return spriteNameRe.MatchString(name) }

// Glyphs returns the glyph range (for example "0-255.pbf") of a font stack.
func (s *Service) Glyphs(ctx context.Context, user, fontstack, glyphRange string) (Tile, error) {
	if !ValidFontstack(fontstack) || !ValidGlyphRange(glyphRange) {
		return Tile{}, ErrInvalid
	}
	// The stack is a cache key (a file name): hashed, the commas and spaces
	// stay out of the file system.
	sum := sha256.Sum256([]byte(fontstack))
	return s.vector(ctx, user, vectorRequest{
		kind:     KindGlyphs,
		key:      filepath.Join("glyphs", hex.EncodeToString(sum[:8]), glyphRange),
		upstream: "/styles/shortbread/fonts/" + strings.ReplaceAll(fontstack, " ", "%20") + "/" + glyphRange,
		accept:   "application/x-protobuf,*/*;q=0.1",
		ttl:      vectorAssetTTL,
		max:      maxGlyphBytes,
	})
}

// Sprite returns a sprite file ("base.json", "base@2x.png", ...).
func (s *Service) Sprite(ctx context.Context, user, name string) (Tile, error) {
	if !ValidSpriteName(name) {
		return Tile{}, ErrInvalid
	}
	accept := "application/json"
	if strings.HasSuffix(name, ".png") {
		accept = "image/png"
	}
	return s.vector(ctx, user, vectorRequest{
		kind:     KindSprite,
		key:      filepath.Join("sprites", name),
		upstream: "/styles/shortbread/sprites/" + strings.ReplaceAll(name, "@", "%40"),
		accept:   accept,
		ttl:      vectorAssetTTL,
		max:      maxSpriteBytes,
	})
}

// contentType is what a file of the request is served with: fixed per kind,
// never what the upstream claimed.
func (r vectorRequest) contentType() string {
	switch r.kind {
	case KindTile:
		return "application/vnd.mapbox-vector-tile"
	case KindGlyphs:
		return "application/x-protobuf"
	case KindSprite:
		if strings.HasSuffix(r.key, ".png") {
			return "image/png"
		}
	}
	return "application/json"
}

func (s *Service) vectorBase() string {
	if s.VectorBase != "" {
		return s.VectorBase
	}
	return DefaultVectorBase
}

// vector serves a file from the cache, or fetches it (an outdated cached
// file is served if the upstream fails).
func (s *Service) vector(ctx context.Context, user string, r vectorRequest) (Tile, error) {
	s.init()
	cfg, err := s.Config(ctx)
	if err != nil {
		return Tile{}, err
	}
	if !cfg.VectorEnabled() {
		return Tile{}, ErrDisabled
	}
	path := filepath.Join(s.Dir, "vector", cacheVersion, r.key)
	ct := r.contentType()
	cached, haveCached := readVectorCache(path, ct, r.max)
	if haveCached && s.Now().Sub(cached.ModTime) < r.ttl {
		return cached, nil
	}
	if !s.take(user) {
		if haveCached {
			return cached, nil
		}
		return Tile{}, ErrRateLimited
	}
	t, err := s.once(ctx, path, func(ctx context.Context) (Tile, error) { return s.fetchVector(ctx, path, ct, r) })
	if err != nil {
		if haveCached && !errors.Is(err, ErrNotFound) {
			return cached, nil // better old than none
		}
		return Tile{}, err
	}
	return t, nil
}

func (s *Service) fetchVector(ctx context.Context, path, ct string, r vectorRequest) (Tile, error) {
	status, _, data, err := s.download(ctx, s.vsem, s.vectorBase()+r.upstream, r.accept, r.max)
	if err != nil {
		return Tile{}, err
	}
	switch {
	case status == http.StatusNotFound:
		return Tile{}, ErrNotFound
	case status != http.StatusOK:
		return Tile{}, fmt.Errorf("%w: HTTP %d", ErrUpstream, status)
	}
	if data, err = checkVector(r, data); err != nil {
		return Tile{}, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	now := s.Now()
	// Serving works without the cache; the next request tries again.
	_ = s.store(path, data, now)
	return Tile{Data: data, ContentType: ct, ModTime: now}, nil
}

// checkVector verifies that what came is what was asked for (an error page
// is not cached and not passed on) and rewrites the TileJSON.
func checkVector(r vectorRequest, data []byte) ([]byte, error) {
	switch {
	case r.kind == KindTileJSON:
		return RewriteTileJSON(data)
	case r.contentType() == "image/png":
		if !bytes.HasPrefix(data, pngMagic) {
			return nil, errors.New("not a PNG image")
		}
	case r.contentType() == "application/json":
		if !json.Valid(data) {
			return nil, errors.New("not JSON")
		}
	default:
		// Protocol buffers have no signature; an HTML or JSON page is the
		// typical wrong answer.
		if t := bytes.TrimLeft(data, " \t\r\n"); len(t) > 0 && (t[0] == '<' || t[0] == '{') {
			return nil, errors.New("not a map file")
		}
	}
	return data, nil
}

// RewriteTileJSON turns the upstream TileJSON into the one the browser gets:
// the tile address is the core's own, the zoom range is clamped to what the
// core serves, the attribution is fixed; only known fields survive.
func RewriteTileJSON(in []byte) ([]byte, error) {
	var up map[string]json.RawMessage
	if err := json.Unmarshal(in, &up); err != nil {
		return nil, errors.New("the TileJSON is not JSON")
	}
	var tiles []string
	if json.Unmarshal(up["tiles"], &tiles) != nil || len(tiles) == 0 {
		return nil, errors.New("the TileJSON names no tiles")
	}
	zoom := func(field string, def int) (int, error) {
		raw, ok := up[field]
		if !ok {
			return def, nil
		}
		var f float64
		if err := json.Unmarshal(raw, &f); err != nil || f != float64(int(f)) {
			return 0, fmt.Errorf("the TileJSON %s is not a whole number", field)
		}
		return int(f), nil
	}
	minZoom, err := zoom("minzoom", 0)
	if err != nil {
		return nil, err
	}
	maxZoom, err := zoom("maxzoom", MaxVectorZoom)
	if err != nil {
		return nil, err
	}
	minZoom = max(minZoom, 0)
	maxZoom = min(maxZoom, MaxVectorZoom)
	if minZoom > maxZoom {
		return nil, errors.New("the TileJSON zoom range is empty")
	}
	out := map[string]any{
		"tilejson":    "3.0.0",
		"scheme":      "xyz",
		"tiles":       []string{VectorTilePath},
		"minzoom":     minZoom,
		"maxzoom":     maxZoom,
		"attribution": VectorAttribution,
	}
	// Plain descriptive fields: kept if they have the expected shape.
	for _, f := range []string{"name", "description"} {
		var v string
		if json.Unmarshal(up[f], &v) == nil && v != "" {
			out[f] = v
		}
	}
	var bounds []float64
	if json.Unmarshal(up["bounds"], &bounds) == nil && len(bounds) == 4 {
		out["bounds"] = bounds
	}
	var layers []json.RawMessage
	if json.Unmarshal(up["vector_layers"], &layers) == nil && len(layers) > 0 {
		out["vector_layers"] = layers
	}
	return json.Marshal(out)
}

// readVectorCache reads a cached file; the content type is not stored, it
// follows from the kind.
func readVectorCache(path, ct string, max int64) (Tile, bool) {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > max {
		return Tile{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Tile{}, false
	}
	return Tile{Data: data, ContentType: ct, ModTime: fi.ModTime()}, true
}
