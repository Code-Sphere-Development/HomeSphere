package maptiles

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// newVec is a service whose vector upstream is the fake server (TLS on
// 127.0.0.1, trusted by the service's client); the image tile address stays
// at its default, which is what switches the vector map on.
func newVec(t *testing.T, srv *httptest.Server) *Service {
	t.Helper()
	s := newSvc(t, nil, "")
	s.VectorBase = srv.URL
	s.Client = func() (*http.Client, error) { return srv.Client(), nil }
	return s
}

const upstreamTileJSON = `{"tilejson":"3.0.0","name":"Shortbread","scheme":"xyz","minzoom":0,"maxzoom":14,
"attribution":"<a href=\"https://evil.example\">x</a>","tiles":["https://vector.openstreetmap.org/shortbread_v1/{z}/{x}/{y}.mvt"],
"vector_layers":[{"id":"ocean","fields":{}}],"bounds":[-180,-85,180,85],"secret":"x"}`

func TestVectorFetchThenCache(t *testing.T) {
	var hits atomic.Int32
	var gotUA, gotCookie, gotAuth, gotReferer, gotPath atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotUA.Store(r.UserAgent())
		gotCookie.Store(r.Header.Get("Cookie"))
		gotAuth.Store(r.Header.Get("Authorization"))
		gotReferer.Store(r.Header.Get("Referer"))
		gotPath.Store(r.URL.EscapedPath())
		switch {
		case strings.HasSuffix(r.URL.Path, "tilejson.json"):
			_, _ = w.Write([]byte(upstreamTileJSON))
		case strings.HasSuffix(r.URL.Path, ".png"):
			_, _ = w.Write(append(append([]byte{}, pngMagic...), 1, 2, 3))
		case strings.HasSuffix(r.URL.Path, ".json"):
			_, _ = w.Write([]byte(`{"icon-cafe":{"x":0}}`))
		default:
			_, _ = w.Write([]byte{0x1a, 0x05, 'h', 'e', 'l', 'l', 'o'})
		}
	}))
	defer srv.Close()
	s := newVec(t, srv)
	ctx := context.Background()

	cases := []struct {
		name string
		get  func() (Tile, error)
		path string
		ct   string
	}{
		{"tile", func() (Tile, error) { return s.VectorTile(ctx, "u1", 5, 17, 11) }, "/shortbread_v1/5/17/11.mvt", "application/vnd.mapbox-vector-tile"},
		{"tilejson", func() (Tile, error) { return s.TileJSON(ctx, "u1") }, "/shortbread_v1/tilejson.json", "application/json"},
		{"glyphs", func() (Tile, error) { return s.Glyphs(ctx, "u1", "noto_sans_regular", "0-255.pbf") }, "/styles/shortbread/fonts/noto_sans_regular/0-255.pbf", "application/x-protobuf"},
		{"glyphs with space and comma", func() (Tile, error) { return s.Glyphs(ctx, "u1", "Open Sans,Noto_x", "256-511.pbf") }, "/styles/shortbread/fonts/Open%20Sans,Noto_x/256-511.pbf", "application/x-protobuf"},
		{"sprite json", func() (Tile, error) { return s.Sprite(ctx, "u1", "base@2x.json") }, "/styles/shortbread/sprites/base%402x.json", "application/json"},
		{"sprite png", func() (Tile, error) { return s.Sprite(ctx, "u1", "icons.png") }, "/styles/shortbread/sprites/icons.png", "image/png"},
	}
	for _, c := range cases {
		before := hits.Load()
		tile, err := c.get()
		if err != nil || tile.ContentType != c.ct || len(tile.Data) == 0 {
			t.Fatalf("%s: %v %v", c.name, tile.ContentType, err)
		}
		if gotPath.Load() != c.path {
			t.Errorf("%s: upstream path %v, want %v", c.name, gotPath.Load(), c.path)
		}
		if gotUA.Load() != "HomeSphere/test (+https://example.org/project)" || gotCookie.Load() != "" || gotAuth.Load() != "" || gotReferer.Load() != "" {
			t.Errorf("%s: request carries %v %v %v %v", c.name, gotUA.Load(), gotCookie.Load(), gotAuth.Load(), gotReferer.Load())
		}
		// The same file again (another user) comes from the cache.
		if _, err := c.get(); err != nil || hits.Load() != before+1 {
			t.Errorf("%s: %v, %d upstream requests", c.name, err, hits.Load()-before)
		}
	}
	before := hits.Load()
	if _, err := s.Glyphs(ctx, "u9", "noto_sans_regular", "0-255.pbf"); err != nil || hits.Load() != before {
		t.Fatalf("glyphs again: %v, upstream requests %d", err, hits.Load()-before)
	}

	// The cache files are private.
	_ = filepath.WalkDir(s.Dir, func(p string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			if fi, err := d.Info(); err != nil || fi.Mode().Perm()&0o077 != 0 {
				t.Errorf("cache file %s: %v %v", p, fi.Mode(), err)
			}
		}
		return nil
	})
}

