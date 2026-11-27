package widgetgh

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"smarthome/internal/store"
	"smarthome/internal/widgets"
)

func manifest(id, ver string) string {
	return fmt.Sprintf(`id: %s
version: %s
title: {de: Wetter, en: Weather}
icon: "mdi:weather-cloudy"
element: x-%s-card
module: widget.js
sizes: {min: {w: 1, h: 1}, max: {w: 4, h: 2}}
binding: none
config_schema: {type: object, properties: {}, additionalProperties: false}
`, id, ver, id)
}

func widgetZip(t *testing.T, id, ver string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"widget.yaml": manifest(id, ver), "widget.js": "customElements.define('x-" + id + "-card', class extends HTMLElement {});"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, body)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeGitHub serves /repos/<repo>/releases/latest and the assets.
type fakeGitHub struct {
	mu     sync.Mutex
	srv    *httptest.Server
	tag    string
	assets map[string][]byte // name → body
	calls  []string
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	g := &fakeGitHub{assets: map[string][]byte{}}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.calls = append(g.calls, r.URL.Path)
		if r.Header.Get("User-Agent") == "" {
			http.Error(w, "no user agent", http.StatusForbidden)
			return
		}
		switch {
		case r.URL.Path == "/repos/acme/weather-widget/releases/latest":
			if g.tag == "" {
				http.NotFound(w, r)
				return
			}
			var parts []string
			for name, body := range g.assets {
				parts = append(parts, fmt.Sprintf(`{"name":%q,"browser_download_url":%q,"size":%d}`, name, g.srv.URL+"/dl/"+name, len(body)))
			}
			fmt.Fprintf(w, `{"tag_name":%q,"assets":[%s]}`, g.tag, strings.Join(parts, ","))
		case strings.HasPrefix(r.URL.Path, "/dl/"):
			body, ok := g.assets[strings.TrimPrefix(r.URL.Path, "/dl/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) release(tag string, assets map[string][]byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tag, g.assets = tag, assets
}

func newService(t *testing.T, g *fakeGitHub) (*Service, *widgets.Store) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	ws, err := widgets.NewStore(filepath.Join(t.TempDir(), "widgets"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(db, ws, func() (*http.Client, error) { return g.srv.Client(), nil }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.apiBase, s.allowHTTP = g.srv.URL, true
	return s, ws
}

func TestParseRepo(t *testing.T) {
	for in, want := range map[string]string{
		"acme/weather-widget":                               "acme/weather-widget",
		"https://github.com/acme/weather-widget":            "acme/weather-widget",
		"https://github.com/acme/weather-widget.git":        "acme/weather-widget",
		"https://github.com/acme/weather-widget/releases/x": "acme/weather-widget",
		"github.com/acme/weather-widget/":                   "acme/weather-widget",
		" https://www.github.com/acme/w.x ":                 "acme/w.x",
	} {
		if got, err := ParseRepo(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "acme", "https://gitlab.com/acme/w", "https://user:pw@github.com/a/b", "ftp://github.com/a/b",
		"acme/..", "-x/y", "a/b c", "https://evil.example/github.com/a/b"} {
		if _, err := ParseRepo(bad); !errors.Is(err, ErrInvalidRepo) {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
}

func TestInstallCheckUpdate(t *testing.T) {
	g := newFakeGitHub(t)
	s, ws := newService(t, g)
	ctx := context.Background()
	g.release("v1.0.0", map[string][]byte{"weather-widget.zip": widgetZip(t, "weather", "1.0.0"), "source.zip": []byte("x")})

	p, rec, err := s.Install(ctx, "https://github.com/acme/weather-widget", "anna", false)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "weather" || p.Version != "1.0.0" || rec.Repo != "acme/weather-widget" || rec.Tag != "v1.0.0" || len(rec.SHA256) != 64 || rec.UpdateAvailable() {
		t.Fatalf("installed %+v %+v", p, rec)
	}
	if list, _ := ws.List(ctx); len(list) != 1 {
		t.Fatalf("store: %+v", list)
	}

	// Nothing new: no update.
	if _, _, err := s.Update(ctx, "weather", "anna"); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("update without release: %v", err)
	}
	// A newer release: the check shows it, the update installs it.
	g.release("v1.1.0", map[string][]byte{"weather-widget.zip": widgetZip(t, "weather", "1.1.0")})
	rec, err = s.Check(ctx, "weather")
	if err != nil || !rec.UpdateAvailable() || rec.LatestVersion != "1.1.0" {
		t.Fatalf("check: %+v %v", rec, err)
	}
	p, rec, err = s.Update(ctx, "weather", "anna")
	if err != nil || p.Version != "1.1.0" || p.Previous != "1.0.0" || rec.Tag != "v1.1.0" || rec.UpdateAvailable() {
		t.Fatalf("update: %+v %+v %v", p, rec, err)
	}

	// A release with another package ID is refused as update.
	g.release("v2.0.0", map[string][]byte{"w.zip": widgetZip(t, "other", "2.0.0")})
	if _, _, err := s.Update(ctx, "weather", "anna"); !errors.Is(err, widgets.ErrInvalidPackage) {
		t.Fatalf("foreign package as update: %v", err)
	}
	// A failing check is recorded.
	g.release("", nil)
	if rec, err := s.Check(ctx, "weather"); err == nil || rec.LastError == "" {
		t.Fatalf("failed check: %+v %v", rec, err)
	}
	if got, _ := s.Get(ctx, "weather"); got.LastError == "" || got.Tag != "v1.1.0" {
		t.Fatalf("stored: %+v", got)
	}
	if err := s.Forget(ctx, "weather"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "weather"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after forget: %v", err)
	}
}

func TestInstallRefusesBadReleases(t *testing.T) {
	g := newFakeGitHub(t)
	s, _ := newService(t, g)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		tag    string
		assets map[string][]byte
		want   error
	}{
		"no release":    {"", nil, ErrNoRelease},
		"no zip":        {"v1", map[string][]byte{"notes.txt": []byte("x")}, ErrNoRelease},
		"two zips":      {"v1", map[string][]byte{"a.zip": []byte("x"), "b.zip": []byte("y")}, ErrNoRelease},
		"too large":     {"v1", map[string][]byte{"w.zip": bytes.Repeat([]byte("x"), widgets.MaxPackageBytes+1)}, widgets.ErrTooLarge},
		"not a package": {"v1", map[string][]byte{"w.zip": []byte("not a zip")}, widgets.ErrInvalidPackage},
	} {
		g.release(tc.tag, tc.assets)
		if _, _, err := s.Install(ctx, "acme/weather-widget", "anna", false); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if list, _ := s.List(ctx); len(list) != 0 {
		t.Fatalf("records after failures: %+v", list)
	}
}

func TestUpdateAvailable(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		rec  Record
		want bool
	}{
		{Record{Tag: "v1.0.0", Version: "1.0.0"}, false},
		{Record{Tag: "v1.0.0", Version: "1.0.0", LatestTag: "v1.0.0", LatestVersion: "1.0.0"}, false},
		{Record{Tag: "v1.0.0", Version: "1.0.0", LatestTag: "v1.2.0", LatestVersion: "1.2.0"}, true},
		{Record{Tag: "v1.2.0", Version: "1.2.0", LatestTag: "v1.1.0", LatestVersion: "1.1.0"}, false},
		{Record{Tag: "nightly-1", Version: "1.0.0", LatestTag: "nightly-2", CheckedAt: &now}, true},
	} {
		if got := tc.rec.UpdateAvailable(); got != tc.want {
			t.Errorf("%+v: %v", tc.rec, got)
		}
	}
}

func TestInstallDoesNotSilentlyReplaceAnotherPackage(t *testing.T) {
	g := newFakeGitHub(t)
	s, ws := newService(t, g)
	ctx := context.Background()
	z := widgetZip(t, "weather", "1.0.0")
	if _, err := ws.Install(ctx, bytes.NewReader(z), int64(len(z)), "admin"); err != nil {
		t.Fatal(err)
	}
	g.release("v2.0.0", map[string][]byte{"weather-widget.zip": widgetZip(t, "weather", "2.0.0")})
	if _, _, err := s.Install(ctx, "acme/weather-widget", "anna", false); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("uploaded package replaced silently: %v", err)
	}
	if p, _, err := s.Install(ctx, "acme/weather-widget", "anna", true); err != nil || p.Version != "2.0.0" {
		t.Fatalf("replace on request: %+v %v", p, err)
	}
	// From the same repository again: no question.
	if _, _, err := s.Install(ctx, "acme/weather-widget", "anna", false); err != nil {
		t.Fatalf("reinstall from the same repo: %v", err)
	}
}

func TestRedirectToPlainHTTPRefused(t *testing.T) {
	g := newFakeGitHub(t)
	s, _ := newService(t, g)
	s.allowHTTP = false
	c := g.srv.Client()
	s.httpsOnly(c)
	req, _ := http.NewRequest(http.MethodGet, "https://example.org/", nil)
	if err := c.CheckRedirect(&http.Request{URL: mustURL(t, "http://example.org/x")}, []*http.Request{req}); err == nil {
		t.Fatal("redirect to http allowed")
	}
	if err := c.CheckRedirect(&http.Request{URL: mustURL(t, "https://objects.githubusercontent.com/x")}, []*http.Request{req}); err != nil {
		t.Fatalf("https redirect refused: %v", err)
	}
	if got := truncate(strings.Repeat("ä", 400), maxStoredError); len(got) > maxStoredError+len("…") || !utf8.ValidString(got) {
		t.Fatalf("truncate: %d bytes", len(got))
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
