package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"smarthome/internal/maptiles"
)

// mapEnv starts the API with a map service whose tile server is a fake
// (TLS on 127.0.0.1, trusted by the service's client); answer decides what
// it sends, hits counts the requests that reached it.
func mapEnv(t *testing.T, answer func(w http.ResponseWriter, r *http.Request)) (*env, *atomic.Int32, *httptest.Server) {
	t.Helper()
	hits := &atomic.Int32{}
	tileSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		answer(w, r)
	}))
	t.Cleanup(tileSrv.Close)
	e := newEnv(t, func(d *Deps) {
		d.Tiles = &maptiles.Service{Settings: d.Settings, Dir: t.TempDir(), UserAgent: "HomeSphere/test",
			Client: func() (*http.Client, error) { return tileSrv.Client(), nil }}
	})
	if err := e.settings.Set(context.Background(), maptiles.SettingTileURL, tileSrv.URL+"/tiles/{z}/{x}/{y}.png"); err != nil {
		t.Fatal(err)
	}
	return e, hits, tileSrv
}

func okTile(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(testPNG)
}

// TestMapTiles: a valid tile is fetched once and then served from the cache
// with fixed headers; bad coordinates are 400 without a request to the tile
// server; anonymous callers get 401; a failing tile server is a 502.
func TestMapTiles(t *testing.T) {
	var gotPath atomic.Value
	e, hits, _ := mapEnv(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath.Store(r.URL.Path)
		okTile(w, r)
	})
	anna, _ := e.signedIn("anna", false)

	r := anna.do("GET", "/api/v1/map/tiles/4/8/5.png", nil)
	if r.status != 200 || string(r.raw) != string(testPNG) || r.header.Get("Content-Type") != "image/png" ||
		r.header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(r.header.Get("Cache-Control"), "private, max-age=") {
		t.Fatalf("tile: %d %v", r.status, r.header)
	}
	if gotPath.Load() != "/tiles/4/8/5.png" {
		t.Fatalf("path at the tile server: %v", gotPath.Load())
	}
	// Another user, same tile: from the cache.
	bob, _ := e.signedIn("bob", false)
	if r := bob.do("GET", "/api/v1/map/tiles/4/8/5.png", nil); r.status != 200 || hits.Load() != 1 {
		t.Fatalf("second: %d, hits %d", r.status, hits.Load())
	}

	for name, path := range map[string]string{
		"zoom too deep": "/api/v1/map/tiles/20/0/0.png",
		"x too large":   "/api/v1/map/tiles/2/4/0.png",
		"y too large":   "/api/v1/map/tiles/2/0/4.png",
		"negative":      "/api/v1/map/tiles/2/-1/0.png",
		"text":          "/api/v1/map/tiles/a/b/c.png",
		"no extension":  "/api/v1/map/tiles/2/1/1",
		"other type":    "/api/v1/map/tiles/2/1/1.jpg",
		"plus sign":     "/api/v1/map/tiles/2/+1/1.png",
		"encoded dots":  "/api/v1/map/tiles/2/%2e%2e/1.png",
		"float":         "/api/v1/map/tiles/2/1.5/1.png",
	} {
		before := hits.Load()
		if r := anna.do("GET", path, nil); r.status != http.StatusBadRequest && r.status != http.StatusNotFound {
			t.Errorf("%s: %d", name, r.status)
		}
		if hits.Load() != before {
			t.Errorf("%s reached the tile server", name)
		}
	}
	// Extra path parts never reach a handler.
	if r := anna.do("GET", "/api/v1/map/tiles/2/1/1/extra.png", nil); r.status != http.StatusNotFound {
		t.Errorf("extra part: %d", r.status)
	}

	anon := e.browser()
	if r := anon.do("GET", "/api/v1/map/tiles/4/8/5.png", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", r.status)
	}
	if r := anon.do("GET", "/api/v1/map/config", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous config: %d", r.status)
	}
}

