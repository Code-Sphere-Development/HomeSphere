package widgets

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

const goodManifest = `id: weather
version: 1.0.0
title: {de: Wetter, en: Weather}
icon: "mdi:weather-cloudy"
element: x-weather-card
module: widget.js
sizes: {min: {w: 2, h: 1}, max: {w: 6, h: 3}, default: {desktop: {w: 4, h: 2}}}
binding: capability
display_types: [temperature]
config_schema: {type: object, properties: {city: {type: string, maxLength: 40}}, additionalProperties: false}
`

type entry struct {
	name string
	body string
	mode fs.FileMode // 0: regular 0644
}

func makeZip(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		} else {
			h.SetMode(0o644)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func goodZip(t *testing.T, extra ...entry) []byte {
	return makeZip(t, append([]entry{
		{name: ManifestFile, body: goodManifest},
		{name: "widget.js", body: "customElements.define('x-weather-card', class extends HTMLElement {});\n"},
		{name: "i18n/de.json", body: `{"hello":"Hallo"}`},
	}, extra...)...)
}

// newStore returns a store in <tmp>/data/widgets and the <tmp> directory
// (to check that nothing is written outside the store).
func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	base := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(filepath.Join(base, "data", "widgets"))
	if err != nil {
		t.Fatal(err)
	}
	return s, base
}

func install(s *Store, z []byte) (Package, error) {
	return s.Install(context.Background(), bytes.NewReader(z), int64(len(z)), "admin")
}

// tree lists every path below dir (relative, sorted).
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// assertRejected installs z, expects a rejection and that nothing was
// written anywhere (the store directory stays empty, nothing appears
// beside it).
func assertRejected(t *testing.T, z []byte, want error) {
	t.Helper()
	s, base := newStore(t)
	before := tree(t, base)
	_, err := install(s, z)
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
	if after := tree(t, base); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Fatalf("files written: before %v after %v", before, after)
	}
	if list, _ := s.List(context.Background()); len(list) != 0 {
		t.Fatalf("installed: %+v", list)
	}
}

func TestWidgetPackageRejectsZipSlip(t *testing.T) {
	for _, name := range []string{"../evil.js", "a/../../evil.js", "/etc/evil.js", `..\evil.js`, `C:\evil.js`,
		"C:/evil.js", "./widget2.js", "a//b.js", ".hidden.js", "i18n/../../x.js"} {
		t.Run(name, func(t *testing.T) {
			assertRejected(t, goodZip(t, entry{name: name, body: "x"}), ErrInvalidPackage)
		})
	}
	t.Run("directory entry escaping", func(t *testing.T) {
		assertRejected(t, goodZip(t, entry{name: "../dir/", mode: fs.ModeDir | 0o755}), ErrInvalidPackage)
	})
}

func TestWidgetPackageRejectsSymlink(t *testing.T) {
	assertRejected(t, goodZip(t, entry{name: "link.js", body: "/etc/passwd", mode: fs.ModeSymlink | 0o777}), ErrInvalidPackage)
	// The module itself as a symlink.
	assertRejected(t, makeZip(t,
		entry{name: ManifestFile, body: goodManifest},
		entry{name: "widget.js", body: "../../core/secret.key", mode: fs.ModeSymlink | 0o777}), ErrInvalidPackage)
	// Other non-regular entries (a named pipe, a device).
	assertRejected(t, goodZip(t, entry{name: "fifo.js", mode: fs.ModeNamedPipe | 0o644}), ErrInvalidPackage)
	assertRejected(t, goodZip(t, entry{name: "dev.js", mode: fs.ModeDevice | 0o644}), ErrInvalidPackage)
}

