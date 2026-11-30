package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/notify/signal"
)

// Signal: an administrator sets the signal-cli-rest-api service; a user
// links their own number by a code that is sent to it through Signal.

// signalRoutes registers the endpoints below /me (sessions only).
func (s *server) signalRoutes(r chi.Router) {
	r.Get("/me/signal", s.getMySignal)
	// Sending codes costs messages: its own rate-limit bucket.
	r.With(s.rateLimitUser("signal")).Post("/me/signal", s.startMySignal)
	r.With(s.rateLimitUser("signal")).Post("/me/signal/confirm", s.confirmMySignal)
	r.Delete("/me/signal", s.unlinkMySignal)
}

// signalAdminRoutes registers the endpoints below /admin.
func (s *server) signalAdminRoutes(r chi.Router) {
	r.Get("/notify/signal", s.adminGetSignal)
	r.Put("/notify/signal", s.adminPutSignal)
	r.Delete("/notify/signal", s.adminDeleteSignal)
}

func (s *server) signalError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, signal.ErrNotConfigured):
		writeError(w, http.StatusConflict, CodeConflict, "signal is not configured")
	case errors.Is(err, signal.ErrInvalid), errors.Is(err, signal.ErrWrongCode), errors.Is(err, signal.ErrNoPending):
		invalidInput(w, err.Error())
	default:
		// The Signal service failed or is unreachable.
		writeError(w, http.StatusBadGateway, CodeSourceUnreachable, err.Error())
	}
}

func (s *server) getMySignal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, cerr := s.deps.Signal.GetConfig(ctx)
	l, err := s.deps.Signal.GetLink(ctx, authFrom(ctx).user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": cerr == nil, "link": l})
}

func (s *server) startMySignal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Number string `json:"number"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	expires, err := s.deps.Signal.StartLink(r.Context(), authFrom(r.Context()).user.ID, in.Number)
	if err != nil {
		s.signalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"expires_at": expires.UTC().Format(time.RFC3339)})
}

func (s *server) confirmMySignal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	l, err := s.deps.Signal.ConfirmLink(r.Context(), authFrom(r.Context()).user.ID, in.Code)
	if err != nil {
		s.signalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"link": l})
}

func (s *server) unlinkMySignal(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Signal.Unlink(r.Context(), authFrom(r.Context()).user.ID); err != nil {
		internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) adminGetSignal(w http.ResponseWriter, r *http.Request) {
	c, err := s.deps.Signal.GetConfig(r.Context())
	if errors.Is(err, signal.ErrNotConfigured) {
		writeJSON(w, http.StatusOK, map[string]any{"config": nil})
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": c})
}

func (s *server) adminPutSignal(w http.ResponseWriter, r *http.Request) {
	var in signal.Config
	if !decodeJSON(w, r, &in) {
		return
	}
	c, err := s.deps.Signal.SetConfig(r.Context(), in)
	if err != nil {
		s.signalError(w, r, err)
		return
	}
	s.recordAdmin(r, "notify.signal_set", "signal", "1", c.APIURL, map[string]any{"sender": c.Sender})
	writeJSON(w, http.StatusOK, map[string]any{"config": c})
}

func (s *server) adminDeleteSignal(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Signal.DeleteConfig(r.Context()); err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "notify.signal_delete", "signal", "1", "", nil)
	w.WriteHeader(http.StatusNoContent)
}
