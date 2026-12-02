package widgets

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"smarthome/internal/dashboards"
)

// installFile is written by the core next to the package files (never
// served): who installed the package when, and its file list.
const installFile = "install.json"

// Name prefixes of the store's working directories below its root.
const (
	tmpPrefix = ".tmp-" // an install being written
	oldPrefix = ".old-" // the package an update replaces (put back if the update did not finish)
	delPrefix = ".del-" // a removed package (always deleted)
)

// prevSuffix names the previous version of package <id> (<id>.prev),
// kept for Rollback.
const prevSuffix = ".prev"

type installInfo struct {
	InstalledBy string    `json:"installed_by"`
	InstalledAt time.Time `json:"installed_at"`
	Files       []string  `json:"files"`
	Bytes       int64     `json:"bytes"`
}

// Store holds the installed widget packages below its directory, one
// subdirectory per package ID. It is safe for concurrent use.
type Store struct {
	dir string
	now func() time.Time

	// IsMarket, if set, tells whether package id was installed from the
	// marketplace; Install then refuses to replace it with an upload. Set
	// it before the store is used.
	IsMarket func(id string) bool

	mu   sync.RWMutex
	pkgs map[string]Package
}

// NewStore opens the package directory dir (created with mode 0700; it must
// be a real directory of the user the core runs as), finishes or discards
// an install interrupted by a crash and loads the installed packages.
// Packages that fail to load are logged and left out.
func NewStore(dir string) (*Store, error) {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("widgets: %w", err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil, fmt.Errorf("widgets: %w", err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("widgets: %s is not a directory (symlinks are not accepted)", dir)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		return nil, fmt.Errorf("widgets: %s is owned by uid %d, not by the core (%d)", dir, st.Uid, os.Geteuid())
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("widgets: %w", err)
	}
	s := &Store{dir: dir, now: time.Now, pkgs: map[string]Package{}}
	s.recover()
	s.load()
	return s, nil
}

// recover removes temporary and removed packages' directories and puts
// back a package whose replacement was interrupted between its two renames.
func (s *Store) recover() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		slog.Error("widgets: read directory", "err", err)
		return
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasPrefix(name, tmpPrefix), strings.HasPrefix(name, delPrefix):
			s.removeAll(name)
		case strings.HasPrefix(name, oldPrefix):
			id, _, _ := strings.Cut(strings.TrimPrefix(name, oldPrefix), ".")
			if _, err := os.Lstat(filepath.Join(s.dir, id)); idPattern.MatchString(id) && errors.Is(err, fs.ErrNotExist) {
				if err := os.Rename(filepath.Join(s.dir, name), filepath.Join(s.dir, id)); err != nil {
					slog.Error("widgets: restore interrupted update", "id", id, "err", err)
				}
				continue
			}
			s.removeAll(name)
		}
	}
}

func (s *Store) removeAll(name string) {
	if err := os.RemoveAll(filepath.Join(s.dir, name)); err != nil {
		slog.Error("widgets: remove", "dir", name, "err", err)
	}
}

func (s *Store) load() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		slog.Error("widgets: read directory", "err", err)
		return
	}
	for _, e := range entries {
		if !idPattern.MatchString(e.Name()) {
			continue
		}
		p, err := s.loadPackage(e.Name())
		if err != nil {
			slog.Error("widgets: package not loaded", "id", e.Name(), "err", err)
			continue
		}
		s.pkgs[p.ID] = p
	}
}

func (s *Store) loadPackage(id string) (Package, error) {
	root, err := os.OpenRoot(filepath.Join(s.dir, id)) // also refuses a symlinked package directory's escapes
	if err != nil {
		return Package{}, err
	}
	defer root.Close()
	raw, err := readLimited(root, ManifestFile, maxManifestBytes)
	if err != nil {
		return Package{}, err
	}
	m, err := parseManifest(raw)
	if err != nil {
		return Package{}, err
	}
	if m.ID != id {
		return Package{}, fmt.Errorf("widgets: %s declares id %q", id, m.ID)
	}
	infoRaw, err := readLimited(root, installFile, maxManifestBytes)
	if err != nil {
		return Package{}, err
	}
	var info installInfo
	if err := json.Unmarshal(infoRaw, &info); err != nil {
		return Package{}, fmt.Errorf("widgets: %s: %w", installFile, err)
	}
	return newPackage(m, info), nil
}

func readLimited(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("widgets: %s is not a regular file", name)
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("widgets: %s larger than %d bytes", name, limit)
	}
	return raw, nil
}

func newPackage(m manifest, info installInfo) Package {
	return Package{ID: m.ID, Type: TypePrefix + m.ID, Version: m.Version, Module: m.Module, WidgetDecl: m.WidgetDecl,
		Files: info.Files, Bytes: info.Bytes, InstalledBy: info.InstalledBy, InstalledAt: info.InstalledAt}
}