func TestVectorFreshnessAndStaleOnFailure(t *testing.T) {
	var hits atomic.Int32
	fail := atomic.Bool{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte{0x1a, 0x01, 'x'})
	}))
	defer srv.Close()
	s := newVec(t, srv)
	ctx := context.Background()
	now := time.Now()
	s.Now = func() time.Time { return now }
	if _, err := s.VectorTile(ctx, "u", 3, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Glyphs(ctx, "u", "f", "0-255.pbf"); err != nil {
		t.Fatal(err)
	}
	// After a week the tile is stale (fetched again), the glyphs still fresh.
	now = now.Add(TTL + time.Hour)
	if _, err := s.VectorTile(ctx, "u", 3, 1, 1); err != nil || hits.Load() != 3 {
		t.Fatalf("tile after a week: %v, hits %d", err, hits.Load())
	}
	if _, err := s.Glyphs(ctx, "u", "f", "0-255.pbf"); err != nil || hits.Load() != 3 {
		t.Fatalf("glyphs after a week: %v, hits %d", err, hits.Load())
	}
	// After 31 days both are stale; with the upstream down the old files are served.
	now = now.Add(31 * 24 * time.Hour)
	fail.Store(true)
	if tile, err := s.VectorTile(ctx, "u", 3, 1, 1); err != nil || len(tile.Data) == 0 {
		t.Fatalf("stale tile: %v", err)
	}
	if tile, err := s.Glyphs(ctx, "u", "f", "0-255.pbf"); err != nil || len(tile.Data) == 0 {
		t.Fatalf("stale glyphs: %v", err)
	}
	// Without an old file the failure is reported.
	if _, err := s.VectorTile(ctx, "u", 3, 2, 2); !errors.Is(err, ErrUpstream) {
		t.Fatalf("no old file: %v", err)
	}
}

func TestVectorTileJSONFreshness(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(upstreamTileJSON))
	}))
	defer srv.Close()
	s := newVec(t, srv)
	now := time.Now()
	s.Now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if _, err := s.TileJSON(context.Background(), "u"); err != nil {
			t.Fatal(err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("hits %d", hits.Load())
	}
	now = now.Add(2 * time.Hour) // the TileJSON is short-lived
	if _, err := s.TileJSON(context.Background(), "u"); err != nil || hits.Load() != 2 {
		t.Fatalf("after two hours: %v, hits %d", err, hits.Load())
	}
}

