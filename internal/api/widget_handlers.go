package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/dashboards"
	"smarthome/internal/market"
	"smarthome/internal/plugins"
	"smarthome/internal/widgetgh"
	"smarthome/internal/widgets"
)

// WidgetStore is what the API uses of the widget package store
// (*widgets.Store).
type WidgetStore interface {
	Install(ctx context.Context, r io.ReaderAt, size int64, actor string) (widgets.Package, error)
	List(ctx context.Context) ([]widgets.Package, error)
	Remove(ctx context.Context, id, actor string) (widgets.Package, error)
	Asset(id, name string) (io.ReadSeeker, string, error)
}

// WidgetGitHub is what the API uses of the GitHub widget source
// (*widgetgh.Service).
type WidgetGitHub interface {
	Install(ctx context.Context, repo, actor string, replace bool) (widgets.Package, widgetgh.Record, error)
	Check(ctx context.Context, id string) (widgetgh.Record, error)
	Update(ctx context.Context, id, actor string) (widgets.Package, widgetgh.Record, error)
	List(ctx context.Context) ([]widgetgh.Record, error)
	Forget(ctx context.Context, id string) error
}

// widgetAssetPrefix is where the files of widget packages are served.
const widgetAssetPrefix = "/api/v1/widgets/"

// multipartOverhead is what a multipart body may carry besides the package.
const multipartOverhead = 64 << 10

// foreignWidgetView is one foreign widget type of GET /widgets: what the
// web UI needs to load (script_url) and register it.
type foreignWidgetView struct {
	Type   string `json:"type"`
	Source string `json:"source"` // "plugin" or "package"
	// Origin is the plugin ID or the package ID.
	Origin    string `json:"origin"`
	ScriptURL string `json:"script_url"`
	// Sandboxed: the widget runs in the sandbox frame (widgets of market
	// plugins and every package, spec 10.1).
	Sandboxed bool `json:"sandboxed"`
	dashboards.WidgetDecl
}