func TestMapTilesUpstreamFailures(t *testing.T) {
	var mode atomic.Value
	mode.Store("html")
	e, _, _ := mapEnv(t, func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case "html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<h1>hi</h1>"))
		case "redirect":
			http.Redirect(w, r, "https://elsewhere.example/x.png", http.StatusFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	anna, _ := e.signedIn("anna", false)
	for _, m := range []string{"html", "redirect", "error"} {
		mode.Store(m)
		r := anna.do("GET", "/api/v1/map/tiles/3/1/1.png", nil)
		if r.status != http.StatusBadGateway || strings.Contains(string(r.raw), "127.0.0.1") {
			t.Errorf("%s: %d %s", m, r.status, r.raw)
		}
	}
}

func TestMapTilesOffAndSettings(t *testing.T) {
	e, _, _ := mapEnv(t, okTile)
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"map.tile_url": "http://insecure.example/{z}/{x}/{y}.png"}); r.status != 400 {
		t.Fatalf("http template: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"map.tile_url": "https://tiles.example/{z}/{x}.png"}); r.status != 400 {
		t.Fatalf("template without y: %d", r.status)
	}
	if r := anna.do("GET", "/api/v1/map/config", nil); r.status != 200 || r.body["enabled"] != true || r.body["attribution"] == "" || strings.Contains(string(r.raw), "tile_url") || strings.Contains(string(r.raw), "127.0.0.1") {
		t.Fatalf("config: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"map.enabled": false}); r.status != 200 {
		t.Fatalf("switch off: %d %s", r.status, r.raw)
	}
	if r := anna.do("GET", "/api/v1/map/tiles/3/1/1.png", nil); r.status != http.StatusNotFound {
		t.Fatalf("off: %d", r.status)
	}
	if r := anna.do("GET", "/api/v1/map/config", nil); r.status != 200 || r.body["enabled"] != false {
		t.Fatalf("config off: %d %s", r.status, r.raw)
	}
}

// TestMapZonesRights: administrators get the zones and the home; a user only
// when they may see a device with a location (their own phone); nobody gets
// more than id, name, icon, centre and radius.
func TestMapZonesRights(t *testing.T) {
	e, _, _ := mapEnv(t, okTile)
	e.setHome(50.9413, 6.9583)
	admin, _ := e.signedIn("admin", true)
	if r := admin.do("POST", "/api/v1/admin/zones", map[string]any{"name": "Arbeit", "address": "Geheimweg 1", "latitude": 50.95, "longitude": 6.97, "radius_m": 200}); r.status != http.StatusCreated {
		t.Fatalf("zone: %d %s", r.status, r.raw)
	}
	admin.do("POST", "/api/v1/admin/zones", map[string]any{"name": "Ohne Ort"})

	r := admin.do("GET", "/api/v1/map/config", nil)
	zones := listOf(r, "zones")
	if r.status != 200 || len(zones) != 2 || zones[0]["id"] == "home" || zones[0]["name"] != "Wohnung" || zones[0]["is_home"] != true || zones[0]["is_primary"] != true || zones[1]["is_primary"] != false || zones[1]["name"] != "Arbeit" || zones[1]["radius_m"] != float64(200) {
		t.Fatalf("admin zones: %d %s", r.status, r.raw)
	}
	if strings.Contains(string(r.raw), "Geheimweg") || strings.Contains(string(r.raw), "Ohne Ort") {
		t.Fatalf("admin data leaks: %s", r.raw)
	}

	anna, _ := e.signedIn("anna", false)
	if r := anna.do("GET", "/api/v1/map/config", nil); r.status != 200 || len(listOf(r, "zones")) != 0 {
		t.Fatalf("user without a located device: %s", r.raw)
	}
	e.registerApp(anna, "Annas iPhone", mobileApp1)
	if r := anna.do("GET", "/api/v1/map/config", nil); r.status != 200 || len(listOf(r, "zones")) != 2 {
		t.Fatalf("user with a located device: %s", r.raw)
	}
	// Bob does not see Anna's phone, so not the zones either.
	bob, _ := e.signedIn("bob", false)
	if r := bob.do("GET", "/api/v1/map/config", nil); r.status != 200 || len(listOf(r, "zones")) != 0 {
		t.Fatalf("bob: %s", r.raw)
	}
}

func TestMapWithoutService(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.signedIn("anna", false)
	if r := anna.do("GET", "/api/v1/map/config", nil); r.status != http.StatusNotFound {
		t.Fatalf("config: %d", r.status)
	}
	if r := anna.do("GET", "/api/v1/map/tiles/1/0/0.png", nil); r.status != http.StatusNotFound {
		t.Fatalf("tile: %d", r.status)
	}
}

// vectorEnv starts the API with a map service at its default settings (the
// vector map is on) whose vector upstream is a fake.
func vectorEnv(t *testing.T, answer func(w http.ResponseWriter, r *http.Request)) (*env, *atomic.Int32) {
	t.Helper()
	hits := &atomic.Int32{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	e := newEnv(t, func(d *Deps) {
		d.Tiles = &maptiles.Service{Settings: d.Settings, Dir: t.TempDir(), UserAgent: "HomeSphere/test", VectorBase: srv.URL,
			Client: func() (*http.Client, error) { return srv.Client(), nil }}
	})
	return e, hits
}

func okVector(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "tilejson.json"):
		_, _ = w.Write([]byte(`{"tiles":["https://vector.openstreetmap.org/x/{z}/{x}/{y}.mvt"],"maxzoom":14}`))
	case strings.HasSuffix(r.URL.Path, ".png"):
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nxyz"))
	case strings.HasSuffix(r.URL.Path, ".json"):
		_, _ = w.Write([]byte(`{}`))
	default:
		_, _ = w.Write([]byte{0x1a, 0x03, 'a', 'b', 'c'})
	}
}