func TestRewriteTileJSON(t *testing.T) {
	out, err := RewriteTileJSON([]byte(upstreamTileJSON))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	tiles, _ := got["tiles"].([]any)
	if len(tiles) != 1 || tiles[0] != VectorTilePath {
		t.Fatalf("tiles: %v", got["tiles"])
	}
	if got["attribution"] != VectorAttribution || got["scheme"] != "xyz" || got["maxzoom"] != float64(14) || got["minzoom"] != float64(0) {
		t.Fatalf("fields: %v", got)
	}
	if _, ok := got["secret"]; ok {
		t.Error("an unknown field survived")
	}
	if _, ok := got["vector_layers"]; !ok {
		t.Error("vector_layers lost")
	}
	if strings.Contains(string(out), "openstreetmap.org/shortbread") || strings.Contains(string(out), "evil.example") {
		t.Errorf("upstream address or attribution left: %s", out)
	}

	// The zoom range is clamped to what the core serves.
	out, err = RewriteTileJSON([]byte(`{"tiles":["x"],"minzoom":-3,"maxzoom":22}`))
	if err != nil || !strings.Contains(string(out), `"maxzoom":14`) || !strings.Contains(string(out), `"minzoom":0`) {
		t.Fatalf("clamp: %s %v", out, err)
	}

	for name, in := range map[string]string{
		"not json":      `<html>`,
		"no tiles":      `{"minzoom":0}`,
		"empty tiles":   `{"tiles":[]}`,
		"tiles a text":  `{"tiles":"https://x/{z}"}`,
		"fractional":    `{"tiles":["x"],"maxzoom":1.5}`,
		"zoom a string": `{"tiles":["x"],"maxzoom":"14"}`,
		"empty range":   `{"tiles":["x"],"minzoom":20,"maxzoom":22}`,
	} {
		if _, err := RewriteTileJSON([]byte(in)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestVectorInvalidNames(t *testing.T) {
	s := newSvc(t, nil, "")
	ctx := context.Background()
	for _, c := range [][3]int{{-1, 0, 0}, {15, 0, 0}, {0, 1, 0}, {0, 0, 1}, {3, 8, 0}, {3, 0, 8}, {3, -1, 0}} {
		if _, err := s.VectorTile(ctx, "u", c[0], c[1], c[2]); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v", c, err)
		}
	}
	for _, f := range []string{"", "..", "../x", "a/b", "a\\b", "a.b", "a%2fb", "a\nb", strings.Repeat("a", 65), "a,b,c,d,e,f,g,h,i", "a,", ",a", "a;b", "a?b", "é"} {
		if _, err := s.Glyphs(ctx, "u", f, "0-255.pbf"); !errors.Is(err, ErrInvalid) {
			t.Errorf("fontstack %q: %v", f, err)
		}
	}
	for _, r := range []string{"", "0-255", "0-255.png", "a-b.pbf", "0-255.pbf/x", "../0-255.pbf", "-1-255.pbf", "123456-1.pbf", "0-255.pbf?x=1", "0-255.PBF"} {
		if _, err := s.Glyphs(ctx, "u", "noto_sans_regular", r); !errors.Is(err, ErrInvalid) {
			t.Errorf("range %q: %v", r, err)
		}
	}
	for _, n := range []string{"", "base", "base.gif", "other.json", "../base.json", "base/../icons.json", "base@3x.png", "base@2x", "Base.json", "base.json?x", "base%2ejson", "base.json.gz"} {
		if _, err := s.Sprite(ctx, "u", n); !errors.Is(err, ErrInvalid) {
			t.Errorf("sprite %q: %v", n, err)
		}
	}
	for _, ok := range []string{"noto_sans_regular", "Open Sans", "a,b", "fira_sans-bold,noto_sans_regular"} {
		if !ValidFontstack(ok) {
			t.Errorf("fontstack %q refused", ok)
		}
	}
	for _, ok := range []string{"base.json", "base.png", "base@2x.json", "base@2x.png", "extras.png", "icons@2x.json"} {
		if !ValidSpriteName(ok) {
			t.Errorf("sprite %q refused", ok)
		}
	}
}

// The vector map is on only while the map is on and the image tile address is
// the default; the checks come before any request.
func TestVectorSwitches(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte{0x1a, 0x01, 'x'})
	}))
	defer srv.Close()
	ctx := context.Background()

	s := newVec(t, srv)
	if _, err := s.VectorTile(ctx, "u", 2, 1, 1); err != nil {
		t.Fatalf("default: %v", err)
	}
	cfg, _ := s.Config(ctx)
	if !cfg.VectorEnabled() {
		t.Error("not enabled by default")
	}

	if err := s.Settings.SetJSON(ctx, SettingTileURL, json.RawMessage(`"https://tiles.example.org/{z}/{x}/{y}.png"`)); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := s.Config(ctx); cfg.VectorEnabled() {
		t.Error("enabled with another tile server")
	}
	before := hits.Load()
	if _, err := s.VectorTile(ctx, "u", 2, 1, 0); !errors.Is(err, ErrDisabled) {
		t.Errorf("another tile server: %v", err)
	}
	if _, err := s.TileJSON(ctx, "u"); !errors.Is(err, ErrDisabled) {
		t.Errorf("tilejson with another tile server: %v", err)
	}
	// Not even a cached file is served then.
	if _, err := s.VectorTile(ctx, "u", 2, 1, 1); !errors.Is(err, ErrDisabled) {
		t.Errorf("cached tile with another tile server: %v", err)
	}

	if err := s.Settings.SetJSON(ctx, SettingTileURL, json.RawMessage(`"`+DefaultTileURL+`"`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Settings.SetJSON(ctx, SettingEnabled, json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Sprite(ctx, "u", "base.json"); !errors.Is(err, ErrDisabled) {
		t.Errorf("map off: %v", err)
	}
	if hits.Load() != before {
		t.Errorf("the upstream was asked %d times while off", hits.Load()-before)
	}
}

func TestVectorRejectsBadAnswers(t *testing.T) {
	gz := func(n int) []byte {
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		_, _ = zw.Write(make([]byte, n))
		_ = zw.Close()
		return b.Bytes()
	}
	bomb := gz(maxVectorTileBytes + 1)
	if len(bomb) > 100<<10 {
		t.Fatalf("test bomb is too big: %d", len(bomb))
	}
	type answer func(w http.ResponseWriter)
	cases := map[string]struct {
		get func(s *Service) error
		do  answer
		err error
	}{
		"tile is html": {
			get: func(s *Service) error { _, err := s.VectorTile(context.Background(), "u", 2, 1, 1); return err },
			do:  func(w http.ResponseWriter) { _, _ = w.Write([]byte("<html>error</html>")) },
			err: ErrUpstream,
		},
		"tile is json": {
			get: func(s *Service) error { _, err := s.VectorTile(context.Background(), "u", 2, 1, 1); return err },
			do:  func(w http.ResponseWriter) { _, _ = w.Write([]byte(` {"error":1}`)) },
			err: ErrUpstream,
		},
		"tile too large": {
			get: func(s *Service) error { _, err := s.VectorTile(context.Background(), "u", 2, 1, 1); return err },
			do:  func(w http.ResponseWriter) { _, _ = w.Write(make([]byte, maxVectorTileBytes+1)) },
			err: ErrUpstream,
		},
		"tile too large after decompression": {
			get: func(s *Service) error { _, err := s.VectorTile(context.Background(), "u", 2, 1, 1); return err },
			do: func(w http.ResponseWriter) {
				w.Header().Set("Content-Encoding", "gzip")
				_, _ = w.Write(bomb)
			},
			err: ErrUpstream,
		},
		"tile server error": {
			get: func(s *Service) error { _, err := s.VectorTile(context.Background(), "u", 2, 1, 1); return err },
			do:  func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
			err: ErrUpstream,
		},
		"tile missing": {
			get: func(s *Service) error { _, err := s.VectorTile(context.Background(), "u", 2, 1, 1); return err },
			do:  func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) },
			err: ErrNotFound,
		},
		"sprite png is not a png": {
			get: func(s *Service) error { _, err := s.Sprite(context.Background(), "u", "base.png"); return err },
			do:  func(w http.ResponseWriter) { _, _ = w.Write([]byte("<svg/>")) },
			err: ErrUpstream,
		},
		"sprite json is not json": {
			get: func(s *Service) error { _, err := s.Sprite(context.Background(), "u", "base.json"); return err },
			do:  func(w http.ResponseWriter) { _, _ = w.Write([]byte("nope")) },
			err: ErrUpstream,
		},
		"tilejson without tiles": {
			get: func(s *Service) error { _, err := s.TileJSON(context.Background(), "u"); return err },
			do:  func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"minzoom":0}`)) },
			err: ErrUpstream,
		},
		"tilejson too large": {
			get: func(s *Service) error { _, err := s.TileJSON(context.Background(), "u"); return err },
			do:  func(w http.ResponseWriter) { _, _ = w.Write(bytes.Repeat([]byte(" "), maxTileJSONBytes+1)) },
			err: ErrUpstream,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { c.do(w) }))
			defer srv.Close()
			s := newVec(t, srv)
			if err := c.get(s); !errors.Is(err, c.err) {
				t.Fatalf("%v, want %v", err, c.err)
			}
			n := 0
			_ = filepath.WalkDir(s.Dir, func(_ string, d os.DirEntry, _ error) error {
				if d != nil && !d.IsDir() {
					n++
				}
				return nil
			})
			if n != 0 {
				t.Fatalf("%d files cached", n)
			}
		})
	}
}

func TestVectorEmptyTileIsFine(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer srv.Close()
	s := newVec(t, srv)
	tile, err := s.VectorTile(context.Background(), "u", 2, 1, 1)
	if err != nil || len(tile.Data) != 0 {
		t.Fatalf("%v %v", tile, err)
	}
}

func TestVectorRedirects(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte{0x1a, 0x01, 'x'})
	}))
	defer other.Close()
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/1/1/1.mvt"):
			http.Redirect(w, r, other.URL+"/x.mvt", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/1/1/0.mvt"):
			http.Redirect(w, r, srv.URL+"/real.mvt", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/real.mvt"):
			_, _ = w.Write([]byte{0x1a, 0x01, 'x'})
		default:
			http.Redirect(w, r, srv.URL+r.URL.Path, http.StatusFound)
		}
	}))
	defer srv.Close()
	both := srv.Client()
	both.Transport.(*http.Transport).TLSClientConfig.RootCAs.AddCert(other.Certificate())
	s := newSvc(t, nil, "")
	s.VectorBase = srv.URL
	s.Client = func() (*http.Client, error) { return both, nil }
	ctx := context.Background()
	if _, err := s.VectorTile(ctx, "u", 1, 1, 1); !errors.Is(err, ErrUpstream) {
		t.Errorf("redirect to another host: %v", err)
	}
	if _, err := s.VectorTile(ctx, "u", 1, 1, 0); err != nil {
		t.Errorf("redirect within the host: %v", err)
	}
	if _, err := s.VectorTile(ctx, "u", 1, 0, 0); !errors.Is(err, ErrUpstream) {
		t.Errorf("redirect loop: %v", err)
	}
}

func TestVectorRateLimitAndParallelism(t *testing.T) {
	var cur, peak, hits atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		<-release
		cur.Add(-1)
		_, _ = w.Write([]byte{0x1a, 0x01, 'x'})
	}))
	defer srv.Close()
	s := newVec(t, srv)
	var wg sync.WaitGroup
	// Twelve different tiles and, for one of them, three more requests.
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.VectorTile(context.Background(), "u", 6, i, 0); err != nil {
				t.Error(err)
			}
		}()
	}
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.VectorTile(context.Background(), "u2", 6, 0, 0); err != nil {
				t.Error(err)
			}
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for hits.Load() < parallelVectorFetches && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if peak.Load() > parallelVectorFetches {
		t.Fatalf("parallel fetches: %d", peak.Load())
	}
	close(release)
	wg.Wait()
	if peak.Load() > parallelVectorFetches || hits.Load() != 12 {
		t.Fatalf("peak %d, hits %d (want 12: one per tile)", peak.Load(), hits.Load())
	}

	// The limit counts new files per user; cached ones are free.
	srv2 := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte{0x1a, 0x01, 'x'}) }))
	defer srv2.Close()
	s2 := newVec(t, srv2)
	now := time.Now()
	s2.Now = func() time.Time { return now }
	limited := 0
	for i := 0; i < 130; i++ {
		if _, err := s2.VectorTile(context.Background(), "greedy", 10, i, 0); errors.Is(err, ErrRateLimited) {
			limited++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if limited != 30 {
		t.Fatalf("limited %d, want 30", limited)
	}
	if _, err := s2.VectorTile(context.Background(), "greedy", 10, 0, 0); err != nil {
		t.Fatalf("cached file of the limited user: %v", err)
	}
	if _, err := s2.VectorTile(context.Background(), "other", 10, 200, 0); err != nil {
		t.Fatalf("other user: %v", err)
	}
}

// Vector files share the cache directory with the image tiles and count
// against the same limit.
func TestVectorCacheSizeLimit(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte{0x1a}, 100))
	}))
	defer srv.Close()
	s := newVec(t, srv)
	s.MaxCacheBytes = 1000
	now := time.Now()
	s.Now = func() time.Time { return now }
	for i := 0; i < 40; i++ {
		now = now.Add(time.Second)
		if _, err := s.VectorTile(context.Background(), "u", 8, 0, i); err != nil {
			t.Fatal(err)
		}
	}
	var total int64
	_ = filepath.WalkDir(s.Dir, func(_ string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			fi, _ := d.Info()
			total += fi.Size()
		}
		return nil
	})
	if total > s.MaxCacheBytes {
		t.Fatalf("cache %d bytes (limit %d)", total, s.MaxCacheBytes)
	}
}
