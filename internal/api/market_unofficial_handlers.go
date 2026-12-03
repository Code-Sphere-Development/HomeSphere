package api

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"smarthome/internal/market"
	"smarthome/internal/plugins"
	"smarthome/internal/widgetgh"
)

// unofficialPackage is a plugin or widget package of an unofficial source.
type unofficialPackage struct {
	Type            string     `json:"type"` // "plugin" or "widget"
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Version         string     `json:"version"`
	InstalledAt     *time.Time `json:"installed_at,omitempty"`
	CheckedAt       *time.Time `json:"checked_at,omitempty"`
	UpdateAvailable bool       `json:"update_available"`
	LatestVersion   string     `json:"latest_version,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	// Missing: the record exists, but the files are gone.
	Missing bool `json:"missing,omitempty"`
}

// unofficialRepo is a GitHub repository packages were installed from.
type unofficialRepo struct {
	Repo      string              `json:"repo"` // owner/name
	Owner     string              `json:"owner"`
	URL       string              `json:"url"`
	CheckedAt *time.Time          `json:"checked_at,omitempty"` // the latest check of its packages
	UpdatedAt *time.Time          `json:"updated_at,omitempty"` // the latest install or update
	Packages  []unofficialPackage `json:"packages"`
}

func laterOf(a *time.Time, b time.Time) *time.Time {
	if b.IsZero() || (a != nil && !b.After(*a)) {
		return a
	}
	return &b
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func sortUnofficialPackages(p []unofficialPackage) {
	sort.Slice(p, func(i, j int) bool {
		a, b := strings.ToLower(p[i].Name), strings.ToLower(p[j].Name)
		if a != b {
			return a < b
		}
		if p[i].Type != p[j].Type {
			return p[i].Type < p[j].Type
		}
		return p[i].ID < p[j].ID
	})
}

func widgetName(title map[string]string, lang, id string) string {
	if n := plugins.LocalizedText(title).In(lang); n != "" {
		return n
	}
	return id
}

// marketListUnofficial lists the unofficial sources: the GitHub
// repositories plugin and widget packages were installed from (by name),
// and the packages placed by hand or uploaded (by name).
func (s *server) marketListUnofficial(w http.ResponseWriter, r *http.Request) {
	lang := authFrom(r.Context()).user.Locale
	ctx := plugins.WithLanguage(r.Context(), lang)
	repos := map[string]*unofficialRepo{}
	add := func(repo string, p unofficialPackage, checked *time.Time, installed time.Time) {
		g := repos[repo]
		if g == nil {
			owner, _, _ := strings.Cut(repo, "/")
			g = &unofficialRepo{Repo: repo, Owner: owner, URL: "https://github.com/" + repo, Packages: []unofficialPackage{}}
			repos[repo] = g
		}
		g.Packages = append(g.Packages, p)
		if checked != nil {
			g.CheckedAt = laterOf(g.CheckedAt, *checked)
		}
		g.UpdatedAt = laterOf(g.UpdatedAt, installed)
	}
	manual := []unofficialPackage{}

	// Plugins: the GitHub records, and the plugins placed by hand.
	list := s.deps.Plugins.List(ctx)
	byID := map[string]plugins.PluginStatus{}
	for _, p := range list {
		byID[p.ID] = p
	}
	if s.deps.PluginGitHub != nil {
		recs, err := s.deps.PluginGitHub.List(ctx)
		if err != nil {
			internalError(w, r, err)
			return
		}
		for _, rec := range recs {
			p, present := byID[rec.PluginID]
			name := rec.PluginID
			if present {
				name = p.Name.In(lang)
			}
			add(rec.Repo, unofficialPackage{Type: market.TypePlugin, ID: rec.PluginID, Name: name, Version: rec.Version,
				InstalledAt: timePtr(rec.InstalledAt), CheckedAt: rec.CheckedAt, UpdateAvailable: rec.UpdateAvailable(),
				LatestVersion: rec.LatestVersion, LastError: rec.LastError, Missing: !present}, rec.CheckedAt, rec.InstalledAt)
		}
	}
	for _, p := range list {
		if p.Origin == plugins.OriginManual {
			manual = append(manual, unofficialPackage{Type: market.TypePlugin, ID: p.ID, Name: p.Name.In(lang), Version: p.Version})
		}
	}

	// Widgets: the GitHub records; what is not from the marketplace
	// otherwise was uploaded.
	if s.deps.Widgets != nil {
		pkgs, err := s.deps.Widgets.List(r.Context())
		if err != nil {
			internalError(w, r, err)
			return
		}
		origins, err := s.marketOrigins(r.Context(), market.TypeWidget)
		if err != nil {
			internalError(w, r, err)
			return
		}
		recs := map[string]int{}
		var wrecs []widgetgh.Record
		if s.deps.WidgetGitHub != nil {
			wrecs, err = s.deps.WidgetGitHub.List(r.Context())
			if err != nil {
				internalError(w, r, err)
				return
			}
			for i, rec := range wrecs {
				recs[rec.PackageID] = i
			}
		}
		for _, p := range pkgs {
			if _, ok := origins[p.ID]; ok {
				continue
			}
			name := widgetName(p.Title, lang, p.ID)
			if i, ok := recs[p.ID]; ok {
				rec := wrecs[i]
				add(rec.Repo, unofficialPackage{Type: market.TypeWidget, ID: p.ID, Name: name, Version: rec.Version,
					InstalledAt: timePtr(rec.InstalledAt), CheckedAt: rec.CheckedAt, UpdateAvailable: rec.UpdateAvailable(),
					LatestVersion: rec.LatestVersion, LastError: rec.LastError}, rec.CheckedAt, rec.InstalledAt)
				continue
			}
			manual = append(manual, unofficialPackage{Type: market.TypeWidget, ID: p.ID, Name: name, Version: p.Version, InstalledAt: timePtr(p.InstalledAt)})
		}
	}

	out := make([]unofficialRepo, 0, len(repos))
	for _, g := range repos {
		sortUnofficialPackages(g.Packages)
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Repo) < strings.ToLower(out[j].Repo) })
	sortUnofficialPackages(manual)
	writeJSON(w, http.StatusOK, map[string]any{"github": out, "manual": manual})
}
