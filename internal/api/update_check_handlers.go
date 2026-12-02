package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"smarthome/internal/market"
	"smarthome/internal/plugins"
)

// updateCheckTimeout bounds one "check for updates now" run.
const updateCheckTimeout = 60 * time.Second

// updateCheckItem is something with a newer version.
type updateCheckItem struct {
	Type      string `json:"type"` // plugin, widget, app
	ID        string `json:"id"`
	Name      string `json:"name"`
	Installed string `json:"installed"`
	Latest    string `json:"latest"`
}

// updateCheckError is a check that failed; it does not stop the others.
type updateCheckError struct {
	ID    string `json:"id"`
	Error string `json:"error"`
}

// adminCheckUpdates looks for updates of everything installed now instead of
// waiting for the background check: plugins and widgets from GitHub (each on
// its own: one failing check does not stop the rest) and the marketplace (all
// sources are fetched, then installed packages are compared with the
// catalog). One run at a time (409 busy while another runs), at most
// updateCheckTimeout. Error texts are the ones the checks keep with their
// records and sources (no addresses with credentials).
func (s *server) adminCheckUpdates(w http.ResponseWriter, r *http.Request) {
	if !s.updateCheckMu.TryLock() {
		writeError(w, http.StatusConflict, CodeBusy, "an update check is already running")
		return
	}
	defer s.updateCheckMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), updateCheckTimeout)
	defer cancel()
	lang := userLang(r)

	checked := 0
	updates := []updateCheckItem{}
	errs := []updateCheckError{}

	// Plugins installed from GitHub.
	if s.deps.PluginGitHub != nil {
		names := map[string]string{}
		if s.deps.Plugins != nil {
			for _, p := range s.deps.Plugins.List(plugins.WithLanguage(ctx, lang)) {
				names[p.ID] = p.Name.In(lang)
			}
		}
		recs, err := s.deps.PluginGitHub.List(ctx)
		if err != nil {
			errs = append(errs, updateCheckError{ID: "plugins", Error: "list failed"})
		}
		for _, rec := range recs {
			if ctx.Err() != nil {
				break
			}
			checked++
			got, err := s.deps.PluginGitHub.Check(ctx, rec.PluginID)
			if err != nil && got.PluginID == "" {
				errs = append(errs, updateCheckError{ID: rec.PluginID, Error: "check failed"})
				continue
			}
			if got.LastError != "" {
				errs = append(errs, updateCheckError{ID: rec.PluginID, Error: got.LastError})
			}
			if got.UpdateAvailable() {
				name := names[rec.PluginID]
				if name == "" {
					name = rec.PluginID
				}
				updates = append(updates, updateCheckItem{Type: market.TypePlugin, ID: rec.PluginID, Name: name, Installed: got.Version, Latest: firstNonEmpty(got.LatestVersion, got.LatestTag)})
			}
		}
	}

	// Widget packages from GitHub.
	if s.deps.WidgetGitHub != nil {
		recs, err := s.deps.WidgetGitHub.List(ctx)
		if err != nil {
			errs = append(errs, updateCheckError{ID: "widgets", Error: "list failed"})
		}
		for _, rec := range recs {
			if ctx.Err() != nil {
				break
			}
			checked++
			got, err := s.deps.WidgetGitHub.Check(ctx, rec.PackageID)
			if err != nil && got.PackageID == "" {
				errs = append(errs, updateCheckError{ID: rec.PackageID, Error: "check failed"})
				continue
			}
			if got.LastError != "" {
				errs = append(errs, updateCheckError{ID: rec.PackageID, Error: got.LastError})
			}
			if got.UpdateAvailable() {
				updates = append(updates, updateCheckItem{Type: market.TypeWidget, ID: rec.PackageID, Name: rec.PackageID, Installed: got.Version, Latest: firstNonEmpty(got.LatestVersion, got.LatestTag)})
			}
		}
	}

	// The marketplace: fetch the sources, then compare.
	if s.deps.Market != nil {
		s.deps.Market.RefreshAll(ctx)
		s.announceMarket()
		if srcs, err := s.deps.Market.List(ctx); err == nil {
			for _, src := range srcs {
				if src.Enabled && src.LastError != "" {
					errs = append(errs, updateCheckError{ID: src.ID, Error: src.LastError})
				}
			}
		}
		views, err := s.deps.Market.Catalog(ctx, market.Filter{}, lang)
		if err != nil {
			errs = append(errs, updateCheckError{ID: "market", Error: "catalog failed"})
		}
		for _, pv := range views {
			if pv.Installed == nil {
				continue
			}
			checked++
			if pv.UpdateAvailable {
				updates = append(updates, updateCheckItem{Type: pv.Package.Type, ID: pv.Package.ID,
					Name: localizedName(pv.Package.Name, lang, pv.Package.ID), Installed: pv.Installed.Version, Latest: pv.UpdateVersion})
			}
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		errs = append(errs, updateCheckError{ID: "timeout", Error: "the check was cut off after " + updateCheckTimeout.String()})
	}

	sort.SliceStable(updates, func(i, j int) bool {
		a, b := updates[i], updates[j]
		if an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name); an != bn {
			return an < bn
		}
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		return a.ID < b.ID
	})
	sort.SliceStable(errs, func(i, j int) bool { return errs[i].ID < errs[j].ID })
	s.recordAdmin(r, "plugin.check_updates", "plugin", "", "", map[string]any{"checked": checked, "updates": len(updates), "errors": len(errs)})
	writeJSON(w, http.StatusOK, map[string]any{"checked": checked, "updates": updates, "errors": errs})
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
