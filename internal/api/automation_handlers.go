package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/automations"
	"smarthome/internal/identity"
)

// Automations (Spec TP4 §5): administrators create, change, enable and
// delete rules and read their traces. Rules run as their owner.

const codeAutomationConflict = "automation_conflict"

// automationRoutes registers the automation endpoints below /admin
// (requireAdmin is applied by the caller).
func (s *server) automationRoutes(r chi.Router) {
	r.Get("/automations", s.adminListAutomations)
	r.Post("/automations", s.adminCreateAutomation)
	r.Get("/automations/{id}", s.adminGetAutomation)
	r.Patch("/automations/{id}", s.adminPatchAutomation)
	r.Delete("/automations/{id}", s.adminDeleteAutomation)
	r.Post("/automations/{id}/enable", s.adminEnableAutomation)
	r.Post("/automations/{id}/disable", s.adminDisableAutomation)
	r.Post("/automations/{id}/resume", s.adminResumeAutomation)
	r.Get("/automations/{id}/traces", s.adminListAutomationTraces)
	if s.deps.AutomationEngine != nil {
		r.Post("/automations/dry-run", s.adminDryRunDraft)
		r.Post("/automations/{id}/dry-run", s.adminDryRunAutomation)
	}
}

// AutomationEngine is what the API uses of *automations.Engine.
type AutomationEngine interface {
	Reload(ctx context.Context, id string) error
	DryRun(ctx context.Context, id string, trig *automations.TriggerInfo) (automations.Trace, error)
	DryRunRule(ctx context.Context, a automations.Automation, trig *automations.TriggerInfo) (automations.Trace, error)
	// LockedRules lists the rules a manual override currently holds off.
	LockedRules() map[string]bool
}

// reloadAutomation tells the engine about a stored change. The change is
// saved either way; a failed reload is logged (the engine reloads all
// rules on the next start).
func (s *server) reloadAutomation(ctx context.Context, id string) {
	if s.deps.AutomationEngine == nil {
		return
	}
	// The change is committed: finish the reload even if the client
	// went away.
	if err := s.deps.AutomationEngine.Reload(context.WithoutCancel(ctx), id); err != nil {
		slog.Error("api: reload automation", "automation", id, "err", err)
	}
}

// adminDryRunAutomation evaluates a rule against the current states with an
// optional simulated trigger and returns the trace of what would happen;
// nothing is sent or stored.
func (s *server) adminDryRunAutomation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Trigger *automations.TriggerInfo `json:"trigger"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	t, err := s.deps.AutomationEngine.DryRun(r.Context(), chi.URLParam(r, "id"), req.Trigger)
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// adminDryRunDraft is the dry run of a rule that is not saved (the editor's
// copy): the body holds the rule as for creating it, plus an optional
// simulated trigger. The rule is validated like on saving.
func (s *server) adminDryRunDraft(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string                   `json:"name"`
		Kind          string                   `json:"kind"`
		OwnerUserID   string                   `json:"owner_user_id"`
		RunMode       string                   `json:"run_mode"`
		QueueLimit    int                      `json:"queue_limit"`
		AllowSecurity bool                     `json:"allow_security"`
		Override      *automations.Override    `json:"override"`
		Definition    json.RawMessage          `json:"definition"`
		Trigger       *automations.TriggerInfo `json:"trigger"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	owner := req.OwnerUserID
	if owner == "" {
		owner = authFrom(r.Context()).user.ID
	} else if !s.checkOwner(w, r, owner) {
		return
	}
	a, err := s.deps.Automations.Draft(r.Context(), automations.NewRule{Name: req.Name, Kind: req.Kind,
		OwnerUserID: owner, RunMode: req.RunMode, QueueLimit: req.QueueLimit, AllowSecurity: req.AllowSecurity,
		Override: req.Override, Definition: req.Definition})
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	t, err := s.deps.AutomationEngine.DryRunRule(r.Context(), a, req.Trigger)
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *server) automationError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *automations.Error
	switch {
	case errors.As(err, &ve):
		msg := ve.Message
		if ve.Path != "" {
			msg = ve.Path + ": " + msg
		}
		writeError(w, http.StatusBadRequest, ve.Code, msg)
	case errors.Is(err, automations.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, automations.ErrRevisionConflict):
		writeError(w, http.StatusConflict, codeAutomationConflict, "the automation was changed meanwhile; reload it")
	case errors.Is(err, automations.ErrInvalidCursor):
		invalidInput(w, "invalid cursor")
	case errors.Is(err, automations.ErrInvalid):
		invalidInput(w, "invalid automation data")
	default:
		internalError(w, r, err)
	}
}

