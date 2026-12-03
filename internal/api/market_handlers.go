package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/audit"
	"smarthome/internal/events"
	"smarthome/internal/market"
	"smarthome/internal/marketindex"
	"smarthome/internal/plugins"
)

// Error codes of the marketplace endpoints (CodeBusy and
// CodeAlreadyInstalled are shared with the supervisor endpoints).
const (
	CodeIDTaken           = "id_taken"
	CodeWrongSource       = "wrong_source"
	CodeIncompatible      = "incompatible"
	CodeTypeNotSupported  = "type_not_supported"
	CodeNoPrevious        = "no_previous"
	CodeUpToDate          = "up_to_date"
	CodeSourceCheckFailed = "source_check_failed"
	CodeSourceError       = "source_error"
	CodeSourceInUse       = "source_in_use"
	CodeOfficialSource    = "official_source"
	CodeMarketManaged     = "market_managed"
	CodeShuttingDown      = "shutting_down"
	CodeArtifactInvalid   = "artifact_invalid"
	CodeSourceUnreachable = "source_unreachable"
	CodeTopicConflict     = "topic_conflict"
)

// marketMediaPrefix is where the cached icons and screenshots are served.
const marketMediaPrefix = "/api/v1/admin/market/media/"

// maxMarketQuery bounds the search text of GET /packages.
const maxMarketQuery = 200

// MarketSources is what the API uses of the marketplace sources
// (*market.Sources).
type MarketSources interface {
	List(ctx context.Context) ([]market.Source, error)
	Get(ctx context.Context, id string) (market.Source, error)
	Add(ctx context.Context, name, rawURL, key string) (market.Source, error)
	Update(ctx context.Context, id string, p market.Patch) error
	Remove(ctx context.Context, id string) error
	Refresh(ctx context.Context, id string) error
	RefreshAll(ctx context.Context)
	Catalog(ctx context.Context, filter market.Filter, lang string) ([]market.PackageView, error)
	Media(sourceID, sha string) (path, contentType string, err error)
	ListInstalled(ctx context.Context) ([]market.Installed, error)
	GetInstalled(ctx context.Context, typ, id string) (market.Installed, error)
}

// MarketInstaller is what the API uses of the marketplace installer
// (*market.Installer).
type MarketInstaller interface {
	Prepare(ctx context.Context, actor audit.Actor, sourceID, typ, id, version string) (market.ManifestSummary, error)
	Install(ctx context.Context, actor audit.Actor, sourceID, typ, id, version string) (string, error)
	Update(ctx context.Context, actor audit.Actor, typ, id, version string) (string, error)
	Rollback(ctx context.Context, actor audit.Actor, typ, id string) (string, error)
	Remove(ctx context.Context, actor audit.Actor, typ, id string, purge bool) (string, error)
	Job(id string) (market.Job, bool)
	Crashing(id string) bool
}

var (
	_ MarketSources   = (*market.Sources)(nil)
	_ MarketInstaller = (*market.Installer)(nil)
)

// marketRoutes registers /admin/market (requireAdmin is applied by the
// caller).
func (s *server) marketRoutes(r chi.Router) {
	r.Route("/market", func(r chi.Router) {
		r.Get("/sources", s.marketListSources)
		r.Get("/sources/unofficial", s.marketListUnofficial)
		r.Post("/sources", s.marketAddSource)
		r.Patch("/sources/{id}", s.marketPatchSource)
		r.Delete("/sources/{id}", s.marketRemoveSource)
		r.Post("/sources/{id}/refresh", s.marketRefreshSource)
		r.Post("/refresh", s.marketRefreshAll)
		r.Get("/packages", s.marketListPackages)
		r.Get("/packages/{source}/{type}/{id}", s.marketGetPackage)
		r.Get("/media/{source}/{sha256}", s.marketMedia)
		r.Get("/installed", s.marketListInstalled)
		r.Post("/installed", s.marketInstall)
		r.Post("/installed/{type}/{id}/update", s.marketUpdate)
		r.Post("/installed/{type}/{id}/rollback", s.marketRollback)
		r.Delete("/installed/{type}/{id}", s.marketRemove)
		r.Get("/jobs/{id}", s.marketJob)
	})
}

