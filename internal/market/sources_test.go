package market

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"smarthome/internal/store"
)

// publisher is a fake source: it serves a signed index and static files.
type publisher struct {
	t     *testing.T
	sk    SecretKey
	pk    PublicKey
	srv   *httptest.Server
	mu    sync.Mutex
	index []byte
	sig   string
	files map[string][]byte
	hits  int
}

func newPublisher(t *testing.T) *publisher {
	t.Helper()
	sk, pk, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	p := &publisher{t: t, sk: sk, pk: pk, files: map[string][]byte{}}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.hits++
		switch r.URL.Path {
		case "/index.json":
			w.Write(p.index)
		case "/index.json.sig":
			w.Write([]byte(p.sig + "\n"))
		default:
			if b, ok := p.files[r.URL.Path]; ok {
				w.Write(b)
				return
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *publisher) publish(idx Index) []byte {
	p.t.Helper()
	data := marshal(p.t, idx)
	p.mu.Lock()
	p.index, p.sig = data, Sign(p.sk, data)
	p.mu.Unlock()
	return data
}

func (p *publisher) serve(path string, b []byte) {
	p.mu.Lock()
	p.files[path] = b
	p.mu.Unlock()
}

func (p *publisher) hitCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hits
}

func (p *publisher) key() string { return p.pk.String() }

func sumHex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func pngBytes(t *testing.T, shade uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 2, 2))
	img.Pix[0] = shade
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// pkg builds a plugin with the given versions (descending), all "any".
func pkg(id, name string, versions ...string) Package {
	p := Package{Type: "plugin", ID: id, Name: map[string]string{"de": name}}
	for _, v := range versions {
		p.Versions = append(p.Versions, Version{Version: v, Released: "2026-11-20", MinPlatform: "0.6.0",
			Artifacts: []Artifact{{Platform: "any", URL: "https://x/a.tgz", SHA256: hex64, Size: 10}}})
	}
	return p
}

func indexOf(serial int64, pkgs ...Package) Index {
	return Index{Format: 1, Serial: serial, Name: "Quelle", Generated: mustTime("2026-11-23T10:00:00Z"), Packages: pkgs}
}

type env struct {
	db  *store.DB
	src *Sources
	now time.Time
	dir string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	e := &env{db: db, now: time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC), dir: filepath.Join(t.TempDir(), "media")}
	e.src = NewSources(db, nil, e.dir, func() time.Time { return e.now })
	t.Cleanup(e.src.Close)
	return e
}

