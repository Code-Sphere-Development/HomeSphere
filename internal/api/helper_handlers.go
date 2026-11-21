package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/helpers"
)

// HelperService is what the API uses of the helpers service
// (*helpers.Service).
type HelperService interface {
	Modes(ctx context.Context) ([]helpers.Mode, error)
	Mode(ctx context.Context, id string) (helpers.Mode, error)
	CreateMode(ctx context.Context, name, kind string, options []string, initial any) (helpers.Mode, error)
	UpdateMode(ctx context.Context, id string, p helpers.ModePatch) (helpers.Mode, error)
	DeleteMode(ctx context.Context, id string) error
}

// helperRoutes registers the helper endpoints below /admin (requireAdmin is
// applied by the caller).
func (s *server) helperRoutes(r chi.Router) {
	r.Get("/modes", s.adminListModes)
	r.Post("/modes", s.adminCreateMode)
	r.Patch("/modes/{id}", s.adminPatchMode)
	r.Delete("/modes/{id}", s.adminDeleteMode)
}

func helperError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, helpers.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, helpers.ErrDuplicate):
		writeError(w, http.StatusConflict, CodeConflict, "name already used")
	case errors.Is(err, helpers.ErrInvalid):
		invalidInput(w, strings.TrimPrefix(err.Error(), helpers.ErrInvalid.Error()+": "))
	default:
		internalError(w, r, err)
	}
}

func (s *server) adminListModes(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Helpers.Modes(r.Context()) // sorted by name (service)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"modes": list})
}

func modeDetails(m helpers.Mode) map[string]any {
	d := map[string]any{"kind": m.Kind}
	if m.Kind == helpers.KindSelect {
		d["options"] = m.Options
		d["option"] = m.Option
	} else {
		d["on"] = m.On
	}
	return d
}

func (s *server) adminCreateMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    string   `json:"name"`
		Kind    string   `json:"kind"`
		Options []string `json:"options"`
		Initial any      `json:"initial"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	m, err := s.deps.Helpers.CreateMode(r.Context(), req.Name, req.Kind, req.Options, req.Initial)
	if err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "mode.create", "mode", m.ID, m.Name, modeDetails(m))
	writeJSON(w, http.StatusCreated, m)
}

func (s *server) adminPatchMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name    *string   `json:"name"`
		Options *[]string `json:"options"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.Options == nil {
		invalidInput(w, "nothing to change")
		return
	}
	m, err := s.deps.Helpers.UpdateMode(r.Context(), chi.URLParam(r, "id"), helpers.ModePatch{Name: req.Name, Options: req.Options})
	if err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "mode.update", "mode", m.ID, m.Name, modeDetails(m))
	writeJSON(w, http.StatusOK, m)
}

func (s *server) adminDeleteMode(w http.ResponseWriter, r *http.Request) {
	m, err := s.deps.Helpers.Mode(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		helperError(w, r, err)
		return
	}
	if err := s.deps.Helpers.DeleteMode(r.Context(), m.ID); err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "mode.delete", "mode", m.ID, m.Name, nil)
	w.WriteHeader(http.StatusNoContent)
}
