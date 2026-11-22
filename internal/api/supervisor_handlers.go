package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/apps"
	appsup "smarthome/internal/apps/supervisor"
	"smarthome/internal/supervisor"
)

// Error codes of the supervisor endpoints.
const (
	CodeSupervisorUnavailable = "supervisor_unavailable"
	CodeSupervisorError       = "supervisor_error"
	CodeBusy                  = "busy"
	CodeAlreadyInstalled      = "already_installed"
	CodeNotInstalled          = "not_installed"
)

const (
	defaultPollInterval = time.Second
	defaultJobTimeout   = 15 * time.Minute
	defaultLogTail      = 200
	maxLogTail          = 1000
	syncTimeout         = 30 * time.Second
)

var (
	catalogIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	jobIDRe     = regexp.MustCompile(`^[0-9a-f]{1,64}$`)
)

// SupervisorClient is what the core uses of the supervisor
// (internal/apps/supervisor.Client).
type SupervisorClient interface {
	Status(ctx context.Context) (supervisor.StatusResponse, error)
	Catalog(ctx context.Context) ([]supervisor.CatalogEntry, error)
	Installed(ctx context.Context) ([]supervisor.Installed, error)
	Install(ctx context.Context, catalogID string) (string, error)
	Start(ctx context.Context, id string) (string, error)
	Stop(ctx context.Context, id string) (string, error)
	Restart(ctx context.Context, id string) (string, error)
	Update(ctx context.Context, id string) (string, error)
	Remove(ctx context.Context, id string, deleteData bool) (string, error)
	Logs(ctx context.Context, id string, tail int) ([]string, error)
	Job(ctx context.Context, id string) (supervisor.JobResponse, error)
}

var _ SupervisorClient = (*appsup.Client)(nil)

func (a *AppService) baseCtx() context.Context {
	if a.BaseCtx != nil {
		return a.BaseCtx
	}
	return context.Background()
}

// WaitJobs is the shutdown call: it refuses new follow-ups and waits for
// the running ones (cancel BaseCtx first).
func (a *AppService) WaitJobs() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	a.followers.Wait()
}

// waitIdle waits for the running follow-ups without closing (tests).
func (a *AppService) waitIdle() { a.followers.Wait() }

// goFollower runs fn as a tracked background task, unless WaitJobs ran.
func (a *AppService) goFollower(fn func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	a.followers.Go(fn)
}

// clearOrphan deletes the installed-app records of catalogID when the
// supervisor answers and does not list the app (its container is gone, e.g.
// a remove job whose outcome was missed). It reports whether a record was
// deleted; any error or a still listed app keeps the records.
func (a *AppService) clearOrphan(ctx context.Context, catalogID string) bool {
	if a.Super == nil {
		return false
	}
	installed, err := a.Super.Installed(ctx)
	if err != nil {
		return false
	}
	for _, in := range installed {
		if in.CatalogID == catalogID {
			return false
		}
	}
	list, err := a.Store.List(ctx)
	if err != nil {
		return false
	}
	deleted := false
	for _, app := range list {
		if app.Kind == apps.KindInstalled && app.CatalogID == catalogID {
			if err := a.Store.DeleteInstalled(ctx, app.ID); err != nil {
				slog.Warn("api: delete orphan app failed", "catalog_id", catalogID, "err", err)
				continue
			}
			deleted = true
		}
	}
	if deleted {
		a.reload(ctx)
	}
	return deleted
}

// clearOrphanDetached is clearOrphan for a request handler: the client
// hanging up must not cut the deletion and reload short.
func (a *AppService) clearOrphanDetached(ctx context.Context, catalogID string) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), syncTimeout)
	defer cancel()
	return a.clearOrphan(ctx, catalogID)
}

// Sync reconciles the app records with the supervisor's installed apps and
// reloads the listeners. removedID, if set, names a catalog entry whose
// remove job succeeded: its record is deleted first (the only path that
// deletes installed records).
func (a *AppService) Sync(ctx context.Context, removedID string) error {
	if a.Super == nil {
		return appsup.ErrUnavailable
	}
	installed, err := a.Super.Installed(ctx)
	if err != nil {
		return err
	}
	catalog, err := a.Super.Catalog(ctx)
	if err != nil {
		return err
	}
	if removedID != "" {
		list, err := a.Store.List(ctx)
		if err != nil {
			return err
		}
		for _, app := range list {
			if app.Kind == apps.KindInstalled && app.CatalogID == removedID {
				if err := a.Store.DeleteInstalled(ctx, app.ID); err != nil {
					return err
				}
			}
		}
	}
	changed, err := a.Store.Reconcile(ctx, installed, catalog)
	if rerr := a.Manager.Reload(ctx); rerr != nil {
		slog.Error("api: apps reload failed", "err", rerr)
	}
	if changed || removedID != "" {
		a.announce()
	}
	return err
}

