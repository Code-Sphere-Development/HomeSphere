package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/apps"
	"smarthome/internal/dashboards"
	"smarthome/internal/events"
	"smarthome/internal/policy"
)

// CodeAppInstalled: an installed app is removed through the supervisor.
const CodeAppInstalled = "app_installed"

// AppService is what the app endpoints use of the apps package. Store,
// Auth and Manager are required, Checker is optional (status "unknown"
// without it).
type AppService struct {
	Store   *apps.Store
	Auth    *apps.Auth
	Manager *apps.Manager
	Checker *apps.Checker
	// Super is the supervisor client; nil answers the supervisor endpoints
	// like a missing socket (503).
	Super SupervisorClient
	// Bus, if set, gets events.KindAppsChanged after every change of the
	// app list or of an app's access, so open pages reload their navigation.
	Bus *events.Bus
	// BaseCtx is the lifetime of the job follow-ups (the app's, not a
	// request's); nil means context.Background(). PollInterval (default 1 s)
	// and JobTimeout (default 15 min) tune them.
	BaseCtx      context.Context
	PollInterval time.Duration
	JobTimeout   time.Duration

	// followers are the background syncs and job follow-ups; closed (set by
	// WaitJobs under mu) refuses new ones so Add never races with Wait.
	mu        sync.Mutex
	closed    bool
	followers sync.WaitGroup
}

// appsService returns the service, or answers 404 when apps are not wired.
func (s *server) appsService(w http.ResponseWriter, r *http.Request) (*AppService, bool) {
	if s.deps.AppService == nil || s.deps.Dashboards == nil {
		notFound(w, r)
		return nil, false
	}
	return s.deps.AppService, true
}

// status is the app's availability; an app whose port could not be bound
// is down, whatever its upstream answers.
func (a *AppService) status(id string) string {
	if a.Manager != nil && a.Manager.PortBusy(id) {
		return apps.StatusDown
	}
	if a.Checker == nil {
		return apps.StatusUnknown
	}
	return a.Checker.Status(id)
}

// appError maps a store error to a response.
func (s *server) appError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, apps.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, apps.ErrInvalid):
		// The store names the field after "apps: invalid: ".
		msg := "invalid"
		if f := strings.TrimPrefix(err.Error(), apps.ErrInvalid.Error()+": "); f != err.Error() {
			msg += ": " + f
		}
		invalidInput(w, msg)
	case errors.Is(err, apps.ErrInstalled):
		writeError(w, http.StatusConflict, CodeAppInstalled, "installed apps are removed through the supervisor")
	case errors.Is(err, apps.ErrConflict):
		writeError(w, http.StatusConflict, CodeConflict, "port or hostname already in use")
	default:
		internalError(w, r, err)
	}
}

// reloadApps applies a change to the app listeners and announces it. A
// failure is logged; the change itself succeeded.
func (s *server) reloadApps(ctx context.Context, svc *AppService) { svc.reload(ctx) }

// reload brings the listeners in line with the stored apps and announces
// the change. The change is stored already, so a client hanging up must
// not cancel it (context.WithoutCancel).
func (a *AppService) reload(ctx context.Context) {
	if err := a.Manager.Reload(context.WithoutCancel(ctx)); err != nil {
		slog.Error("api: apps reload failed", "err", err)
	}
	a.announce()
}

// announce publishes events.KindAppsChanged (when a Bus is set).
func (a *AppService) announce() {
	if a.Bus != nil {
		a.Bus.Publish(events.Event{Kind: events.KindAppsChanged})
	}
}

// Users.