// checkOwner reports whether id is an existing user; it has written the
// 400 response if not.
func (s *server) checkOwner(w http.ResponseWriter, r *http.Request, id string) bool {
	if _, err := s.deps.Identity.GetUser(r.Context(), id); err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			invalidInput(w, "unknown owner_user_id")
		} else {
			internalError(w, r, err)
		}
		return false
	}
	return true
}

// automationDetails is the audit detail of a rule (never its definition,
// which may hold script sources).
func automationDetails(a automations.Automation) map[string]any {
	return map[string]any{"kind": a.Kind, "enabled": a.Enabled, "owner_user_id": a.OwnerUserID,
		"run_mode": a.RunMode, "allow_security": a.AllowSecurity, "revision": a.Revision}
}

// automationView is a rule with the default it was created as ("" for
// rules of administrators), so the UI can mark the built-in ones, and its
// status (Spec TP4 §9): the last run (null: none), its result, and whether
// a manual override holds it off.
type automationView struct {
	automations.Automation
	DefaultID  string     `json:"default_id"`
	LastRunAt  *time.Time `json:"last_run_at"`
	LastResult string     `json:"last_result"`
	Locked     bool       `json:"locked"`
}

// automationViews adds defaults and status to rules.
func (s *server) automationViews(ctx context.Context, list []automations.Automation) ([]automationView, error) {
	defaults, err := s.deps.Automations.DefaultRuleIDs(ctx)
	if err != nil {
		return nil, err
	}
	last, err := s.deps.Automations.LastRuns(ctx)
	if err != nil {
		return nil, err
	}
	var locked map[string]bool
	if s.deps.AutomationEngine != nil {
		locked = s.deps.AutomationEngine.LockedRules()
	}
	out := make([]automationView, len(list))
	for i, a := range list {
		v := automationView{Automation: a, DefaultID: defaults[a.ID], Locked: locked[a.ID]}
		if lr, ok := last[a.ID]; ok {
			at := lr.At
			v.LastRunAt, v.LastResult = &at, lr.Result
		}
		out[i] = v
	}
	return out, nil
}

func (s *server) adminListAutomations(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Automations.List(r.Context()) // sorted by name (service)
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	out, err := s.automationViews(r.Context(), list)
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"automations": out})
}

func (s *server) adminGetAutomation(w http.ResponseWriter, r *http.Request) {
	a, err := s.deps.Automations.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	out, err := s.automationViews(r.Context(), []automations.Automation{a})
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out[0])
}