func TestWidgetPackageRejectsOversize(t *testing.T) {
	t.Run("zip larger than 2 MB", func(t *testing.T) {
		noise := make([]byte, MaxPackageBytes)
		_, _ = rand.Read(noise)
		z := goodZip(t, entry{name: "noise.js", body: string(noise)})
		if len(z) <= MaxPackageBytes {
			t.Fatalf("zip only %d bytes", len(z))
		}
		assertRejected(t, z, ErrTooLarge)
	})
	t.Run("zip bomb entry", func(t *testing.T) {
		z := goodZip(t, entry{name: "bomb.js", body: strings.Repeat("a", MaxEntryBytes+1)})
		if len(z) > MaxPackageBytes {
			t.Fatal("bomb does not compress")
		}
		assertRejected(t, z, ErrInvalidPackage)
	})
	t.Run("entry lying about its size", func(t *testing.T) {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, e := range []entry{{name: ManifestFile, body: goodManifest}, {name: "widget.js", body: "x"}} {
			w, _ := zw.Create(e.name)
			_, _ = io.WriteString(w, e.body)
		}
		// A stored entry whose header claims 10 bytes but holds more than MaxEntryBytes.
		body := []byte(strings.Repeat("b", MaxEntryBytes+10))
		w, err := zw.CreateRaw(&zip.FileHeader{Name: "liar.js", Method: zip.Store,
			CompressedSize64: uint64(len(body)), UncompressedSize64: 10})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(body)
		_ = zw.Close()
		// Larger than the zip limit too; check the entry limit on its own.
		_, _, err = readPackageNoSizeLimit(buf.Bytes())
		if !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("all entries together too large", func(t *testing.T) {
		big := strings.Repeat("c", MaxEntryBytes-100)
		assertRejected(t, goodZip(t, entry{name: "a.js", body: big}, entry{name: "b.js", body: big},
			entry{name: "c.js", body: big}), ErrInvalidPackage)
	})
	t.Run("too many entries", func(t *testing.T) {
		var extra []entry
		for i := 0; i < MaxEntries; i++ {
			extra = append(extra, entry{name: "f" + strings.Repeat("x", i) + ".js", body: "1"})
		}
		assertRejected(t, goodZip(t, extra...), ErrInvalidPackage)
	})
}

// readPackageNoSizeLimit checks a zip as Install does, without the limit
// on the zip itself.
func readPackageNoSizeLimit(z []byte) (map[string][]byte, manifest, error) {
	zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		return nil, manifest{}, err
	}
	for _, f := range zr.File {
		if _, err := readEntry(f); err != nil {
			return nil, manifest{}, invalid("%s: %v", f.Name, err)
		}
	}
	return nil, manifest{}, nil
}

func TestWidgetPackageRejectsUnknownFile(t *testing.T) {
	for _, name := range []string{"README.md", "widget.wasm", "style.css", "i18n/deutsch.json", "i18n/fr.json", "data.json",
		"i18n/de.yaml", "sub/widget.yaml", "install.json"} {
		t.Run(name, func(t *testing.T) {
			assertRejected(t, goodZip(t, entry{name: name, body: "{}"}), ErrInvalidPackage)
		})
	}
	t.Run("duplicate", func(t *testing.T) {
		assertRejected(t, goodZip(t, entry{name: "Widget.js", body: "x"}), ErrInvalidPackage)
	})
	t.Run("file and directory", func(t *testing.T) {
		assertRejected(t, goodZip(t, entry{name: "a.js", body: "x"}, entry{name: "a.js/b.js", body: "y"}), ErrInvalidPackage)
		assertRejected(t, goodZip(t, entry{name: "widget.js/x.js", body: "y"}), ErrInvalidPackage)
	})
	t.Run("translation not a string map", func(t *testing.T) {
		assertRejected(t, goodZip(t, entry{name: "i18n/en.json", body: `{"a":{"b":1}}`}), ErrInvalidPackage)
	})
	t.Run("not a zip", func(t *testing.T) {
		assertRejected(t, []byte("PK not really"), ErrInvalidPackage)
	})
}

func TestWidgetPackageRejectsBadManifest(t *testing.T) {
	cases := map[string][2]string{
		"bad id":             {"id: weather", "id: Weather"},
		"id too short":       {"id: weather", "id: w"},
		"id path":            {"id: weather", "id: ../weather"},
		"id too long":        {"id: weather", "id: w" + strings.Repeat("x", 33)},
		"bad version":        {"version: 1.0.0", "version: latest"},
		"module missing":     {"module: widget.js", "module: other.js"},
		"module not js":      {"module: widget.js", "module: i18n/de.json"},
		"module escapes":     {"module: widget.js", "module: ../widget.js"},
		"bad element":        {"element: x-weather-card", "element: weather"},
		"bad binding":        {"binding: capability", "binding: all"},
		"sizes":              {"max: {w: 6, h: 3}", "max: {w: 1, h: 3}"},
		"title":              {"{de: Wetter, en: Weather}", "{de: Wetter}"},
		"unknown field":      {"binding: capability", "binding: capability\nscript: evil.js"},
		"schema not object":  {"config_schema: {type: object,", "config_schema: {type: array,"},
		"second document":    {"display_types: [temperature]", "display_types: [temperature]\n---\nid: other"},
		"display types none": {"binding: capability", "binding: none"},
	}
	for name, r := range cases {
		t.Run(name, func(t *testing.T) {
			m := strings.Replace(goodManifest, r[0], r[1], 1)
			if m == goodManifest {
				t.Fatal("replacement did not apply")
			}
			assertRejected(t, makeZip(t, entry{name: ManifestFile, body: m},
				entry{name: "widget.js", body: "x"}, entry{name: "i18n/de.json", body: "{}"}), ErrInvalidPackage)
		})
	}
	t.Run("manifest missing", func(t *testing.T) {
		assertRejected(t, makeZip(t, entry{name: "widget.js", body: "x"}), ErrInvalidPackage)
	})
	t.Run("module not text", func(t *testing.T) {
		assertRejected(t, makeZip(t, entry{name: ManifestFile, body: goodManifest},
			entry{name: "widget.js", body: "\x00asm\x01\x00\x00\x00"}), ErrInvalidPackage)
	})
}

func TestWidgetPackageInstallUpdateRemove(t *testing.T) {
	s, base := newStore(t)
	ctx := context.Background()
	dir := filepath.Join(base, "data", "widgets")
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("store dir %v %v", fi, err)
	}

	p, err := install(s, goodZip(t, entry{name: "lib/util.js", body: "export const x = 1;"}))
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "weather" || p.Type != "x-weather" || p.Version != "1.0.0" || p.Previous != "" || p.InstalledBy != "admin" ||
		strings.Join(p.Files, ",") != "i18n/de.json,lib/util.js,widget.js,widget.yaml" {
		t.Fatalf("package %+v", p)
	}
	if got := tree(t, dir); strings.Join(got, ",") != ".,weather,weather/i18n,weather/i18n/de.json,weather/install.json,weather/lib,weather/lib/util.js,weather/widget.js,weather/widget.yaml" {
		t.Fatalf("tree %v", got)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "weather", "widget.js")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", fi.Mode())
	}
	spec, ok := s.Lookup("x-weather")
	if !ok || spec.MinW != 2 || spec.MaxH != 3 || spec.Binding != "capability" || !strings.Contains(string(spec.ConfigSchema), "city") {
		t.Fatalf("spec %+v %v", spec, ok)
	}
	if _, ok := s.Lookup("weather"); ok {
		t.Fatal("lookup without prefix")
	}

	// Assets: scripts and translations only.
	r, ctype, err := s.Asset("weather", "widget.js")
	if err != nil || ctype != "text/javascript" {
		t.Fatalf("asset %v %q", err, ctype)
	}
	if body, _ := io.ReadAll(r); !strings.Contains(string(body), "x-weather-card") {
		t.Fatalf("body %q", body)
	}
	if _, ctype, err := s.Asset("weather", "i18n/de.json"); err != nil || ctype != "application/json" {
		t.Fatalf("i18n %v %q", err, ctype)
	}
	for _, name := range []string{ManifestFile, installFile, "../weather/widget.js", "lib/../widget.js", "missing.js", "/widget.js", ""} {
		if _, _, err := s.Asset("weather", name); !errors.Is(err, ErrNotFound) {
			t.Errorf("asset %q: %v", name, err)
		}
	}
	if _, _, err := s.Asset("other", "widget.js"); !errors.Is(err, ErrNotFound) {
		t.Error("asset of unknown package")
	}

	// Update (same id): the old files are replaced, nothing is left over.
	p2, err := install(s, makeZip(t, entry{name: ManifestFile, body: strings.Replace(goodManifest, "version: 1.0.0", "version: 1.1.0", 1)},
		entry{name: "widget.js", body: "// v2"}))
	if err != nil {
		t.Fatal(err)
	}
	if p2.Version != "1.1.0" || p2.Previous != "1.0.0" {
		t.Fatalf("update %+v", p2)
	}
	if got := tree(t, dir); strings.Join(got, ",") != ".,weather,weather.prev,weather.prev/i18n,weather.prev/i18n/de.json,"+
		"weather.prev/install.json,weather.prev/lib,weather.prev/lib/util.js,weather.prev/widget.js,weather.prev/widget.yaml,"+
		"weather/install.json,weather/widget.js,weather/widget.yaml" {
		t.Fatalf("tree after update %v", got)
	}

	// A second package; List sorts by title.
	if _, err := install(s, makeZip(t, entry{name: ManifestFile, body: strings.NewReplacer("id: weather", "id: alarm-panel",
		"{de: Wetter, en: Weather}", "{de: Alarm, en: Alarm}").Replace(goodManifest)}, entry{name: "widget.js", body: "x"})); err != nil {
		t.Fatal(err)
	}
	list, _ := s.List(ctx)
	if len(list) != 2 || list[0].ID != "alarm-panel" || list[1].ID != "weather" {
		t.Fatalf("list %+v", list)
	}

	// A new store on the same directory loads what was installed.
	s2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if l2, _ := s2.List(ctx); len(l2) != 2 || l2[1].Version != "1.1.0" || l2[1].InstalledBy != "admin" {
		t.Fatalf("reloaded %+v", l2)
	}

	if _, err := s.Remove(ctx, "weather", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remove(ctx, "weather", "admin"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove: %v", err)
	}
	if _, ok := s.Lookup("x-weather"); ok {
		t.Fatal("removed package still known")
	}
	if _, _, err := s.Asset("weather", "widget.js"); !errors.Is(err, ErrNotFound) {
		t.Fatal("asset of removed package")
	}
	if got := tree(t, dir); strings.Join(got, ",") != ".,alarm-panel,alarm-panel/install.json,alarm-panel/widget.js,alarm-panel/widget.yaml" {
		t.Fatalf("tree after remove %v", got)
	}
}

