// Package widgets stores the widget packages administrators upload: a zip
// with widget.yaml, ES modules (*.js) and optional translations
// (i18n/de.json, i18n/en.json), at most 2 MB, installed below <data>/core/widgets/<id>/
// and offered as dashboard widget type x-<id>.
//
// Packages are untrusted input: every entry is checked (no absolute paths,
// no "..", no symlinks or other non-regular entries, only the allowed
// files, bounded entry count and decompressed sizes) before anything is
// written, and a package is installed atomically (temporary directory,
// then rename).
package widgets

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"smarthome/internal/dashboards"
)

// Limits of a widget package.
const (
	// MaxPackageBytes bounds the uploaded zip file.
	MaxPackageBytes = 2 << 20
	// MaxEntryBytes bounds one decompressed file (zip bombs).
	MaxEntryBytes = 2 << 20
	// MaxTotalBytes bounds all decompressed files together.
	MaxTotalBytes = 4 << 20
	// MaxEntries bounds the entries of the zip (directories included).
	MaxEntries = 64

	maxManifestBytes = 64 << 10
	maxI18nBytes     = 64 << 10
)

// ManifestFile is the package manifest.
const ManifestFile = "widget.yaml"

// TypePrefix namespaces package widget types: x-<id>.
const TypePrefix = "x-"

