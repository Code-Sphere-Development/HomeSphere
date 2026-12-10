package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/helpers"
	"smarthome/internal/policy"
)

// HelperService is what the API uses of the helpers service
// (*helpers.Service).
type HelperService interface {
	Modes(ctx context.Context) ([]helpers.Mode, error)
	Mode(ctx context.Context, id string) (helpers.Mode, error)
	CreateMode(ctx context.Context, name, kind string, options []string, initial any) (helpers.Mode, error)
	UpdateMode(ctx context.Context, id string, p helpers.ModePatch) (helpers.Mode, error)
	DeleteMode(ctx context.Context, id string) error
	Numbers(ctx context.Context) ([]helpers.Number, error)
	Number(ctx context.Context, id string) (helpers.Number, error)
	CreateNumber(ctx context.Context, in helpers.NumberInput) (helpers.Number, error)
	UpdateNumber(ctx context.Context, id string, p helpers.NumberPatch) (helpers.Number, error)
	DeleteNumber(ctx context.Context, id string) error
	Timers(ctx context.Context) ([]helpers.Timer, error)
	Timer(ctx context.Context, id string) (helpers.Timer, error)
	CreateTimer(ctx context.Context, name string, durationSeconds int) (helpers.Timer, error)
	UpdateTimer(ctx context.Context, id string, p helpers.TimerPatch) (helpers.Timer, error)
	DeleteTimer(ctx context.Context, id string) error
	StartTimer(ctx context.Context, id string, seconds int) (helpers.Timer, error)
	PauseTimer(ctx context.Context, id string) (helpers.Timer, error)
	CancelTimer(ctx context.Context, id string) (helpers.Timer, error)
	FinishTimer(ctx context.Context, id string) (helpers.Timer, error)
	Persons(ctx context.Context) ([]helpers.Person, error)
	Person(ctx context.Context, id string) (helpers.Person, error)
	CreatePerson(ctx context.Context, actor policy.Actor, in helpers.PersonInput) (helpers.Person, error)
	UserPresence(ctx context.Context, userID string) (helpers.Person, error)
	SetUserPresence(ctx context.Context, actor policy.Actor, userID string, patch helpers.UserPresencePatch) (helpers.Person, error)
	UpdatePerson(ctx context.Context, actor policy.Actor, id string, p helpers.PersonPatch) (helpers.Person, error)
	DeletePerson(ctx context.Context, id string) error
}

