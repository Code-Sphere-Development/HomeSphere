package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/audit"
	"smarthome/internal/identity"
)

// Cookies.
const (
	sessionCookie = "sh_session"
	clientCookie  = "sh_client"

	clientCookieMaxAge = 400 * 24 * time.Hour
)

// Input limits.
const (
	maxUsernameLen    = 64
	maxDisplayNameLen = 100
	maxPasswordLen    = 1024
)

var (
	locales = map[string]bool{"de": true, "en": true}
	pinRe   = regexp.MustCompile(`^[0-9]{4,8}$`)
)

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, lifetime time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", MaxAge: int(lifetime.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: requestIsHTTPS(r)})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: requestIsHTTPS(r)})
}

func setClientCookie(w http.ResponseWriter, r *http.Request, clientID string) {
	http.SetCookie(w, &http.Cookie{Name: clientCookie, Value: clientID, Path: "/", MaxAge: int(clientCookieMaxAge.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: requestIsHTTPS(r)})
}

func (s *server) sessionLifetime(ctx context.Context) time.Duration {
	d, err := s.deps.Settings.GetDuration(ctx, identity.SettingSessionLifetime)
	if err != nil || d <= 0 {
		if err != nil {
			slog.Warn("api: session lifetime unreadable, using default", "err", err)
		}
		return identity.DefaultSessionLifetime
	}
	return d
}

func (s *server) passwordMinLength(ctx context.Context) int {
	n, err := s.deps.Settings.GetInt(ctx, identity.SettingPasswordMinLength)
	if err != nil || n < 1 {
		if err != nil {
			slog.Warn("api: password minimum unreadable, using default", "err", err)
		}
		return identity.DefaultPasswordMinLength
	}
	return n
}

// checkNewPassword returns a message if pw is not acceptable.
func (s *server) checkNewPassword(ctx context.Context, pw string) string {
	n := utf8.RuneCountInString(pw)
	if n < s.passwordMinLength(ctx) {
		return "password too short"
	}
	if len(pw) > maxPasswordLen {
		return "password too long"
	}
	return ""
}

// checkName trims a username or display name and checks its length.
func checkName(v string, max int) (string, bool) {
	v = strings.TrimSpace(v)
	return v, v != "" && utf8.RuneCountInString(v) <= max
}

// Views.

type userView struct {
	ID          string      `json:"id"`
	Username    string      `json:"username"`
	DisplayName string      `json:"display_name"`
	Kind        string      `json:"kind"`
	Locale      string      `json:"locale"`
	IsAdmin     bool        `json:"is_admin"`
	RoleIDs     []string    `json:"role_ids"`
	Client      *clientView `json:"client,omitempty"`
}

func viewUser(u identity.User) userView {
	roles := u.RoleIDs
	if roles == nil {
		roles = []string{}
	}
	return userView{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Kind: u.Kind, Locale: u.Locale,
		IsAdmin: u.IsAdmin, RoleIDs: roles}
}

type clientView struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	UserAgent          string    `json:"user_agent"`
	FormFactorOverride *string   `json:"form_factor_override"`
	CreatedAt          time.Time `json:"created_at"`
	LastSeenAt         time.Time `json:"last_seen_at"`
	Revoked            bool      `json:"revoked"`
	Current            bool      `json:"current"`
}

func viewClient(c identity.Client, currentID string) clientView {
	v := clientView{ID: c.ID, Name: c.Name, UserAgent: c.UserAgent, CreatedAt: c.CreatedAt, LastSeenAt: c.LastSeenAt,
		Revoked: c.Revoked, Current: c.ID == currentID}
	if c.FormFactorOverride != "" {
		ff := c.FormFactorOverride
		v.FormFactorOverride = &ff
	}
	return v
}

type sessionView struct {
	User       userView `json:"user"`
	MFAPending bool     `json:"mfa_pending"`
}

// Audit.

func (a *authInfo) auditActor() audit.Actor { return audit.ActorOf(a.actor, a.user.DisplayName) }

func userAuditActor(u identity.User) audit.Actor {
	return audit.ActorOf(userActor(u), u.DisplayName)
}

// securityEntry is an audit entry of a security event (logins, credential
// and client changes); result is audit.ResultOK or the failure code.
func securityEntry(a audit.Actor, action, targetKind, targetID, targetName string, details any, result string) audit.Entry {
	e := audit.AdminEntry(a, action, targetKind, targetID, targetName, details)
	e.Result = result
	return e
}

func currentClientID(a *authInfo) string {
	if a == nil || a.session == nil {
		return ""
	}
	return a.session.ClientID
}

// Handlers: /auth.

func (s *server) authState(w http.ResponseWriter, r *http.Request) {
	required, err := s.deps.Identity.SetupRequired(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		SetupRequired bool      `json:"setup_required"`
		Authenticated bool      `json:"authenticated"`
		User          *userView `json:"user,omitempty"`
		MFAPending    bool      `json:"mfa_pending"`
	}{SetupRequired: required}
	if a := authFrom(r.Context()); a != nil {
		u := viewUser(a.user)
		out.Authenticated, out.User = true, &u
	}
	writeJSON(w, http.StatusOK, out)
}