var (
	// ErrInvalidPackage is wrapped by every rejection of a package.
	ErrInvalidPackage = errors.New("widgets: invalid package")
	// ErrTooLarge: the zip is larger than MaxPackageBytes.
	ErrTooLarge = errors.New("widgets: package too large")
	// ErrNotFound: no installed package with this ID or file.
	ErrNotFound = errors.New("widgets: not found")
	// ErrNoPrevious: the package has no previous version to roll back to.
	ErrNoPrevious = errors.New("widgets: no previous version")

	idPattern      = regexp.MustCompile(`^[a-z][a-z0-9-]{1,32}$`)
	versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]+)?$`)
	segmentPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	i18nPattern    = regexp.MustCompile(`^i18n/(de|en)\.json$`)
)

// Package is an installed widget package.
type Package struct {
	ID      string `json:"id"`
	Type    string `json:"type"` // x-<id>
	Version string `json:"version"`
	Module  string `json:"module"`
	dashboards.WidgetDecl
	// Files are the package's files (slash paths, sorted), widget.yaml included.
	Files       []string  `json:"files"`
	Bytes       int64     `json:"bytes"`
	InstalledBy string    `json:"installed_by"`
	InstalledAt time.Time `json:"installed_at"`
	// Previous is the version an Install replaced ("" for a new package).
	Previous string `json:"-"`
}

// manifest is widget.yaml.
type manifest struct {
	ID                    string `yaml:"id"`
	Version               string `yaml:"version"`
	Module                string `yaml:"module"`
	dashboards.WidgetDecl `yaml:",inline"`
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidPackage, fmt.Sprintf(format, args...))
}

// allowedFile reports whether a package may contain the file name.
func allowedFile(name string) bool {
	return name == ManifestFile || strings.HasSuffix(name, ".js") || i18nPattern.MatchString(name)
}

// validName accepts relative slash paths of plain segments (letters,
// digits, "._-", no leading dot), so no absolute paths, drive letters,
// backslashes, "." or ".." can pass.
func validName(name string) bool {
	if name == "" || len(name) > 255 {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if !segmentPattern.MatchString(seg) {
			return false
		}
	}
	return true
}

// readPackage reads and checks a zip without writing anything: the files
// by name and the parsed manifest.
func readPackage(r io.ReaderAt, size int64) (map[string][]byte, manifest, error) {
	if size > MaxPackageBytes {
		return nil, manifest{}, ErrTooLarge
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, manifest{}, invalid("not a zip file: %v", err)
	}
	if len(zr.File) > MaxEntries {
		return nil, manifest{}, invalid("more than %d entries", MaxEntries)
	}
	files := map[string][]byte{}
	lower := map[string]bool{}
	var total int64
	for _, f := range zr.File {
		name := f.Name
		mode := f.Mode()
		if mode.IsDir() {
			if !validName(strings.TrimSuffix(name, "/")) {
				return nil, manifest{}, invalid("entry %q: invalid path", name)
			}
			continue
		}
		if !mode.IsRegular() {
			return nil, manifest{}, invalid("entry %q is not a regular file", name)
		}
		if !validName(name) {
			return nil, manifest{}, invalid("entry %q: invalid path", name)
		}
		if !allowedFile(name) {
			return nil, manifest{}, invalid("entry %q: only %s, *.js, i18n/de.json and i18n/en.json are allowed", name, ManifestFile)
		}
		if l := strings.ToLower(name); lower[l] {
			return nil, manifest{}, invalid("entry %q appears twice", name)
		} else {
			lower[l] = true
		}
		if f.UncompressedSize64 > MaxEntryBytes {
			return nil, manifest{}, invalid("entry %q larger than %d bytes", name, MaxEntryBytes)
		}
		body, err := readEntry(f)
		if err != nil {
			return nil, manifest{}, invalid("entry %q: %v", name, err)
		}
		total += int64(len(body))
		if total > MaxTotalBytes {
			return nil, manifest{}, invalid("files larger than %d bytes together", MaxTotalBytes)
		}
		files[name] = body
	}
	// A file that is also a directory of another file ("a.js" and
	// "a.js/b.js") could not be written.
	for name := range files {
		for i := strings.IndexByte(name, '/'); i >= 0; i = nextSlash(name, i) {
			if _, clash := files[name[:i]]; clash {
				return nil, manifest{}, invalid("entry %q is a file and a directory", name[:i])
			}
		}
	}
	m, err := parseManifest(files[ManifestFile])
	if err != nil {
		return nil, manifest{}, err
	}
	if err := checkFiles(files, m); err != nil {
		return nil, manifest{}, err
	}
	return files, m, nil
}

// nextSlash returns the index of the next "/" in s after i, or -1.
func nextSlash(s string, i int) int {
	if j := strings.IndexByte(s[i+1:], '/'); j >= 0 {
		return i + 1 + j
	}
	return -1
}

// readEntry decompresses one entry, stopping after MaxEntryBytes whatever
// its header claims.
func readEntry(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	body, err := io.ReadAll(io.LimitReader(rc, MaxEntryBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > MaxEntryBytes {
		return nil, fmt.Errorf("larger than %d bytes", MaxEntryBytes)
	}
	return body, nil
}

// parseManifest parses and validates widget.yaml (unknown fields are errors).
func parseManifest(raw []byte) (manifest, error) {
	if raw == nil {
		return manifest{}, invalid("%s missing", ManifestFile)
	}
	if len(raw) > maxManifestBytes {
		return manifest{}, invalid("%s larger than %d bytes", ManifestFile, maxManifestBytes)
	}
	var m manifest
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return manifest{}, invalid("%s: %v", ManifestFile, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return manifest{}, invalid("%s: more than one YAML document", ManifestFile)
	}
	if !idPattern.MatchString(m.ID) {
		return manifest{}, invalid("id %q must match %s", m.ID, idPattern)
	}
	if !versionPattern.MatchString(m.Version) {
		return manifest{}, invalid("version %q is not x.y.z", m.Version)
	}
	if !validName(m.Module) || !strings.HasSuffix(m.Module, ".js") {
		return manifest{}, invalid("module %q must be a .js file of the package", m.Module)
	}
	if err := m.WidgetDecl.Validate(); err != nil {
		return manifest{}, invalid("%s: %v", ManifestFile, err)
	}
	return m, nil
}

// checkFiles requires the module to exist, scripts to be UTF-8 text and
// translations to be flat JSON objects of strings.
func checkFiles(files map[string][]byte, m manifest) error {
	if _, ok := files[m.Module]; !ok {
		return invalid("module %q missing", m.Module)
	}
	for name, body := range files {
		switch {
		case strings.HasSuffix(name, ".js"):
			if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
				return invalid("%s is not a JavaScript text file", name)
			}
		case i18nPattern.MatchString(name):
			var msgs map[string]string
			if len(body) > maxI18nBytes || json.Unmarshal(body, &msgs) != nil {
				return invalid("%s must be a JSON object of strings (at most %d bytes)", name, maxI18nBytes)
			}
		}
	}
	return nil
}

func sortedNames(files map[string][]byte) ([]string, int64) {
	names := make([]string, 0, len(files))
	var n int64
	for name, body := range files {
		names = append(names, name)
		n += int64(len(body))
	}
	sort.Strings(names)
	return names, n
}

// servable reports whether a package file is delivered to browsers:
// scripts and translations, never widget.yaml.
func servable(name string) (contentType string, ok bool) {
	switch {
	case path.Ext(name) == ".js":
		return "text/javascript", true
	case i18nPattern.MatchString(name):
		return "application/json", true
	}
	return "", false
}

// CheckPackage runs the checks of Install on a zip without installing it
// (publisher tooling) and returns the package's ID and version.
func CheckPackage(data []byte) (id, version string, err error) {
	_, m, err := readPackage(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", "", err
	}
	return m.ID, m.Version, nil
}
