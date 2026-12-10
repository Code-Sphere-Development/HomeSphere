package api

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/helpers"
)

// Numbers and timers (helpers like the modes): administration of their
// definition. Their values are set and their timers run through the
// capabilities like any device (commands, automations).

func (s *server) numberAndTimerRoutes(r chi.Router) {
	r.Get("/numbers", s.adminListNumbers)
	r.Post("/numbers", s.adminCreateNumber)
	r.Patch("/numbers/{id}", s.adminPatchNumber)
	r.Delete("/numbers/{id}", s.adminDeleteNumber)
	r.Get("/timers", s.adminListTimers)
	r.Post("/timers", s.adminCreateTimer)
	r.Patch("/timers/{id}", s.adminPatchTimer)
	r.Delete("/timers/{id}", s.adminDeleteTimer)
	r.Post("/timers/{id}/start", s.adminControlTimer("start"))
	r.Post("/timers/{id}/pause", s.adminControlTimer("pause"))
	r.Post("/timers/{id}/cancel", s.adminControlTimer("cancel"))
	r.Post("/timers/{id}/finish", s.adminControlTimer("finish"))
}

func (s *server) adminListNumbers(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Helpers.Numbers(r.Context()) // sorted by name (service)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"numbers": list})
}

func numberDetails(n helpers.Number) map[string]any {
	return map[string]any{"min": n.Min, "max": n.Max, "step": n.Step, "unit": n.Unit, "value": n.Value}
}

func (s *server) adminCreateNumber(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string   `json:"name"`
		Min     *float64 `json:"min"`
		Max     *float64 `json:"max"`
		Step    float64  `json:"step"`
		Unit    string   `json:"unit"`
		Initial *float64 `json:"initial"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Min == nil || req.Max == nil {
		invalidInput(w, "min and max are required")
		return
	}
	n, err := s.deps.Helpers.CreateNumber(r.Context(), helpers.NumberInput{Name: req.Name, Min: *req.Min, Max: *req.Max,
		Step: req.Step, Unit: req.Unit, Value: req.Initial})
	if err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "number.create", "number", n.ID, n.Name, numberDetails(n))
	writeJSON(w, http.StatusCreated, n)
}

func (s *server) adminPatchNumber(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name *string  `json:"name"`
		Min  *float64 `json:"min"`
		Max  *float64 `json:"max"`
		Step *float64 `json:"step"`
		Unit *string  `json:"unit"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.Min == nil && req.Max == nil && req.Step == nil && req.Unit == nil {
		invalidInput(w, "nothing to change")
		return
	}
	n, err := s.deps.Helpers.UpdateNumber(r.Context(), chi.URLParam(r, "id"),
		helpers.NumberPatch{Name: req.Name, Min: req.Min, Max: req.Max, Step: req.Step, Unit: req.Unit})
	if err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "number.update", "number", n.ID, n.Name, numberDetails(n))
	writeJSON(w, http.StatusOK, n)
}

func (s *server) adminDeleteNumber(w http.ResponseWriter, r *http.Request) {
	n, err := s.deps.Helpers.Number(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		helperError(w, r, err)
		return
	}
	if err := s.deps.Helpers.DeleteNumber(r.Context(), n.ID); err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "number.delete", "number", n.ID, n.Name, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminListTimers(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Helpers.Timers(r.Context()) // sorted by name (service)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"timers": list})
}

func (s *server) adminCreateTimer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            string `json:"name"`
		DurationSeconds int    `json:"duration_seconds"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	t, err := s.deps.Helpers.CreateTimer(r.Context(), req.Name, req.DurationSeconds)
	if err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "timer.create", "timer", t.ID, t.Name, map[string]any{"duration_seconds": t.DurationSeconds})
	writeJSON(w, http.StatusCreated, t)
}

func (s *server) adminPatchTimer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            *string `json:"name"`
		DurationSeconds *int    `json:"duration_seconds"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.DurationSeconds == nil {
		invalidInput(w, "nothing to change")
		return
	}
	t, err := s.deps.Helpers.UpdateTimer(r.Context(), chi.URLParam(r, "id"), helpers.TimerPatch{Name: req.Name, DurationSeconds: req.DurationSeconds})
	if err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "timer.update", "timer", t.ID, t.Name, map[string]any{"duration_seconds": t.DurationSeconds})
	writeJSON(w, http.StatusOK, t)
}

func (s *server) adminDeleteTimer(w http.ResponseWriter, r *http.Request) {
	t, err := s.deps.Helpers.Timer(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		helperError(w, r, err)
		return
	}
	if err := s.deps.Helpers.DeleteTimer(r.Context(), t.ID); err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "timer.delete", "timer", t.ID, t.Name, nil)
	w.WriteHeader(http.StatusNoContent)
}

// adminControlTimer starts (optionally with duration_seconds for this run),
// pauses, cancels or finishes a timer.
func (s *server) adminControlTimer(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			DurationSeconds int `json:"duration_seconds"`
		}
		if action == "start" && r.ContentLength != 0 && !decodeJSON(w, r, &req) {
			return
		}
		id := chi.URLParam(r, "id")
		var t helpers.Timer
		var err error
		switch action {
		case "start":
			t, err = s.deps.Helpers.StartTimer(r.Context(), id, req.DurationSeconds)
		case "pause":
			t, err = s.deps.Helpers.PauseTimer(r.Context(), id)
		case "cancel":
			t, err = s.deps.Helpers.CancelTimer(r.Context(), id)
		default:
			t, err = s.deps.Helpers.FinishTimer(r.Context(), id)
		}
		if err != nil {
			helperError(w, r, err)
			return
		}
		s.recordAdmin(r, "timer."+action, "timer", t.ID, t.Name, map[string]any{"state": t.State})
		writeJSON(w, http.StatusOK, t)
	}
}
