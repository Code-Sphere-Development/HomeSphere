package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/mobile"
	"smarthome/internal/notify/apns"
)

// App push (APNs): an administrator sets the instance's APNs key; the key is
// write-only (never returned, never audited). The apps report their push
// token with the device token, see mobilePutPush.

// apnsAdminRoutes registers the endpoints below /admin.
func (s *server) apnsAdminRoutes(r chi.Router) {
	r.Get("/notify/app", s.adminGetApns)
	r.Put("/notify/app", s.adminPutApns)
	r.Delete("/notify/app", s.adminDeleteApns)
}

func (s *server) adminApnsStatus() map[string]any {
	st := s.deps.Apns.Status()
	return map[string]any{"configured": st.Configured, "key_id": st.KeyID, "team_id": st.TeamID, "topic": st.Topic, "invalid": st.Invalid}
}

func (s *server) adminGetApns(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.adminApnsStatus())
}

// adminPutApns sets key (PEM of the .p8 file; empty keeps the stored one),
// key ID, team ID and bundle ID.
func (s *server) adminPutApns(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key    string `json:"key"`
		KeyID  string `json:"key_id"`
		TeamID string `json:"team_id"`
		Topic  string `json:"topic"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	err := s.deps.Apns.Configure(r.Context(), apns.Input{KeyPEM: req.Key, KeyID: req.KeyID, TeamID: req.TeamID, Topic: req.Topic})
	switch {
	case errors.Is(err, apns.ErrInvalidKey):
		invalidInput(w, "key must be the content of an APNs .p8 file (PEM, EC P-256)")
	case errors.Is(err, apns.ErrInvalid):
		invalidInput(w, "key_id and team_id must be 10 characters (A-Z, 0-9), topic a bundle ID")
	case err != nil:
		internalError(w, r, err)
	default:
		s.recordAdmin(r, "notify.app_push_set", "setting", "notify.app", "", map[string]any{"key_id": strings.TrimSpace(req.KeyID)})
		writeJSON(w, http.StatusOK, s.adminApnsStatus())
	}
}

func (s *server) adminDeleteApns(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Apns.Clear(r.Context()); err != nil {
		internalError(w, r, err)
		return
	}
	s.recordAdmin(r, "notify.app_push_cleared", "setting", "notify.app", "", nil)
	w.WriteHeader(http.StatusNoContent)
}

// mobilePutPush stores the device's push token (device token auth).
func (s *server) mobilePutPush(w http.ResponseWriter, r *http.Request) {
	d := mobileDeviceFrom(r.Context())
	var req struct {
		Token       string `json:"token"`
		Environment string `json:"environment"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	switch err := s.deps.Mobile.SetPush(r.Context(), d.ID, req.Token, req.Environment); {
	case errors.Is(err, mobile.ErrInvalid):
		invalidInput(w, strings.TrimPrefix(err.Error(), mobile.ErrInvalid.Error()+": "))
	case errors.Is(err, mobile.ErrNotFound):
		writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "invalid device token")
	case err != nil:
		internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// mobileDeletePush clears the device's push token.
func (s *server) mobileDeletePush(w http.ResponseWriter, r *http.Request) {
	d := mobileDeviceFrom(r.Context())
	switch err := s.deps.Mobile.ClearPush(r.Context(), d.ID); {
	case errors.Is(err, mobile.ErrNotFound):
		writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "invalid device token")
	case err != nil:
		internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
