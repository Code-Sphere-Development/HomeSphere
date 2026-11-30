package api

import (
	"errors"
	"net/http"

	"smarthome/internal/notify/alexa"
)

// Alexa ("Notify Me" skill): a user links their skill access code (checked
// with a test notification); it is never returned.

func (s *server) getMyAlexa(w http.ResponseWriter, r *http.Request) {
	at, err := s.deps.Alexa.LinkedAt(r.Context(), authFrom(r.Context()).user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"linked": at != nil, "linked_at": at})
}

func (s *server) linkMyAlexa(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AccessCode string `json:"access_code"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	at, err := s.deps.Alexa.Link(r.Context(), authFrom(r.Context()).user.ID, in.AccessCode)
	switch {
	case errors.Is(err, alexa.ErrInvalid):
		invalidInput(w, "the Notify Me skill did not accept the access code")
	case err != nil:
		writeError(w, http.StatusBadGateway, CodeSourceUnreachable, err.Error())
	default:
		writeJSON(w, http.StatusOK, map[string]any{"linked": true, "linked_at": at})
	}
}

func (s *server) unlinkMyAlexa(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Alexa.Unlink(r.Context(), authFrom(r.Context()).user.ID); err != nil {
		internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
