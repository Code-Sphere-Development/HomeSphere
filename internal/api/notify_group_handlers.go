package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/notify"
)

// Recipient groups of notifications (Verwaltung › Benachrichtigungen):
// named sets of users and devices that automations can address, and the
// channels a notification can be restricted to. Admin only; audited.

// notifyGroupRoutes registers /admin/notify/groups and /admin/notify/channels.
func (s *server) notifyGroupRoutes(r chi.Router) {
	r.Get("/notify/channels", s.adminNotifyChannels)
	r.Get("/notify/groups", s.adminListNotifyGroups)
	r.Post("/notify/groups", s.adminCreateNotifyGroup)
	r.Put("/notify/groups/{id}", s.adminUpdateNotifyGroup)
	r.Delete("/notify/groups/{id}", s.adminDeleteNotifyGroup)
}

type notifyGroupInput struct {
	Name    string          `json:"name"`
	Members []notify.Member `json:"members"`
}

// adminNotifyChannels lists the channel names a notification can be
// restricted to (sorted; the center is always on and not listed).
func (s *server) adminNotifyChannels(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"channels": s.deps.Notify.ChannelNames()})
}

func (s *server) adminListNotifyGroups(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Notify.ListGroups(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	if list == nil {
		list = []notify.Group{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": list})
}

func (s *server) notifyGroupError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, notify.ErrGroupNotFound):
		notFound(w, r)
	case errors.Is(err, notify.ErrGroupName), errors.Is(err, notify.ErrInvalid):
		invalidInput(w, err.Error())
	default:
		internalError(w, r, err)
	}
}

func (s *server) adminCreateNotifyGroup(w http.ResponseWriter, r *http.Request) {
	var in notifyGroupInput
	if !decodeJSON(w, r, &in) {
		return
	}
	g, err := s.deps.Notify.CreateGroup(r.Context(), in.Name, in.Members)
	if err != nil {
		s.notifyGroupError(w, r, err)
		return
	}
	s.recordAdmin(r, "notify.group_create", "notify_group", g.ID, g.Name, map[string]any{"members": len(g.Members)})
	writeJSON(w, http.StatusCreated, g)
}

func (s *server) adminUpdateNotifyGroup(w http.ResponseWriter, r *http.Request) {
	var in notifyGroupInput
	if !decodeJSON(w, r, &in) {
		return
	}
	g, err := s.deps.Notify.UpdateGroup(r.Context(), chi.URLParam(r, "id"), in.Name, in.Members)
	if err != nil {
		s.notifyGroupError(w, r, err)
		return
	}
	s.recordAdmin(r, "notify.group_update", "notify_group", g.ID, g.Name, map[string]any{"members": len(g.Members)})
	writeJSON(w, http.StatusOK, g)
}

func (s *server) adminDeleteNotifyGroup(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	g, err := s.deps.Notify.GetGroup(r.Context(), id)
	if err == nil {
		err = s.deps.Notify.DeleteGroup(r.Context(), id)
	}
	if err != nil {
		s.notifyGroupError(w, r, err)
		return
	}
	s.recordAdmin(r, "notify.group_delete", "notify_group", g.ID, g.Name, nil)
	w.WriteHeader(http.StatusNoContent)
}