// announceMarket publishes market_changed (WebSocket) after a change.
func (s *server) announceMarket() {
	if s.deps.Bus != nil {
		s.deps.Bus.Publish(events.Event{Kind: events.KindMarketChanged})
	}
}

// marketError maps an error of the sources or the installer.
func (s *server) marketError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, market.ErrBusy):
		writeError(w, http.StatusConflict, CodeBusy, "another installation is running")
	case errors.Is(err, market.ErrClosed):
		writeError(w, http.StatusServiceUnavailable, CodeShuttingDown, "the platform is shutting down")
	case errors.Is(err, market.ErrIDTaken):
		writeError(w, http.StatusConflict, CodeIDTaken, "the ID is taken by the platform or a package uploaded by hand")
	case errors.Is(err, market.ErrWrongSource):
		writeError(w, http.StatusConflict, CodeWrongSource, "the package is installed from another source")
	case errors.Is(err, market.ErrInstalled):
		writeError(w, http.StatusConflict, CodeAlreadyInstalled, "the package is already installed")
	case errors.Is(err, market.ErrUpToDate):
		writeError(w, http.StatusConflict, CodeUpToDate, "the package is up to date")
	case errors.Is(err, market.ErrNoPrevious):
		writeError(w, http.StatusConflict, CodeNoPrevious, "there is no previous version")
	case errors.Is(err, market.ErrIncompatible):
		writeError(w, http.StatusUnprocessableEntity, CodeIncompatible, "the version does not fit this platform")
	case errors.Is(err, market.ErrTypeNotSupported):
		writeError(w, http.StatusUnprocessableEntity, CodeTypeNotSupported, "this package type is not supported")
	case errors.Is(err, market.ErrNotFound), errors.Is(err, market.ErrNotInstalled):
		notFound(w, r)
	case errors.Is(err, market.ErrConflict):
		writeError(w, http.StatusConflict, CodeConflict, "a source with this address exists already")
	case errors.Is(err, market.ErrInUse):
		writeError(w, http.StatusConflict, CodeSourceInUse, "packages of this source are installed")
	case errors.Is(err, market.ErrOfficialKey):
		writeError(w, http.StatusConflict, CodeOfficialSource, "the key of the official source is built in")
	case errors.Is(err, market.ErrArtifact):
		// The texts name size, hash, archive or manifest problems and
		// redacted URLs only.
		writeError(w, http.StatusUnprocessableEntity, CodeArtifactInvalid, err.Error())
	case errors.Is(err, market.ErrUnreachable):
		writeError(w, http.StatusBadGateway, CodeSourceUnreachable, err.Error())
	case errors.Is(err, market.ErrTopicConflict):
		// The text names the overlapping topics and the other plugin.
		writeError(w, http.StatusConflict, CodeTopicConflict, err.Error())
	case errors.Is(err, market.ErrOfficial):
		writeError(w, http.StatusConflict, CodeOfficialSource, "the official source can be disabled but not removed")
	case errors.Is(err, market.ErrFetch):
		// The admin entered the address: the reason (redacted URL, HTTP
		// status, signature) helps and is no internal detail.
		writeError(w, http.StatusBadRequest, CodeSourceCheckFailed, err.Error())
	case errors.Is(err, market.ErrInvalid):
		invalidInput(w, err.Error())
	default:
		internalError(w, r, err)
	}
}

