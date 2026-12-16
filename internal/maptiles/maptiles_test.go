package maptiles

import (
	"bytes"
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

	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// A 1x1 PNG.
var png = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1f, 0x15, 0xc4, 0x89}

func newSvc(t *testing.T, srv *httptest.Server, path string) *Service {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	st := settings.New(db)
	RegisterSettings(st)
	if srv != nil {
		raw, _ := json.Marshal(srv.URL + path)
		if err := st.SetJSON(context.Background(), SettingTileURL, raw); err != nil {
			t.Fatal(err)
		}
	}
	svc := &Service{Settings: st, Dir: filepath.Join(t.TempDir(), "tiles"), UserAgent: "HomeSphere/test (+https://example.org/project)"}
	if srv != nil {
		svc.Client = func() (*http.Client, error) { return srv.Client(), nil }
	}
	return svc
}

func TestFetchThenCache(t *testing.T) {
	var hits atomic.Int32
	var gotUA, gotCookie, gotAuth, gotPath atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotUA.Store(r.UserAgent())
		gotCookie.Store(r.Header.Get("Cookie"))
		gotAuth.Store(r.Header.Get("Authorization"))
		gotPath.Store(r.URL.Path)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	s := newSvc(t, srv, "/{z}/{x}/{y}.png")
	ctx := context.Background()
	tile, err := s.Get(ctx, "u1", 5, 17, 11)
	if err != nil || !bytes.Equal(tile.Data, png) || tile.ContentType != "image/png" {
		t.Fatalf("first: %v %v", tile, err)
	}
	if gotPath.Load() != "/5/17/11.png" || gotUA.Load() != "HomeSphere/test (+https://example.org/project)" || gotCookie.Load() != "" || gotAuth.Load() != "" {
		t.Fatalf("request: %v %v %v %v", gotPath.Load(), gotUA.Load(), gotCookie.Load(), gotAuth.Load())
	}
	if _, err := s.Get(ctx, "u2", 5, 17, 11); err != nil || hits.Load() != 1 {
		t.Fatalf("second from the cache: %v, hits %d", err, hits.Load())
	}
	// The cache is a file below Dir, not world readable.
	var found string
	_ = filepath.WalkDir(s.Dir, func(p string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			found = p
		}
		return nil
	})
	if fi, err := os.Stat(found); err != nil || fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("cache file: %v %v", found, err)
	}
	// Stale: fetched again; and if the server fails then, the old tile is served.
	now := time.Now().Add(TTL + time.Hour)
	s.Now = func() time.Time { return now }
	if _, err := s.Get(ctx, "u1", 5, 17, 11); err != nil || hits.Load() != 2 {
		t.Fatalf("refetch: %v hits %d", err, hits.Load())
	}
	now = now.Add(TTL + time.Hour)
	srv.Close()
	if tile, err := s.Get(ctx, "u1", 5, 17, 11); err != nil || !bytes.Equal(tile.Data, png) {
		t.Fatalf("stale on failure: %v", err)
	}
}

func TestInvalidCoordinates(t *testing.T) {
	s := newSvc(t, nil, "")
	for _, c := range [][3]int{{-1, 0, 0}, {20, 0, 0}, {0, 1, 0}, {0, 0, 1}, {3, 8, 0}, {3, 0, 8}, {3, -1, 0}, {3, 0, -1}} {
		if _, err := s.Get(context.Background(), "u", c[0], c[1], c[2]); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v", c, err)
		}
	}
}

func TestParseCoord(t *testing.T) {
	for in, ok := range map[string]bool{"0": true, "12": true, "": false, "-1": false, "+1": false, "1 ": false, "1.5": false, "0x1": false, "123456789": false, "../1": false} {
		if _, got := ParseCoord(in); got != ok {
			t.Errorf("%q: %v", in, got)
		}
	}
}

func TestRedirects(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer other.Close()
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/away"):
			http.Redirect(w, r, other.URL+"/tile.png", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/same"):
			http.Redirect(w, r, srv.URL+"/real.png", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/loop"):
			http.Redirect(w, r, srv.URL+r.URL.Path, http.StatusFound)
		default:
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
		}
	}))
	defer srv.Close()
	// One client trusting both test servers.
	both := srv.Client()
	both.Transport.(*http.Transport).TLSClientConfig.RootCAs.AddCert(other.Certificate())

	ctx := context.Background()
	s := newSvc(t, srv, "/away/{z}/{x}/{y}")
	s.Client = func() (*http.Client, error) { return both, nil }
	if _, err := s.Get(ctx, "u", 1, 0, 0); !errors.Is(err, ErrUpstream) {
		t.Fatalf("redirect to another host: %v", err)
	}
	s = newSvc(t, srv, "/same/{z}/{x}/{y}")
	s.Client = func() (*http.Client, error) { return both, nil }
	if _, err := s.Get(ctx, "u", 1, 0, 0); err != nil {
		t.Fatalf("redirect within the host: %v", err)
	}
	s = newSvc(t, srv, "/loop/{z}/{x}/{y}")
	s.Client = func() (*http.Client, error) { return both, nil }
	if _, err := s.Get(ctx, "u", 1, 0, 0); !errors.Is(err, ErrUpstream) {
		t.Fatalf("redirect loop: %v", err)
	}
}