func (s *server) adminCreateAutomation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string                `json:"name"`
		Description   string                `json:"description"`
		Kind          string                `json:"kind"`
		Enabled       bool                  `json:"enabled"`
		OwnerUserID   string                `json:"owner_user_id"`
		RunMode       string                `json:"run_mode"`
		QueueLimit    int                   `json:"queue_limit"`
		AllowSecurity bool                  `json:"allow_security"`
		Override      *automations.Override `json:"override"`
		Definition    json.RawMessage       `json:"definition"`
		Origin        string                `json:"origin"`
		OriginRef     string                `json:"origin_ref"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	owner := req.OwnerUserID
	if owner == "" {
		owner = authFrom(r.Context()).user.ID
	} else if !s.checkOwner(w, r, owner) {
		return
	}
	a, err := s.deps.Automations.Create(r.Context(), automations.NewRule{Name: req.Name, Description: req.Description,
		Kind: req.Kind, Enabled: req.Enabled, OwnerUserID: owner, RunMode: req.RunMode, QueueLimit: req.QueueLimit,
		AllowSecurity: req.AllowSecurity, Override: req.Override, Definition: req.Definition, Origin: req.Origin,
		OriginRef: req.OriginRef})
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	s.recordAdmin(r, "automation.create", "automation", a.ID, a.Name, automationDetails(a))
	s.reloadAutomation(r.Context(), a.ID)
	writeJSON(w, http.StatusCreated, a)
}

// adminPatchAutomation changes a rule if the revision the caller read is
// current (409 automation_conflict otherwise). Enabling goes through
// /enable and /disable.
func (s *server) adminPatchAutomation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Revision      *int                  `json:"revision"`
		Name          *string               `json:"name"`
		Description   *string               `json:"description"`
		OwnerUserID   *string               `json:"owner_user_id"`
		RunMode       *string               `json:"run_mode"`
		QueueLimit    *int                  `json:"queue_limit"`
		AllowSecurity *bool                 `json:"allow_security"`
		Override      *automations.Override `json:"override"`
		Definition    json.RawMessage       `json:"definition"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Revision == nil {
		invalidInput(w, "revision is required")
		return
	}
	if req.OwnerUserID != nil && !s.checkOwner(w, r, *req.OwnerUserID) {
		return
	}
	a, err := s.deps.Automations.Update(r.Context(), chi.URLParam(r, "id"), *req.Revision, automations.Patch{
		Name: req.Name, Description: req.Description, OwnerUserID: req.OwnerUserID, RunMode: req.RunMode,
		QueueLimit: req.QueueLimit, AllowSecurity: req.AllowSecurity, Override: req.Override, Definition: req.Definition})
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	s.recordAdmin(r, "automation.update", "automation", a.ID, a.Name, automationDetails(a))
	s.reloadAutomation(r.Context(), a.ID)
	writeJSON(w, http.StatusOK, a)
}

func (s *server) adminDeleteAutomation(w http.ResponseWriter, r *http.Request) {
	a, err := s.deps.Automations.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	if err := s.deps.Automations.Delete(r.Context(), a.ID); err != nil {
		s.automationError(w, r, err)
		return
	}
	s.recordAdmin(r, "automation.delete", "automation", a.ID, a.Name, nil)
	s.reloadAutomation(r.Context(), a.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminEnableAutomation(w http.ResponseWriter, r *http.Request) {
	s.setAutomationEnabled(w, r, true, "automation.enable")
}

func (s *server) adminDisableAutomation(w http.ResponseWriter, r *http.Request) {
	s.setAutomationEnabled(w, r, false, "automation.disable")
}

func (s *server) setAutomationEnabled(w http.ResponseWriter, r *http.Request, enabled bool, action string) {
	a, err := s.deps.Automations.SetEnabled(r.Context(), chi.URLParam(r, "id"), enabled)
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	s.recordAdmin(r, action, "automation", a.ID, a.Name, nil)
	s.reloadAutomation(r.Context(), a.ID)
	writeJSON(w, http.StatusOK, a)
}

// adminResumeAutomation resumes a rule the engine paused (flapping); a rule
// that is not paused is returned unchanged.
func (s *server) adminResumeAutomation(w http.ResponseWriter, r *http.Request) {
	a, err := s.deps.Automations.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	if a.PausedReason == "" {
		writeJSON(w, http.StatusOK, a)
		return
	}
	if a, err = s.deps.Automations.SetPaused(r.Context(), a.ID, "", ""); err != nil {
		s.automationError(w, r, err)
		return
	}
	s.recordAdmin(r, "automation.resume", "automation", a.ID, a.Name, nil)
	s.reloadAutomation(r.Context(), a.ID)
	writeJSON(w, http.StatusOK, a)
}

// adminListAutomationTraces lists the runs of a rule newest first, paged by
// limit (1–200, default 50) and cursor.
func (s *server) adminListAutomationTraces(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > automations.MaxTraceLimit {
			invalidInput(w, "limit must be between 1 and "+strconv.Itoa(automations.MaxTraceLimit))
			return
		}
		limit = n
	}
	list, next, err := s.deps.Automations.Traces(r.Context(), chi.URLParam(r, "id"), limit, q.Get("cursor"))
	if err != nil {
		s.automationError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traces": list, "next_cursor": next})
}
