package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/dashboards"
	"smarthome/internal/devices"
	"smarthome/internal/identity"
)

// Dashboards (Spec 7.13). Admins create, change and delete dashboards and
// set who may open them; users read what they may open and set their own
// navigation and start dashboard (sessions only, never tokens).

type dashboardView struct {
	ID            string    `json:"id"`
	Slug          string    `json:"slug"`
	Title         string    `json:"title"`
	Icon          string    `json:"icon"`
	NavIcon       *string   `json:"nav_icon"`
	ShowInSidebar bool      `json:"show_in_sidebar"`
	Position      int       `json:"position"`
	Template      *string   `json:"template"`
	CreatedAt     time.Time `json:"created_at"`
}

func viewDashboard(d dashboards.Dashboard) dashboardView {
	v := dashboardView{ID: d.ID, Slug: d.Slug, Title: d.Title, Icon: d.Icon, ShowInSidebar: d.ShowInSidebar,
		Position: d.Position, CreatedAt: d.CreatedAt}
	if d.NavIcon != "" {
		v.NavIcon = &d.NavIcon
	}
	if d.Template != "" {
		v.Template = &d.Template
	}
	return v
}

type accessEntryView struct {
	UserID  string `json:"user_id,omitempty"`
	RoleID  string `json:"role_id,omitempty"`
	Allowed bool   `json:"allowed"`
}

func viewAccess(list []dashboards.AccessEntry) []accessEntryView {
	out := make([]accessEntryView, 0, len(list))
	for _, e := range list {
		out = append(out, accessEntryView{UserID: e.UserID, RoleID: e.RoleID, Allowed: e.Allowed})
	}
	return out
}

func (s *server) dashboardError(w http.ResponseWriter, r *http.Request, err error) {
	var le *dashboards.LayoutError
	switch {
	case errors.As(err, &le):
		status := http.StatusBadRequest
		if le.Code == dashboards.CodeTooLarge {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, le.Code, le.Message)
	case errors.Is(err, dashboards.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, dashboards.ErrSlotMissing):
		writeError(w, http.StatusBadRequest, "slot_missing", err.Error())
	case errors.Is(err, dashboards.ErrSlotUnknown):
		writeError(w, http.StatusBadRequest, "slot_unknown", err.Error())
	case errors.Is(err, dashboards.ErrInvalidTemplate):
		writeError(w, http.StatusBadRequest, "invalid_template", err.Error())
	case errors.Is(err, dashboards.ErrNotConvertible):
		writeError(w, http.StatusBadRequest, "not_convertible", "the Aufgaben dashboard adapts to each viewer's rights and cannot be converted or exported")
	case errors.Is(err, dashboards.ErrInvalid):
		invalidInput(w, "invalid dashboard data")
	case errors.Is(err, dashboards.ErrLayoutConflict):
		writeError(w, http.StatusConflict, "layout_conflict", "the layout was changed meanwhile; reload it")
	case errors.Is(err, dashboards.ErrConflict):
		writeError(w, http.StatusConflict, CodeConflict, "slug or template already in use")
	default:
		internalError(w, r, err)
	}
}

// Users.