// sourceView is a source in the API.
type sourceView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	URL        string     `json:"url"`
	PublicKey  string     `json:"public_key"`
	KeyID      string     `json:"key_id"`
	Enabled    bool       `json:"enabled"`
	Prerelease bool       `json:"prerelease"`
	Official   bool       `json:"official"`
	Serial     int64      `json:"serial"`
	FetchedAt  *time.Time `json:"fetched_at"`
	CheckedAt  *time.Time `json:"checked_at"`
	LastError  string     `json:"last_error"`
	// InsecureHTTP: the index comes over plain HTTP (signed, but anyone on
	// the way sees what is fetched).
	InsecureHTTP bool `json:"insecure_http"`
}

func keyID(publicKey string) string {
	pk, err := marketindex.ParsePublicKey(publicKey)
	if err != nil {
		return ""
	}
	return pk.ID()
}

func insecureHTTP(rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && u.Scheme == "http"
}

func newSourceView(src market.Source) sourceView {
	return sourceView{ID: src.ID, Name: src.Name, URL: src.URL, PublicKey: src.PublicKey, KeyID: keyID(src.PublicKey),
		Enabled: src.Enabled, Prerelease: src.Prerelease, Official: src.Official, Serial: src.Serial,
		FetchedAt: src.FetchedAt, CheckedAt: src.CheckedAt, LastError: src.LastError, InsecureHTTP: insecureHTTP(src.URL)}
}