// listForeignWidgets answers the foreign widget types every signed-in user
// may place or see: the widgets of enabled plugins and of installed
// packages, sorted by type. Widget code runs with the viewer's rights and
// reaches only what the viewer may reach, so the list is the same for all.
func (s *server) listForeignWidgets(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := []foreignWidgetView{}
	var enabled []plugins.Manifest
	origins := map[string]plugins.Origin{}
	for _, p := range s.deps.Plugins.List(ctx) {
		if p.Enabled {
			enabled = append(enabled, p.Manifest)
			origins[p.ID] = p.Origin
		}
	}
	for _, pw := range plugins.PluginWidgets(enabled) {
		out = append(out, foreignWidgetView{Type: pw.Type, Source: "plugin", Origin: pw.PluginID,
			ScriptURL: assetURL(pw.PluginID, pw.Widget.Script), Sandboxed: pluginSandboxed(origins[pw.PluginID]),
			WidgetDecl: pw.Widget.WidgetDecl})
	}
	if s.deps.Widgets != nil {
		pkgs, err := s.deps.Widgets.List(ctx)
		if err != nil {
			internalError(w, r, err)
			return
		}
		for _, p := range pkgs {
			out = append(out, foreignWidgetView{Type: p.Type, Source: "package", Origin: p.ID,
				ScriptURL: widgetAssetPrefix + p.ID + "/assets/" + p.Module, Sandboxed: true, WidgetDecl: p.WidgetDecl})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	writeJSON(w, http.StatusOK, map[string]any{"widgets": out})
}

// widgetAsset serves a script or translation of an installed widget
// package (signed-in sessions only, like the plugin UI it mirrors).
func (s *server) widgetAsset(w http.ResponseWriter, r *http.Request) {
	s.serveWidgetAsset(w, r, chi.URLParam(r, "id"), chi.URLParam(r, "*"), scriptAssetCSP)
}

// serveWidgetAsset serves file name of widget package id: scripts get
// scriptCSP, translations are sandboxed; anything else is a 404.
func (s *server) serveWidgetAsset(w http.ResponseWriter, r *http.Request, id, name, scriptCSP string) {
	if s.deps.Widgets == nil {
		notFound(w, r)
		return
	}
	body, ctype, err := s.deps.Widgets.Asset(id, name)
	if err != nil {
		notFound(w, r)
		return
	}
	h := w.Header()
	if ctype == "text/javascript" {
		h.Set("Content-Security-Policy", scriptCSP)
	} else {
		h.Set("Content-Security-Policy", sandboxCSP)
	}
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, body)
}

// adminWidgetView is an installed widget package with where it came from.
type adminWidgetView struct {
	widgets.Package
	// Origin is "market" (installed from a source, MarketSource),
	// "github" (from the releases of GitHub, GitHub) or "upload" (by hand).
	Origin       string `json:"origin"`
	MarketSource string `json:"market_source"`
	// GitHub is the repository record of a package from GitHub, with
	// UpdateVersion set when a newer release was found.
	GitHub *githubView `json:"github,omitempty"`
}

type githubView struct {
	widgetgh.Record
	UpdateAvailable bool `json:"update_available"`
}

func newGithubView(r widgetgh.Record) *githubView {
	return &githubView{Record: r, UpdateAvailable: r.UpdateAvailable()}
}

// adminListWidgets lists the installed widget packages (sorted by title).
func (s *server) adminListWidgets(w http.ResponseWriter, r *http.Request) {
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
	gh := map[string]widgetgh.Record{}
	if s.deps.WidgetGitHub != nil {
		list, err := s.deps.WidgetGitHub.List(r.Context())
		if err != nil {
			internalError(w, r, err)
			return
		}
		for _, rec := range list {
			gh[rec.PackageID] = rec
		}
	}
	out := make([]adminWidgetView, 0, len(pkgs))
	for _, p := range pkgs {
		v := adminWidgetView{Package: p, Origin: "upload"}
		if src, ok := origins[p.ID]; ok {
			v.Origin, v.MarketSource = "market", src
		} else if rec, ok := gh[p.ID]; ok {
			v.Origin, v.GitHub = "github", newGithubView(rec)
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"widgets": out})
}

// adminInstallWidget installs or updates (same id) a widget package from
// the multipart field "package". Audited as widget.install / widget.update.
func (s *server) adminInstallWidget(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, widgets.MaxPackageBytes+multipartOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		invalidInput(w, `expected multipart/form-data with the field "package"`)
		return
	}
	var raw []byte
	found := false
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.uploadError(w, err)
			return
		}
		if part.FormName() != "package" {
			part.Close()
			continue
		}
		raw, err = io.ReadAll(io.LimitReader(part, widgets.MaxPackageBytes+1))
		part.Close()
		if err != nil {
			s.uploadError(w, err)
			return
		}
		found = true
		break
	}
	if !found {
		invalidInput(w, `the field "package" is missing`)
		return
	}
	if len(raw) > widgets.MaxPackageBytes {
		writeError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, "the package is larger than 2 MB")
		return
	}
	a := authFrom(ctx)
	p, err := s.deps.Widgets.Install(ctx, bytes.NewReader(raw), int64(len(raw)), a.user.Username)
	switch {
	case errors.Is(err, widgets.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, "the package is larger than 2 MB")
		return
	case errors.Is(err, widgets.ErrInvalidPackage):
		invalidInput(w, strings.TrimPrefix(err.Error(), widgets.ErrInvalidPackage.Error()+": "))
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	// An uploaded package is no longer the one from GitHub.
	if s.deps.WidgetGitHub != nil {
		if err := s.deps.WidgetGitHub.Forget(ctx, p.ID); err != nil {
			internalError(w, r, err)
			return
		}
	}
	s.recordWidgetInstall(r, p, nil)
	writeJSON(w, http.StatusOK, p)
}

// recordWidgetInstall audits an install or update (widget.install /
// widget.update), with the GitHub repository and tag if given.
func (s *server) recordWidgetInstall(r *http.Request, p widgets.Package, gh *widgetgh.Record) {
	action, details := "widget.install", map[string]any{"version": p.Version}
	if p.Previous != "" {
		action, details["previous"] = "widget.update", p.Previous
	}
	if gh != nil {
		details["repo"], details["tag"], details["sha256"] = gh.Repo, gh.Tag, gh.SHA256
	}
	s.recordAdmin(r, action, "widget", p.ID, p.Title["en"], details)
}