// TestMapVectorFiles: the files of the vector style are served with fixed
// types and headers, from the cache the second time; bad names are 400
// before the upstream is asked; anonymous callers get 401.
func TestMapVectorFiles(t *testing.T) {
	e, hits := vectorEnv(t, okVector)
	anna, _ := e.signedIn("anna", false)
	for _, c := range []struct{ path, ct, maxAge string }{
		{"/api/v1/map/vector/4/8/5.mvt", "application/vnd.mapbox-vector-tile", "604800"},
		{"/api/v1/map/tilejson.json", "application/json", "300"},
		{"/api/v1/map/glyphs/noto_sans_regular/0-255.pbf", "application/x-protobuf", "2592000"},
		{"/api/v1/map/glyphs/Open%20Sans,Bold/0-255.pbf", "application/x-protobuf", "2592000"},
		{"/api/v1/map/sprites/base.json", "application/json", "2592000"},
		{"/api/v1/map/sprites/base@2x.png", "image/png", "2592000"},
		{"/api/v1/map/sprites/base%402x.png", "image/png", "2592000"},
	} {
		r := anna.do("GET", c.path, nil)
		if r.status != 200 || r.header.Get("Content-Type") != c.ct || r.header.Get("X-Content-Type-Options") != "nosniff" ||
			r.header.Get("Cache-Control") != "private, max-age="+c.maxAge || r.header.Get("Content-Length") == "" {
			t.Errorf("%s: %d %v", c.path, r.status, r.header)
		}
	}
	// The TileJSON names the core's own tile address.
	r := anna.do("GET", "/api/v1/map/tilejson.json", nil)
	if !strings.Contains(string(r.raw), maptiles.VectorTilePath) || strings.Contains(string(r.raw), "openstreetmap.org/x") {
		t.Fatalf("tilejson: %s", r.raw)
	}
	before := hits.Load()
	if r := anna.do("GET", "/api/v1/map/vector/4/8/5.mvt", nil); r.status != 200 || hits.Load() != before {
		t.Fatalf("cached: %d, hits %d", r.status, hits.Load()-before)
	}

	before = hits.Load()
	for name, path := range map[string]string{
		"zoom too deep":      "/api/v1/map/vector/15/0/0.mvt",
		"x too large":        "/api/v1/map/vector/2/4/0.mvt",
		"no extension":       "/api/v1/map/vector/2/1/1",
		"image extension":    "/api/v1/map/vector/2/1/1.png",
		"text":               "/api/v1/map/vector/a/b/c.mvt",
		"encoded dots":       "/api/v1/map/vector/2/%2e%2e/1.mvt",
		"font with dots":     "/api/v1/map/glyphs/..%2fx/0-255.pbf",
		"font with slash":    "/api/v1/map/glyphs/a%2fb/0-255.pbf",
		"font with query":    "/api/v1/map/glyphs/a%3fb/0-255.pbf",
		"range wrong ending": "/api/v1/map/glyphs/noto/0-255.png",
		"range text":         "/api/v1/map/glyphs/noto/x.pbf",
		"unknown sprite":     "/api/v1/map/sprites/secret.json",
		"sprite traversal":   "/api/v1/map/sprites/..%2fbase.json",
		"sprite gz":          "/api/v1/map/sprites/base.json.gz",
	} {
		if r := anna.do("GET", path, nil); r.status != http.StatusBadRequest && r.status != http.StatusNotFound {
			t.Errorf("%s: %d", name, r.status)
		}
	}
	if hits.Load() != before {
		t.Errorf("bad names reached the upstream %d times", hits.Load()-before)
	}

	anon := e.browser()
	for _, p := range []string{"/api/v1/map/vector/4/8/5.mvt", "/api/v1/map/tilejson.json", "/api/v1/map/glyphs/noto/0-255.pbf", "/api/v1/map/sprites/base.json"} {
		if r := anon.do("GET", p, nil); r.status != http.StatusUnauthorized {
			t.Errorf("anonymous %s: %d", p, r.status)
		}
	}
}