type navItemView struct {
	DashboardID string `json:"dashboard_id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Icon        string `json:"icon"`
	NavIcon     string `json:"nav_icon"`
	Visible     bool   `json:"visible"`
	Position    int    `json:"position"`
}

type navigationView struct {
	Items            []navItemView `json:"items"`
	StartDashboardID *string       `json:"start_dashboard_id"`
}

func viewNavigation(n dashboards.Navigation) navigationView {
	v := navigationView{Items: make([]navItemView, 0, len(n.Items))}
	for _, it := range n.Items {
		v.Items = append(v.Items, navItemView{DashboardID: it.DashboardID, Slug: it.Slug, Title: it.Title, Icon: it.Icon,
			NavIcon: it.NavIcon, Visible: it.Visible, Position: it.Position})
	}
	if n.StartDashboardID != "" {
		v.StartDashboardID = &n.StartDashboardID
	}
	return v
}

// listDashboards returns the dashboards the caller may open, in the order of
// their navigation (on the session's client, if any), hidden ones included.
func (s *server) listDashboards(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	// List first: a dashboard deleted before the navigation is read is then
	// skipped below instead of shown as an empty entry.
	all, err := s.deps.Dashboards.List(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	nav, err := s.deps.Dashboards.Navigation(ctx, a.actor.Subject, currentClientID(a))
	if err != nil {
		internalError(w, r, err)
		return
	}
	byID := make(map[string]dashboards.Dashboard, len(all))
	for _, d := range all {
		byID[d.ID] = d
	}
	type item struct {
		dashboardView
		Visible bool `json:"visible"`
	}
	out := struct {
		Dashboards []item `json:"dashboards"`
	}{Dashboards: make([]item, 0, len(nav.Items))}
	for _, it := range nav.Items {
		d, ok := byID[it.DashboardID]
		if !ok {
			continue // created after List
		}
		out.Dashboards = append(out.Dashboards, item{viewDashboard(d), it.Visible})
	}
	writeJSON(w, http.StatusOK, out)
}

// clientFormFactor is the form factor of the session's client if it is fixed.
func (s *server) clientFormFactor(r *http.Request) dashboards.FormFactor {
	a := authFrom(r.Context())
	if id := currentClientID(a); id != "" {
		if c, err := s.deps.Identity.GetClient(r.Context(), id); err == nil {
			if ff, ok := dashboards.ParseFormFactor(c.FormFactorOverride); ok {
				return ff
			}
		}
	}
	return dashboards.FFDesktop
}

// getDashboard returns a dashboard with its layout for ?form_factor=
// (default: the client's fixed form factor, else desktop). A dashboard the
// caller may not open does not exist (404).
func (s *server) getDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, err := s.deps.Dashboards.GetBySlug(ctx, chi.URLParam(r, "slug"))
	if err != nil && !errors.Is(err, dashboards.ErrNotFound) {
		internalError(w, r, err)
		return
	}
	if err != nil || !s.deps.Dashboards.CanOpen(ctx, dashboards.KindDashboard, d.ID, ActorFrom(ctx).Subject) {
		notFound(w, r)
		return
	}
	ff := s.clientFormFactor(r)
	if q := r.URL.Query().Get("form_factor"); q != "" {
		var ok bool
		if ff, ok = dashboards.ParseFormFactor(q); !ok {
			invalidInput(w, "invalid form_factor")
			return
		}
	}
	visible, ok := s.visibleDevices(w, r)
	if !ok {
		return
	}
	var allAreas []string
	// Admins edit what they read: keep every area. Never for a token with
	// target restrictions: area ids and titles outside its scope must not be
	// revealed.
	if actor := ActorFrom(ctx); actor.Subject.IsAdmin && (actor.Scope == nil || len(actor.Scope.Targets) == 0) {
		areas, err := s.deps.Devices.ListAreas(ctx)
		if err != nil {
			internalError(w, r, err)
			return
		}
		for _, a := range areas {
			allAreas = append(allAreas, a.ID)
		}
	}
	lists, err := s.dashboardTaskLists(ctx, d)
	if err != nil {
		internalError(w, r, err)
		return
	}
	view, err := s.deps.Dashboards.LayoutFor(ctx, d, visible, lists, ff, allAreas...)
	if err != nil {
		internalError(w, r, err)
		return
	}
	tabs, err := s.deps.Dashboards.Tabs(ctx, d.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	var from *string
	if view.InheritedFrom != "" {
		f := string(view.InheritedFrom)
		from = &f
	}
	writeJSON(w, http.StatusOK, struct {
		Dashboard     dashboardView       `json:"dashboard"`
		Tabs          []dashboards.Tab    `json:"tabs"`
		Layout        dashboards.LayoutV2 `json:"layout"`
		Revision      int                 `json:"revision"`
		InheritedFrom *string             `json:"inherited_from"`
	}{viewDashboard(d), tabs, view.Layout, view.Revision, from})
}

// ownClient checks a client_id of a request: "" is allowed (the user's own
// settings), else the client must be an active client of the user.
func (s *server) ownClient(w http.ResponseWriter, r *http.Request, clientID string) bool {
	if clientID == "" {
		return true
	}
	c, err := s.deps.Identity.GetClient(r.Context(), clientID)
	if err == nil && (c.UserID != authFrom(r.Context()).user.ID || c.Revoked) {
		err = identity.ErrNotFound
	}
	if err != nil {
		clientError(w, r, err)
		return false
	}
	return true
}

func (s *server) writeNavigation(w http.ResponseWriter, r *http.Request, clientID string) {
	a := authFrom(r.Context())
	nav, err := s.deps.Dashboards.Navigation(r.Context(), a.actor.Subject, clientID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewNavigation(nav))
}

// getNavigation resolves the navigation for ?client_id= (without it: the
// user's own settings only).
func (s *server) getNavigation(w http.ResponseWriter, r *http.Request) {
	clientID := r.URL.Query().Get("client_id")
	if !s.ownClient(w, r, clientID) {
		return
	}
	s.writeNavigation(w, r, clientID)
}

func (s *server) putNavigation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID *string `json:"client_id"`
		Items    []struct {
			DashboardID string `json:"dashboard_id"`
			Visible     *bool  `json:"visible"`
			Position    *int   `json:"position"`
		} `json:"items"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	clientID := ""
	if req.ClientID != nil {
		clientID = *req.ClientID
	}
	if !s.ownClient(w, r, clientID) {
		return
	}
	items := make([]dashboards.NavPref, 0, len(req.Items))
	for _, it := range req.Items {
		items = append(items, dashboards.NavPref{DashboardID: it.DashboardID, Visible: it.Visible, Position: it.Position})
	}
	if err := s.deps.Dashboards.SetNavPrefs(r.Context(), authFrom(r.Context()).actor.Subject, clientID, items); err != nil {
		s.dashboardError(w, r, err)
		return
	}
	s.writeNavigation(w, r, clientID)
}