func TestWidgetStoreRecoversInterruptedUpdate(t *testing.T) {
	s, base := newStore(t)
	dir := filepath.Join(base, "data", "widgets")
	if _, err := install(s, goodZip(t)); err != nil {
		t.Fatal(err)
	}
	// Crash between the two renames of an update: only .old-weather.* is
	// left, plus a temporary directory.
	if err := os.Rename(filepath.Join(dir, "weather"), filepath.Join(dir, ".old-weather.abc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".tmp-123"), 0o700); err != nil {
		t.Fatal(err)
	}
	s2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Lookup("x-weather"); !ok {
		t.Fatal("package not restored")
	}
	if got := tree(t, dir); got[1] != "weather" || strings.Contains(strings.Join(got, ","), ".tmp-") {
		t.Fatalf("tree %v", got)
	}
}

func TestWidgetStoreRefusesSymlinkedDir(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "elsewhere")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(base, "widgets")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(filepath.Join(base, "widgets")); err == nil {
		t.Fatal("symlinked store directory accepted")
	}
}

func TestWidgetStoreConcurrentInstall(t *testing.T) {
	s, _ := newStore(t)
	z := goodZip(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := install(s, z); err != nil {
				t.Error(err)
			}
			_, _, _ = s.Asset("weather", "widget.js")
			_, _ = s.List(context.Background())
			s.Lookup("x-weather")
		}()
	}
	wg.Wait()
	if l, _ := s.List(context.Background()); len(l) != 1 {
		t.Fatalf("list %+v", l)
	}
}