func TestMapVectorUpstreamFailures(t *testing.T) {
	var mode atomic.Value
	mode.Store("html")
	e, _ := vectorEnv(t, func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case "html":
			_, _ = w.Write([]byte("<h1>hi</h1>"))
		case "missing":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	anna, _ := e.signedIn("anna", false)
	for m, want := range map[string]int{"html": http.StatusBadGateway, "error": http.StatusBadGateway, "missing": http.StatusNotFound} {
		mode.Store(m)
		r := anna.do("GET", "/api/v1/map/vector/3/1/1.mvt", nil)
		if r.status != want || strings.Contains(string(r.raw), "127.0.0.1") {
			t.Errorf("%s: %d %s", m, r.status, r.raw)
		}
	}
}

// TestMapVectorSwitches: the config says whether the map is a vector map; a
// tile address of the administrator's own turns it into an image map and
// closes the vector endpoints; switching the map off closes everything.
func TestMapVectorSwitches(t *testing.T) {
	e, hits := vectorEnv(t, okVector)
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)
	if r := anna.do("GET", "/api/v1/map/config", nil); r.status != 200 || r.body["vector"] != true || r.body["enabled"] != true || !strings.Contains(r.body["tiles"].(string), "/map/tiles/") {
		t.Fatalf("default config: %d %s", r.status, r.raw)
	}
	if r := anna.do("GET", "/api/v1/map/vector/3/1/1.mvt", nil); r.status != 200 {
		t.Fatalf("vector: %d", r.status)
	}
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"map.tile_url": "https://tiles.example.org/{z}/{x}/{y}.png"}); r.status != 200 {
		t.Fatalf("own address: %d %s", r.status, r.raw)
	}
	before := hits.Load()
	if r := anna.do("GET", "/api/v1/map/config", nil); r.body["vector"] != false || r.body["enabled"] != true {
		t.Fatalf("config with own address: %s", r.raw)
	}
	for _, p := range []string{"/api/v1/map/vector/3/1/1.mvt", "/api/v1/map/tilejson.json", "/api/v1/map/glyphs/noto/0-255.pbf", "/api/v1/map/sprites/base.json"} {
		if r := anna.do("GET", p, nil); r.status != http.StatusNotFound {
			t.Errorf("%s with own address: %d", p, r.status)
		}
	}
	if hits.Load() != before {
		t.Error("the vector upstream was asked with an own tile address")
	}
	if r := admin.do("PATCH", "/api/v1/admin/settings", map[string]any{"map.tile_url": maptiles.DefaultTileURL, "map.enabled": false}); r.status != 200 {
		t.Fatalf("off: %d %s", r.status, r.raw)
	}
	if r := anna.do("GET", "/api/v1/map/config", nil); r.body["vector"] != false || r.body["enabled"] != false {
		t.Fatalf("config off: %s", r.raw)
	}
	if r := anna.do("GET", "/api/v1/map/sprites/base.json", nil); r.status != http.StatusNotFound {
		t.Fatalf("off: %d", r.status)
	}
}