// marketListSources lists the sources: official first, then by name.
func (s *server) marketListSources(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Market.List(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := make([]sourceView, 0, len(list))
	for _, src := range list {
		out = append(out, newSourceView(src))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": out})
}

func (s *server) marketAddSource(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name      string `json:"name"`
		URL       string `json:"url"`
		PublicKey string `json:"public_key"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	src, err := s.deps.Market.Add(r.Context(), req.Name, req.URL, req.PublicKey)
	if err != nil {
		s.marketError(w, r, err)
		return
	}
	s.recordAdmin(r, "market.source_add", "market_source", src.ID, "", map[string]any{"key_id": keyID(src.PublicKey)})
	s.announceMarket()
	writeJSON(w, http.StatusCreated, newSourceView(src))
}

func (s *server) marketPatchSource(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       *string `json:"name"`
		Enabled    *bool   `json:"enabled"`
		Prerelease *bool   `json:"prerelease"`
		PublicKey  *string `json:"public_key"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	id := chi.URLParam(r, "id")
	if err := s.deps.Market.Update(r.Context(), id, market.Patch{Name: req.Name, Enabled: req.Enabled,
		Prerelease: req.Prerelease, PublicKey: req.PublicKey}); err != nil {
		s.marketError(w, r, err)
		return
	}
	details := map[string]any{}
	if req.Name != nil {
		details["name"] = true
	}
	if req.Enabled != nil {
		details["enabled"] = *req.Enabled
	}
	if req.Prerelease != nil {
		details["prerelease"] = *req.Prerelease
	}
	if req.PublicKey != nil {
		details["key_id"] = keyID(strings.TrimSpace(*req.PublicKey))
	}
	s.recordAdmin(r, "market.source_update", "market_source", id, "", details)
	s.announceMarket()
	src, err := s.deps.Market.Get(r.Context(), id)
	if err != nil {
		s.marketError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newSourceView(src))
}

func (s *server) marketRemoveSource(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.deps.Market.Remove(r.Context(), id); err != nil {
		s.marketError(w, r, err)
		return
	}
	s.recordAdmin(r, "market.source_remove", "market_source", id, "", nil)
	s.announceMarket()
	w.WriteHeader(http.StatusNoContent)
}

// marketRefreshSource fetches one source now. A failed fetch keeps the old
// index; its reason is stored with the source and answered as 502.
func (s *server) marketRefreshSource(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ferr := s.deps.Market.Refresh(r.Context(), id)
	src, err := s.deps.Market.Get(r.Context(), id)
	if err != nil {
		s.marketError(w, r, err)
		return
	}
	s.announceMarket()
	if ferr != nil {
		msg := src.LastError
		if msg == "" {
			internalError(w, r, ferr)
			return
		}
		writeError(w, http.StatusBadGateway, CodeSourceError, msg)
		return
	}
	writeJSON(w, http.StatusOK, newSourceView(src))
}

// marketRefreshAll fetches every enabled source now; failures are kept
// with the sources, which are answered.
func (s *server) marketRefreshAll(w http.ResponseWriter, r *http.Request) {
	s.deps.Market.RefreshAll(r.Context())
	s.announceMarket()
	s.marketListSources(w, r)
}

// mediaURL is the address of a cached image of a source ("" for none).
func mediaURL(sourceID string, m *market.Media) string {
	if m == nil {
		return ""
	}
	return marketMediaPrefix + url.PathEscape(sourceID) + "/" + m.SHA256
}

// webURL passes http(s) links of an index (homepage, rating page) only.
func webURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return raw
}

type ratingView struct {
	Average float64 `json:"average"`
	Count   int     `json:"count"`
	URL     string  `json:"url"`
	// Source names who rated: ratings are the source's, not the platform's.
	Source string `json:"source"`
}

type versionView struct {
	Version      string            `json:"version"`
	Released     string            `json:"released"`
	MinPlatform  string            `json:"min_platform"`
	Changelog    map[string]string `json:"changelog"`
	Platforms    []string          `json:"platforms"`
	Compatible   bool              `json:"compatible"`
	Incompatible string            `json:"incompatible"`
}

type installedStateView struct {
	Version         string `json:"version"`
	PreviousVersion string `json:"previous_version"`
	State           string `json:"state"`
	Error           string `json:"error"`
}

type packageView struct {
	Source          string              `json:"source"`
	SourceName      string              `json:"source_name"`
	SourceKeyID     string              `json:"source_key_id"`
	InsecureHTTP    bool                `json:"insecure_http"`
	Type            string              `json:"type"`
	ID              string              `json:"id"`
	Name            map[string]string   `json:"name"`
	Summary         map[string]string   `json:"summary"`
	Description     map[string]string   `json:"description"`
	Author          string              `json:"author"`
	License         string              `json:"license"`
	Homepage        string              `json:"homepage"`
	Icon            string              `json:"icon"`
	Screenshots     []string            `json:"screenshots"`
	Rating          *ratingView         `json:"rating"`
	Requires        []market.Ref        `json:"requires"`
	Latest          versionView         `json:"latest"`
	Compatible      bool                `json:"compatible"`
	Incompatible    string              `json:"incompatible"`
	Installed       *installedStateView `json:"installed"`
	UpdateAvailable bool                `json:"update_available"`
	UpdateVersion   string              `json:"update_version"`
	// Versions are listed by the detail endpoint only.
	Versions []versionView `json:"versions,omitempty"`
}

func newVersionView(typ string, v market.Version) versionView {
	vv := versionView{Version: v.Version, Released: v.Released, MinPlatform: v.MinPlatform, Changelog: v.Changelog,
		Platforms: []string{}}
	for _, a := range v.Artifacts {
		vv.Platforms = append(vv.Platforms, a.Platform)
	}
	vv.Compatible, vv.Incompatible = market.Compatible(typ, v)
	return vv
}

func newInstalledStateView(in *market.Installed) *installedStateView {
	if in == nil {
		return nil
	}
	return &installedStateView{Version: in.Version, PreviousVersion: in.PreviousVersion, State: in.State, Error: in.Error}
}

// newPackageView builds the view of a catalog entry; src is its source.
func newPackageView(pv market.PackageView, src market.Source) packageView {
	p := pv.Package
	v := packageView{Source: pv.SourceID, SourceName: pv.SourceName, SourceKeyID: keyID(src.PublicKey),
		InsecureHTTP: insecureHTTP(src.URL), Type: p.Type, ID: p.ID, Name: p.Name, Summary: p.Summary,
		Description: p.Description, Author: p.Author, License: p.License, Homepage: webURL(p.Homepage),
		Icon: mediaURL(pv.SourceID, p.Icon), Screenshots: []string{}, Requires: p.Requires,
		Latest: newVersionView(p.Type, pv.Latest), Compatible: pv.Compatible, Incompatible: pv.Incompatible,
		Installed: newInstalledStateView(pv.Installed), UpdateAvailable: pv.UpdateAvailable, UpdateVersion: pv.UpdateVersion}
	if v.Requires == nil {
		v.Requires = []market.Ref{}
	}
	for i := range p.Screenshots {
		v.Screenshots = append(v.Screenshots, mediaURL(pv.SourceID, &p.Screenshots[i]))
	}
	if r := p.Rating; r != nil {
		v.Rating = &ratingView{Average: r.Average, Count: r.Count, URL: webURL(r.URL), Source: pv.SourceName}
	}
	return v
}

// sourcesByID loads all sources keyed by ID.
func (s *server) sourcesByID(ctx context.Context) (map[string]market.Source, error) {
	list, err := s.deps.Market.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]market.Source, len(list))
	for _, src := range list {
		out[src.ID] = src
	}
	return out, nil
}

