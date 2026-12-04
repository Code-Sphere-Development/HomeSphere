package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"smarthome/internal/dashboards"
	"smarthome/internal/dashboards/lovelace"
	"smarthome/internal/devices"
	"smarthome/internal/plugins"
)

// Import of Home Assistant dashboards. The HA bridge reads the Lovelace
// configuration (action list_dashboards, read-only); the core translates it
// (dashboards/lovelace), shows the report and, on request, creates a new
// dashboard. An existing dashboard is never changed.

const (
	haDashboardsAction = "list_dashboards"
	maxHADashboards    = 100
	codeHADashEmpty    = "ha_dashboard_empty"
	haImportSuffix     = " (Import)"
)

// haURLPathPattern limits the url_path of a HA dashboard ("" = the default one).
var haURLPathPattern = regexp.MustCompile(`^[A-Za-z0-9_.:@+-]{0,200}$`)

// haDashboard is a dashboard as list_dashboards returns it.
type haDashboard struct {
	URLPath string          `json:"url_path"`
	Title   string          `json:"title"`
	Mode    string          `json:"mode"`
	Default bool            `json:"default"`
	Config  json.RawMessage `json:"config"`
	Error   string          `json:"error"`
}

// haDashboardItem is a dashboard in the list.
type haDashboardItem struct {
	URLPath string `json:"url_path"`
	Title   string `json:"title"`
	Mode    string `json:"mode"`
	Default bool   `json:"default"`
	Error   string `json:"error"`
	Views   int    `json:"views"`
}

// haDashboardSource reads the dashboards of HA through the bridge (all, or
// the one with url_path *only). A non-empty reason says why there are none;
// notFound is set when the bridge does not know the url_path.
func (s *server) haDashboardSource(ctx context.Context, only *string) (list []haDashboard, reason string, notFound bool) {
	if reason := s.haReady(ctx); reason != "" {
		return nil, reason, false
	}
	var payload json.RawMessage
	if only != nil {
		payload, _ = json.Marshal(map[string]string{"url_path": *only})
	}
	res, err := s.deps.Plugins.Action(ctx, haPluginID, haDashboardsAction, payload)
	if err != nil {
		var pe *plugins.PluginError
		switch {
		case errors.Is(err, plugins.ErrNotFound) || errors.Is(err, plugins.ErrUnknownAction):
			return nil, haNoPlugin, false
		case errors.As(err, &pe) && pe.Code == "not_found":
			return nil, "", true
		}
		slog.Warn("api: ha import: list_dashboards failed", "err", err)
		return nil, haUnreachable, false
	}
	var out struct {
		Dashboards []haDashboard `json:"dashboards"`
	}
	if err := json.Unmarshal(res, &out); err != nil || len(out.Dashboards) > maxHADashboards {
		slog.Warn("api: ha import: unusable list_dashboards result", "err", err, "count", len(out.Dashboards))
		return nil, haUnreachable, false
	}
	return out.Dashboards, "", false
}

// haDashboardTitle is the name of a HA dashboard for the user.
func haDashboardTitle(d haDashboard) string {
	t := strings.TrimSpace(d.Title)
	if t == "" {
		var cfg struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(d.Config, &cfg) == nil {
			t = strings.TrimSpace(cfg.Title)
		}
	}
	if t == "" {
		t = d.URLPath
	}
	if t == "" {
		t = "Home Assistant"
	}
	return t
}

// adminListHADashboards lists the HA dashboards. available is false (with a
// reason) without a running bridge.
func (s *server) adminListHADashboards(w http.ResponseWriter, r *http.Request) {
	list, reason, _ := s.haDashboardSource(r.Context(), nil)
	if reason != "" {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": reason, "dashboards": []haDashboardItem{}})
		return
	}
	items := make([]haDashboardItem, 0, len(list))
	for _, d := range list {
		it := haDashboardItem{URLPath: d.URLPath, Title: haDashboardTitle(d), Mode: d.Mode, Default: d.Default, Error: d.Error}
		var cfg struct {
			Views []json.RawMessage `json:"views"`
		}
		if d.Error == "" && json.Unmarshal(d.Config, &cfg) == nil {
			it.Views = len(cfg.Views)
		}
		items = append(items, it)
	}
	// The default dashboard first, then by title, then url_path.
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Default != b.Default {
			return a.Default
		}
		if x, y := strings.ToLower(a.Title), strings.ToLower(b.Title); x != y {
			return x < y
		}
		return a.URLPath < b.URLPath
	})
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "reason": "", "dashboards": items})
}