// SyncAtStart reconciles once when the supervisor is reachable; it never
// blocks on or fails because of an absent supervisor.
func (a *AppService) SyncAtStart(ctx context.Context) {
	if a.Super == nil {
		return
	}
	if av, ok := a.Super.(interface{ Available(context.Context) bool }); ok && !av.Available(ctx) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	if err := a.Sync(ctx, ""); err != nil {
		slog.Warn("api: apps reconcile at start failed", "err", err)
	}
}

// StartSync runs SyncAtStart in the background, bound to BaseCtx.
func (a *AppService) StartSync() {
	a.goFollower(func() { a.SyncAtStart(a.baseCtx()) })
}

// follow polls a started job until it ends (at most JobTimeout), then
// reconciles and reloads; for a successful remove job the app record goes.
func (a *AppService) follow(jobID, catalogID string, remove bool) {
	base := a.baseCtx()
	every, limit := a.PollInterval, a.JobTimeout
	if every <= 0 {
		every = defaultPollInterval
	}
	if limit <= 0 {
		limit = defaultJobTimeout
	}
	a.goFollower(func() {
		pollCtx, cancel := context.WithTimeout(base, limit)
		defer cancel()
		state, lost := "", false
		t := time.NewTicker(every)
		defer t.Stop()
	poll:
		for {
			j, err := a.Super.Job(pollCtx, jobID)
			switch {
			case err == nil && j.State != supervisor.JobRunning:
				state = j.State
				break poll
			case errors.Is(err, appsup.ErrNotFound):
				lost = true
				break poll // the supervisor forgot the job; look at the result anyway
			case err != nil:
				slog.Debug("api: job poll failed", "job", jobID, "err", err)
			}
			select {
			case <-pollCtx.Done():
				break poll
			case <-t.C:
			}
		}
		if base.Err() != nil {
			return
		}
		ctx, cancelSync := context.WithTimeout(base, syncTimeout)
		defer cancelSync()
		removed := ""
		if remove && lost {
			// The outcome is unknown: delete only if the supervisor no
			// longer lists the app.
			ctxOrphan, cancelOrphan := context.WithTimeout(base, syncTimeout)
			a.clearOrphan(ctxOrphan, catalogID)
			cancelOrphan()
		}
		if remove && state == supervisor.JobDone {
			removed = catalogID
		}
		if err := a.Sync(ctx, removed); err != nil {
			slog.Warn("api: apps reconcile after job failed", "job", jobID, "err", err)
		}
	})
}

// supervisorError maps a client error to the response.
func (s *server) supervisorError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, appsup.ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, CodeSupervisorUnavailable, "the app supervisor is not available")
	case errors.Is(err, appsup.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, appsup.ErrBusy):
		writeError(w, http.StatusConflict, CodeBusy, "another job for this app is running")
	case errors.Is(err, appsup.ErrAlreadyInstalled):
		writeError(w, http.StatusConflict, CodeAlreadyInstalled, "the app is already installed")
	case errors.Is(err, appsup.ErrNotInstalled):
		writeError(w, http.StatusConflict, CodeNotInstalled, "the app is not installed")
	default:
		slog.Error("api: supervisor call failed", "method", r.Method, "route", routePattern(r), "err", err)
		writeError(w, http.StatusBadGateway, CodeSupervisorError, "the app supervisor answered with an error")
	}
}

// superService returns the service and its supervisor client, or answers
// 404 (apps not wired) or 503 (no supervisor).
func (s *server) superService(w http.ResponseWriter, r *http.Request) (*AppService, bool) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return nil, false
	}
	if svc.Super == nil {
		s.supervisorError(w, r, appsup.ErrUnavailable)
		return nil, false
	}
	return svc, true
}

type catalogEntryView struct {
	ID          string                 `json:"id"`
	Name        string                 `json:"name"`
	Description supervisor.CatalogText `json:"description"`
	Icon        string                 `json:"icon"`
	Image       string                 `json:"image"`
	WebPort     int                    `json:"web_port"`
	MemoryMB    int                    `json:"memory_mb"`
}