func validPackageType(t string) bool {
	switch t {
	case market.TypePlugin, market.TypeWidget, market.TypeTemplate, market.TypeApp:
		return true
	}
	return false
}

// userLang is the language of the request's user.
func userLang(r *http.Request) string {
	if a := authFrom(r.Context()); a != nil && a.user.Locale != "" {
		return a.user.Locale
	}
	return "de"
}

// marketListPackages lists the packages of all enabled sources, by
// default by name (A–Z in the user's language); sort=rating or updated.
func (s *server) marketListPackages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := market.Filter{Type: q.Get("type"), Query: q.Get("q"), Sort: q.Get("sort")}
	if f.Type != "" && !validPackageType(f.Type) {
		invalidInput(w, "type must be plugin, widget, template or app")
		return
	}
	switch f.Sort {
	case "", "name", "rating", "updated":
	default:
		invalidInput(w, "sort must be name, rating or updated")
		return
	}
	if len(f.Query) > maxMarketQuery {
		invalidInput(w, "q is too long")
		return
	}
	views, err := s.deps.Market.Catalog(r.Context(), f, userLang(r))
	if err != nil {
		internalError(w, r, err)
		return
	}
	srcs, err := s.sourcesByID(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := make([]packageView, 0, len(views))
	for _, pv := range views {
		out = append(out, newPackageView(pv, srcs[pv.SourceID]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": out})
}

// marketGetPackage is one package with all versions the source shows.
func (s *server) marketGetPackage(w http.ResponseWriter, r *http.Request) {
	sourceID, typ, id := chi.URLParam(r, "source"), chi.URLParam(r, "type"), chi.URLParam(r, "id")
	if !validPackageType(typ) || !marketindex.ValidID(typ, id) {
		notFound(w, r)
		return
	}
	src, err := s.deps.Market.Get(r.Context(), sourceID)
	if err != nil {
		s.marketError(w, r, err)
		return
	}
	views, err := s.deps.Market.Catalog(r.Context(), market.Filter{Type: typ}, userLang(r))
	if err != nil {
		internalError(w, r, err)
		return
	}
	for _, pv := range views {
		if pv.SourceID != sourceID || pv.Package.ID != id {
			continue
		}
		v := newPackageView(pv, src)
		v.Versions = []versionView{}
		for _, ver := range pv.Package.Versions {
			if !src.Prerelease && marketindex.IsPrerelease(ver.Version) {
				continue
			}
			v.Versions = append(v.Versions, newVersionView(typ, ver))
		}
		writeJSON(w, http.StatusOK, v)
		return
	}
	notFound(w, r)
}

// marketMedia serves a cached image of a source: only hashes its verified
// index lists, the type sniffed from the file, sandboxed.
func (s *server) marketMedia(w http.ResponseWriter, r *http.Request) {
	path, ctype, err := s.deps.Market.Media(chi.URLParam(r, "source"), chi.URLParam(r, "sha256"))
	if err != nil {
		if errors.Is(err, market.ErrNotFound) {
			notFound(w, r)
			return
		}
		internalError(w, r, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		notFound(w, r)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("Content-Security-Policy", sandboxCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, f)
}

type installedView struct {
	Type            string            `json:"type"`
	ID              string            `json:"id"`
	Source          string            `json:"source"`
	SourceName      string            `json:"source_name"`
	Name            map[string]string `json:"name"`
	Icon            string            `json:"icon"`
	Version         string            `json:"version"`
	PreviousVersion string            `json:"previous_version"`
	State           string            `json:"state"`
	Error           string            `json:"error"`
	UpdateAvailable bool              `json:"update_available"`
	UpdateVersion   string            `json:"update_version"`
	// Crashing: a plugin failed to start repeatedly after its update; the
	// UI offers the previous version (spec §6.3).
	Crashing    bool      `json:"crashing"`
	InstalledAt time.Time `json:"installed_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// localizedName picks lang, then de, then en, else fallback.
func localizedName(m map[string]string, lang, fallback string) string {
	for _, l := range []string{lang, "de", "en"} {
		if v := m[l]; v != "" {
			return v
		}
	}
	return fallback
}

// marketListInstalled lists the installed packages: those with an update
// first, then by name in the user's language.
func (s *server) marketListInstalled(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	lang := userLang(r)
	rows, err := s.deps.Market.ListInstalled(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	views, err := s.deps.Market.Catalog(ctx, market.Filter{}, lang)
	if err != nil {
		internalError(w, r, err)
		return
	}
	srcs, err := s.sourcesByID(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	type key struct{ source, typ, id string }
	catalog := make(map[key]market.PackageView, len(views))
	for _, pv := range views {
		catalog[key{pv.SourceID, pv.Package.Type, pv.Package.ID}] = pv
	}
	out := make([]installedView, 0, len(rows))
	for _, in := range rows {
		v := installedView{Type: in.Type, ID: in.PackageID, Source: in.SourceID, SourceName: srcs[in.SourceID].Name,
			Name: map[string]string{}, Version: in.Version, PreviousVersion: in.PreviousVersion, State: in.State,
			Error: in.Error, InstalledAt: in.InstalledAt, UpdatedAt: in.UpdatedAt}
		if pv, ok := catalog[key{in.SourceID, in.Type, in.PackageID}]; ok {
			if pv.Package.Name != nil {
				v.Name = pv.Package.Name
			}
			v.Icon = mediaURL(in.SourceID, pv.Package.Icon)
			v.UpdateAvailable, v.UpdateVersion = pv.UpdateAvailable, pv.UpdateVersion
		}
		if in.Type == market.TypePlugin {
			v.Crashing = s.deps.MarketInstaller.Crashing(in.PackageID)
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.UpdateAvailable != b.UpdateAvailable {
			return a.UpdateAvailable
		}
		an := strings.ToLower(localizedName(a.Name, lang, a.ID))
		bn := strings.ToLower(localizedName(b.Name, lang, b.ID))
		if an != bn {
			return an < bn
		}
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		return a.ID < b.ID
	})
	writeJSON(w, http.StatusOK, map[string]any{"installed": out})
}

// marketJobStarted answers 202 with the job ID.
func marketJobStarted(w http.ResponseWriter, jobID string) {
	writeJSON(w, http.StatusAccepted, map[string]string{"job_id": jobID})
}

// marketInstall starts an install job, or with dry_run downloads, checks
// and stages a plugin and answers its manifest summary (nothing is
// activated; the install that follows uses the staged files).
func (s *server) marketInstall(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source  string `json:"source"`
		Type    string `json:"type"`
		ID      string `json:"id"`
		Version string `json:"version"`
		DryRun  bool   `json:"dry_run"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Source == "" || !validPackageType(req.Type) || !marketindex.ValidID(req.Type, req.ID) {
		invalidInput(w, "source, a valid type and id are required")
		return
	}
	actor := authFrom(r.Context()).auditActor()
	if req.DryRun {
		sum, err := s.deps.MarketInstaller.Prepare(r.Context(), actor, req.Source, req.Type, req.ID, req.Version)
		if err != nil {
			s.marketError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"summary": sum})
		return
	}
	jobID, err := s.deps.MarketInstaller.Install(r.Context(), actor, req.Source, req.Type, req.ID, req.Version)
	if err != nil {
		s.marketError(w, r, err)
		return
	}
	marketJobStarted(w, jobID)
}

// installedParams returns the validated {type} and {id}, or answers 404.
func installedParams(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	typ, id := chi.URLParam(r, "type"), chi.URLParam(r, "id")
	if !validPackageType(typ) || !marketindex.ValidID(typ, id) {
		notFound(w, r)
		return "", "", false
	}
	return typ, id, true
}

// marketUpdate starts an update job; without a version (or body) to the
// newest compatible version of the package's source.
func (s *server) marketUpdate(w http.ResponseWriter, r *http.Request) {
	typ, id, ok := installedParams(w, r)
	if !ok {
		return
	}
	var req struct {
		Version string `json:"version"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	jobID, err := s.deps.MarketInstaller.Update(r.Context(), authFrom(r.Context()).auditActor(), typ, id, req.Version)
	if err != nil {
		s.marketError(w, r, err)
		return
	}
	marketJobStarted(w, jobID)
}

func (s *server) marketRollback(w http.ResponseWriter, r *http.Request) {
	typ, id, ok := installedParams(w, r)
	if !ok {
		return
	}
	jobID, err := s.deps.MarketInstaller.Rollback(r.Context(), authFrom(r.Context()).auditActor(), typ, id)
	if err != nil {
		s.marketError(w, r, err)
		return
	}
	marketJobStarted(w, jobID)
}

// marketRemove starts a removal job; purge=true also deletes a plugin's
// data and configuration.
func (s *server) marketRemove(w http.ResponseWriter, r *http.Request) {
	typ, id, ok := installedParams(w, r)
	if !ok {
		return
	}
	purge := false
	if v := r.URL.Query().Get("purge"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			invalidInput(w, "purge must be true or false")
			return
		}
		purge = b
	}
	jobID, err := s.deps.MarketInstaller.Remove(r.Context(), authFrom(r.Context()).auditActor(), typ, id, purge)
	if err != nil {
		s.marketError(w, r, err)
		return
	}
	marketJobStarted(w, jobID)
}

type marketJobView struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	PackageID string    `json:"package_id"`
	Step      string    `json:"step"`
	Error     string    `json:"error"`
	Done      bool      `json:"done"`
	StartedAt time.Time `json:"started_at"`
}

func (s *server) marketJob(w http.ResponseWriter, r *http.Request) {
	j, ok := s.deps.MarketInstaller.Job(chi.URLParam(r, "id"))
	if !ok {
		notFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, marketJobView{ID: j.ID, Type: j.Type, PackageID: j.PackageID, Step: j.Step,
		Error: j.Error, Done: j.Done, StartedAt: j.StartedAt})
}

// marketOrigins maps the IDs of the packages of type typ installed from
// the marketplace to their source IDs (empty without the marketplace).
func (s *server) marketOrigins(ctx context.Context, typ string) (map[string]string, error) {
	out := map[string]string{}
	if s.deps.Market == nil {
		return out, nil
	}
	rows, err := s.deps.Market.ListInstalled(ctx)
	if err != nil {
		return nil, err
	}
	for _, in := range rows {
		if in.Type == typ {
			out[in.PackageID] = in.SourceID
		}
	}
	return out, nil
}

// pluginMarketSource is the source of a market plugin ("" for others).
func pluginMarketSource(origins map[string]string, p plugins.PluginStatus) string {
	if p.Origin != plugins.OriginMarket {
		return ""
	}
	return origins[p.ID]
}
