package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	"smarthome/internal/audit"
	"smarthome/internal/identity"
)

// pinRe is the format of a PIN.
var pinRe = regexp.MustCompile(`^[0-9]{4,8}$`)

// Handlers: /me.

// meView is GET /me: the user, the current client (for sessions) and the
// colour scheme: Theme is the one in effect (client -> user -> auto),
// UserTheme the user's own setting (null = not set).
type meView struct {
	userView
	Theme     string  `json:"theme"`
	UserTheme *string `json:"user_theme"`
}

func (s *server) meView(ctx context.Context, a *authInfo, u identity.User) (meView, error) {
	v := meView{userView: viewUser(u)}
	clientTheme := ""
	if id := currentClientID(a); id != "" {
		c, err := s.deps.Identity.GetClient(ctx, id)
		if err != nil {
			return meView{}, err
		}
		cv := viewClient(c, id)
		v.Client = &cv
		clientTheme = c.Theme
	}
	v.Theme = identity.ResolveTheme(u.Theme, clientTheme)
	v.UserTheme = optional(u.Theme)
	return v, nil
}

// optional is s, or nil for "".
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// decodeTheme reads an optional, nullable theme field of a PATCH body: nil
// when absent, "" for null, else a valid theme; ok is false for anything
// else.
func decodeTheme(raw json.RawMessage) (theme *string, ok bool) {
	if len(raw) == 0 {
		return nil, true
	}
	t := ""
	if string(raw) != "null" {
		if err := json.Unmarshal(raw, &t); err != nil || !identity.ValidTheme(t) {
			return nil, false
		}
	}
	return &t, true
}

func (s *server) getMe(w http.ResponseWriter, r *http.Request) {
	a := authFrom(r.Context())
	v, err := s.meView(r.Context(), a, a.user)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *server) patchMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		DisplayName *string         `json:"display_name"`
		Email       *string         `json:"email"`
		Locale      *string         `json:"locale"`
		Theme       json.RawMessage `json:"theme"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	var name, locale string
	if req.DisplayName != nil {
		var ok bool
		if name, ok = checkName(*req.DisplayName, maxDisplayNameLen); !ok {
			invalidInput(w, "invalid display name")
			return
		}
	}
	if req.Locale != nil {
		if !identity.ValidLocale(*req.Locale) {
			invalidInput(w, "unsupported locale")
			return
		}
		locale = *req.Locale
	}
	if req.Email != nil {
		if _, err := identity.NormalizeEmail(*req.Email); err != nil {
			invalidInput(w, "invalid e-mail address")
			return
		}
	}
	theme, ok := decodeTheme(req.Theme)
	if !ok {
		invalidInput(w, "invalid theme")
		return
	}
	// Only the profile columns: the session's user snapshot may be stale.
	if err := s.deps.Identity.UpdateProfile(ctx, a.user.ID, name, locale, req.Email); err != nil {
		if errors.Is(err, identity.ErrDuplicateEmail) {
			writeError(w, http.StatusConflict, CodeEmailTaken, "e-mail address taken")
			return
		}
		internalError(w, r, err)
		return
	}
	if theme != nil {
		if err := s.deps.Identity.SetUserTheme(ctx, a.user.ID, *theme); err != nil {
			internalError(w, r, err)
			return
		}
	}
	u, err := s.deps.Identity.GetUser(ctx, a.user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	v, err := s.meView(ctx, a, u)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// putMeEmails replaces the caller's additional e-mail addresses with the
// given list (max identity.MaxExtraEmails). An address of another user
// (primary or additional) or the caller's own primary is 409 email_taken.
func (s *server) putMeEmails(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		Emails []string `json:"emails"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	list, err := s.deps.Identity.SetUserEmails(ctx, a.user.ID, req.Emails)
	switch {
	case errors.Is(err, identity.ErrInvalidInput):
		invalidInput(w, "invalid e-mail address list")
		return
	case errors.Is(err, identity.ErrDuplicateEmail):
		writeError(w, http.StatusConflict, CodeEmailTaken, "e-mail address taken")
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	s.recordUser(r, "user.emails", "user", a.user.ID, map[string]any{"emails": list})
	u, err := s.deps.Identity.GetUser(ctx, a.user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	v, err := s.meView(ctx, a, u)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// verifyPassword checks the caller's current password before a credential
// change; on failure it has written the response.
func (s *server) verifyPassword(w http.ResponseWriter, r *http.Request, a *authInfo, pw string) bool {
	if len(pw) > maxPasswordLen {
		invalidInput(w, "password too long")
		return false
	}
	ok, err := s.deps.Identity.CheckPassword(r.Context(), a.user.ID, pw)
	if err != nil {
		internalError(w, r, err)
		return false
	}
	if !ok {
		writeError(w, http.StatusForbidden, CodeInvalidCredentials, "current password is wrong")
		return false
	}
	return true
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if msg := s.checkNewPassword(ctx, req.New); msg != "" {
		invalidInput(w, msg)
		return
	}
	if !s.verifyPassword(w, r, a, req.Current) {
		return
	}
	if err := s.deps.Identity.SetPassword(ctx, a.user.ID, req.New); err != nil {
		internalError(w, r, err)
		return
	}
	// Whoever knew the old password is signed out everywhere else.
	if err := s.deps.Identity.DeleteOtherSessions(ctx, a.user.ID, a.token); err != nil {
		internalError(w, r, err)
		return
	}
	s.sandbox.DropUserSessions(a.user.ID, a.session.IDHash)
	s.record(ctx, securityEntry(a.auditActor(), "user.password_change", "user", a.user.ID, a.user.DisplayName,
		map[string]any{"ip": ClientIP(ctx)}, audit.ResultOK))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) changePIN(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		Password string `json:"password"`
		PIN      string `json:"pin"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !pinRe.MatchString(req.PIN) {
		invalidInput(w, "PIN must be 4 to 8 digits")
		return
	}
	if !s.verifyPassword(w, r, a, req.Password) {
		return
	}
	if err := s.deps.Identity.SetPIN(ctx, a.user.ID, req.PIN); err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "user.pin_change", "user", a.user.ID, a.user.DisplayName,
		map[string]any{"ip": ClientIP(ctx)}, audit.ResultOK))
	w.WriteHeader(http.StatusNoContent)
}