// haDashResolver resolves HA entities and calendars to HomeSphere objects.
type haDashResolver struct {
	ctx     context.Context
	s       *server
	caps    map[string]*lovelace.Cap
	printer *string
	err     error
}

func (r *haDashResolver) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

func (r *haDashResolver) Entity(entityID string) (lovelace.Cap, bool) {
	if c, ok := r.caps[entityID]; ok {
		if c == nil {
			return lovelace.Cap{}, false
		}
		return *c, true
	}
	var out *lovelace.Cap
	reg := r.s.deps.Devices
	if id, err := reg.CapabilityBySource(r.ctx, haPluginID, entityID); err == nil {
		cp, err := reg.GetCapability(r.ctx, id)
		if err == nil {
			dev, derr := reg.GetDevice(r.ctx, cp.DeviceID)
			if derr != nil && !errors.Is(derr, devices.ErrNotFound) {
				r.fail(derr)
			}
			out = &lovelace.Cap{ID: cp.ID, Type: string(cp.Type), Name: cp.Name, DeviceID: cp.DeviceID,
				AreaID: dev.AreaID, Display: string(devices.EffectiveDisplayType(cp, dev.Category))}
		} else if !errors.Is(err, devices.ErrNotFound) {
			r.fail(err)
		}
	} else if !errors.Is(err, devices.ErrNotFound) {
		r.fail(err)
	}
	r.caps[entityID] = out
	if out == nil {
		return lovelace.Cap{}, false
	}
	return *out, true
}

func (r *haDashResolver) Calendar(entityID string) (string, bool) {
	if r.s.deps.Calendars == nil {
		return "", false
	}
	list, err := r.s.deps.Calendars.ListCalendars(r.ctx, "")
	if err != nil {
		r.fail(err)
		return "", false
	}
	for _, c := range list {
		if c.RemoteURL == entityID {
			return c.ID, true
		}
	}
	return "", false
}

// Printer finds a device with the keys of a 3D printer (state, progress, nozzle).
func (r *haDashResolver) Printer() (string, bool) {
	if r.printer == nil {
		id := ""
		list, err := r.s.deps.Devices.ListDevices(r.ctx)
		if err != nil {
			r.fail(err)
		}
		for _, d := range list {
			keys := map[string]bool{}
			for _, c := range d.Capabilities {
				keys[c.Key] = true
			}
			if keys["state"] && keys["progress"] && keys["nozzle"] {
				id = d.ID
				break
			}
		}
		r.printer = &id
	}
	return *r.printer, *r.printer != ""
}

// haDashPreview is a translated dashboard before it is created.
type haDashPreview struct {
	Title  string
	Result lovelace.Result
}

// haDashTranslate fetches one HA dashboard and translates it. The returned
// HTTP status is non-zero when the request is answered (error written).
func (s *server) haDashTranslate(w http.ResponseWriter, r *http.Request, urlPath string) (haDashPreview, bool) {
	ctx := r.Context()
	list, reason, notFoundErr := s.haDashboardSource(ctx, &urlPath)
	if reason != "" {
		writeError(w, http.StatusServiceUnavailable, codeHAUnavailable, "Home Assistant is not available: "+reason)
		return haDashPreview{}, false
	}
	var found *haDashboard
	for i := range list {
		if list[i].URLPath == urlPath {
			found = &list[i]
		}
	}
	if notFoundErr || found == nil {
		notFound(w, r)
		return haDashPreview{}, false
	}
	if found.Error != "" || len(found.Config) == 0 {
		writeError(w, http.StatusUnprocessableEntity, codeHAUntranslated, "this Home Assistant dashboard cannot be read ("+found.Error+")")
		return haDashPreview{}, false
	}
	title := haDashboardTitle(*found)
	res := &haDashResolver{ctx: ctx, s: s, caps: map[string]*lovelace.Cap{}}
	out, err := lovelace.Translate(found.Config, res, title)
	if res.err != nil {
		internalError(w, r, res.err)
		return haDashPreview{}, false
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, codeHAUntranslated, "this Home Assistant dashboard cannot be translated: "+err.Error())
		return haDashPreview{}, false
	}
	return haDashPreview{Title: title, Result: out}, true
}