// widgetInstallError answers the errors of installing a package.
func (s *server) widgetInstallError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, widgets.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, "the package is larger than 2 MB")
	case errors.Is(err, widgets.ErrInvalidPackage):
		invalidInput(w, strings.TrimPrefix(err.Error(), widgets.ErrInvalidPackage.Error()+": "))
	case errors.Is(err, widgetgh.ErrInvalidRepo), errors.Is(err, widgetgh.ErrNoRelease):
		invalidInput(w, err.Error())
	case errors.Is(err, widgetgh.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, widgetgh.ErrIDTaken):
		writeError(w, http.StatusConflict, CodeIDTaken, "a package with this ID is installed from elsewhere; send replace to replace it")
	case errors.Is(err, widgetgh.ErrUpToDate):
		writeError(w, http.StatusConflict, CodeUpToDate, "the latest release is installed")
	default:
		// GitHub unreachable or answering errors: a gateway problem, not ours.
		writeError(w, http.StatusBadGateway, CodeSourceUnreachable, err.Error())
	}
}

// adminInstallWidgetGitHub installs the latest release of {"repo": …};
// an installed package of the same ID from elsewhere only with "replace".
func (s *server) adminInstallWidgetGitHub(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Repo    string `json:"repo"`
		Replace bool   `json:"replace"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	a := authFrom(r.Context())
	p, rec, err := s.deps.WidgetGitHub.Install(r.Context(), in.Repo, a.user.Username, in.Replace)
	if err != nil {
		s.widgetInstallError(w, r, err)
		return
	}
	s.recordWidgetInstall(r, p, &rec)
	writeJSON(w, http.StatusOK, adminWidgetView{Package: p, Origin: "github", GitHub: newGithubView(rec)})
}

// adminCheckWidgetGitHub looks for a newer release now.
func (s *server) adminCheckWidgetGitHub(w http.ResponseWriter, r *http.Request) {
	rec, err := s.deps.WidgetGitHub.Check(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, widgetgh.ErrNotFound) {
		notFound(w, r)
		return
	}
	// A failed check is part of the record (last_error), not an error here.
	writeJSON(w, http.StatusOK, newGithubView(rec))
}

// adminUpdateWidgetGitHub installs the newer release (409 up_to_date if none).
func (s *server) adminUpdateWidgetGitHub(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	p, rec, err := s.deps.WidgetGitHub.Update(r.Context(), chi.URLParam(r, "id"), a.user.Username)
	if err != nil {
		s.widgetInstallError(w, r, err)
		return
	}
	s.recordWidgetInstall(r, p, &rec)
	writeJSON(w, http.StatusOK, adminWidgetView{Package: p, Origin: "github", GitHub: newGithubView(rec)})
}

func (s *server) uploadError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, "the package is larger than 2 MB")
		return
	}
	invalidInput(w, "the upload could not be read")
}

// adminRemoveWidget removes a widget package (audited as widget.remove).
// Layouts keep widgets of the removed type: viewers see an error tile in
// their place (the code is gone), and a layout save keeps them as long
// as they are unchanged (see dashboards.Service.SetLayout). A package
// installed from the marketplace is removed there (409 market_managed),
// so its record does not go stale.
func (s *server) adminRemoveWidget(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	id := chi.URLParam(r, "id")
	if s.deps.Market != nil {
		_, err := s.deps.Market.GetInstalled(r.Context(), market.TypeWidget, id)
		switch {
		case err == nil:
			writeError(w, http.StatusConflict, CodeMarketManaged, "the package was installed from the marketplace; remove it there")
			return
		case !errors.Is(err, market.ErrNotFound):
			internalError(w, r, err)
			return
		}
	}
	p, err := s.deps.Widgets.Remove(r.Context(), id, a.user.Username)
	if errors.Is(err, widgets.ErrNotFound) {
		notFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	if s.deps.WidgetGitHub != nil {
		if err := s.deps.WidgetGitHub.Forget(r.Context(), p.ID); err != nil {
			internalError(w, r, err)
			return
		}
	}
	s.recordAdmin(r, "widget.remove", "widget", p.ID, p.Title["en"], map[string]any{"version": p.Version})
	w.WriteHeader(http.StatusNoContent)
}

// widgetRoutes registers /admin/widgets (requireAdmin is applied by the caller).
func (s *server) widgetRoutes(r chi.Router) {
	r.Get("/widgets", s.adminListWidgets)
	r.Post("/widgets", s.adminInstallWidget)
	r.Delete("/widgets/{id}", s.adminRemoveWidget)
	if s.deps.WidgetGitHub != nil {
		r.Post("/widgets/github", s.adminInstallWidgetGitHub)
		r.Post("/widgets/{id}/github/check", s.adminCheckWidgetGitHub)
		r.Post("/widgets/{id}/github/update", s.adminUpdateWidgetGitHub)
	}
}