func (s *server) putStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID    *string `json:"client_id"`
		DashboardID *string `json:"dashboard_id"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	clientID, dashID := "", ""
	if req.ClientID != nil {
		clientID = *req.ClientID
	}
	if req.DashboardID != nil {
		dashID = *req.DashboardID
	}
	if !s.ownClient(w, r, clientID) {
		return
	}
	if err := s.deps.Dashboards.SetStart(r.Context(), authFrom(r.Context()).actor.Subject, clientID, dashID); err != nil {
		s.dashboardError(w, r, err)
		return
	}
	s.writeNavigation(w, r, clientID)
}

// Admin.

// Template sources.
const (
	templateSourceBuiltin = "builtin"
	templateSourceMarket  = "market"
)

// templateView is a template. Built-in ones are translated by ID in the
// web UI; market ones bring their titles (de, en) and slots.
type templateView struct {
	ID        string            `json:"id"`
	Title     string            `json:"title"`
	Titles    map[string]string `json:"titles,omitempty"`
	Icon      string            `json:"icon"`
	Available bool              `json:"available"`
	Exists    bool              `json:"exists"`
	Source    string            `json:"source"`
	Slots     []dashboards.Slot `json:"slots,omitempty"`
}

// listDashboardTemplates offers every built-in template in specification
// order, deleted ones included, then the installed marketplace templates
// by German title. A market template can be applied any number of times
// (exists is always false).
func (s *server) listDashboardTemplates(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Dashboards.Templates(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	market := s.deps.Dashboards.MarketTemplates()
	out := struct {
		Templates []templateView `json:"templates"`
	}{Templates: make([]templateView, 0, len(list)+len(market))}
	for _, t := range list {
		out.Templates = append(out.Templates, templateView{ID: t.ID, Title: t.Title, Icon: t.Icon, Available: t.Available,
			Exists: t.Exists, Source: templateSourceBuiltin})
	}
	for _, t := range market {
		title := t.Title["de"]
		icon := t.Icon
		if icon == "" {
			icon = "mdi:view-dashboard"
		}
		out.Templates = append(out.Templates, templateView{ID: t.ID, Title: title, Titles: t.Title, Icon: icon, Available: true,
			Source: templateSourceMarket, Slots: t.Slots})
	}
	writeJSON(w, http.StatusOK, out)
}

// exportDashboardTemplate returns the desktop layout of a dashboard as a
// marketplace template file to download: every capability, device and
// area becomes a slot labelled with its current name.
func (s *server) exportDashboardTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, err := s.deps.Dashboards.Get(ctx, chi.URLParam(r, "id"))
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	visible, ok := s.visibleDevices(w, r)
	if !ok {
		return
	}
	var lookupErr error
	note := func(err error) {
		if err != nil && !errors.Is(err, devices.ErrNotFound) && lookupErr == nil {
			lookupErr = err
		}
	}
	caps := map[string]devices.Capability{}
	capability := func(id string) (devices.Capability, bool) {
		if c, ok := caps[id]; ok {
			return c, c.ID != ""
		}
		c, err := s.deps.Devices.GetCapability(ctx, id)
		note(err)
		if err != nil {
			c = devices.Capability{}
		}
		caps[id] = c
		return c, c.ID != ""
	}
	var areas map[string]string
	names := func(kind, id string) string {
		switch kind {
		case dashboards.SlotCapability:
			if c, ok := capability(id); ok {
				if c.Name != "" {
					return c.Name
				}
				return c.Key
			}
		case dashboards.SlotDevice:
			dev, err := s.deps.Devices.GetDevice(ctx, id)
			note(err)
			if err == nil {
				return dev.Name
			}
		case dashboards.SlotArea:
			if areas == nil {
				areas = map[string]string{}
				list, err := s.deps.Devices.ListAreas(ctx)
				note(err)
				for _, a := range list {
					areas[a.ID] = a.Name
				}
			}
			return areas[id]
		}
		return ""
	}
	capType := func(id string) string {
		c, _ := capability(id)
		return string(c.Type)
	}
	lists, err := s.dashboardTaskLists(ctx, d)
	if err != nil {
		internalError(w, r, err)
		return
	}
	t, err := s.deps.Dashboards.ExportTemplate(ctx, d, visible, lists, names, capType)
	if err == nil {
		err = lookupErr
	}
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	raw, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		internalError(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Disposition", `attachment; filename="`+d.Slug+`.json"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(raw, '\n'))
}