// helperRoutes registers the helper endpoints below /admin (requireAdmin is
// applied by the caller).
func (s *server) helperRoutes(r chi.Router) {
	r.Get("/modes", s.adminListModes)
	r.Post("/modes", s.adminCreateMode)
	r.Patch("/modes/{id}", s.adminPatchMode)
	r.Delete("/modes/{id}", s.adminDeleteMode)
	s.numberAndTimerRoutes(r)
	r.Get("/persons", s.adminListPersons)
	r.Post("/persons", s.adminCreatePerson) // no user: a household member of the tasks
	r.Get("/users/{id}/presence", s.adminGetUserPresence)
	r.Put("/users/{id}/presence", s.adminPutUserPresence)
	r.Patch("/persons/{id}", s.adminPatchPerson)
	r.Delete("/persons/{id}", s.adminDeletePerson)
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

func (s *server) adminListPersons(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Helpers.Persons(r.Context()) // sorted by name (service)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"persons": list})
}

func personDetails(p helpers.Person) map[string]any {
	return map[string]any{"user_id": p.UserID, "debounce_seconds": p.DebounceSeconds, "sources": p.Sources}
}

// adminGetUserPresence is the presence of a user: the sources (also the
// phones the core assigned itself, auto_sources) and the debounce time. A
// user without presence has the default debounce time and no sources.
func (s *server) adminGetUserPresence(w http.ResponseWriter, r *http.Request) {
	u, ok := s.userByID(w, r)
	if !ok {
		return
	}
	p, err := s.deps.Helpers.UserPresence(r.Context(), u.ID)
	if err != nil {
		helperError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// adminPutUserPresence sets the sources and the debounce time of a user's
// presence (created on first use; the phones are always part of it).
func (s *server) adminPutUserPresence(w http.ResponseWriter, r *http.Request) {
	u, ok := s.userByID(w, r)
	if !ok {
		return
	}
	var req struct {
		DebounceSeconds *int      `json:"debounce_seconds"`
		Sources         *[]string `json:"sources"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.DebounceSeconds == nil && req.Sources == nil {
		invalidInput(w, "nothing to change")
		return
	}
	p, err := s.deps.Helpers.SetUserPresence(r.Context(), authFrom(r.Context()).actor, u.ID,
		helpers.UserPresencePatch{Sources: req.Sources, DebounceSeconds: req.DebounceSeconds})
	if err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "user.presence", "user", u.ID, u.DisplayName, personDetails(p))
	writeJSON(w, http.StatusOK, p)
}

// presenceSourceView is a source of one's own presence (getMyPresence).
type presenceSourceView struct {
	CapabilityID string `json:"capability_id"`
	Name         string `json:"name"`
	Auto         bool   `json:"auto"`
}

// getMyPresence shows the signed-in user which devices count for their
// presence (read only; the administration assigns them) and the state.
func (s *server) getMyPresence(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.deps.Helpers.UserPresence(ctx, authFrom(ctx).user.ID)
	if err != nil {
		helperError(w, r, err)
		return
	}
	auto := map[string]bool{}
	for _, c := range p.AutoSources {
		auto[c] = true
	}
	out := struct {
		Configured      bool                 `json:"configured"`
		Present         bool                 `json:"present"`
		Uncertain       bool                 `json:"uncertain"`
		DebounceSeconds int                  `json:"debounce_seconds"`
		Sources         []presenceSourceView `json:"sources"`
	}{Configured: p.ID != "", Present: p.Present, Uncertain: p.Uncertain, DebounceSeconds: p.DebounceSeconds,
		Sources: make([]presenceSourceView, 0, len(p.Sources))}
	for _, c := range p.Sources {
		name := c
		if s.deps.Devices != nil {
			if cp, err := s.deps.Devices.GetCapability(ctx, c); err == nil {
				name = cp.Name
				if d, err := s.deps.Devices.GetDevice(ctx, cp.DeviceID); err == nil {
					name = d.Name + " / " + cp.Name
				}
			}
		}
		out.Sources = append(out.Sources, presenceSourceView{CapabilityID: c, Name: name, Auto: auto[c]})
	}
	sort.Slice(out.Sources, func(i, j int) bool { // by name, then ID
		a, b := out.Sources[i], out.Sources[j]
		if la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name); la != lb {
			return la < lb
		}
		return a.CapabilityID < b.CapabilityID
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *server) adminPatchPerson(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            *string   `json:"name"`
		UserID          *string   `json:"user_id"`
		DebounceSeconds *int      `json:"debounce_seconds"`
		Sources         *[]string `json:"sources"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == nil && req.UserID == nil && req.DebounceSeconds == nil && req.Sources == nil {
		invalidInput(w, "nothing to change")
		return
	}
	p, err := s.deps.Helpers.UpdatePerson(r.Context(), authFrom(r.Context()).actor, chi.URLParam(r, "id"),
		helpers.PersonPatch{Name: req.Name, UserID: req.UserID, DebounceSeconds: req.DebounceSeconds, Sources: req.Sources})
	if err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "person.update", "person", p.ID, p.Name, personDetails(p))
	writeJSON(w, http.StatusOK, p)
}

func (s *server) adminDeletePerson(w http.ResponseWriter, r *http.Request) {
	p, err := s.deps.Helpers.Person(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		helperError(w, r, err)
		return
	}
	if err := s.deps.Helpers.DeletePerson(r.Context(), p.ID); err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "person.delete", "person", p.ID, p.Name, nil)
	// (Tasks name users, not persons: nothing to announce there.)
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) adminCreatePerson(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            string   `json:"name"`
		UserID          string   `json:"user_id"`
		DebounceSeconds *int     `json:"debounce_seconds"`
		Sources         []string `json:"sources"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.deps.Helpers.CreatePerson(r.Context(), authFrom(r.Context()).actor,
		helpers.PersonInput{Name: req.Name, UserID: req.UserID, DebounceSeconds: req.DebounceSeconds, Sources: req.Sources})
	if err != nil {
		helperError(w, r, err)
		return
	}
	s.recordAdmin(r, "person.create", "person", p.ID, p.Name, personDetails(p))
	writeJSON(w, http.StatusCreated, p)
}
