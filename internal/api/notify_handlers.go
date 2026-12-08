package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/notify"
)

// Notifications (Spec TP4 §7): a user reads and acknowledges their own
// center entries and sets their quiet hours; never anybody else's.

// notifyRoutes registers the endpoints below /me (sessions only).
func (s *server) notifyRoutes(r chi.Router) {
	r.Get("/me/notifications", s.listMyNotifications)
	r.Post("/me/notifications/read-all", s.readAllMyNotifications)
	r.Post("/me/notifications/delete-read", s.deleteReadMyNotifications)
	r.Delete("/me/notifications/{id}", s.deleteMyNotification)
	r.Post("/me/notifications/{id}/read", s.readMyNotification)
	r.Post("/me/notifications/{id}/ack", s.ackMyNotification)
	r.Get("/me/notify-prefs", s.getNotifyPrefs)
	r.Put("/me/notify-prefs", s.putNotifyPrefs)
}

// listMyNotifications: newest first; limit (default 50, at most 200) and
// the cursor of the previous page's next_cursor.
func (s *server) listMyNotifications(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			invalidInput(w, "limit must be 1 to 200")
			return
		}
		limit = n
	}
	entries, next, unread, err := s.deps.Notify.List(r.Context(), authFrom(r.Context()).user.ID, limit, r.URL.Query().Get("cursor"))
	if errors.Is(err, notify.ErrBadCursor) {
		invalidInput(w, "invalid cursor")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": entries, "unread": unread, "next_cursor": next})
}

func (s *server) readMyNotification(w http.ResponseWriter, r *http.Request) {
	s.notifyAction(w, r, s.deps.Notify.MarkRead)
}

func (s *server) ackMyNotification(w http.ResponseWriter, r *http.Request) {
	s.notifyAction(w, r, s.deps.Notify.Ack)
}

// notifyAction applies fn to the user's own entry {id}; an entry of
// somebody else is as unknown as a missing one.
func (s *server) notifyAction(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, userID, id string) error) {
	err := fn(r.Context(), authFrom(r.Context()).user.ID, chi.URLParam(r, "id"))
	switch {
	case errors.Is(err, notify.ErrNotFound):
		notFound(w, r)
	case err != nil:
		internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// deleteMyNotification removes the user's own entry; an unacknowledged
// critical one answers 409 (acknowledge it first).
func (s *server) deleteMyNotification(w http.ResponseWriter, r *http.Request) {
	err := s.deps.Notify.Delete(r.Context(), authFrom(r.Context()).user.ID, chi.URLParam(r, "id"))
	switch {
	case errors.Is(err, notify.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, notify.ErrNotDeletable):
		writeError(w, http.StatusConflict, CodeConflict, "a critical notification must be acknowledged before it can be deleted")
	case err != nil:
		internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// deleteReadMyNotifications removes all read entries that are not pending
// acknowledgement and answers how many.
func (s *server) deleteReadMyNotifications(w http.ResponseWriter, r *http.Request) {
	n, err := s.deps.Notify.DeleteRead(r.Context(), authFrom(r.Context()).user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"deleted": n})
}

func (s *server) readAllMyNotifications(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Notify.MarkAllRead(r.Context(), authFrom(r.Context()).user.ID); err != nil {
		internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) getNotifyPrefs(w http.ResponseWriter, r *http.Request) {
	p, err := s.deps.Notify.Prefs(r.Context(), authFrom(r.Context()).user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// putNotifyPrefs sets the quiet hours: both "HH:MM" (local time of the
// home) and different, or both empty; it answers the stored settings.
func (s *server) putNotifyPrefs(w http.ResponseWriter, r *http.Request) {
	var p notify.Prefs
	if !decodeJSON(w, r, &p) {
		return
	}
	userID := authFrom(r.Context()).user.ID
	err := s.deps.Notify.SetPrefs(r.Context(), userID, p)
	switch {
	case errors.Is(err, notify.ErrInvalidPrefs):
		invalidInput(w, "quiet_from and quiet_to must both be HH:MM and differ, or both be empty")
	case err != nil:
		internalError(w, r, err)
	default:
		// What was stored (normalized), not what was sent.
		saved, err := s.deps.Notify.Prefs(r.Context(), userID)
		if err != nil {
			internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, saved)
	}
}