func TestRejectsBadAnswers(t *testing.T) {
	big := append(append([]byte{}, png...), make([]byte, MaxTileBytes)...)
	cases := map[string]func(w http.ResponseWriter){
		"html": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<script>"))
		},
		"claims image": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("<script>alert(1)</script>"))
		},
		"svg": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>"))
		},
		"too large":     func(w http.ResponseWriter) { w.Header().Set("Content-Type", "image/png"); _, _ = w.Write(big) },
		"server error":  func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
		"not found":     func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) },
		"empty success": func(w http.ResponseWriter) { w.Header().Set("Content-Type", "image/png") },
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { h(w) }))
			defer srv.Close()
			s := newSvc(t, srv, "/{z}/{x}/{y}.png")
			if _, err := s.Get(context.Background(), "u", 2, 1, 1); !errors.Is(err, ErrUpstream) {
				t.Fatalf("%v", err)
			}
			// Nothing bad is kept.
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

func TestSettingsValidation(t *testing.T) {
	ok := []string{DefaultTileURL, "https://tiles.example.org/{z}/{x}/{y}.png?key=abc", "https://a.example/{z}/{y}/{x}", "https://a.example:8443/t/{z}/{x}/{y}.jpg"}
	bad := []string{"", "http://tile.example/{z}/{x}/{y}.png", "ftp://a/{z}/{x}/{y}", "https://a.example/{z}/{x}.png", "https://{z}.example/{x}/{y}", "https://user:pw@a.example/{z}/{x}/{y}",
		"https://a.example/{z}/{x}/{y} ", "https:///{z}/{x}/{y}", "/{z}/{x}/{y}", "https://a.example/{z}/{x}/{y}\n", "https://a.example{z}/{x}/{y}", "https://a.example:{x}/{z}/{y}"}
	for _, v := range ok {
		if err := ValidateTemplate(v); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
	for _, v := range bad {
		if err := ValidateTemplate(v); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
	// The registered validator is the same, and the attribution needs text.
	s := newSvc(t, nil, "")
	if err := s.Settings.Check(SettingTileURL, json.RawMessage(`"http://a.example/{z}/{x}/{y}"`)); err == nil {
		t.Error("http accepted by the setting")
	}
	if err := s.Settings.Check(SettingAttribution, json.RawMessage(`"  "`)); err == nil {
		t.Error("empty attribution accepted")
	}
}

func TestDisabled(t *testing.T) {
	s := newSvc(t, nil, "")
	if err := s.Settings.SetJSON(context.Background(), SettingEnabled, json.RawMessage(`false`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(context.Background(), "u", 1, 0, 0); !errors.Is(err, ErrDisabled) {
		t.Fatalf("%v", err)
	}
}

func TestRateLimitPerUser(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	s := newSvc(t, srv, "/{z}/{x}/{y}.png")
	now := time.Now()
	s.Now = func() time.Time { return now }
	ctx := context.Background()
	limited := 0
	for i := 0; i < 130; i++ {
		_, err := s.Get(ctx, "greedy", 10, i, 0)
		if errors.Is(err, ErrRateLimited) {
			limited++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if limited != 30 {
		t.Fatalf("limited %d, want 30", limited)
	}
	// Another user is not affected; cached tiles do not cost anything.
	if _, err := s.Get(ctx, "other", 10, 200, 0); err != nil {
		t.Fatalf("other user: %v", err)
	}
	if _, err := s.Get(ctx, "greedy", 10, 0, 0); err != nil {
		t.Fatalf("cached tile of the limited user: %v", err)
	}
}

func TestParallelismAndDedup(t *testing.T) {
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
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	s := newSvc(t, srv, "/{z}/{x}/{y}.png")
	var wg sync.WaitGroup
	// Five different tiles and, for one of them, three more requests.
	reqs := [][3]int{{6, 0, 0}, {6, 1, 0}, {6, 2, 0}, {6, 3, 0}, {6, 4, 0}, {6, 0, 0}, {6, 0, 0}, {6, 0, 0}}
	for _, c := range reqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Get(context.Background(), "u", c[0], c[1], c[2]); err != nil {
				t.Error(err)
			}
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for hits.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if peak.Load() > 2 {
		t.Fatalf("parallel fetches: %d", peak.Load())
	}
	close(release)
	wg.Wait()
	if peak.Load() > 2 || hits.Load() != 5 {
		t.Fatalf("peak %d, hits %d (want 5: one per tile)", peak.Load(), hits.Load())
	}
}

func TestCacheSizeLimit(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	s := newSvc(t, srv, "/{z}/{x}/{y}.png")
	s.MaxCacheBytes = int64(len(png)) * 10
	now := time.Now()
	s.Now = func() time.Time { return now }
	for i := 0; i < 30; i++ {
		now = now.Add(time.Second)
		if _, err := s.Get(context.Background(), "u", 8, 0, i); err != nil {
			t.Fatal(err)
		}
	}
	var total int64
	var names []string
	_ = filepath.WalkDir(s.Dir, func(p string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			fi, _ := d.Info()
			total += fi.Size()
			names = append(names, filepath.Base(p))
		}
		return nil
	})
	if total > s.MaxCacheBytes {
		t.Fatalf("cache %d bytes (limit %d)", total, s.MaxCacheBytes)
	}
	// The newest tile is still there, the oldest is gone.
	has := func(n string) bool {
		for _, x := range names {
			if x == n {
				return true
			}
		}
		return false
	}
	if has("0") || !has("29") {
		t.Fatalf("eviction order: %v", names)
	}
}
