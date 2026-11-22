package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/audit"
	"smarthome/internal/identity"
)

type kioskDim struct {
	From string `json:"from"` // HH:MM, local time of the client
	To   string `json:"to"`
}

type clientView struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	UserAgent          string    `json:"user_agent"`
	FormFactorOverride *string   `json:"form_factor_override"`
	Theme              *string   `json:"theme"` // the client's own; null = inherits the user's
	Kiosk              bool      `json:"kiosk"`
	KioskIdleMinutes   int       `json:"kiosk_idle_minutes"`
	KioskDim           *kioskDim `json:"kiosk_dim"` // null = no dimming
	CreatedAt          time.Time `json:"created_at"`
	LastSeenAt         time.Time `json:"last_seen_at"`
	Revoked            bool      `json:"revoked"`
	Current            bool      `json:"current"`
}

func viewClient(c identity.Client, currentID string) clientView {
	v := clientView{ID: c.ID, Name: c.Name, UserAgent: c.UserAgent, CreatedAt: c.CreatedAt, LastSeenAt: c.LastSeenAt,
		Revoked: c.Revoked, Current: c.ID == currentID, Theme: optional(c.Theme),
		Kiosk: c.Kiosk, KioskIdleMinutes: c.KioskIdleMinutes}
	if !c.KioskDim.IsZero() {
		v.KioskDim = &kioskDim{From: c.KioskDim.From, To: c.KioskDim.To}
	}
	if c.FormFactorOverride != "" {
		ff := c.FormFactorOverride
		v.FormFactorOverride = &ff
	}
	return v
}

func currentClientID(a *authInfo) string {
	if a == nil || a.session == nil {
		return ""
	}
	return a.session.ClientID
}

// Handlers: clients.

type clientList struct {
	Clients []clientView `json:"clients"`
}

func (s *server) writeClients(w http.ResponseWriter, r *http.Request, userID, currentID string) {
	list, err := s.deps.Identity.ListClients(r.Context(), userID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := clientList{Clients: make([]clientView, 0, len(list))}
	for _, c := range list { // sorted last_seen_at DESC by identity
		out.Clients = append(out.Clients, viewClient(c, currentID))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) listMyClients(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	s.writeClients(w, r, a.user.ID, currentClientID(a))
}

// clientError answers an identity error of a client operation.
func clientError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, identity.ErrNotFound):
		notFound(w, r)
	case errors.Is(err, identity.ErrInvalidInput):
		invalidInput(w, "invalid client data")
	default:
		internalError(w, r, err)
	}
}

func (s *server) patchMyClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		Name               *string         `json:"name"`
		FormFactorOverride json.RawMessage `json:"form_factor_override"`
		Theme              json.RawMessage `json:"theme"`
		Kiosk              *bool           `json:"kiosk"`
		KioskIdleMinutes   *int            `json:"kiosk_idle_minutes"`
		KioskDim           json.RawMessage `json:"kiosk_dim"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	patch := identity.ClientPatch{Name: req.Name}
	if len(req.FormFactorOverride) > 0 {
		ff := ""
		if string(req.FormFactorOverride) != "null" {
			if err := json.Unmarshal(req.FormFactorOverride, &ff); err != nil || ff == "" {
				invalidInput(w, "invalid form_factor_override")
				return
			}
		}
		patch.FormFactorOverride = &ff
	}
	theme, ok := decodeTheme(req.Theme)
	if !ok {
		invalidInput(w, "invalid theme")
		return
	}
	patch.Theme = theme
	patch.Kiosk = req.Kiosk
	patch.KioskIdleMinutes = req.KioskIdleMinutes
	if len(req.KioskDim) > 0 { // null removes the window
		var d kioskDim
		if string(req.KioskDim) != "null" {
			if err := json.Unmarshal(req.KioskDim, &d); err != nil {
				invalidInput(w, "invalid kiosk_dim")
				return
			}
		}
		patch.KioskDim = &identity.KioskDim{From: d.From, To: d.To}
	}
	id := chi.URLParam(r, "id")
	if err := s.deps.Identity.UpdateClient(ctx, a.user.ID, id, patch); err != nil {
		clientError(w, r, err)
		return
	}
	c, err := s.deps.Identity.GetClient(ctx, id)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, viewClient(c, currentClientID(a)))
}

// revokeClient revokes a client of userID on behalf of a and records it.
func (s *server) revokeClient(w http.ResponseWriter, r *http.Request, a *authInfo, userID, clientID string) {
	ctx := r.Context()
	c, err := s.deps.Identity.GetClient(ctx, clientID)
	if err == nil && c.UserID != userID {
		err = identity.ErrNotFound
	}
	if err == nil {
		err = s.deps.Identity.RevokeClient(ctx, userID, clientID)
	}
	if err != nil {
		clientError(w, r, err)
		return
	}
	dropErr := s.dropPush(r, clientID)
	s.record(ctx, securityEntry(a.auditActor(), "client.revoke", "client", c.ID, c.Name,
		map[string]any{"user_id": userID, "ip": ClientIP(ctx)}, audit.ResultOK))
	if clientID == currentClientID(a) {
		clearSessionCookie(w, r)
	}
	if dropErr != nil {
		// Revoked, but its push subscriptions are left: the caller learns
		// it and may retry (delivery skips revoked clients meanwhile).
		internalError(w, r, dropErr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) revokeMyClient(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	s.revokeClient(w, r, a, a.user.ID, chi.URLParam(r, "id"))
}

func (s *server) copyClientSettings(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	err := s.deps.Identity.CopyClientSettings(r.Context(), a.user.ID, chi.URLParam(r, "id"), chi.URLParam(r, "target"))
	if err != nil {
		clientError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Handlers: admin.

func (s *server) adminListClients(w http.ResponseWriter, r *http.Request) {
	userID := chi.URLParam(r, "id")
	if _, err := s.deps.Identity.GetUser(r.Context(), userID); err != nil {
		clientError(w, r, err)
		return
	}
	s.writeClients(w, r, userID, currentClientID(authFrom(r.Context())))
}

func (s *server) adminRevokeClient(w http.ResponseWriter, r *http.Request) {
	s.revokeClient(w, r, authFrom(r.Context()), chi.URLParam(r, "id"), chi.URLParam(r, "clientID"))
}
