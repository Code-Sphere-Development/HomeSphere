package plugingh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"smarthome/internal/ghrelease"
	"smarthome/internal/market"
	"smarthome/internal/pluginpkg"
	"smarthome/internal/plugins"
	"smarthome/internal/store"
)

// fakeInstaller stands in for market.Installer: an archive is the text
// "<id> <version>"; the real unpacking and checks are tested in market.
type fakeInstaller struct {
	mu      sync.Mutex
	present map[string]string // id -> version
	taken   map[string]bool   // IDs the platform or market owns
	removed []string
	busy    bool
	keep    []bool // KeepState of each install
}

func (f *fakeInstaller) InstallArchive(ctx context.Context, job market.ArchiveJob) (plugins.Manifest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy {
		return plugins.Manifest{}, market.ErrBusy
	}
	f.keep = append(f.keep, job.KeepState)
	var buf bytes.Buffer
	if err := job.Fetch(ctx, &buf); err != nil {
		return plugins.Manifest{}, err
	}
	parts := strings.Fields(buf.String())
	if len(parts) != 2 {
		return plugins.Manifest{}, fmt.Errorf("%w: not a package", market.ErrArtifact)
	}
	m := plugins.Manifest{ID: parts[0], Version: parts[1]}
	if job.WantID != "" && m.ID != job.WantID {
		return plugins.Manifest{}, fmt.Errorf("%w: wrong id", market.ErrArtifact)
	}
	if f.taken[m.ID] {
		return plugins.Manifest{}, market.ErrIDTaken
	}
	if job.Claim != nil {
		if err := job.Claim(ctx, m); err != nil {
			return plugins.Manifest{}, err
		}
	}
	f.present[m.ID] = m.Version
	if job.Commit != nil {
		if err := job.Commit(ctx, m); err != nil {
			return plugins.Manifest{}, err
		}
	}
	return m, nil
}

func (f *fakeInstaller) RemovePlugin(ctx context.Context, id string, forget func(context.Context) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.present, id)
	f.removed = append(f.removed, id)
	return forget(ctx)
}

func (f *fakeInstaller) PluginPresent(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.present[id]
	return ok
}