func (e *env) add(t *testing.T, p *publisher, name string) Source {
	t.Helper()
	s, err := e.src.Add(context.Background(), name, p.srv.URL, p.key())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func count(t *testing.T, db *store.DB, q string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAddVerifiesBeforeStoring(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	p.publish(indexOf(1, pkg("shelly", "Shelly", "1.0.0")))
	p.mu.Lock()
	p.sig = Sign(p.sk, []byte("something else"))
	p.mu.Unlock()
	if _, err := e.src.Add(context.Background(), "x", p.srv.URL, p.key()); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("err = %v, want ErrBadSignature", err)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_sources`); n != 0 {
		t.Fatalf("%d sources stored", n)
	}
	// wrong key, relative URL, bad key text
	other := newPublisher(t)
	if _, err := e.src.Add(context.Background(), "x", p.srv.URL, other.key()); err == nil {
		t.Fatal("wrong key accepted")
	}
	if _, err := e.src.Add(context.Background(), "x", "/rel", p.key()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("relative url: %v", err)
	}
	if _, err := e.src.Add(context.Background(), "x", p.srv.URL, "nope"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad key: %v", err)
	}
}

func TestAddStoresAndRejectsDuplicateURL(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	p.publish(indexOf(7, pkg("shelly", "Shelly", "1.0.0")))
	var hooked atomic.Int32
	e.src.OnIndex = func(ctx context.Context, s Source, data []byte, sig string) {
		if s.Serial == 7 && len(data) > 0 && sig != "" && ctx.Err() == nil {
			hooked.Add(1)
		}
	}
	s, err := e.src.Add(context.Background(), "", p.srv.URL+"/", p.key())
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "Quelle" || s.Serial != 7 || !s.Enabled || s.Official || s.URL != p.srv.URL || s.FetchedAt == nil {
		t.Fatalf("source = %+v", s)
	}
	e.src.Wait()
	if n := hooked.Load(); n != 1 {
		t.Fatalf("OnIndex called %d times", n)
	}
	if _, err := e.src.Add(context.Background(), "again", p.srv.URL, p.key()); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	idx, data, sig, err := e.src.Index(context.Background(), s.ID)
	if err != nil || idx.Serial != 7 || len(data) == 0 || sig == "" {
		t.Fatalf("Index = %v %v", idx.Serial, err)
	}
}

func TestSerialRollbackRejected(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	ctx := context.Background()
	p.publish(indexOf(5, pkg("shelly", "Shelly", "1.0.0")))
	s := e.add(t, p, "q")
	p.publish(indexOf(4, pkg("shelly", "Shelly", "1.0.0")))
	e.now = e.now.Add(time.Hour)
	if err := e.src.Refresh(ctx, s.ID); err == nil {
		t.Fatal("older serial accepted")
	}
	got, _ := e.src.Get(ctx, s.ID)
	if got.Serial != 5 || got.LastError == "" || got.CheckedAt == nil || !got.CheckedAt.After(*got.FetchedAt) {
		t.Fatalf("source = %+v", got)
	}
	if idx, _, _, _ := e.src.Index(ctx, s.ID); idx.Serial != 5 {
		t.Fatalf("index serial = %d", idx.Serial)
	}
	// A higher serial recovers and clears the error.
	p.publish(indexOf(6, pkg("shelly", "Shelly", "1.0.0")))
	if err := e.src.Refresh(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ = e.src.Get(ctx, s.ID); got.Serial != 6 || got.LastError != "" {
		t.Fatalf("source = %+v", got)
	}
}

func TestSameSerialDifferentBytesRejected(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	ctx := context.Background()
	p.publish(indexOf(5, pkg("shelly", "Shelly", "1.0.0")))
	s := e.add(t, p, "q")
	// Same serial, same bytes: fine.
	if err := e.src.Refresh(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	p.publish(indexOf(5, pkg("shelly", "Anders", "1.0.0")))
	if err := e.src.Refresh(ctx, s.ID); err == nil {
		t.Fatal("same serial with other bytes accepted")
	}
	idx, _, _, _ := e.src.Index(ctx, s.ID)
	if idx.Packages[0].Name["de"] != "Shelly" {
		t.Fatalf("index replaced: %v", idx.Packages[0].Name)
	}
}

func TestRefreshKeepsOldIndexOnError(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	ctx := context.Background()
	p.publish(indexOf(1, pkg("shelly", "Shelly", "1.0.0")))
	s := e.add(t, p, "q")
	// bad signature
	p.mu.Lock()
	p.sig = Sign(p.sk, []byte("x"))
	p.mu.Unlock()
	if err := e.src.Refresh(ctx, s.ID); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("err = %v", err)
	}
	// server down
	p.srv.Close()
	if err := e.src.Refresh(ctx, s.ID); err == nil {
		t.Fatal("unreachable source ok")
	}
	got, _ := e.src.Get(ctx, s.ID)
	if got.Serial != 1 || got.LastError == "" {
		t.Fatalf("source = %+v", got)
	}
	if idx, _, _, err := e.src.Index(ctx, s.ID); err != nil || len(idx.Packages) != 1 {
		t.Fatalf("old index lost: %v", err)
	}
}

func TestRemoveInUse(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	ctx := context.Background()
	p.publish(indexOf(1, pkg("shelly", "Shelly", "1.0.0")))
	s := e.add(t, p, "q")
	insertInstalled(t, e, "plugin", "shelly", s.ID, "1.0.0")
	if err := e.src.Remove(ctx, s.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("err = %v", err)
	}
	if _, err := e.db.Exec(`DELETE FROM market_installed`); err != nil {
		t.Fatal(err)
	}
	if err := e.src.Remove(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.src.Remove(ctx, s.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove: %v", err)
	}
}

func insertInstalled(t *testing.T, e *env, typ, id, source, ver string) {
	t.Helper()
	ts := store.FormatTime(e.now)
	if _, err := e.db.Exec(`INSERT INTO market_installed (type, package_id, source_id, version, sha256, state, installed_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'installed', ?, ?)`, typ, id, source, ver, hex64, ts, ts); err != nil {
		t.Fatal(err)
	}
}

func TestOfficialSeededOnlyWithConstants(t *testing.T) {
	ctx := context.Background()
	oldURL, oldKey := OfficialURL, OfficialKey
	t.Cleanup(func() { OfficialURL, OfficialKey = oldURL, oldKey })

	e := newEnv(t)
	OfficialURL, OfficialKey = "", ""
	if err := e.src.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	OfficialURL = "https://market.example.org/"
	if err := e.src.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_sources`); n != 0 {
		t.Fatalf("seeded with one constant: %d", n)
	}
	_, pk, _ := GenerateKey()
	OfficialKey = pk.String()
	for i := 0; i < 2; i++ { // idempotent
		if err := e.src.Seed(ctx); err != nil {
			t.Fatal(err)
		}
	}
	p := newPublisher(t)
	p.publish(indexOf(1, pkg("a-plugin", "Zeta", "1.0.0")))
	e.add(t, p, "Alpha")
	list, err := e.src.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %v, %v", list, err)
	}
	if !list[0].Official || list[0].ID != OfficialID || list[0].URL != "https://market.example.org" {
		t.Fatalf("official not first: %+v", list[0])
	}
	if err := e.src.Remove(ctx, OfficialID); !errors.Is(err, ErrOfficial) {
		t.Fatalf("remove official: %v", err)
	}
	off := false
	if err := e.src.Update(ctx, OfficialID, Patch{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.src.Get(ctx, OfficialID); got.Enabled {
		t.Fatal("official still enabled")
	}
	OfficialKey = "garbage"
	if err := e.src.Seed(ctx); err == nil {
		t.Fatal("bad built-in key accepted")
	}
}

func TestListOrderAfterOfficialIsName(t *testing.T) {
	e := newEnv(t)
	for _, n := range []string{"beta", "Alpha", "gamma"} {
		p := newPublisher(t)
		p.publish(indexOf(1, pkg("a-plugin", "X", "1.0.0")))
		e.add(t, p, n)
	}
	list, _ := e.src.List(context.Background())
	if list[0].Name != "Alpha" || list[1].Name != "beta" || list[2].Name != "gamma" {
		t.Fatalf("order: %v %v %v", list[0].Name, list[1].Name, list[2].Name)
	}
}

func TestUpdateSource(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	p.publish(indexOf(1, pkg("shelly", "Shelly", "1.0.0")))
	s := e.add(t, p, "q")
	name, on := "Neu", true
	if err := e.src.Update(context.Background(), s.ID, Patch{Name: &name, Prerelease: &on}); err != nil {
		t.Fatal(err)
	}
	got, _ := e.src.Get(context.Background(), s.ID)
	if got.Name != "Neu" || !got.Prerelease || !got.Enabled {
		t.Fatalf("got %+v", got)
	}
	empty := " "
	if err := e.src.Update(context.Background(), s.ID, Patch{Name: &empty}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	if err := e.src.Update(context.Background(), "nope", Patch{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestRunFirstDelay(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	p.publish(indexOf(1, pkg("shelly", "Shelly", "1.0.0")))
	e.add(t, p, "q")
	base := p.hitCount()
	e.src.FirstDelay, e.src.Interval = 150*time.Millisecond, 100*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.src.Run(ctx); close(done) }()
	time.Sleep(60 * time.Millisecond)
	if p.hitCount() != base {
		t.Fatal("fetched before FirstDelay")
	}
	deadline := time.Now().Add(3 * time.Second)
	for p.hitCount() < base+4 && time.Now().Before(deadline) { // 2 refreshes = 2 requests each
		time.Sleep(10 * time.Millisecond)
	}
	if p.hitCount() < base+4 {
		t.Fatalf("hits = %d, want first and periodic refresh", p.hitCount()-base)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestRefreshAllSkipsDisabled(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	p.publish(indexOf(1, pkg("shelly", "Shelly", "1.0.0")))
	s := e.add(t, p, "q")
	off := false
	e.src.Update(context.Background(), s.ID, Patch{Enabled: &off})
	base := p.hitCount()
	e.src.RefreshAll(context.Background())
	if p.hitCount() != base {
		t.Fatal("disabled source fetched")
	}
}

func TestRedirectLimit(t *testing.T) {
	e := newEnv(t)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+r.URL.Path+"x", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	_, pk, _ := GenerateKey()
	if _, err := e.src.Add(context.Background(), "x", srv.URL, pk.String()); err == nil {
		t.Fatal("endless redirect followed")
	}
}

func TestMediaOnlyKnownHashes(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	icon, shot, stray := pngBytes(t, 1), pngBytes(t, 2), pngBytes(t, 3)
	p.serve("/icon.png", icon)
	p.serve("/shot.png", shot)
	p.serve("/stray.png", stray)
	pk := pkg("shelly", "Shelly", "1.0.0")
	pk.Icon = &Media{URL: p.srv.URL + "/icon.png", SHA256: sumHex(icon), Size: int64(len(icon))}
	pk.Screenshots = []Media{{URL: p.srv.URL + "/shot.png", SHA256: sumHex(shot), Size: int64(len(shot))}}
	p.publish(indexOf(1, pk))
	s := e.add(t, p, "q")
	e.src.Wait()

	path, ct, err := e.src.Media(s.ID, sumHex(icon))
	if err != nil || ct != "image/png" || filepath.Base(path) != sumHex(icon) {
		t.Fatalf("icon: %q %q %v", path, ct, err)
	}
	if _, _, err := e.src.Media(s.ID, sumHex(shot)); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	for _, sha := range []string{sumHex(stray), "../../etc/passwd", "", hex64} {
		if _, _, err := e.src.Media(s.ID, sha); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Media(%q) = %v", sha, err)
		}
	}
	if _, _, err := e.src.Media("other", sumHex(icon)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other source: %v", err)
	}
}

func TestMediaRejectsSVG(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	bad := pngBytes(t, 9)
	p.serve("/i.svg", svg)
	p.serve("/h.png", bad) // served bytes do not match the announced hash
	pk := pkg("shelly", "Shelly", "1.0.0")
	pk.Icon = &Media{URL: p.srv.URL + "/i.svg", SHA256: sumHex(svg), Size: int64(len(svg))}
	pk.Screenshots = []Media{{URL: p.srv.URL + "/h.png", SHA256: hex64, Size: int64(len(bad))}}
	p.publish(indexOf(1, pk))
	s := e.add(t, p, "q") // the source is added; only the images are skipped
	e.src.Wait()
	for _, sha := range []string{sumHex(svg), hex64} {
		if _, _, err := e.src.Media(s.ID, sha); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Media(%s) = %v", sha, err)
		}
	}
}

func TestAddDoesNotWaitForImages(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	release := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	t.Cleanup(hang.Close)
	t.Cleanup(func() { close(release) })
	pk := pkg("shelly", "Shelly", "1.0.0")
	pk.Icon = &Media{URL: hang.URL + "/i.png", SHA256: hex64, Size: 10}
	p.publish(indexOf(1, pk))
	start := time.Now()
	s := e.add(t, p, "q")
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Add took %v", d)
	}
	// A refresh does not block either, and a second prefetch is skipped.
	if err := e.src.Refresh(context.Background(), s.ID); err != nil {
		t.Fatal(err)
	}
	e.src.pmu.Lock()
	running := e.src.prefetching[s.ID]
	e.src.pmu.Unlock()
	if !running {
		t.Fatal("prefetch not running in the background")
	}
	// Close cancels the hanging download.
	done := make(chan struct{})
	go func() { e.src.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not stop the prefetch")
	}
}

func publicResolver(context.Context, string) ([]net.IP, error) {
	return []net.IP{net.ParseIP("8.8.8.8")}, nil
}

func TestContentClientRefusesPrivateForPublicSource(t *testing.T) {
	e := newEnv(t)
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hi")) }))
	t.Cleanup(local.Close)

	e.src.resolve = publicResolver
	c, err := e.src.ContentClient(Source{URL: "http://market.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(local.URL); err == nil {
		t.Fatal("public source reached 127.0.0.1")
	}
	// The dialed address is checked, not the URL, so redirects and DNS
	// rebinding into the LAN fail the same way.
	// A LAN source may reach private addresses.
	c, err = e.src.ContentClient(Source{URL: local.URL})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Get(local.URL)
	if err != nil {
		t.Fatalf("LAN source refused: %v", err)
	}
	resp.Body.Close()
	// A hostname resolving to a private address counts as a LAN source.
	e.src.resolve = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("192.168.1.5")}, nil }
	if _, err := e.src.ContentClient(Source{URL: "http://nas.lan"}); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateIPClassifier(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.0.1", "169.254.1.1", "0.0.0.0",
		"::1", "fe80::1", "fc00::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "::", "100.64.0.1",
		"2002:7f00:1::1", "2002:0a00:0001::", "2002:c0a8:0101::5", // 6to4 of 127.0.0.1, 10.0.0.1, 192.168.1.1
		"2001:0:4136:e378:8000:63bf:80ff:fffe",                   // Teredo client 127.0.0.1
		"2001:0:4136:e378:8000:63bf:f5ff:fffe",                   // Teredo client 10.0.0.1
		"64:ff9b::7f00:1", "64:ff9b::a00:1", "64:ff9b::c0a8:101", // NAT64
		"2001:db8::1"} {
		if !privateIP(net.ParseIP(s)) {
			t.Errorf("%s not private", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "2606:4700::1111", "::ffff:8.8.8.8",
		"2002:0808:0808::1", "64:ff9b::808:808", "2001:0:4136:e378:8000:63bf:f7f7:f7f7"} {
		if privateIP(net.ParseIP(s)) {
			t.Errorf("%s private", s)
		}
	}
}

func TestPrefetchSkipsPrivateMediaOfPublicSource(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	icon := pngBytes(t, 1)
	p.serve("/icon.png", icon)
	pk := pkg("shelly", "Shelly", "1.0.0")
	pk.Icon = &Media{URL: p.srv.URL + "/icon.png", SHA256: sumHex(icon), Size: int64(len(icon))}
	p.publish(indexOf(1, pk))
	s := e.add(t, p, "q")
	e.src.Wait()
	if _, _, err := e.src.Media(s.ID, sumHex(icon)); err != nil {
		t.Fatalf("LAN source image missing: %v", err)
	}
	// Same index from a source whose host resolves to a public address.
	e.src.resolve = publicResolver
	e.src.prefetching = map[string]bool{}
	os.RemoveAll(e.dir)
	e.src.startPrefetch(Source{ID: s.ID, URL: "http://public.example.org"}, Index{Packages: []Package{pk}})
	e.src.Wait()
	if _, _, err := e.src.Media(s.ID, sumHex(icon)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private image fetched for public source: %v", err)
	}
}

func TestAddRejectsUserinfoAndErrorsAreRedacted(t *testing.T) {
	e := newEnv(t)
	_, pk, _ := GenerateKey()
	if _, err := e.src.Add(context.Background(), "x", "http://user:secret@example.org", pk.String()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("userinfo accepted: %v", err)
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	_, err := e.src.Add(context.Background(), "x", srv.URL+"?token=geheim", pk.String())
	if err == nil || strings.Contains(err.Error(), "geheim") {
		t.Fatalf("err = %v", err)
	}
}

func TestLastErrorTruncated(t *testing.T) {
	if got := truncateUTF8(strings.Repeat("ä", 400), 500); len(got) != 500 || !utf8.ValidString(got) {
		t.Fatalf("len %d valid %v", len(got), utf8.ValidString(got))
	}
	if got := truncateUTF8(strings.Repeat("ä", 400)+"x", 499); !utf8.ValidString(got) || len(got) != 498 {
		t.Fatalf("len %d", len(got))
	}
	e := newEnv(t)
	p := newPublisher(t)
	p.publish(indexOf(1, pkg("shelly", "Shelly", "1.0.0")))
	s := e.add(t, p, "q")
	p.mu.Lock()
	p.files["/x"] = nil
	p.index = []byte(strings.Repeat("ä", 1000))
	p.mu.Unlock()
	if err := e.src.Refresh(context.Background(), s.ID); err == nil {
		t.Fatal("garbage accepted")
	}
	got, _ := e.src.Get(context.Background(), s.ID)
	if len(got.LastError) > 500 || got.LastError == "" {
		t.Fatalf("last_error len %d", len(got.LastError))
	}
}

func TestOrphanedMediaRemoved(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	icon, old := pngBytes(t, 1), pngBytes(t, 2)
	p.serve("/icon.png", icon)
	pk := pkg("shelly", "Shelly", "1.0.0")
	pk.Icon = &Media{URL: p.srv.URL + "/icon.png", SHA256: sumHex(icon), Size: int64(len(icon))}
	p.publish(indexOf(1, pk))
	if err := os.MkdirAll(e.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(e.dir, sumHex(old))
	os.WriteFile(orphan, old, 0o644)
	e.add(t, p, "q")
	e.src.Wait()
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, sumHex(icon))); err != nil {
		t.Fatalf("referenced image removed: %v", err)
	}
}

func TestMixedResolutionIsPublic(t *testing.T) {
	e := newEnv(t)
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hi")) }))
	t.Cleanup(local.Close)
	e.src.resolve = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("203.0.113.7"), net.ParseIP("10.0.0.1")}, nil
	}
	c, err := e.src.ContentClient(Source{URL: "http://evil.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(local.URL); err == nil {
		t.Fatal("mixed A records unlocked the LAN")
	}
	e.src.resolve = func(context.Context, string) ([]net.IP, error) { return nil, nil }
	if local, _ := e.src.sourceIsLocal(context.Background(), "http://x.example.org"); local {
		t.Fatal("no address classified local")
	}
}

func TestRedirectIntoLANRefusedForPublicSource(t *testing.T) {
	e := newEnv(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("secret")) }))
	t.Cleanup(target.Close)
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redir" {
			http.Redirect(w, r, target.URL, http.StatusFound)
			return
		}
		w.Write([]byte("ok"))
	}))
	t.Cleanup(first.Close)
	// Simulate: the first server is a "public" host, only the target is LAN.
	firstAddr := strings.TrimPrefix(first.URL, "http://")
	e.src.blocked = func(address string) bool { return address != firstAddr }
	e.src.resolve = publicResolver
	c, err := e.src.ContentClient(Source{URL: "http://market.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Get(first.URL)
	if err != nil {
		t.Fatalf("allowed first hop refused: %v", err)
	}
	resp.Body.Close()
	if _, err := c.Get(first.URL + "/redir"); err == nil {
		t.Fatal("redirect into the LAN followed")
	}
}

func TestCleanupWaitsForPrefetch(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	p.publish(indexOf(1, pkg("shelly", "Shelly", "1.0.0")))
	s := e.add(t, p, "q")
	e.src.Wait()
	img := pngBytes(t, 4)
	file := filepath.Join(e.dir, sumHex(img))
	e.src.mediaMu.RLock() // a prefetch run in progress
	os.WriteFile(file, img, 0o644)
	done := make(chan struct{})
	go func() { e.src.cleanupMedia(context.Background()); close(done) }()
	select {
	case <-done:
		t.Fatal("cleanup ran during a prefetch")
	case <-time.After(150 * time.Millisecond):
	}
	// The prefetch run finishes; its index references the file.
	pk := pkg("shelly", "Shelly", "1.0.0")
	pk.Icon = &Media{URL: "https://x/i.png", SHA256: sumHex(img), Size: int64(len(img))}
	data := marshal(t, indexOf(2, pk))
	if _, err := e.db.Exec(`UPDATE market_sources SET index_json = ?, serial = 2 WHERE id = ?`, data, s.ID); err != nil {
		t.Fatal(err)
	}
	e.src.mediaMu.RUnlock()
	<-done
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("file of the finished prefetch deleted: %v", err)
	}
}