// startSession signs u in on this browser: it picks the client (the
// sh_client cookie's if it is u's and not revoked, else a new one), creates
// the session and sets both cookies. An existing session cookie is ended.
func (s *server) startSession(w http.ResponseWriter, r *http.Request, u identity.User) (identity.Client, error) {
	ctx := r.Context()
	if old, err := r.Cookie(sessionCookie); err == nil && old.Value != "" {
		if err := s.deps.Identity.DeleteSession(ctx, old.Value); err != nil {
			return identity.Client{}, err
		}
	}
	cookieClient := ""
	if c, err := r.Cookie(clientCookie); err == nil {
		cookieClient = c.Value
	}
	client, err := s.deps.Identity.ClientForLogin(ctx, u.ID, cookieClient, r.UserAgent(), u.Locale)
	if err != nil {
		return identity.Client{}, err
	}
	lifetime := s.sessionLifetime(ctx)
	// MFA is not passed: two-factor login arrives with Task 13.
	token, _, err := s.deps.Identity.CreateSession(ctx, u.ID, client.ID, lifetime, false)
	if err != nil {
		return identity.Client{}, err
	}
	setSessionCookie(w, r, token, lifetime)
	setClientCookie(w, r, client.ID)
	return client, nil
}

func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
		Locale      string `json:"locale"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// Refuse early, before hashing anything, once set up.
	if required, err := s.deps.Identity.SetupRequired(ctx); err != nil {
		internalError(w, r, err)
		return
	} else if !required {
		writeError(w, http.StatusConflict, CodeConflict, "setup already done")
		return
	}
	username, ok := checkName(req.Username, maxUsernameLen)
	if !ok {
		invalidInput(w, "invalid username")
		return
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if utf8.RuneCountInString(displayName) > maxDisplayNameLen {
		invalidInput(w, "display name too long")
		return
	}
	if req.Locale == "" {
		req.Locale = "de"
	}
	if !locales[req.Locale] {
		invalidInput(w, "unsupported locale")
		return
	}
	if msg := s.checkNewPassword(ctx, req.Password); msg != "" {
		invalidInput(w, msg)
		return
	}
	u, err := s.deps.Identity.Setup(ctx, identity.NewUser{Username: username, Password: req.Password,
		DisplayName: displayName, Locale: req.Locale})
	if errors.Is(err, identity.ErrSetupDone) {
		writeError(w, http.StatusConflict, CodeConflict, "setup already done")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	client, err := s.startSession(w, r, u)
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(userAuditActor(u), "auth.setup", "user", u.ID, u.DisplayName,
		map[string]any{"ip": ClientIP(ctx), "client_id": client.ID}, audit.ResultOK))
	writeJSON(w, http.StatusCreated, sessionView{User: viewUser(u)})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Username) > 4*maxUsernameLen || len(req.Password) > maxPasswordLen {
		invalidInput(w, "input too long")
		return
	}
	u, err := s.deps.Identity.Authenticate(ctx, req.Username, req.Password)
	if errors.Is(err, identity.ErrInvalidCredentials) {
		// The attempted username is recorded, never the password.
		s.record(ctx, securityEntry(audit.Actor{Kind: "anonymous", Name: req.Username}, "auth.login_failed",
			"user", "", req.Username, map[string]any{"ip": ClientIP(ctx)}, CodeInvalidCredentials))
		writeError(w, http.StatusUnauthorized, CodeInvalidCredentials, "invalid username or password")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	client, err := s.startSession(w, r, u)
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(userAuditActor(u), "auth.login", "user", u.ID, u.DisplayName,
		map[string]any{"ip": ClientIP(ctx), "client_id": client.ID}, audit.ResultOK))
	writeJSON(w, http.StatusOK, sessionView{User: viewUser(u)})
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if a := authFrom(ctx); a != nil && a.session != nil {
		if err := s.deps.Identity.DeleteSession(ctx, a.token); err != nil {
			internalError(w, r, err)
			return
		}
		s.record(ctx, securityEntry(a.auditActor(), "auth.logout", "user", a.user.ID, a.user.DisplayName,
			map[string]any{"ip": ClientIP(ctx), "client_id": a.session.ClientID}, audit.ResultOK))
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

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
	u := a.user
	if req.DisplayName != nil {
		name, ok := checkName(*req.DisplayName, maxDisplayNameLen)
		if !ok {
			invalidInput(w, "invalid display name")
			return
		}
		u.DisplayName = name
	}
	if req.Locale != nil {
		if !locales[*req.Locale] {
			invalidInput(w, "unsupported locale")
			return
		}
		u.Locale = *req.Locale
	}
	if err := s.deps.Identity.UpdateUser(ctx, u); err != nil {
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
	s.record(ctx, securityEntry(a.auditActor(), "client.revoke", "client", c.ID, c.Name,
		map[string]any{"user_id": userID, "ip": ClientIP(ctx)}, audit.ResultOK))
	if clientID == currentClientID(a) {
		clearSessionCookie(w, r)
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
