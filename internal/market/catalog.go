package market

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"sort"
	"strings"

	"smarthome/internal/version"
)

// Reasons a package cannot be installed, as keys for the UI.
const (
	ReasonMinPlatform = "min_platform"
	ReasonNoArtifact  = "no_artifact"
)

// platform is the artifact platform of this build; tests override it.
var platform = runtime.GOOS + "/" + runtime.GOARCH

// Filter narrows and orders the catalog. Sort is "name" (default), "rating"
// or "updated".
type Filter struct{ Type, Query, Sort string }

// PackageView is one package of one source, merged with local state.
type PackageView struct {
	SourceID, SourceName string
	Package              Package
	Latest               Version
	Compatible           bool
	Incompatible         string // reason key if !Compatible
	Installed            *Installed
	UpdateAvailable      bool
	// UpdateVersion is the newest compatible version if UpdateAvailable.
	UpdateVersion string
}

// Compatible checks a version of a package of type typ against this
// platform and returns the reason key if it does not fit.
func Compatible(typ string, v Version) (bool, string) { return compatible(typ, v) }

// compatible checks a version against this platform. Apps carry no
// artifacts, so only min_platform applies to them.
func compatible(typ string, v Version) (bool, string) {
	if v.MinPlatform != "" {
		if c, err := version.Compare(v.MinPlatform, version.Version); err != nil || c > 0 {
			return false, ReasonMinPlatform
		}
	}
	if typ == TypeApp {
		return true, ""
	}
	if _, ok := v.ArtifactFor(platform); !ok {
		return false, ReasonNoArtifact
	}
	return true, ""
}

// latestCompatible is the newest shown version this platform can install.
func latestCompatible(p Package, prerelease bool) (Version, bool) {
	for _, v := range p.Versions {
		if !prerelease && isPrerelease(v.Version) {
			continue
		}
		if ok, _ := compatible(p.Type, v); ok {
			return v, true
		}
	}
	return Version{}, false
}

// Catalog merges the indexes of all enabled sources. Packages without a
// shown version are skipped.
func (s *Sources) Catalog(ctx context.Context, filter Filter, lang string) ([]PackageView, error) {
	sources, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	installed, err := s.ListInstalled(ctx)
	if err != nil {
		return nil, err
	}
	type key struct{ source, typ, id string }
	inst := map[key]*Installed{}
	for i := range installed {
		in := &installed[i]
		inst[key{in.SourceID, in.Type, in.PackageID}] = in
	}

	query := strings.ToLower(strings.TrimSpace(filter.Query))
	out := []PackageView{}
	for _, src := range sources {
		if !src.Enabled {
			continue
		}
		idx, _, _, err := s.Index(ctx, src.ID)
		if err == ErrNotFound {
			continue
		}
		if errors.Is(err, ErrStoredIndex) {
			// One unreadable index (e.g. stricter rules after an upgrade)
			// must not hide the other sources; the next refresh replaces it.
			slog.Warn("market: stored index skipped", "source", src.ID, "err", err)
			s.markIndexError(ctx, src, err)
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, p := range idx.Packages {
			if p.Type == TypeTemplate { // dashboards never come from outside
				continue
			}
			if filter.Type != "" && p.Type != filter.Type {
				continue
			}
			latest, ok := p.Latest(src.Prerelease)
			if !ok {
				continue
			}
			if query != "" && !matches(p, query, lang) {
				continue
			}
			v := PackageView{SourceID: src.ID, SourceName: src.Name, Package: p, Latest: latest}
			v.Compatible, v.Incompatible = compatible(p.Type, latest)
			if in := inst[key{src.ID, p.Type, p.ID}]; in != nil {
				v.Installed = in
				if lc, ok := latestCompatible(p, src.Prerelease); ok {
					if c, err := version.Compare(in.Version, lc.Version); err == nil && c < 0 {
						v.UpdateAvailable, v.UpdateVersion = true, lc.Version
					}
				}
			}
			out = append(out, v)
		}
	}
	sortViews(out, filter.Sort, lang)
	return out, nil
}

// markIndexError records an unreadable stored index as the source's
// error unless one is recorded already (best effort: Catalog only reads).
func (s *Sources) markIndexError(ctx context.Context, src Source, err error) {
	if src.LastError != "" {
		return
	}
	if _, uerr := s.db.ExecContext(ctx, `UPDATE market_sources SET last_error = ? WHERE id = ?`,
		truncateUTF8(err.Error(), maxStoredError), src.ID); uerr != nil {
		slog.Warn("market: record index error", "source", src.ID, "err", uerr)
	}
}

// localized picks lang, then "de", then "en"; fallback if all are empty.
func localized(m map[string]string, lang, fallback string) string {
	for _, l := range []string{lang, "de", "en"} {
		if s := m[l]; s != "" {
			return s
		}
	}
	return fallback
}

func matches(p Package, query, lang string) bool {
	for _, s := range []string{localized(p.Name, lang, p.ID), localized(p.Summary, lang, ""), p.ID, p.Author} {
		if strings.Contains(strings.ToLower(s), query) {
			return true
		}
	}
	return false
}

func sortViews(v []PackageView, by, lang string) {
	name := func(x PackageView) string { return strings.ToLower(localized(x.Package.Name, lang, x.Package.ID)) }
	rating := func(x PackageView) (float64, int) {
		if r := x.Package.Rating; r != nil {
			return r.Average, r.Count
		}
		return 0, 0
	}
	sort.SliceStable(v, func(i, j int) bool {
		a, b := v[i], v[j]
		switch by {
		case "rating":
			aa, ac := rating(a)
			ba, bc := rating(b)
			if aa != ba {
				return aa > ba
			}
			if ac != bc {
				return ac > bc
			}
		case "updated":
			if a.Latest.Released != b.Latest.Released {
				return a.Latest.Released > b.Latest.Released
			}
		}
		if an, bn := name(a), name(b); an != bn {
			return an < bn
		}
		// Stable total order for equal names.
		if a.SourceID != b.SourceID {
			return a.SourceID < b.SourceID
		}
		if a.Package.Type != b.Package.Type {
			return a.Package.Type < b.Package.Type
		}
		return a.Package.ID < b.Package.ID
	})
}