// Install checks the zip (size bytes, read through r) and installs it as
// <dir>/<id>/, replacing an installed package with the same ID (then
// Package.Previous is its version, and its files are kept as <id>.prev for
// Rollback). Nothing is written for a rejected package (ErrTooLarge, or an
// error wrapping ErrInvalidPackage). A package installed from the
// marketplace (IsMarket) is not replaced by an upload. actor is recorded
// as the installer.
func (s *Store) Install(ctx context.Context, r io.ReaderAt, size int64, actor string) (Package, error) {
	files, m, err := readPackage(r, size)
	if err != nil {
		return Package{}, err
	}
	if s.IsMarket != nil && s.IsMarket(m.ID) {
		return Package{}, invalid("%s ist aus dem Marktplatz installiert; Updates kommen von dort", m.ID)
	}
	if err := ctx.Err(); err != nil {
		return Package{}, err
	}
	return s.install(files, m, actor)
}

// InstallBytes installs the zip data like Install, for the marketplace:
// the package must declare the ID wantID and the version wantVersion
// (else an error wrapping ErrInvalidPackage), and IsMarket is not asked.
func (s *Store) InstallBytes(data []byte, wantID, wantVersion string) (Package, error) {
	files, m, err := readPackage(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Package{}, err
	}
	if m.ID != wantID || m.Version != wantVersion {
		return Package{}, invalid("Paket ist %s %s, erwartet %s %s", m.ID, m.Version, wantID, wantVersion)
	}
	return s.install(files, m, MarketActor)
}

// MarketActor is recorded as the installer of marketplace packages.
const MarketActor = "market"