func (s *server) adminSupervisor(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.superService(w, r)
	if !ok {
		return
	}
	st, err := svc.Super.Status(r.Context())
	if err != nil {
		s.supervisorError(w, r, err)
		return
	}
	cat, err := svc.Super.Catalog(r.Context())
	if err != nil {
		s.supervisorError(w, r, err)
		return
	}
	view := make([]catalogEntryView, 0, len(cat))
	for _, e := range cat {
		view = append(view, catalogEntryView{ID: e.ID, Name: e.Name, Description: e.Description, Icon: e.Icon,
			Image: e.Image, WebPort: e.WebPort, MemoryMB: e.MemoryMB})
	}
	writeJSON(w, http.StatusOK, struct {
		Available bool                      `json:"available"`
		Status    supervisor.StatusResponse `json:"status"`
		Catalog   []catalogEntryView        `json:"catalog"`
	}{true, st, view})
}

func (s *server) adminSupervisorApps(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.superService(w, r)
	if !ok {
		return
	}
	list, err := svc.Super.Installed(r.Context())
	if err != nil {
		s.supervisorError(w, r, err)
		return
	}
	if list == nil {
		list = []supervisor.Installed{}
	}
	writeJSON(w, http.StatusOK, struct {
		Apps []supervisor.Installed `json:"apps"`
	}{list})
}

// startedJob answers 202 {job_id}, audits the action and starts the
// follow-up of the job.
func (s *server) startedJob(w http.ResponseWriter, r *http.Request, svc *AppService, action, catalogID, jobID string, remove bool) {
	s.recordAdmin(r, action, "app", catalogID, "", map[string]any{"catalog_id": catalogID, "job_id": jobID})
	svc.follow(jobID, catalogID, remove)
	writeJSON(w, http.StatusAccepted, supervisor.JobRef{JobID: jobID})
}

func (s *server) adminSupervisorInstall(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.superService(w, r)
	if !ok {
		return
	}
	var req supervisor.InstallRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !catalogIDRe.MatchString(req.CatalogID) {
		invalidInput(w, "invalid catalog_id")
		return
	}
	jobID, err := svc.Super.Install(r.Context(), req.CatalogID)
	if err != nil {
		s.supervisorError(w, r, err)
		return
	}
	s.startedJob(w, r, svc, "app.install", req.CatalogID, jobID, false)
}

// catalogParam returns the validated {catalog_id}, or answers 400.
func catalogParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "catalog_id")
	if !catalogIDRe.MatchString(id) {
		invalidInput(w, "invalid catalog_id")
		return "", false
	}
	return id, true
}

// adminSupervisorOp serves start, stop, restart and update.
func (s *server) adminSupervisorOp(action string, call func(SupervisorClient, context.Context, string) (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := s.superService(w, r)
		if !ok {
			return
		}
		id, ok := catalogParam(w, r)
		if !ok {
			return
		}
		jobID, err := call(svc.Super, r.Context(), id)
		if err != nil {
			s.supervisorError(w, r, err)
			return
		}
		s.startedJob(w, r, svc, action, id, jobID, false)
	}
}

func (s *server) adminSupervisorRemove(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.superService(w, r)
	if !ok {
		return
	}
	id, ok := catalogParam(w, r)
	if !ok {
		return
	}
	del := false
	if v := r.URL.Query().Get("delete_data"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			invalidInput(w, "delete_data must be true or false")
			return
		}
		del = b
	}
	jobID, err := svc.Super.Remove(r.Context(), id, del)
	if errors.Is(err, appsup.ErrNotInstalled) && svc.clearOrphanDetached(r.Context(), id) {
		// Only the record was left: the container is gone.
		s.recordAdmin(r, "app.remove", "app", id, "", map[string]any{"catalog_id": id, "orphan": true})
		writeJSON(w, http.StatusOK, struct {
			Removed bool `json:"removed"`
		}{true})
		return
	}
	if err != nil {
		s.supervisorError(w, r, err)
		return
	}
	s.startedJob(w, r, svc, "app.remove", id, jobID, true)
}

func (s *server) adminSupervisorLogs(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.superService(w, r)
	if !ok {
		return
	}
	id, ok := catalogParam(w, r)
	if !ok {
		return
	}
	tail := defaultLogTail
	if v := r.URL.Query().Get("tail"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			invalidInput(w, "tail must be a number")
			return
		}
		tail = min(max(n, 1), maxLogTail)
	}
	lines, err := svc.Super.Logs(r.Context(), id, tail)
	if err != nil {
		s.supervisorError(w, r, err)
		return
	}
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, http.StatusOK, struct {
		Lines []string `json:"lines"`
	}{lines})
}

func (s *server) adminSupervisorJob(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.superService(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if !jobIDRe.MatchString(id) {
		notFound(w, r)
		return
	}
	j, err := svc.Super.Job(r.Context(), id)
	if err != nil {
		s.supervisorError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}
