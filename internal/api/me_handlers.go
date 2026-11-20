package api

import (
	"context"
	"net/http"
	"regexp"

	"smarthome/internal/audit"
	"smarthome/internal/identity"
)

// pinRe is the format of a PIN.
var pinRe = regexp.MustCompile(`^[0-9]{4,8}$`)

// Handlers: /me.

func (s *server) meView(ctx context.Context, a *authInfo, u identity.User) (userView, error) {
	v := viewUser(u)
	if id := currentClientID(a); id != "" {
		c, err := s.deps.Identity.GetClient(ctx, id)
		if err != nil {
			return userView{}, err
		}
		cv := viewClient(c, id)
		v.Client = &cv
	}
	return v, nil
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
		DisplayName *string `json:"display_name"`
		Locale      *string `json:"locale"`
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
	// Only the profile columns: the session's user snapshot may be stale.
	if err := s.deps.Identity.UpdateProfile(ctx, a.user.ID, name, locale); err != nil {
		internalError(w, r, err)
		return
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