type appItemView struct {
	ID       string `json:"id"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Icon     string `json:"icon"`
	OpenMode string `json:"open_mode"`
	Status   string `json:"status"`
}

func (s *server) listApps(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	sub := authFrom(ctx).actor.Subject
	list, err := svc.Store.List(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	var access map[string][]dashboards.AccessEntry
	if !sub.IsAdmin && !sub.Disabled {
		if access, err = s.deps.Dashboards.AccessAll(ctx, dashboards.KindApp); err != nil {
			internalError(w, r, err)
			return
		}
	}
	out := struct {
		Apps []appItemView `json:"apps"`
	}{Apps: make([]appItemView, 0, len(list))}
	for _, a := range list { // standard order
		if !appOpenable(sub, access[a.ID]) {
			continue
		}
		out.Apps = append(out.Apps, appItemView{ID: a.ID, Slug: a.Slug, Name: a.Name, Icon: a.Icon,
			OpenMode: a.OpenMode, Status: svc.status(a.ID)})
	}
	writeJSON(w, http.StatusOK, out)
}

// appOpenable decides from a preloaded access list, as CanOpen does.
func appOpenable(sub policy.Subject, list []dashboards.AccessEntry) bool {
	if sub.Disabled {
		return false
	}
	return sub.IsAdmin || dashboards.Decide(list, sub)
}

func (s *server) launchApp(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	var req struct {
		Next string `json:"next"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	info := authFrom(ctx)
	app, err := svc.Store.Get(ctx, chi.URLParam(r, "id"))
	if errors.Is(err, apps.ErrNotFound) || (err == nil && !s.deps.Dashboards.CanOpen(ctx, dashboards.KindApp, app.ID, info.actor.Subject)) {
		notFound(w, r) // the same answer for "no such app" and "not yours"
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	origin, err := svc.Manager.AppOrigin(app, r)
	if err != nil {
		invalidInput(w, "the app's address cannot be determined; check apps.platform_url")
		return
	}
	ticket := svc.Auth.IssueTicket(app.ID, info.token, info.user.ID)
	writeJSON(w, http.StatusOK, struct {
		URL string `json:"url"`
	}{origin + "/__smarthome/enter?ticket=" + url.QueryEscape(ticket) + "&next=" + url.QueryEscape(apps.SafeNext(req.Next))})
}

// Admins.

type adminAppView struct {
	ID            string    `json:"id"`
	Slug          string    `json:"slug"`
	Name          string    `json:"name"`
	Icon          string    `json:"icon"`
	Kind          string    `json:"kind"`
	UpstreamURL   string    `json:"upstream_url"`
	TLSSkipVerify bool      `json:"tls_skip_verify"`
	OpenMode      string    `json:"open_mode"`
	Port          int       `json:"port"`
	Hostname      string    `json:"hostname"`
	CatalogID     string    `json:"catalog_id"`
	Position      int       `json:"position"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	// Computed for the request.
	Origin   string `json:"origin"`
	PortBusy bool   `json:"port_busy"`
	Status   string `json:"status"`
}

func (s *server) viewAdminApp(svc *AppService, a apps.App, r *http.Request) adminAppView {
	origin, _ := svc.Manager.AppOrigin(a, r) // "" when not computable
	return adminAppView{ID: a.ID, Slug: a.Slug, Name: a.Name, Icon: a.Icon, Kind: a.Kind, UpstreamURL: a.UpstreamURL,
		TLSSkipVerify: a.TLSSkipVerify, OpenMode: a.OpenMode, Port: a.Port, Hostname: a.Hostname, CatalogID: a.CatalogID,
		Position: a.Position, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
		Origin: origin, PortBusy: svc.Manager.PortBusy(a.ID), Status: svc.status(a.ID)}
}

func (s *server) adminListApps(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	list, err := svc.Store.List(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	access, err := s.deps.Dashboards.AccessAll(ctx, dashboards.KindApp)
	if err != nil {
		internalError(w, r, err)
		return
	}
	type item struct {
		adminAppView
		Access []accessEntryView `json:"access"`
	}
	out := struct {
		Apps []item `json:"apps"`
	}{Apps: make([]item, 0, len(list))}
	for _, a := range list { // standard order
		out.Apps = append(out.Apps, item{s.viewAdminApp(svc, a, r), viewAccess(access[a.ID])})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) adminGetApp(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	a, err := svc.Store.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.appError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.viewAdminApp(svc, a, r))
}

func (s *server) adminCreateApp(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	var req struct {
		Name          string `json:"name"`
		Icon          string `json:"icon"`
		UpstreamURL   string `json:"upstream_url"`
		TLSSkipVerify bool   `json:"tls_skip_verify"`
		OpenMode      string `json:"open_mode"`
		Port          int    `json:"port"`
		Hostname      string `json:"hostname"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	a, err := svc.Store.Create(r.Context(), apps.NewApp{Name: req.Name, Icon: req.Icon, UpstreamURL: req.UpstreamURL,
		TLSSkipVerify: req.TLSSkipVerify, OpenMode: req.OpenMode, Port: req.Port, Hostname: req.Hostname})
	if err != nil {
		s.appError(w, r, err)
		return
	}
	s.recordAdmin(r, "app.create", "app", a.ID, "", map[string]any{"slug": a.Slug})
	s.reloadApps(r.Context(), svc)
	writeJSON(w, http.StatusCreated, s.viewAdminApp(svc, a, r))
}

func (s *server) adminPatchApp(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	var req struct {
		Name          *string `json:"name"`
		Icon          *string `json:"icon"`
		UpstreamURL   *string `json:"upstream_url"`
		TLSSkipVerify *bool   `json:"tls_skip_verify"`
		OpenMode      *string `json:"open_mode"`
		Port          *int    `json:"port"`
		Hostname      *string `json:"hostname"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	a, err := svc.Store.Update(r.Context(), chi.URLParam(r, "id"), apps.Patch{Name: req.Name, Icon: req.Icon,
		UpstreamURL: req.UpstreamURL, TLSSkipVerify: req.TLSSkipVerify, OpenMode: req.OpenMode, Port: req.Port, Hostname: req.Hostname})
	if err != nil {
		s.appError(w, r, err)
		return
	}
	s.recordAdmin(r, "app.update", "app", a.ID, "", map[string]any{"slug": a.Slug})
	s.reloadApps(r.Context(), svc)
	writeJSON(w, http.StatusOK, s.viewAdminApp(svc, a, r))
}

func (s *server) adminDeleteApp(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if err := svc.Store.Delete(r.Context(), id); err != nil {
		s.appError(w, r, err)
		return
	}
	s.recordAdmin(r, "app.delete", "app", id, "", nil)
	s.reloadApps(r.Context(), svc)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminGetAppAccess(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := svc.Store.Get(r.Context(), id); err != nil {
		s.appError(w, r, err)
		return
	}
	list, err := s.deps.Dashboards.Access(r.Context(), dashboards.KindApp, id)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Access []accessEntryView `json:"access"`
	}{viewAccess(list)})
}

func (s *server) adminPutAppAccess(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	var req []accessEntryView
	if !decodeJSON(w, r, &req) {
		return
	}
	id := chi.URLParam(r, "id")
	if _, err := svc.Store.Get(r.Context(), id); err != nil {
		s.appError(w, r, err)
		return
	}
	entries := make([]dashboards.AccessEntry, 0, len(req))
	for _, e := range req {
		entries = append(entries, dashboards.AccessEntry{UserID: e.UserID, RoleID: e.RoleID, Allowed: e.Allowed})
	}
	if err := s.deps.Dashboards.SetAccess(r.Context(), dashboards.KindApp, id, entries); err != nil {
		if errors.Is(err, dashboards.ErrInvalid) {
			invalidInput(w, "invalid access list")
			return
		}
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "app.access", "app", id, "", map[string]any{"access": viewAccess(entries)})
	svc.announce()
	writeJSON(w, http.StatusOK, struct {
		Access []accessEntryView `json:"access"`
	}{viewAccess(entries)})
}

func (s *server) adminPutAppOrder(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.appsService(w, r)
	if !ok {
		return
	}
	var req struct {
		IDs []string `json:"ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := svc.Store.SetOrder(r.Context(), req.IDs); err != nil {
		s.appError(w, r, err)
		return
	}
	s.recordAdmin(r, "app.order", "app", "", "", map[string]any{"ids": req.IDs})
	s.reloadApps(r.Context(), svc)
	w.WriteHeader(http.StatusNoContent)
}
