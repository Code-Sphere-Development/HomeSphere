package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"smarthome/internal/audit"
	"smarthome/internal/identity"
	"smarthome/internal/settings"
)

// Cookies.
const (
	sessionCookie = "sh_session"
	clientCookie  = "sh_client"
	// trustCookie holds the client's trust secret (identity.ClientProof):
	// it proves a complete earlier login on this client, so the account
	// lock does not block it. Never shown by the API or the audit log.
	trustCookie = "sh_trust"

	clientCookieMaxAge = 400 * 24 * time.Hour
)

// Input limits.
const (
	maxUsernameLen    = 64
	maxDisplayNameLen = 100
	maxPasswordLen    = 1024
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

func setTrustCookie(w http.ResponseWriter, r *http.Request, secret string) {
	http.SetCookie(w, &http.Cookie{Name: trustCookie, Value: secret, Path: "/", MaxAge: int(clientCookieMaxAge.Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: requestIsHTTPS(r)})
}

func (s *server) sessionLifetime(ctx context.Context) time.Duration {
	return sessionLifetimeOf(ctx, s.deps.Settings)
}

// sessionLifetimeOf reads the session lifetime setting; the default when
// it is unreadable or not positive.
func sessionLifetimeOf(ctx context.Context, st *settings.Service) time.Duration {
	d, err := st.GetDuration(ctx, identity.SettingSessionLifetime)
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
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	// Email is personal data: userView only describes the caller themselves
	// (session, /me) or is sent to administrators.
	Email string `json:"email"`
	// Emails are the additional addresses (sorted, never null).
	Emails  []string    `json:"emails"`
	Kind    string      `json:"kind"`
	Locale  string      `json:"locale"`
	IsAdmin bool        `json:"is_admin"`
	RoleIDs []string    `json:"role_ids"`
	Client  *clientView `json:"client,omitempty"`
}

func viewUser(u identity.User) userView {
	roles := u.RoleIDs
	if roles == nil {
		roles = []string{}
	}
	emails := u.Emails
	if emails == nil {
		emails = []string{}
	}
	return userView{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Email: u.Email, Emails: emails, Kind: u.Kind, Locale: u.Locale,
		IsAdmin: u.IsAdmin, RoleIDs: roles}
}

type sessionView struct {
	User                   userView `json:"user"`
	MFAPending             bool     `json:"mfa_pending"`
	TOTPEnrollmentRequired bool     `json:"totp_enrollment_required"`
}

func viewSession(u identity.User, mfa identity.MFAStatus, mfaPassed bool) sessionView {
	return sessionView{User: viewUser(u), MFAPending: mfa.Enrolled && !mfaPassed,
		TOTPEnrollmentRequired: mfa.Required && !mfa.Enrolled}
}

// Audit.

func (a *authInfo) auditActor() audit.Actor { return audit.ActorOf(a.actor, a.user.DisplayName) }

// anonymousActor is an unauthenticated caller; name is what it claimed to
// be (an attempted username), if anything.
func anonymousActor(name string) audit.Actor { return audit.Actor{Kind: "anonymous", Name: name} }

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

// Handlers: /auth.

func (s *server) authState(w http.ResponseWriter, r *http.Request) {
	required, err := s.deps.Identity.SetupRequired(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		SetupRequired          bool      `json:"setup_required"`
		Authenticated          bool      `json:"authenticated"`
		User                   *userView `json:"user,omitempty"`
		MFAPending             bool      `json:"mfa_pending"`
		TOTPEnrollmentRequired bool      `json:"totp_enrollment_required"`
	}{SetupRequired: required}
	if a := authFrom(r.Context()); a != nil {
		u := viewUser(a.user)
		out.Authenticated, out.User = true, &u
		out.MFAPending, out.TOTPEnrollmentRequired = a.mfaPending(), a.enrollmentRequired()
	}
	writeJSON(w, http.StatusOK, out)
}

// loginStage is how far a login has got when its session starts.
type loginStage int

const (
	// stagePending: password checked, the second factor is still due.
	stagePending loginStage = iota
	// stageComplete: full login of a user without a second factor.
	stageComplete
	// stageMFAPassed: the second factor was checked too.
	stageMFAPassed
)

func cookieValue(r *http.Request, name string) string {
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

// cookieClientID is the client named by the request's sh_client cookie
// ("" if none); whose it is, is checked where it is used.
func cookieClientID(r *http.Request) string { return cookieValue(r, clientCookie) }

// clientProof is the client the request comes from with its trust secret
// (sh_trust); clientID overrides the sh_client cookie if not "".
func clientProof(r *http.Request, clientID string) identity.ClientProof {
	if clientID == "" {
		clientID = cookieClientID(r)
	}
	return identity.ClientProof{ID: clientID, TrustSecret: cookieValue(r, trustCookie)}
}

// startSession signs u in on this browser: it picks the client (the
// sh_client cookie's if it is u's and not revoked, else a new one), creates
// the session (passed MFA at stageMFAPassed) and sets both cookies. A
// complete login (stageComplete, stageMFAPassed) makes the client trusted
// with a new trust secret in the sh_trust cookie (see
// identity.ErrAccountLocked). An existing session cookie is ended, so
// passing MFA also replaces the session token.
func (s *server) startSession(w http.ResponseWriter, r *http.Request, u identity.User, stage loginStage) (identity.Client, error) {
	ctx := r.Context()
	if old, err := r.Cookie(sessionCookie); err == nil && old.Value != "" {
		if err := s.deps.Identity.DeleteSession(ctx, old.Value); err != nil {
			return identity.Client{}, err
		}
		s.sandbox.DropSession(identity.HashSessionToken(old.Value))
	}
	client, err := s.deps.Identity.ClientForLogin(ctx, u.ID, cookieClientID(r), r.UserAgent(), u.Locale)
	if err != nil {
		return identity.Client{}, err
	}
	if stage != stagePending {
		secret, err := s.deps.Identity.MarkClientTrusted(ctx, u.ID, client.ID)
		if err != nil {
			return identity.Client{}, err
		}
		if secret != "" {
			setTrustCookie(w, r, secret)
		}
	}
	lifetime := s.sessionLifetime(ctx)
	token, _, err := s.deps.Identity.CreateSession(ctx, u.ID, client.ID, lifetime, stage == stageMFAPassed)
	if err != nil {
		return identity.Client{}, err
	}
	setSessionCookie(w, r, token, lifetime)
	setClientCookie(w, r, client.ID)
	return client, nil
}

// setupHostAllowed reports whether the first-run setup may be done through
// requestHost: an IP literal, localhost, a .local name, or an origin listed
// in allowed_origins. A DNS-rebinding page (attacker's name pointing at the
// core) therefore cannot claim the admin account before its owner does.
func setupHostAllowed(requestHost string, https bool, allowed []string) bool {
	self := requestOrigin(requestHost, https)
	if _, err := netip.ParseAddr(self.host); err == nil {
		return true
	}
	if self.host == "localhost" || strings.HasSuffix(self.host, ".local") {
		return true
	}
	return originListed(self, allowed)
}

func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !setupHostAllowed(r.Host, requestIsHTTPS(r), stringList(ctx, s.deps.Settings, SettingAllowedOrigins)) {
		writeError(w, http.StatusForbidden, CodeHostNotAllowed,
			"setup is only possible via the IP address (or localhost, or a .local name) of the server; open http://<ip address>:<port>/ instead")
		return
	}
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
	if !identity.ValidLocale(req.Locale) {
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
	client, err := s.startSession(w, r, u, stageComplete)
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(userAuditActor(u), "auth.setup", "user", u.ID, u.DisplayName,
		map[string]any{"ip": ClientIP(ctx), "client_id": client.ID}, audit.ResultOK))
	// With security.require_admin_2fa on, the first administrator must set
	// up two-factor authentication next.
	mfa, err := s.deps.Identity.MFAStatus(ctx, u.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, viewSession(u, mfa, false))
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
	// A trusted client of the user is not blocked by an account lock.
	u, err := s.deps.Identity.Authenticate(ctx, req.Username, req.Password, clientProof(r, ""))
	anonymous := anonymousActor(req.Username)
	switch {
	case errors.Is(err, identity.ErrAccountLocked):
		s.record(ctx, securityEntry(anonymous, "auth.login_failed", "user", "", req.Username,
			map[string]any{"ip": ClientIP(ctx)}, CodeAccountLocked))
		writeError(w, http.StatusForbidden, CodeAccountLocked, "account temporarily locked after too many failed attempts")
		return
	case errors.Is(err, identity.ErrInvalidCredentials):
		// The attempted username is recorded, never the password.
		s.record(ctx, securityEntry(anonymous, "auth.login_failed", "user", "", req.Username,
			map[string]any{"ip": ClientIP(ctx)}, CodeInvalidCredentials))
		s.recordLockout(ctx, anonymous, req.Username, err)
		writeError(w, http.StatusUnauthorized, CodeInvalidCredentials, "invalid username or password")
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	mfa, err := s.deps.Identity.MFAStatus(ctx, u.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	if !mfa.Enrolled {
		// The login is complete; with 2FA that happens in /auth/mfa.
		if err := s.deps.Identity.ResetFailures(ctx, u.ID); err != nil {
			internalError(w, r, err)
			return
		}
	}
	stage := stageComplete
	if mfa.Enrolled {
		stage = stagePending
	}
	client, err := s.startSession(w, r, u, stage)
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(userAuditActor(u), "auth.login", "user", u.ID, u.DisplayName,
		map[string]any{"ip": ClientIP(ctx), "client_id": client.ID, "mfa_pending": mfa.Enrolled}, audit.ResultOK))
	writeJSON(w, http.StatusOK, viewSession(u, mfa, false))
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if a := authFrom(ctx); a != nil && a.session != nil {
		if err := s.deps.Identity.DeleteSession(ctx, a.token); err != nil {
			internalError(w, r, err)
			return
		}
		s.sandbox.DropSession(a.session.IDHash)
		s.oauthStates.dropSession(a.session.IDHash)
		s.record(ctx, securityEntry(a.auditActor(), "auth.logout", "user", a.user.ID, a.user.DisplayName,
			map[string]any{"ip": ClientIP(ctx), "client_id": a.session.ClientID}, audit.ResultOK))
		// The device's push subscriptions would deliver this user's
		// notifications to the next person on it.
		if err := s.dropPush(r, a.session.ClientID); err != nil {
			// The sign-out itself succeeded; delivery skips revoked
			// clients, so this is a leftover row, not a leak.
			slog.Error("api: delete push subscriptions of signed-out client", "client", a.session.ClientID, "err", err)
		}
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}