// haStatusRank orders the report: what is not possible first.
var haStatusRank = map[lovelace.Status]int{lovelace.Impossible: 0, lovelace.Replaced: 1, lovelace.Adopted: 2}

func sortHAItems(items []lovelace.Item) []lovelace.Item {
	out := append([]lovelace.Item{}, items...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Status != b.Status {
			return haStatusRank[a.Status] < haStatusRank[b.Status]
		}
		if a.View != b.View {
			return a.View < b.View
		}
		if a.Card != b.Card {
			return a.Card < b.Card
		}
		return a.Path < b.Path
	})
	return out
}

func haCounts(items []lovelace.Item) map[string]int {
	c := map[string]int{"adopted": 0, "replaced": 0, "impossible": 0}
	for _, it := range items {
		c[string(it.Status)]++
	}
	return c
}

func countWidgets(l dashboards.LayoutV2) int {
	n := 0
	for _, t := range l.Tabs {
		n += len(t.Subheader)
		for _, s := range t.Sections {
			n += len(s.Widgets)
		}
	}
	return n
}

// readHAURLPath decodes the request body: {"url_path": "…"}.
func readHAURLPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxHAImportBody)
	var req struct {
		URLPath *string `json:"url_path"`
	}
	if !decodeJSON(w, r, &req) {
		return "", false
	}
	if req.URLPath == nil || !haURLPathPattern.MatchString(*req.URLPath) {
		invalidInput(w, "invalid url_path")
		return "", false
	}
	return *req.URLPath, true
}

// adminPreviewHADashboard translates one HA dashboard without storing
// anything: the layout (desktop) and the report.
func (s *server) adminPreviewHADashboard(w http.ResponseWriter, r *http.Request) {
	urlPath, ok := readHAURLPath(w, r)
	if !ok {
		return
	}
	p, ok := s.haDashTranslate(w, r, urlPath)
	if !ok {
		return
	}
	res := p.Result
	writeJSON(w, http.StatusOK, map[string]any{
		"title":   p.Title + haImportSuffix,
		"items":   sortHAItems(res.Items),
		"counts":  haCounts(res.Items),
		"widgets": countWidgets(res.Desktop),
		"tabs":    res.Tabs,
		"layout":  res.Desktop,
	})
}

// adminImportHADashboard creates a new dashboard "<HA title> (Import)" from
// a HA dashboard. The translation is made here from what the bridge reads
// now; an existing dashboard is never changed (the slug is made unique).
func (s *server) adminImportHADashboard(w http.ResponseWriter, r *http.Request) {
	urlPath, ok := readHAURLPath(w, r)
	if !ok {
		return
	}
	s.haImportMu.Lock()
	defer s.haImportMu.Unlock()
	p, ok := s.haDashTranslate(w, r, urlPath)
	if !ok {
		return
	}
	res := p.Result
	if countWidgets(res.Desktop) == 0 {
		writeError(w, http.StatusUnprocessableEntity, codeHADashEmpty, "nothing of this Home Assistant dashboard can be adopted")
		return
	}
	d, err := s.deps.Dashboards.CreateImported(r.Context(),
		dashboards.NewDashboard{Title: truncateRunes(p.Title, 100-len([]rune(haImportSuffix))) + haImportSuffix, ShowInSidebar: true},
		res.Layouts(), res.Tabs, dashboards.NewRegistryRefs(s.deps.Devices))
	if err != nil {
		s.dashboardError(w, r, err)
		return
	}
	counts := haCounts(res.Items)
	s.recordAdmin(r, "dashboard.import", "dashboard", d.ID, d.Title, map[string]any{
		"slug": d.Slug, "ha_url_path": urlPath, "origin": "ha_import",
		"adopted": counts["adopted"], "replaced": counts["replaced"], "impossible": counts["impossible"],
		"widgets": countWidgets(res.Desktop)})
	writeJSON(w, http.StatusCreated, map[string]any{
		"dashboard": viewDashboard(d),
		"items":     sortHAItems(res.Items),
		"counts":    counts,
	})
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