func (s *server) adminListDashboards(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := s.deps.Dashboards.List(ctx)
	if err != nil {
		internalError(w, r, err)
		return
	}
	type item struct {
		dashboardView
		Access []accessEntryView `json:"access"`
	}
	out := struct {
		Dashboards []item `json:"dashboards"`
	}{Dashboards: make([]item, 0, len(list))}
	access, err := s.deps.Dashboards.AccessAll(ctx, dashboards.KindDashboard)
	if err != nil {
		internalError(w, r, err)
		return
	}
	for _, d := range list { // standard order
		out.Dashboards = append(out.Dashboards, item{viewDashboard(d), viewAccess(access[d.ID])})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) adminCreateDashboard(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title         string            `json:"title"`
		Icon          string            `json:"icon"`
		NavIcon       string            `json:"nav_icon"`
		ShowInSidebar *bool             `json:"show_in_sidebar"`
		Position      int               `json:"position"`
		Slug          string            `json:"slug"`
		Template      string            `json:"template"`
		Slots         map[string]string `json:"slots"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	show := true
	if req.ShowInSidebar != nil {
		show = *req.ShowInSidebar
	}
	n := dashboards.NewDashboard{Title: req.Title, Icon: req.Icon, NavIcon: req.NavIcon,
		ShowInSidebar: show, Position: req.Position, Slug: req.Slug, Template: req.Template}
	var d dashboards.Dashboard
	var err error
	if _, builtin := dashboards.LookupTemplate(req.Template); req.Template != "" && !builtin {
		// A marketplace template: an own dashboard with the slots filled.
		d, err = s.deps.Dashboards.CreateFromTemplate(r.Context(), n, req.Slots, dashboards.NewRegistryRefs(s.deps.Devices), authFrom(r.Context()).user.Locale)
	} else if len(req.Slots) > 0 {
		err = fmt.Errorf("%w: only marketplace templates have slots", dashboards.ErrSlotUnknown)
	} else {
		d, err = s.deps.Dashboards.Create(r.Context(), n)
	}
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	details := map[string]any{"slug": d.Slug, "template": d.Template}
	if d.Template == "" && req.Template != "" {
		details["market_template"] = req.Template
	}
	s.recordAdmin(r, "dashboard.create", "dashboard", d.ID, d.Title, details)
	writeJSON(w, http.StatusCreated, viewDashboard(d))
}

func (s *server) adminPatchDashboard(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title         *string `json:"title"`
		Icon          *string `json:"icon"`
		NavIcon       *string `json:"nav_icon"`
		ShowInSidebar *bool   `json:"show_in_sidebar"`
		Position      *int    `json:"position"`
		Slug          *string `json:"slug"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	id := chi.URLParam(r, "id")
	before, err := s.deps.Dashboards.Get(r.Context(), id)
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	d, err := s.deps.Dashboards.Update(r.Context(), id, dashboards.Patch{Title: req.Title, Icon: req.Icon, NavIcon: req.NavIcon,
		ShowInSidebar: req.ShowInSidebar, Position: req.Position, Slug: req.Slug})
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	s.recordAdmin(r, "dashboard.update", "dashboard", d.ID, d.Title,
		map[string]any{"before": viewDashboard(before), "after": viewDashboard(d)})
	writeJSON(w, http.StatusOK, viewDashboard(d))
}

func (s *server) adminDeleteDashboard(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	d, err := s.deps.Dashboards.Get(r.Context(), id)
	if err == nil {
		err = s.deps.Dashboards.Delete(r.Context(), id)
	}
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	s.recordAdmin(r, "dashboard.delete", "dashboard", d.ID, d.Title, map[string]any{"slug": d.Slug, "template": d.Template})
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminPutDashboardAccess(w http.ResponseWriter, r *http.Request) {
	var req []accessEntryView
	if !decodeJSON(w, r, &req) {
		return
	}
	id := chi.URLParam(r, "id")
	d, err := s.deps.Dashboards.Get(r.Context(), id)
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	entries := make([]dashboards.AccessEntry, 0, len(req))
	for _, e := range req {
		entries = append(entries, dashboards.AccessEntry{UserID: e.UserID, RoleID: e.RoleID, Allowed: e.Allowed})
	}
	if err := s.deps.Dashboards.SetAccess(r.Context(), dashboards.KindDashboard, id, entries); err != nil {
		s.dashboardError(w, r, err)
		return
	}
	s.recordAdmin(r, "dashboard.access", "dashboard", d.ID, d.Title, map[string]any{"access": viewAccess(entries)})
	writeJSON(w, http.StatusOK, struct {
		Access []accessEntryView `json:"access"`
	}{viewAccess(entries)})
}

// layoutTarget reads {id} and {form_factor} of a layout route.
func (s *server) layoutTarget(w http.ResponseWriter, r *http.Request) (dashboards.Dashboard, dashboards.FormFactor, bool) {
	ff, ok := dashboards.ParseFormFactor(chi.URLParam(r, "form_factor"))
	if !ok {
		invalidInput(w, "invalid form_factor")
		return dashboards.Dashboard{}, "", false
	}
	d, err := s.deps.Dashboards.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.dashboardError(w, r, err)
		return dashboards.Dashboard{}, "", false
	}
	return d, ff, true
}

// adminPutDashboardLayout stores the layout of one form factor if the
// caller's revision is current (409 layout_conflict otherwise). It takes
// layout version 3 and, from older clients, version 2.
func (s *server) adminPutDashboardLayout(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision int             `json:"revision"`
		Layout   json.RawMessage `json:"layout"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	d, ff, ok := s.layoutTarget(w, r)
	if !ok {
		return
	}
	l, err := dashboards.DecodeLayout(req.Layout)
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	rev, err := s.deps.Dashboards.SetLayout(r.Context(), d.ID, ff, req.Revision, l, dashboards.NewRegistryRefs(s.deps.Devices))
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	sections, widgets := 0, 0
	for _, t := range l.Tabs {
		sections += len(t.Sections)
		widgets += len(t.Subheader)
		for _, sec := range t.Sections {
			widgets += len(sec.Widgets)
		}
	}
	s.recordAdmin(r, "dashboard.layout.put", "dashboard", d.ID, d.Title,
		map[string]any{"form_factor": ff, "revision": rev, "sections": sections, "widgets": widgets})
	writeJSON(w, http.StatusOK, struct {
		Revision int `json:"revision"`
	}{rev})
}

// adminPutDashboardTabs replaces the tabs of an own dashboard; content of
// removed tabs is pruned from the stored layouts (their revisions grow).
func (s *server) adminPutDashboardTabs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tabs []dashboards.Tab `json:"tabs"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	d, err := s.deps.Dashboards.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	if err := s.deps.Dashboards.SetTabs(r.Context(), d.ID, req.Tabs); err != nil {
		s.dashboardError(w, r, err)
		return
	}
	tabs, err := s.deps.Dashboards.Tabs(r.Context(), d.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	ids := make([]string, len(req.Tabs))
	for i, t := range req.Tabs {
		ids[i] = t.ID
	}
	s.recordAdmin(r, "dashboard.tabs.put", "dashboard", d.ID, d.Title, map[string]any{"tabs": ids})
	writeJSON(w, http.StatusOK, struct {
		Tabs []dashboards.Tab `json:"tabs"`
	}{tabs})
}

func (s *server) adminDeleteDashboardLayout(w http.ResponseWriter, r *http.Request) {
	d, ff, ok := s.layoutTarget(w, r)
	if !ok {
		return
	}
	if err := s.deps.Dashboards.DeleteLayout(r.Context(), d.ID, ff); err != nil {
		s.dashboardError(w, r, err)
		return
	}
	s.recordAdmin(r, "dashboard.layout.delete", "dashboard", d.ID, d.Title, map[string]any{"form_factor": ff})
	w.WriteHeader(http.StatusNoContent)
}

// adminConvertDashboard turns a standard dashboard into an own one.
func (s *server) adminConvertDashboard(w http.ResponseWriter, r *http.Request) {
	before, err := s.deps.Dashboards.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	visible, ok := s.visibleDevices(w, r)
	if !ok {
		return
	}
	lists, err := s.dashboardTaskLists(r.Context(), before)
	if err != nil {
		internalError(w, r, err)
		return
	}
	d, err := s.deps.Dashboards.Convert(r.Context(), before.ID, visible, lists)
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	s.recordAdmin(r, "dashboard.convert", "dashboard", d.ID, d.Title, map[string]any{"template": before.Template})
	writeJSON(w, http.StatusOK, viewDashboard(d))
}
