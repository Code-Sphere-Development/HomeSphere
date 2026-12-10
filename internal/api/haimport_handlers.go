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

	"github.com/go-chi/chi/v5"

	"smarthome/internal/automations"
	"smarthome/internal/automations/haimport"
	"smarthome/internal/devices"
	"smarthome/internal/plugins"
)

// Home Assistant migration assistant (Spec TP4 §8). The HA bridge plugin
// reads the automations of Home Assistant (action list_automations, read-only);
// the core translates them (haimport) and creates disabled rules on request.
// Nothing here changes Home Assistant.

const (
	haPluginID         = "hass"
	haListAction       = "list_automations"
	maxHAAutomations   = 1000
	maxHAImportBody    = 1 << 10
	codeHAUntranslated = "ha_untranslatable"
	codeHAImported     = "ha_already_imported"
	codeHAUnavailable  = "ha_unavailable"
)

// haIDPattern limits the HA automation ID taken from the URL.
var haIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.:@+-]{1,200}$`)

// Reasons the assistant has no automations to show.
const (
	haNoPlugin    = "no_plugin"   // no hass plugin installed or enabled
	haNotRunning  = "not_running" // plugin enabled but not ready
	haUnreachable = "unreachable" // plugin ready but Home Assistant did not answer
)

// haImportRoutes registers the assistant's endpoints below /admin
// (requireAdmin is applied by the caller).
func (s *server) haImportRoutes(r chi.Router) {
	r.Get("/ha-import/automations", s.adminListHAAutomations)
	r.Post("/ha-import/automations/{haid}", s.adminImportHAAutomation)
	r.Get("/ha-import/dashboards", s.adminListHADashboards)
	r.Post("/ha-import/dashboards/preview", s.adminPreviewHADashboard)
	r.Post("/ha-import/dashboards", s.adminImportHADashboard)
}

// haAutomation is an automation as list_automations returns it.
type haAutomation struct {
	ID       string          `json:"id"`
	EntityID string          `json:"entity_id"`
	Alias    string          `json:"alias"`
	Enabled  bool            `json:"enabled"`
	Config   json.RawMessage `json:"config"`
	Error    string          `json:"error"`
}

// haItem is one automation in the list.
type haItem struct {
	ID             string         `json:"id"`
	EntityID       string         `json:"entity_id"`
	Alias          string         `json:"alias"`
	HAEnabled      bool           `json:"ha_enabled"`
	Status         string         `json:"status"`
	Gaps           []haimport.Gap `json:"gaps"`
	Suggestion     string         `json:"suggestion"`
	ImportedRuleID string         `json:"imported_rule_id"`

	rule automations.NewRule // what an import would create (Status != untranslatable)
}

// haSource reads the automations of Home Assistant through the bridge
// plugin. A non-empty reason says why there are none to show.
func (s *server) haSource(ctx context.Context, only string) (list []haAutomation, reason string) {
	if reason := s.haReady(ctx); reason != "" {
		return nil, reason
	}
	var payload json.RawMessage
	if only != "" {
		payload, _ = json.Marshal(map[string]string{"id": only})
	}
	res, err := s.deps.Plugins.Action(ctx, haPluginID, haListAction, payload)
	if err != nil {
		if errors.Is(err, plugins.ErrNotFound) || errors.Is(err, plugins.ErrUnknownAction) {
			return nil, haNoPlugin
		}
		slog.Warn("api: ha import: list_automations failed", "err", err)
		return nil, haUnreachable
	}
	var out struct {
		Automations []haAutomation `json:"automations"`
	}
	if err := json.Unmarshal(res, &out); err != nil || len(out.Automations) > maxHAAutomations {
		slog.Warn("api: ha import: unusable list_automations result", "err", err, "count", len(out.Automations))
		return nil, haUnreachable
	}
	return out.Automations, ""
}

// haReady says why the HA bridge cannot be asked now ("" if it can).
func (s *server) haReady(ctx context.Context) string {
	var found *plugins.PluginStatus
	for _, p := range s.deps.Plugins.List(ctx) {
		if p.ID == haPluginID {
			p := p
			found = &p
		}
	}
	switch {
	case found == nil:
		return haNoPlugin
	case !found.Enabled || found.Status != plugins.StatusReady:
		return haNotRunning
	}
	return ""
}

// haResolver resolves HA entities to capabilities through the bridge's
// external IDs; a lookup failure other than "not found" is kept in err.
type haResolver struct {
	ctx   context.Context
	reg   *devices.Registry
	cache map[string]*haimport.Cap
	err   error
	// rules maps the entity of an HA automation to the platform rule it
	// was imported as (for automation.turn_on/off and automation states).
	rules map[string]string
	// self is the entity of the automation being translated.
	self string
}

// SelfEntity implements haimport.SelfResolver.
func (r *haResolver) SelfEntity() string { return r.self }

// ResolveAutomation implements haimport.AutomationResolver.
func (r *haResolver) ResolveAutomation(entityID string) (string, bool) {
	id, ok := r.rules[entityID]
	return id, ok
}

func (r *haResolver) Resolve(entityID string) (haimport.Cap, bool) {
	if c, ok := r.cache[entityID]; ok {
		if c == nil {
			return haimport.Cap{}, false
		}
		return *c, true
	}
	id, err := r.reg.CapabilityBySource(r.ctx, haPluginID, entityID)
	var c *haimport.Cap
	switch {
	case errors.Is(err, devices.ErrNotFound):
	case err != nil:
		r.err = err
	default:
		cp, err := r.reg.GetCapability(r.ctx, id)
		switch {
		case errors.Is(err, devices.ErrNotFound):
		case err != nil:
			r.err = err
		default:
			c = &haimport.Cap{ID: cp.ID, Type: string(cp.Type), SecurityRelevant: cp.SecurityRelevant, RequirePIN: cp.RequirePIN}
		}
	}
	r.cache[entityID] = c
	if c == nil {
		return haimport.Cap{}, false
	}
	return *c, true
}

// haSourceGap is the gap of an automation the bridge could not read.
func haSourceGap(code string) haimport.Gap {
	return haimport.Gap{Code: "source_" + code, Severity: haimport.SeverityOmit}
}

// haTranslate translates the automations, validates each result like
// creating it would, and marks the ones already imported. Sorted by alias
// (case-insensitive), then HA ID, then entity.
func (s *server) haTranslate(ctx context.Context, list []haAutomation, owner string) ([]haItem, error) {
	rules, err := s.deps.Automations.List(ctx)
	if err != nil {
		return nil, err
	}
	imported := map[string]string{}
	for _, a := range rules {
		if a.Origin == automations.OriginHAImport {
			imported[a.OriginRef] = a.ID
		}
	}
	res := &haResolver{ctx: ctx, reg: s.deps.Devices, cache: map[string]*haimport.Cap{}, rules: map[string]string{}}
	for _, h := range list {
		if rule := imported[h.ID]; rule != "" && h.EntityID != "" {
			res.rules[h.EntityID] = rule
		}
	}
	items := make([]haItem, 0, len(list))
	for _, h := range list {
		it := haItem{ID: h.ID, EntityID: h.EntityID, Alias: strings.TrimSpace(h.Alias), HAEnabled: h.Enabled,
			Gaps: []haimport.Gap{}, ImportedRuleID: imported[h.ID]}
		var cfg struct {
			Alias string `json:"alias"`
		}
		if it.Alias == "" && json.Unmarshal(h.Config, &cfg) == nil {
			it.Alias = strings.TrimSpace(cfg.Alias)
		}
		if it.Alias == "" {
			it.Alias = h.EntityID
		}
		it.Status = haimport.StatusUntranslatable
		if h.Error != "" || len(h.Config) == 0 || h.ID == "" || !haIDPattern.MatchString(h.ID) {
			code := h.Error
			switch {
			case code != "":
			case h.ID != "" && !haIDPattern.MatchString(h.ID):
				// The import route would refuse this ID: never offer it.
				code = "bad_id"
			default:
				code = "unavailable"
			}
			it.Gaps = append(it.Gaps, haSourceGap(code))
			items = append(items, it)
			continue
		}
		res.self = h.EntityID
		a, gaps := haimport.Translate(h.Config, res)
		if res.err != nil {
			return nil, res.err
		}
		it.Gaps = append(it.Gaps, gaps...)
		it.Status = haimport.Status(a, gaps)
		// A loosened gap makes the item not importable (Translate already
		// returns no definition; checked here on its own).
		for _, g := range gaps {
			if g.Severity == haimport.SeverityLoosened {
				it.Status, a.Definition = haimport.StatusUntranslatable, nil
			}
		}
		if len(a.Definition) > 0 {
			nr := automations.NewRule{Name: a.Name, Description: a.Description, Kind: a.Kind, Enabled: false,
				OwnerUserID: owner, RunMode: a.RunMode, QueueLimit: a.QueueLimit, Override: &a.Override,
				Definition: a.Definition, Origin: automations.OriginHAImport, OriginRef: h.ID}
			if _, err := s.deps.Automations.Draft(ctx, nr); err != nil {
				var ve *automations.Error
				if !errors.As(err, &ve) {
					return nil, err
				}
				// The server validation is authoritative: no invalid rule.
				it.Status = haimport.StatusUntranslatable
				it.Gaps = append(it.Gaps, haimport.Gap{Path: ve.Path, Code: haimport.CodeValidation,
					Severity: haimport.SeverityOmit, Detail: ve.Code})
			} else {
				it.rule = nr
			}
		}
		if it.Status == haimport.StatusUntranslatable && haimport.HasNoActions(h.Config) {
			it.Suggestion = "mode"
		}
		items = append(items, it)
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := strings.ToLower(items[i].Alias), strings.ToLower(items[j].Alias)
		if a != b {
			return a < b
		}
		if items[i].ID != items[j].ID {
			return items[i].ID < items[j].ID
		}
		return items[i].EntityID < items[j].EntityID
	})
	return items, nil
}

// adminListHAAutomations lists the HA automations with their translation
// state. available is false (with a reason) without a running bridge.
func (s *server) adminListHAAutomations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, reason := s.haSource(ctx, "")
	if reason != "" {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": reason, "automations": []haItem{}})
		return
	}
	items, err := s.haTranslate(ctx, list, authFrom(ctx).user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "reason": "", "automations": items})
}

// adminImportHAAutomation creates a disabled rule from a HA automation,
// owned by the importing administrator. The translation is made here,
// from what the bridge reads now; the client sends nothing.
func (s *server) adminImportHAAutomation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, maxHAImportBody)
	haID := chi.URLParam(r, "haid")
	if !haIDPattern.MatchString(haID) {
		invalidInput(w, "invalid automation id")
		return
	}
	s.haImportMu.Lock()
	defer s.haImportMu.Unlock()
	list, reason := s.haSource(ctx, haID)
	if reason != "" {
		writeError(w, http.StatusServiceUnavailable, codeHAUnavailable, "Home Assistant is not available: "+reason)
		return
	}
	var found []haAutomation
	for _, h := range list {
		if h.ID == haID {
			found = append(found, h)
		}
	}
	if len(found) == 0 {
		notFound(w, r)
		return
	}
	user := authFrom(ctx).user.ID
	items, err := s.haTranslate(ctx, found, user)
	if err != nil {
		internalError(w, r, err)
		return
	}
	it := items[0]
	switch {
	case it.ImportedRuleID != "":
		writeError(w, http.StatusConflict, codeHAImported, "this Home Assistant automation was already imported")
		return
	case it.Status == haimport.StatusUntranslatable:
		writeError(w, http.StatusUnprocessableEntity, codeHAUntranslated, "this Home Assistant automation cannot be translated")
		return
	}
	a, err := s.deps.Automations.Create(ctx, it.rule)
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	details := automationDetails(a)
	details["origin"], details["ha_id"], details["translation"], details["gaps"] = a.Origin, a.OriginRef, it.Status, countGaps(it.Gaps)
	s.recordAdmin(r, "automation.import", "automation", a.ID, a.Name, details)
	s.reloadAutomation(ctx, a.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"automation": a, "status": it.Status, "gaps": it.Gaps})
}

// countGaps counts the gaps that left something out or loosened (not the notes).
func countGaps(gaps []haimport.Gap) int {
	n := 0
	for _, g := range gaps {
		if g.Severity != haimport.SeverityNote {
			n++
		}
	}
	return n
}
