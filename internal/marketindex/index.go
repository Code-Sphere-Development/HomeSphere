package marketindex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"time"

	"smarthome/internal/launcher"
	"smarthome/internal/version"
)

// Limits of the index format (spec §4.2).
const (
	IndexFormat       = 1
	MaxIndexSize      = 8 << 20
	MaxVersions       = 20
	MaxPackages       = 1000
	MaxScreenshots    = 6
	MaxMediaSize      = 1 << 20
	MaxPluginArtifact = 100 << 20
	MaxWidgetArtifact = 2 << 20
	MaxTemplateSize   = 1 << 20
)

// Package types.
const (
	TypePlugin   = "plugin"
	TypeWidget   = "widget"
	TypeTemplate = "template"
	TypeApp      = "app"
)

var (
	pluginIDPattern = launcher.PluginIDPattern
	widgetIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,32}$`) // Teilprojekt 3 widget IDs
	otherIDPattern  = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`) // templates and apps
	// SHA256Pattern is a lower-hex SHA-256 sum.
	SHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Index is the parsed index.json of a source.
type Index struct {
	Format    int       `json:"format"`
	Serial    int64     `json:"serial"`
	Generated time.Time `json:"generated"`
	Name      string    `json:"name"`
	Packages  []Package `json:"packages"`
}

// Package is one installable thing of a source.
type Package struct {
	Type        string            `json:"type"`
	ID          string            `json:"id"`
	Name        map[string]string `json:"name"`
	Summary     map[string]string `json:"summary"`
	Description map[string]string `json:"description"`
	Author      string            `json:"author"`
	License     string            `json:"license"`
	Homepage    string            `json:"homepage"`
	Icon        *Media            `json:"icon,omitempty"`
	Screenshots []Media           `json:"screenshots"`
	Rating      *Rating           `json:"rating,omitempty"`
	Requires    []Ref             `json:"requires"`
	Versions    []Version         `json:"versions"`
}

// Media is an image the core downloads, checks against SHA256 and serves.
type Media struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Rating is a read-only rating summary maintained by the publisher.
type Rating struct {
	Average float64 `json:"average"`
	Count   int     `json:"count"`
	URL     string  `json:"url"`
}

// Ref names another package of the same source.
type Ref struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// Version is one release of a package.
type Version struct {
	Version     string            `json:"version"`
	Released    string            `json:"released"` // YYYY-MM-DD
	MinPlatform string            `json:"min_platform"`
	Changelog   map[string]string `json:"changelog"`
	Artifacts   []Artifact        `json:"artifacts"`
	App         json.RawMessage   `json:"app,omitempty"` // catalog entry of an app (spec §8)
}

