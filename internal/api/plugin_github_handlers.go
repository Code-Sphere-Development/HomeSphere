package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/ghrelease"
	"smarthome/internal/market"
	"smarthome/internal/plugingh"
	"smarthome/internal/plugins"
)

// pluginGitHubTimeout bounds an install, update or removal that runs
// detached from its request.
const pluginGitHubTimeout = 15 * time.Minute

// detach lets the work of a request outlive it: a closed tab or a proxy
// timeout must neither stop an install halfway nor lose its audit entry. The
// returned request carries the detached context (values kept), so the audit
// written with it is not cancelled either.
func detach(r *http.Request) (*http.Request, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), pluginGitHubTimeout)
	return r.WithContext(ctx), cancel
}

// CodeNotRemovable: DELETE /admin/plugins/{id} removes plugins installed
// from GitHub only.
const CodeNotRemovable = "not_removable"

// PluginGitHub is what the API uses of the GitHub plugin source
// (*plugingh.Service).
type PluginGitHub interface {
	Install(ctx context.Context, repo string) (plugingh.Record, string, error)
	Check(ctx context.Context, id string) (plugingh.Record, error)
	Update(ctx context.Context, id string) (plugingh.Record, string, error)
	Remove(ctx context.Context, id string) (plugingh.Record, error)
	List(ctx context.Context) ([]plugingh.Record, error)
}

// pluginGithubView is the GitHub record of a plugin, with whether the last
// check found a newer release.
type pluginGithubView struct {
	plugingh.Record
	UpdateAvailable bool `json:"update_available"`
}

func newPluginGithubView(r plugingh.Record) *pluginGithubView {
	return &pluginGithubView{Record: r, UpdateAvailable: r.UpdateAvailable()}
}

// pluginGitHubError answers the errors of installing, updating and
// removing a plugin from GitHub.
func (s *server) pluginGitHubError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ghrelease.ErrInvalidRepo), errors.Is(err, ghrelease.ErrNoRelease):
		writeError(w, http.StatusUnprocessableEntity, CodeInvalidInput, err.Error())
	case errors.Is(err, ghrelease.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, CodeTooLarge, err.Error())
	case errors.Is(err, plugingh.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, plugingh.ErrUpToDate):
		writeError(w, http.StatusConflict, CodeUpToDate, "the latest release is installed")
	case errors.Is(err, market.ErrBusy):
		writeError(w, http.StatusConflict, CodeBusy, "another installation is running")
	case errors.Is(err, market.ErrClosed):
		writeError(w, http.StatusServiceUnavailable, CodeShuttingDown, "the platform is shutting down")
	case errors.Is(err, market.ErrIDTaken):
		writeError(w, http.StatusConflict, CodeIDTaken, err.Error())
	case errors.Is(err, market.ErrArtifact):
		writeError(w, http.StatusUnprocessableEntity, CodeArtifactInvalid, err.Error())
	case errors.Is(err, market.ErrTopicConflict):
		writeError(w, http.StatusConflict, CodeTopicConflict, err.Error())
	case errors.Is(err, plugingh.ErrSource):
		// GitHub unreachable or answering errors: a gateway problem, not ours.
		writeError(w, http.StatusBadGateway, CodeSourceUnreachable, err.Error())
	default:
		internalError(w, r, err)
	}
}

// recordPluginGitHub audits an install or update (plugin.install /
// plugin.update) with repository, tag, version and the replaced version.
func (s *server) recordPluginGitHub(r *http.Request, rec plugingh.Record, previous string) {
	action, details := "plugin.install", map[string]any{"repo": rec.Repo, "tag": rec.Tag, "version": rec.Version, "sha256": rec.SHA256}
	if previous != "" {
		action, details["previous"] = "plugin.update", previous
	}
	s.recordAdmin(r, action, "plugin", rec.PluginID, "", details)
}

// adminInstallPluginGitHub installs the latest release of {"repo": …}
// (disabled; a plugin of the same ID from another source: 409 id_taken).
func (s *server) adminInstallPluginGitHub(w http.ResponseWriter, r *http.Request) {
	r, cancel := detach(r)
	defer cancel()
	var in struct {
		Repo string `json:"repo"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	rec, prev, err := s.deps.PluginGitHub.Install(r.Context(), in.Repo)
	if err != nil {
		s.pluginGitHubError(w, r, err)
		return
	}
	s.recordPluginGitHub(r, rec, prev)
	writeJSON(w, http.StatusOK, newPluginGithubView(rec))
}

// adminCheckPluginGitHub looks for a newer release now.
func (s *server) adminCheckPluginGitHub(w http.ResponseWriter, r *http.Request) {
	rec, err := s.deps.PluginGitHub.Check(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, plugingh.ErrNotFound) {
		notFound(w, r)
		return
	}
	// A failed check is part of the record (last_error), not an error here;
	// without a record (a database error) there is nothing to show.
	if err != nil && rec.PluginID == "" {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newPluginGithubView(rec))
}

// adminUpdatePluginGitHub installs the newer release (409 up_to_date if none).
func (s *server) adminUpdatePluginGitHub(w http.ResponseWriter, r *http.Request) {
	r, cancel := detach(r)
	defer cancel()
	rec, prev, err := s.deps.PluginGitHub.Update(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.pluginGitHubError(w, r, err)
		return
	}
	s.recordPluginGitHub(r, rec, prev)
	writeJSON(w, http.StatusOK, newPluginGithubView(rec))
}

// adminRemovePlugin removes a plugin installed from GitHub (data and
// configuration stay). Plugins of the marketplace are removed there (409
// market_managed), bundled and hand-placed ones are not removable (409
// not_removable).
func (s *server) adminRemovePlugin(w http.ResponseWriter, r *http.Request) {
	r, cancel := detach(r)
	defer cancel()
	id := chi.URLParam(r, "id")
	list, err := s.deps.PluginGitHub.List(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	github := false
	for _, rec := range list {
		github = github || rec.PluginID == id
	}
	if !github {
		for _, p := range s.deps.Plugins.List(r.Context()) {
			switch {
			case p.ID != id:
			case p.Origin == plugins.OriginMarket:
				writeError(w, http.StatusConflict, CodeMarketManaged, "the plugin was installed from the marketplace; remove it there")
				return
			default:
				writeError(w, http.StatusConflict, CodeNotRemovable, "only plugins installed from GitHub can be removed here")
				return
			}
		}
		notFound(w, r)
		return
	}
	rec, err := s.deps.PluginGitHub.Remove(r.Context(), id)
	if err != nil {
		s.pluginGitHubError(w, r, err)
		return
	}
	s.recordAdmin(r, "plugin.remove", "plugin", id, "", map[string]any{
		"repo": rec.Repo, "tag": rec.Tag, "version": rec.Version, "sha256": rec.SHA256})
	w.WriteHeader(http.StatusNoContent)
}

// pluginGitHubRoutes registers the GitHub plugin endpoints under /admin
// (requireAdmin is applied by the caller).
func (s *server) pluginGitHubRoutes(r chi.Router) {
	r.Post("/plugins/github", s.adminInstallPluginGitHub)
	r.Post("/plugins/{id}/github/check", s.adminCheckPluginGitHub)
	r.Post("/plugins/{id}/github/update", s.adminUpdatePluginGitHub)
	r.Delete("/plugins/{id}", s.adminRemovePlugin)
}