func TestIndexFetchRedirectIntoLANRefusedForPublicSource(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	p.publish(indexOf(1, pkg("shelly", "Shelly", "1.0.0")))
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, p.srv.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(redir.Close)
	redirAddr := strings.TrimPrefix(redir.URL, "http://")
	// The source looks public and may be dialed; its redirect target is LAN.
	e.src.resolve = publicResolver
	e.src.blocked = func(address string) bool { return address != redirAddr }
	_, err := e.src.Add(context.Background(), "x", "http://localhost:"+strings.Split(redirAddr, ":")[1], p.key())
	if err == nil || !strings.Contains(err.Error(), "lokalen Netz") {
		t.Fatalf("redirect of the index fetch into the LAN: %v", err)
	}
}

func TestUpdateSourceKey(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(2, pkg("shelly", "Shelly", "1.0.0")))
	src := e.add(t, p, "")

	// The publisher rotates its key and re-signs.
	sk, pk, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.sk, p.pk = sk, pk
	p.mu.Unlock()
	p.publish(indexOf(3, pkg("shelly", "Shelly", "1.1.0")))

	// A key the index does not verify with: nothing changes.
	_, other, _ := GenerateKey()
	key := other.String()
	if err := e.src.Update(ctx, src.ID, Patch{PublicKey: &key}); !errors.Is(err, ErrFetch) {
		t.Fatalf("wrong key: %v", err)
	}
	bad := "smarthome-market-v1:kaputt"
	if err := e.src.Update(ctx, src.ID, Patch{PublicKey: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("malformed key: %v", err)
	}
	if got, _ := e.src.Get(ctx, src.ID); got.PublicKey != src.PublicKey || got.Serial != 2 {
		t.Fatalf("changed after failures: %+v", got)
	}

	// The new key: stored with the index it verified.
	key = pk.String()
	name := "Neu"
	if err := e.src.Update(ctx, src.ID, Patch{PublicKey: &key, Name: &name}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.src.Get(ctx, src.ID); got.PublicKey != key || got.Serial != 3 || got.Name != "Neu" {
		t.Fatalf("after rotation: %+v", got)
	}

	// The serial rule still applies to a key change.
	p.publish(indexOf(1, pkg("shelly", "Shelly", "0.9.0")))
	if err := e.src.Update(ctx, src.ID, Patch{PublicKey: &key}); !errors.Is(err, ErrFetch) {
		t.Fatalf("older serial: %v", err)
	}

	// The official key is built in.
	if err := e.src.Update(ctx, OfficialID, Patch{PublicKey: &key}); !errors.Is(err, ErrOfficialKey) {
		t.Fatalf("official: %v", err)
	}
}

func TestPublicContentClientRefusesLANWhateverDNSSays(t *testing.T) {
	e := newEnv(t)
	lan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("secret")) }))
	t.Cleanup(lan.Close)
	// Even when the name resolves into the LAN (forged DNS), the dial is refused.
	e.src.resolve = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("127.0.0.1")}, nil }
	e.src.blocked = func(string) bool { return true }
	if _, err := e.src.PublicContentClient().Get(lan.URL); err == nil {
		t.Fatal("public client reached a LAN address")
	}
}