func TestWidgetStoreInterruptedRemoveStaysRemoved(t *testing.T) {
	s, base := newStore(t)
	dir := filepath.Join(base, "data", "widgets")
	if _, err := install(s, goodZip(t)); err != nil {
		t.Fatal(err)
	}
	// Crash after Remove's rename, before its RemoveAll: what Remove leaves.
	if _, err := s.Remove(context.Background(), "weather", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".del-weather.abc"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".del-weather.abc", ManifestFile), []byte(goodManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	s2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Lookup("x-weather"); ok {
		t.Fatal("removed package came back")
	}
	if got := tree(t, dir); strings.Join(got, ",") != "." {
		t.Fatalf("tree %v", got)
	}
}

func TestWidgetStoreInstallBytesChecksIDAndVersion(t *testing.T) {
	s, base := newStore(t)
	z := goodZip(t)
	for _, c := range [][2]string{{"other", "1.0.0"}, {"weather", "1.0.1"}} {
		if _, err := s.InstallBytes(z, c[0], c[1]); !errors.Is(err, ErrInvalidPackage) {
			t.Fatalf("%v: %v", c, err)
		}
	}
	if got := tree(t, filepath.Join(base, "data", "widgets")); strings.Join(got, ",") != "." {
		t.Fatalf("written: %v", got)
	}
	p, err := s.InstallBytes(z, "weather", "1.0.0")
	if err != nil || p.InstalledBy != MarketActor {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestWidgetStoreRollback(t *testing.T) {
	s, base := newStore(t)
	dir := filepath.Join(base, "data", "widgets")
	if _, err := s.Rollback("weather"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := install(s, goodZip(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rollback("weather"); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("no previous: %v", err)
	}
	v2 := makeZip(t, entry{name: ManifestFile, body: strings.Replace(goodManifest, "version: 1.0.0", "version: 1.1.0", 1)},
		entry{name: "widget.js", body: "// v2"})
	if _, err := install(s, v2); err != nil {
		t.Fatal(err)
	}
	p, err := s.Rollback("weather")
	if err != nil || p.Version != "1.0.0" || p.Previous != "1.1.0" {
		t.Fatalf("rollback %+v %v", p, err)
	}
	if r, _, err := s.Asset("weather", "i18n/de.json"); err != nil || r == nil {
		t.Fatalf("old files not served: %v", err)
	}
	// Rolling back again returns to 1.1.0; a reloaded store agrees.
	if p, err := s.Rollback("weather"); err != nil || p.Version != "1.1.0" {
		t.Fatalf("second rollback %+v %v", p, err)
	}
	s2, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if spec, ok := s2.Lookup("x-weather"); !ok {
		t.Fatalf("reloaded %+v %v", spec, ok)
	}
	if l, _ := s2.List(context.Background()); len(l) != 1 || l[0].Version != "1.1.0" {
		t.Fatalf("reloaded list %+v", l)
	}
	// Remove drops the previous version as well; a new install has none.
	if _, err := s.Remove(context.Background(), "weather", "admin"); err != nil {
		t.Fatal(err)
	}
	if got := tree(t, dir); strings.Join(got, ",") != "." {
		t.Fatalf("tree after remove %v", got)
	}
}

func TestWidgetStoreRemoveRejectsTraversalIDs(t *testing.T) {
	s, _ := newStore(t)
	if _, err := install(s, goodZip(t)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"..", "../data", "a/b", "", "x/../.."} {
		if _, err := s.Remove(context.Background(), id, "admin"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Remove(%q) = %v, want ErrNotFound", id, err)
		}
	}
	if _, ok := s.Lookup("x-weather"); !ok {
		t.Fatal("package vanished")
	}
}

func TestWidgetStoreUploadRefusesMarketPackage(t *testing.T) {
	s, _ := newStore(t)
	s.IsMarket = func(id string) bool { return id == "weather" }
	if _, err := install(s, goodZip(t)); !errors.Is(err, ErrInvalidPackage) {
		t.Fatalf("upload over market package: %v", err)
	}
	if _, err := s.InstallBytes(goodZip(t), "weather", "1.0.0"); err != nil {
		t.Fatalf("market install: %v", err)
	}
}