// install writes a checked package as <dir>/<id>/; a replaced package
// becomes <id>.prev (an older <id>.prev is dropped).
func (s *Store) install(files map[string][]byte, m manifest, actor string) (Package, error) {
	names, n := sortedNames(files)
	info := installInfo{InstalledBy: actor, InstalledAt: s.now().UTC().Truncate(time.Second), Files: names, Bytes: n}

	s.mu.Lock()
	defer s.mu.Unlock()
	tmp, err := os.MkdirTemp(s.dir, tmpPrefix)
	if err != nil {
		return Package{}, fmt.Errorf("widgets: %w", err)
	}
	if err := writePackage(tmp, files, info); err != nil {
		_ = os.RemoveAll(tmp)
		return Package{}, err
	}
	final := filepath.Join(s.dir, m.ID)
	var old string
	if _, err := os.Lstat(final); err == nil {
		old = filepath.Join(s.dir, oldPrefix+m.ID+"."+randomSuffix())
		if err := os.Rename(final, old); err != nil {
			_ = os.RemoveAll(tmp)
			return Package{}, fmt.Errorf("widgets: %w", err)
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.RemoveAll(tmp)
		if old != "" {
			_ = os.Rename(old, final)
		}
		return Package{}, fmt.Errorf("widgets: %w", err)
	}
	if old != "" {
		s.keepPrevious(m.ID, old)
	} else if err := os.RemoveAll(final + prevSuffix); err != nil { // left over from a removed package
		slog.Error("widgets: remove stale previous version", "id", m.ID, "err", err)
	}
	p := newPackage(m, info)
	if prev, ok := s.pkgs[m.ID]; ok {
		p.Previous = prev.Version
	}
	s.pkgs[m.ID] = p
	slog.Info("widgets: package installed", "id", p.ID, "version", p.Version, "previous", p.Previous, "actor", actor)
	return p, nil
}

// keepPrevious makes the replaced package directory old <id>.prev; if
// that fails it is removed (then there is no previous version).
func (s *Store) keepPrevious(id, old string) {
	prev := filepath.Join(s.dir, id+prevSuffix)
	err := os.RemoveAll(prev)
	if err == nil {
		err = os.Rename(old, prev)
	}
	if err != nil {
		slog.Error("widgets: keep previous version", "id", id, "err", err)
		if err := os.RemoveAll(old); err != nil {
			slog.Error("widgets: remove replaced package", "id", id, "err", err) // removed at the next start
		}
	}
}

// Rollback swaps the installed package id with its previous version
// (<id>.prev) and returns the package now installed, its Previous being
// the version it replaced. ErrNotFound if id is not installed,
// ErrNoPrevious if there is no previous version.
func (s *Store) Rollback(id string) (Package, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.pkgs[id]
	if !ok {
		return Package{}, ErrNotFound
	}
	final := filepath.Join(s.dir, id)
	prev := final + prevSuffix
	if fi, err := os.Lstat(prev); err != nil || !fi.IsDir() {
		return Package{}, ErrNoPrevious
	}
	// The current version goes aside as .old- first: after a crash before
	// the second rename recover puts it back.
	old := filepath.Join(s.dir, oldPrefix+id+"."+randomSuffix())
	if err := os.Rename(final, old); err != nil {
		return Package{}, fmt.Errorf("widgets: %w", err)
	}
	if err := os.Rename(prev, final); err != nil {
		_ = os.Rename(old, final)
		return Package{}, fmt.Errorf("widgets: %w", err)
	}
	p, err := s.loadPackage(id)
	if err != nil {
		// The previous version does not load: put everything back.
		_ = os.Rename(final, prev)
		_ = os.Rename(old, final)
		return Package{}, fmt.Errorf("widgets: previous version of %s: %w", id, err)
	}
	if err := os.Rename(old, prev); err != nil {
		slog.Error("widgets: keep replaced version", "id", id, "err", err)
		_ = os.RemoveAll(old)
	}
	p.Previous = cur.Version
	s.pkgs[id] = p
	slog.Info("widgets: package rolled back", "id", id, "version", p.Version, "previous", p.Previous)
	return p, nil
}

// writePackage writes the files below dir (through an os.Root: nothing can
// land outside it) with modes 0700/0600.
func writePackage(dir string, files map[string][]byte, info installInfo) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("widgets: %w", err)
	}
	defer root.Close()
	infoRaw, err := json.Marshal(info)
	if err != nil {
		return err
	}
	write := func(name string, body []byte) error {
		if d := filepath.Dir(filepath.FromSlash(name)); d != "." {
			if err := root.MkdirAll(d, 0o700); err != nil {
				return err
			}
		}
		f, err := root.OpenFile(filepath.FromSlash(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := f.Write(body); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	for name, body := range files {
		if err := write(name, body); err != nil {
			return fmt.Errorf("widgets: write %s: %w", name, err)
		}
	}
	if err := write(installFile, infoRaw); err != nil {
		return fmt.Errorf("widgets: write %s: %w", installFile, err)
	}
	return nil
}

func randomSuffix() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// List returns the installed packages sorted by English title, then ID.
func (s *Store) List(_ context.Context) ([]Package, error) {
	s.mu.RLock()
	out := make([]Package, 0, len(s.pkgs))
	for _, p := range s.pkgs {
		out = append(out, p)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Title["en"]), strings.ToLower(out[j].Title["en"])
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Remove deletes an installed package with its previous version
// (ErrNotFound if there is none) and returns what it was.
func (s *Store) Remove(_ context.Context, id, actor string) (Package, error) {
	// Only IDs of installed packages occur as keys, and these match
	// idPattern; checked here too so no path is built from anything else.
	if !idPattern.MatchString(id) {
		return Package{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pkgs[id]
	if !ok {
		return Package{}, ErrNotFound
	}
	// A removal must stay a removal: .del- directories are deleted at the
	// next start, never put back like an interrupted update's .old-.
	old := filepath.Join(s.dir, delPrefix+id+"."+randomSuffix())
	if err := os.Rename(filepath.Join(s.dir, id), old); err != nil {
		return Package{}, fmt.Errorf("widgets: %w", err)
	}
	delete(s.pkgs, id)
	if err := os.RemoveAll(old); err != nil {
		slog.Error("widgets: remove package files", "id", id, "err", err) // removed at the next start
	}
	if err := os.RemoveAll(filepath.Join(s.dir, id+prevSuffix)); err != nil {
		slog.Error("widgets: remove previous version", "id", id, "err", err)
	}
	slog.Info("widgets: package removed", "id", id, "actor", actor)
	return p, nil
}

// Asset returns a script or translation of an installed package and its
// content type. Anything else (unknown package or file, widget.yaml,
// install.json, paths with "..") is ErrNotFound.
func (s *Store) Asset(id, name string) (io.ReadSeeker, string, error) {
	ctype, ok := servable(name)
	if !ok || !validName(name) {
		return nil, "", ErrNotFound
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.pkgs[id]
	if !ok || !contains(p.Files, name) {
		return nil, "", ErrNotFound
	}
	root, err := os.OpenRoot(filepath.Join(s.dir, id))
	if err != nil {
		return nil, "", ErrNotFound
	}
	defer root.Close()
	raw, err := readLimited(root, filepath.FromSlash(name), MaxEntryBytes)
	if err != nil {
		return nil, "", ErrNotFound
	}
	return bytes.NewReader(raw), ctype, nil
}

func contains(list []string, s string) bool {
	i := sort.SearchStrings(list, s)
	return i < len(list) && list[i] == s
}

// Lookup implements dashboards.WidgetCatalog for the types x-<id>.
func (s *Store) Lookup(t string) (dashboards.WidgetSpec, bool) {
	id, ok := strings.CutPrefix(t, TypePrefix)
	if !ok {
		return dashboards.WidgetSpec{}, false
	}
	s.mu.RLock()
	p, ok := s.pkgs[id]
	s.mu.RUnlock()
	if !ok {
		return dashboards.WidgetSpec{}, false
	}
	return p.Spec(), true
}