// fakeGitHub answers /repos/<owner>/<name>/releases/latest for every repo
// but "acme/none" (404) and "acme/down" (500).
type fakeGitHub struct {
	mu     sync.Mutex
	srv    *httptest.Server
	tag    string
	assets map[string][]byte // name -> body
	sizes  map[string]int64  // declared size if it differs
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	g := &fakeGitHub{assets: map[string][]byte{}, sizes: map[string]int64{}}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		switch {
		case r.URL.Path == "/repos/acme/none/releases/latest":
			http.NotFound(w, r)
		case r.URL.Path == "/repos/acme/down/releases/latest":
			http.Error(w, "boom", http.StatusInternalServerError)
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			var parts []string
			for name, body := range g.assets {
				size := int64(len(body))
				if s, ok := g.sizes[name]; ok {
					size = s
				}
				parts = append(parts, fmt.Sprintf(`{"name":%q,"browser_download_url":%q,"size":%d}`, name, g.srv.URL+"/dl/"+name, size))
			}
			fmt.Fprintf(w, `{"tag_name":%q,"assets":[%s]}`, g.tag, strings.Join(parts, ","))
		case strings.HasPrefix(r.URL.Path, "/dl/"):
			_, _ = w.Write(g.assets[strings.TrimPrefix(r.URL.Path, "/dl/")])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) release(tag string, assets map[string]string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tag, g.assets, g.sizes = tag, map[string][]byte{}, map[string]int64{}
	for n, b := range assets {
		g.assets[n] = []byte(b)
	}
}

func newService(t *testing.T, g *fakeGitHub) (*Service, *fakeInstaller) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	inst := &fakeInstaller{present: map[string]string{}, taken: map[string]bool{}}
	s := New(db, inst, func() (*http.Client, error) { return g.srv.Client(), nil }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.apiBase, s.allowHTTP = g.srv.URL, true
	s.goos, s.goarch = "linux", "amd64"
	return s, inst
}

func TestPickAsset(t *testing.T) {
	rel := func(names ...string) ghrelease.Release {
		r := ghrelease.Release{Tag: "v1"}
		for _, n := range names {
			r.Assets = append(r.Assets, ghrelease.Asset{Name: n, URL: "https://x/" + n, Size: 10})
		}
		return r
	}
	for name, tc := range map[string]struct {
		r    ghrelease.Release
		want string
		err  error
	}{
		"exact platform":       {rel("tuya-1-linux-amd64.tar.gz", "tuya-1-linux-arm64.tar.gz"), "tuya-1-linux-amd64.tar.gz", nil},
		"platform beats any":   {rel("tuya-1-linux-amd64.tar.gz", "tuya-1-any.tar.gz"), "tuya-1-linux-amd64.tar.gz", nil},
		"any fallback":         {rel("tuya-1-linux-arm64.tar.gz", "tuya-1-any.tar.gz", "notes.txt"), "tuya-1-any.tar.gz", nil},
		"case insensitive":     {rel("Tuya-1-Linux-AMD64.TAR.GZ"), "Tuya-1-Linux-AMD64.TAR.GZ", nil},
		"ambiguous platform":   {rel("a-linux-amd64.tar.gz", "b-linux-amd64.tar.gz", "c-any.tar.gz"), "", ErrNoRelease},
		"ambiguous any":        {rel("a-any.tar.gz", "b-any.tar.gz"), "", ErrNoRelease},
		"none for platform":    {rel("tuya-1-linux-arm64.tar.gz", "tuya-1-darwin-amd64.tar.gz"), "", ErrNoRelease},
		"no assets":            {rel(), "", ErrNoRelease},
		"zip is no plugin":     {rel("tuya-1-linux-amd64.zip"), "", ErrNoRelease},
		"suffix must be exact": {rel("tuya-linux-amd64.tar.gz.sig"), "", ErrNoRelease},
	} {
		a, err := pickAsset(tc.r, "linux", "amd64")
		if !errors.Is(err, tc.err) || a.Name != tc.want {
			t.Errorf("%s: %q %v", name, a.Name, err)
		}
	}
	big := rel("t-any.tar.gz")
	big.Assets[0].Size = pluginpkg.PluginLimits.MaxPacked + 1
	if _, err := pickAsset(big, "linux", "amd64"); !errors.Is(err, ghrelease.ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
}

func TestInstallRecordsRelease(t *testing.T) {
	g := newFakeGitHub(t)
	s, inst := newService(t, g)
	g.release("v0.1.1", map[string]string{"tuya-0.1.1-linux-amd64.tar.gz": "tuya 0.1.1", "tuya-0.1.1-linux-arm64.tar.gz": "tuya 9.9.9"})
	rec, prev, err := s.Install(context.Background(), "https://github.com/acme/tuya.git")
	if err != nil || prev != "" {
		t.Fatalf("install: %v %q", err, prev)
	}
	if rec.PluginID != "tuya" || rec.Repo != "acme/tuya" || rec.Tag != "v0.1.1" || rec.Version != "0.1.1" || len(rec.SHA256) != 64 || rec.UpdateAvailable() {
		t.Fatalf("record %+v", rec)
	}
	if inst.present["tuya"] != "0.1.1" {
		t.Fatal("not installed")
	}
	got, err := s.Get(context.Background(), "tuya")
	if err != nil || got.SHA256 != rec.SHA256 || got.InstalledAt.IsZero() {
		t.Fatalf("stored %+v %v", got, err)
	}
}

func TestInstallErrors(t *testing.T) {
	g := newFakeGitHub(t)
	s, inst := newService(t, g)
	ctx := context.Background()
	g.release("v1.0.0", map[string]string{"tuya-1.0.0-linux-amd64.tar.gz": "tuya 1.0.0"})

	for in, want := range map[string]error{
		"nonsense":     ErrInvalidRepo,
		"acme/none":    ErrNoRelease,
		"acme/down":    ErrSource,
		"acme/garbage": market.ErrArtifact,
	} {
		if in == "acme/garbage" {
			g.release("v1", map[string]string{"x-any.tar.gz": "nonsense"})
		}
		if _, _, err := s.Install(ctx, in); !errors.Is(err, want) {
			t.Errorf("%s: %v", in, err)
		}
	}
	// Size mismatch between release and download.
	g.release("v1.0.0", map[string]string{"tuya-1.0.0-linux-amd64.tar.gz": "tuya 1.0.0"})
	g.sizes["tuya-1.0.0-linux-amd64.tar.gz"] = 3
	if _, _, err := s.Install(ctx, "acme/tuya"); !errors.Is(err, ErrNoRelease) || !strings.Contains(err.Error(), "bytes") {
		t.Errorf("size mismatch: %v", err)
	}
	// ID owned by platform or market.
	g.release("v1.0.0", map[string]string{"tuya-1.0.0-linux-amd64.tar.gz": "tuya 1.0.0"})
	inst.taken["tuya"] = true
	if _, _, err := s.Install(ctx, "acme/tuya"); !errors.Is(err, ErrIDTaken) {
		t.Errorf("taken: %v", err)
	}
	// Busy.
	inst.taken["tuya"], inst.busy = false, true
	if _, _, err := s.Install(ctx, "acme/tuya"); !errors.Is(err, market.ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	inst.busy = false
	if list, _ := s.List(ctx); len(list) != 0 {
		t.Fatalf("records after failures: %+v", list)
	}
	// Another repository must not take over an installed plugin's ID.
	if _, _, err := s.Install(ctx, "acme/tuya"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Install(ctx, "evil/tuya"); !errors.Is(err, ErrIDTaken) {
		t.Errorf("other repo: %v", err)
	}
	if rec, _ := s.Get(ctx, "tuya"); rec.Repo != "acme/tuya" {
		t.Errorf("record taken over: %+v", rec)
	}
	// Same repository again: no question.
	if _, prev, err := s.Install(ctx, "acme/tuya"); err != nil || prev != "1.0.0" {
		t.Errorf("reinstall: %v %q", err, prev)
	}
}

func TestCheckUpdateRemove(t *testing.T) {
	g := newFakeGitHub(t)
	s, inst := newService(t, g)
	ctx := context.Background()
	g.release("v1.0.0", map[string]string{"tuya-1.0.0-linux-amd64.tar.gz": "tuya 1.0.0"})
	if _, _, err := s.Install(ctx, "acme/tuya"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Update(ctx, "tuya"); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("up to date: %v", err)
	}
	if _, _, err := s.Update(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}

	g.release("v1.1.0", map[string]string{"tuya-1.1.0-linux-amd64.tar.gz": "tuya 1.1.0"})
	rec, err := s.Check(ctx, "tuya")
	if err != nil || !rec.UpdateAvailable() || rec.LatestVersion != "1.1.0" || rec.Version != "1.0.0" {
		t.Fatalf("check %+v %v", rec, err)
	}
	rec, prev, err := s.Update(ctx, "tuya")
	if err != nil || prev != "1.0.0" || rec.Version != "1.1.0" || rec.UpdateAvailable() || inst.present["tuya"] != "1.1.0" {
		t.Fatalf("update %+v %q %v", rec, prev, err)
	}

	// A new release with another plugin ID is no update of this plugin.
	g.release("v2.0.0", map[string]string{"other-2.0.0-linux-amd64.tar.gz": "other 2.0.0"})
	if _, _, err := s.Update(ctx, "tuya"); !errors.Is(err, market.ErrArtifact) {
		t.Fatalf("wrong id: %v", err)
	}
	if inst.present["tuya"] != "1.1.0" || inst.present["other"] != "" {
		t.Fatalf("installed %+v", inst.present)
	}

	// Files gone (restore of a backup): Update fetches them again.
	g.release("v1.1.0", map[string]string{"tuya-1.1.0-linux-amd64.tar.gz": "tuya 1.1.0"})
	delete(inst.present, "tuya")
	if _, _, err := s.Update(ctx, "tuya"); err != nil || inst.present["tuya"] != "1.1.0" {
		t.Fatalf("reinstall of missing files: %v", err)
	}

	// Install does not keep stored state, updates do.
	if len(inst.keep) == 0 || inst.keep[0] || !inst.keep[len(inst.keep)-1] {
		t.Fatalf("KeepState of installs: %v", inst.keep)
	}

	// A failing check is kept in the record.
	if _, err := s.db.Exec(`UPDATE plugin_github SET repo = 'acme/down'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Check(ctx, "tuya"); err == nil {
		t.Fatal("check of a failing source succeeded")
	}
	if rec, _ := s.Get(ctx, "tuya"); rec.LastError == "" || rec.CheckedAt == nil {
		t.Fatalf("failure not recorded: %+v", rec)
	}

	if _, err := s.Remove(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove unknown: %v", err)
	}
	rec, err = s.Remove(ctx, "tuya")
	if err != nil || rec.PluginID != "tuya" || len(inst.removed) != 1 {
		t.Fatalf("remove %+v %v", rec, err)
	}
	if _, err := s.Get(ctx, "tuya"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("record kept: %v", err)
	}
}

func TestUpdateAvailable(t *testing.T) {
	for _, tc := range []struct {
		rec  Record
		want bool
	}{
		{Record{Tag: "v1.0.0", Version: "1.0.0"}, false},
		{Record{Tag: "v1.0.0", Version: "1.0.0", LatestTag: "v1.2.0", LatestVersion: "1.2.0"}, true},
		{Record{Tag: "v1.2.0", Version: "1.2.0", LatestTag: "v1.1.0", LatestVersion: "1.1.0"}, false},
	} {
		if got := tc.rec.UpdateAvailable(); got != tc.want {
			t.Errorf("%+v: %v", tc.rec, got)
		}
	}
}
