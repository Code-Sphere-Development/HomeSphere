package api

import (
	"net/http"
	"time"

	"smarthome/internal/health"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

type healthProblemView struct {
	Kind         string         `json:"kind"`
	Severity     string         `json:"severity"`
	CapabilityID string         `json:"capability_id,omitempty"`
	DeviceID     string         `json:"device_id,omitempty"`
	AreaID       string         `json:"area_id,omitempty"`
	PluginID     string         `json:"plugin_id,omitempty"`
	Since        time.Time      `json:"since"`
	Detail       map[string]any `json:"detail"`
}

type healthPluginView struct {
	ID          string                `json:"id"`
	Name        plugins.LocalizedText `json:"name"`
	Enabled     bool                  `json:"enabled"`
	Status      string                `json:"status"`
	LastError   string                `json:"last_error"`
	Restarts24h int                   `json:"restarts_24h"`
	UpdatedAt   *time.Time            `json:"updated_at"`
}

type healthResourcesView struct {
	DiskFreeBytes  uint64 `json:"disk_free_bytes"`
	DiskTotalBytes uint64 `json:"disk_total_bytes"`
	MemoryBytes    uint64 `json:"memory_bytes"`
	DBBytes        int64  `json:"db_bytes"`
}

type healthAreaCount struct {
	AreaID  string `json:"area_id"` // "" for devices without area
	Devices int    `json:"devices"`
}

type healthPluginCount struct {
	PluginID string `json:"plugin_id"`
	Devices  int    `json:"devices"`
}

type healthDailyView struct {
	Day            string  `json:"day"`
	AvailableRatio float64 `json:"available_ratio"`
	Problems       int     `json:"problems"`
}

type healthFiguresView struct {
	AvailableRatio float64             `json:"available_ratio"`
	Capabilities   map[string]int      `json:"capabilities"`
	ByArea         []healthAreaCount   `json:"by_area"`   // most devices first, then area ID
	ByPlugin       []healthPluginCount `json:"by_plugin"` // most devices first, then plugin ID
	Daily          []healthDailyView   `json:"daily"`     // oldest first
}

type healthView struct {
	Status    string              `json:"status"`
	CheckedAt *time.Time          `json:"checked_at"`
	Problems  []healthProblemView `json:"problems"` // problem before warning, then oldest first
	// Administrators only.
	Plugins   []healthPluginView   `json:"plugins,omitempty"`
	Resources *healthResourcesView `json:"resources,omitempty"`
	Figures   *healthFiguresView   `json:"figures,omitempty"`
}

// healthViewer is how the request's actor sees the health state:
// signed-in administrators everything, everyone else (API tokens too) the
// device problems of capabilities they can see.
func (s *server) healthViewer(w http.ResponseWriter, r *http.Request) (health.Viewer, bool) {
	a := authFrom(r.Context())
	if a.actor.Kind == policy.ActorUser && a.user.IsAdmin {
		return health.Viewer{Admin: true}, true
	}
	list, ok := s.visibleDevices(w, r)
	if !ok {
		return health.Viewer{}, false
	}
	visible := map[string]bool{}
	for _, d := range list {
		if d.IsGroup {
			continue // groups are no problems of their own
		}
		for _, c := range d.Capabilities {
			visible[c.ID] = true
		}
	}
	return health.Viewer{Visible: func(id string) bool { return visible[id] }}, true
}

// getHealth: GET /health?area_id=&plugin_id=&kind= (see health.Service.Report).
func (s *server) getHealth(w http.ResponseWriter, r *http.Request) {
	if s.deps.Health == nil {
		notFound(w, r)
		return
	}
	v, ok := s.healthViewer(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	rep, err := s.deps.Health.Report(r.Context(), v, health.Filter{AreaID: q.Get("area_id"), PluginID: q.Get("plugin_id"), Kind: q.Get("kind")})
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := healthView{Status: rep.Status, Problems: make([]healthProblemView, 0, len(rep.Problems))}
	if !rep.CheckedAt.IsZero() {
		t := rep.CheckedAt
		out.CheckedAt = &t
	}
	for _, p := range rep.Problems {
		d := p.Detail
		if d == nil {
			d = map[string]any{}
		}
		out.Problems = append(out.Problems, healthProblemView{Kind: p.Kind, Severity: p.Severity, CapabilityID: p.CapabilityID,
			DeviceID: p.DeviceID, AreaID: p.AreaID, PluginID: p.PluginID, Since: p.Since, Detail: d})
	}
	if a := rep.Admin; a != nil {
		out.Plugins = make([]healthPluginView, 0, len(a.Plugins))
		for _, p := range a.Plugins { // the host's order: name, then ID
			v := healthPluginView{ID: p.ID, Name: p.Name, Enabled: p.Enabled, Status: p.Status, LastError: p.LastError, Restarts24h: p.Restarts24h}
			if !p.UpdatedAt.IsZero() {
				t := p.UpdatedAt
				v.UpdatedAt = &t
			}
			out.Plugins = append(out.Plugins, v)
		}
		out.Resources = &healthResourcesView{DiskFreeBytes: a.Resources.DiskFreeBytes, DiskTotalBytes: a.Resources.DiskTotalBytes,
			MemoryBytes: a.Resources.MemoryBytes, DBBytes: a.Resources.DBBytes}
		f := &healthFiguresView{AvailableRatio: a.Figures.AvailableRatio, Capabilities: map[string]int{},
			ByArea: []healthAreaCount{}, ByPlugin: []healthPluginCount{}, Daily: []healthDailyView{}}
		for k, n := range a.Figures.Capabilities {
			f.Capabilities[string(k)] = n
		}
		for _, c := range a.Figures.ByArea {
			f.ByArea = append(f.ByArea, healthAreaCount{AreaID: c.ID, Devices: c.Devices})
		}
		for _, c := range a.Figures.ByPlugin {
			f.ByPlugin = append(f.ByPlugin, healthPluginCount{PluginID: c.ID, Devices: c.Devices})
		}
		for _, d := range a.Figures.Daily {
			f.Daily = append(f.Daily, healthDailyView{Day: d.Day, AvailableRatio: d.AvailableRatio, Problems: d.Problems})
		}
		out.Figures = f
	}
	writeJSON(w, http.StatusOK, out)
}

// metrics: GET /metrics, Prometheus text format, only for API tokens whose
// scope allows metrics (sessions and other tokens: 403).
func (s *server) metrics(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	if a == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "authentication required")
		return
	}
	if a.actor.Kind != policy.ActorToken || a.actor.Scope == nil || !a.actor.Scope.Metrics {
		writeError(w, http.StatusForbidden, CodeForbidden, "an API token with the metrics scope is required")
		return
	}
	if s.deps.Metrics == nil {
		notFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.deps.Metrics.ServeHTTP(w, r)
}