// Artifact is a downloadable file of a version for one platform.
type Artifact struct {
	Platform string `json:"platform"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

// ParseIndex decodes and validates an index.json. Unknown fields are ignored.
func ParseIndex(data []byte) (Index, error) {
	if len(data) > MaxIndexSize {
		return Index{}, fmt.Errorf("Index zu groß (%d Byte, höchstens %d)", len(data), MaxIndexSize)
	}
	var idx Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return Index{}, fmt.Errorf("Index ungültig: %w", err)
	}
	if err := idx.validate(); err != nil {
		return Index{}, err
	}
	return idx, nil
}

// VerifyIndex checks the signature first and parses only then.
func VerifyIndex(pk PublicKey, data []byte, sig string) (Index, error) {
	if err := Verify(pk, data, sig); err != nil {
		return Index{}, err
	}
	return ParseIndex(data)
}

func (idx Index) validate() error {
	if idx.Format != IndexFormat {
		return fmt.Errorf("Index-Format %d wird nicht unterstützt", idx.Format)
	}
	if idx.Serial < 0 {
		return errors.New("serial darf nicht negativ sein")
	}
	if idx.Generated.IsZero() {
		return errors.New("generated fehlt oder ist kein RFC-3339-Zeitpunkt")
	}
	if len(idx.Packages) > MaxPackages {
		return fmt.Errorf("%d Pakete, höchstens %d", len(idx.Packages), MaxPackages)
	}
	seen := map[Ref]bool{}
	for i, p := range idx.Packages {
		ref := Ref{p.Type, p.ID}
		if seen[ref] {
			return fmt.Errorf("Paket %s/%s doppelt", p.Type, p.ID)
		}
		seen[ref] = true
		if err := p.validate(); err != nil {
			return fmt.Errorf("packages[%d] %s/%s: %w", i, p.Type, p.ID, err)
		}
	}
	return nil
}

// ValidID reports whether id is a valid ID for the package type.
func ValidID(typ, id string) bool {
	switch typ {
	case TypePlugin:
		return pluginIDPattern.MatchString(id)
	case TypeWidget:
		return widgetIDPattern.MatchString(id)
	case TypeTemplate, TypeApp:
		return otherIDPattern.MatchString(id)
	}
	return false
}

func (p Package) validate() error {
	switch p.Type {
	case TypePlugin, TypeWidget, TypeTemplate, TypeApp:
	default:
		return fmt.Errorf("unbekannter Typ %q", p.Type)
	}
	if !ValidID(p.Type, p.ID) {
		return fmt.Errorf("ungültige ID %q", p.ID)
	}
	if len(p.Name) == 0 {
		return errors.New("name fehlt")
	}
	if p.Icon != nil {
		if err := p.Icon.validate(); err != nil {
			return fmt.Errorf("icon: %w", err)
		}
	}
	if len(p.Screenshots) > MaxScreenshots {
		return fmt.Errorf("%d Screenshots, höchstens %d", len(p.Screenshots), MaxScreenshots)
	}
	shots := map[string]bool{}
	for i, m := range p.Screenshots {
		if err := m.validate(); err != nil {
			return fmt.Errorf("screenshots[%d]: %w", i, err)
		}
		if shots[m.SHA256] { // the UI and the media cache key them by hash
			return fmt.Errorf("screenshots[%d]: sha256 doppelt", i)
		}
		shots[m.SHA256] = true
	}
	if r := p.Rating; r != nil {
		if r.Average < 0 || r.Average > 5 {
			return fmt.Errorf("rating.average %v außerhalb 0–5", r.Average)
		}
		if r.Count < 0 {
			return errors.New("rating.count negativ")
		}
		if r.URL != "" && !validHTTPURL(r.URL) {
			return errors.New("rating.url muss eine absolute http(s)-Adresse sein")
		}
	}
	reqs := map[Ref]bool{}
	for _, r := range p.Requires {
		if !ValidID(r.Type, r.ID) {
			return fmt.Errorf("requires %s/%s ungültig", r.Type, r.ID)
		}
		if reqs[r] {
			return fmt.Errorf("requires %s/%s doppelt", r.Type, r.ID)
		}
		reqs[r] = true
	}
	if len(p.Versions) > MaxVersions {
		return fmt.Errorf("%d Versionen, höchstens %d", len(p.Versions), MaxVersions)
	}
	for i, v := range p.Versions {
		if err := v.validate(p.Type); err != nil {
			return fmt.Errorf("version %q: %w", v.Version, err)
		}
		if i > 0 {
			c, _ := version.Compare(p.Versions[i-1].Version, v.Version) // both valid
			if c <= 0 {
				return fmt.Errorf("Versionen nicht absteigend sortiert (%s vor %s)", p.Versions[i-1].Version, v.Version)
			}
		}
	}
	return nil
}

// validHTTPURL reports whether s is an absolute http(s) URL with a host.
func validHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

func (m Media) validate() error {
	if m.URL == "" {
		return errors.New("url fehlt")
	}
	if !validHTTPURL(m.URL) {
		return errors.New("url muss eine absolute http(s)-Adresse sein")
	}
	if !SHA256Pattern.MatchString(m.SHA256) {
		return errors.New("sha256 muss 64 Zeichen Kleinbuchstaben-Hex sein")
	}
	if m.Size <= 0 || m.Size > MaxMediaSize {
		return fmt.Errorf("size %d außerhalb 1–%d", m.Size, MaxMediaSize)
	}
	return nil
}

func (v Version) validate(typ string) error {
	if !version.Valid(v.Version) {
		return errors.New("ungültige Versionsnummer")
	}
	if _, err := time.Parse("2006-01-02", v.Released); err != nil {
		return errors.New("released muss YYYY-MM-DD sein")
	}
	if v.MinPlatform != "" && !version.Valid(v.MinPlatform) {
		return fmt.Errorf("ungültige min_platform %q", v.MinPlatform)
	}
	if typ == TypeApp {
		if len(v.Artifacts) > 0 {
			return errors.New("App-Version darf keine artifacts haben")
		}
		if t := bytes.TrimSpace(v.App); len(t) == 0 || bytes.Equal(t, []byte("null")) {
			return errors.New("App-Version braucht app")
		}
		return nil
	}
	if len(bytes.TrimSpace(v.App)) > 0 && !bytes.Equal(bytes.TrimSpace(v.App), []byte("null")) {
		return errors.New("app ist nur bei Typ app erlaubt")
	}
	if len(v.Artifacts) == 0 {
		return errors.New("artifacts fehlen")
	}
	platforms := map[string]bool{}
	for _, a := range v.Artifacts {
		if err := a.validate(typ); err != nil {
			return fmt.Errorf("artifact %s: %w", a.Platform, err)
		}
		if platforms[a.Platform] {
			return fmt.Errorf("Plattform %s doppelt", a.Platform)
		}
		platforms[a.Platform] = true
	}
	return nil
}

func (a Artifact) validate(typ string) error {
	switch a.Platform {
	case "linux/amd64", "linux/arm64", "any":
	default:
		return fmt.Errorf("unbekannte Plattform %q", a.Platform)
	}
	if a.URL == "" {
		return errors.New("url fehlt")
	}
	if !validHTTPURL(a.URL) {
		return errors.New("url muss eine absolute http(s)-Adresse sein")
	}
	if !SHA256Pattern.MatchString(a.SHA256) {
		return errors.New("sha256 muss 64 Zeichen Kleinbuchstaben-Hex sein")
	}
	limit := int64(MaxTemplateSize)
	switch typ {
	case TypePlugin:
		limit = MaxPluginArtifact
	case TypeWidget:
		limit = MaxWidgetArtifact
	}
	if a.Size <= 0 || a.Size > limit {
		return fmt.Errorf("size %d außerhalb 1–%d", a.Size, limit)
	}
	return nil
}

// Latest returns the newest version; pre-releases only when prerelease is set.
// Versions are sorted descending, so it is the first match.
func (p Package) Latest(prerelease bool) (Version, bool) {
	for _, v := range p.Versions {
		if prerelease || !IsPrerelease(v.Version) {
			return v, true
		}
	}
	return Version{}, false
}

// IsPrerelease reports whether v is a pre-release; "-dev" counts as the plain release, like in version.Compare.
func IsPrerelease(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] == '-' {
			return v[i+1:] != "dev"
		}
	}
	return false
}

// ArtifactFor picks the artifact of the exact platform, else the "any" one.
func (v Version) ArtifactFor(platform string) (Artifact, bool) {
	var fallback *Artifact
	for i, a := range v.Artifacts {
		if a.Platform == platform {
			return a, true
		}
		if a.Platform == "any" {
			fallback = &v.Artifacts[i]
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return Artifact{}, false
}
