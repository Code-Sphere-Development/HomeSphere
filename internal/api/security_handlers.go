package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"smarthome/internal/audit"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
)

// Input limits of the security endpoints.
const (
	maxTokenNameLen     = 100
	maxCodeLen          = 64
	maxInviteHours      = 720
	inviteTokenMaxChars = 128
)

// recordLockout audits the lock of an account if err carries one
// (identity.LockoutTriggered).
func (s *server) recordLockout(ctx context.Context, actor audit.Actor, targetName string, err error) {
	var lt *identity.LockoutTriggered
	if !errors.As(err, &lt) {
		return
	}
	s.record(ctx, securityEntry(actor, "auth.lockout", "user", lt.UserID, targetName,
		map[string]any{"ip": ClientIP(ctx), "kind": lt.Kind, "until": lt.Until}, CodeAccountLocked))
}

// verifyCodeError answers a failed second-factor check; it reports whether
// err was such a failure (otherwise the caller handles err).
func (s *server) verifyCodeError(w http.ResponseWriter, r *http.Request, a *authInfo, action string, err error) bool {
	ctx := r.Context()
	switch {
	case errors.Is(err, identity.ErrAccountLocked):
		s.record(ctx, securityEntry(a.auditActor(), action, "user", a.user.ID, a.user.DisplayName,
			map[string]any{"ip": ClientIP(ctx)}, CodeAccountLocked))
		writeError(w, http.StatusForbidden, CodeAccountLocked, "account temporarily locked after too many failed attempts")
	case errors.Is(err, identity.ErrInvalidCode):
		s.record(ctx, securityEntry(a.auditActor(), action, "user", a.user.ID, a.user.DisplayName,
			map[string]any{"ip": ClientIP(ctx)}, CodeInvalidCredentials))
		s.recordLockout(ctx, a.auditActor(), a.user.DisplayName, err)
		writeError(w, http.StatusUnauthorized, CodeInvalidCredentials, "invalid code")
	default:
		return false
	}
	return true
}

// Handlers: second factor.

func (s *server) mfa(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	if a == nil || a.session == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthenticated, "authentication required")
		return
	}
	if !a.mfaPending() {
		writeError(w, http.StatusConflict, CodeConflict, "no two-factor check pending")
		return
	}
	var req struct {
		Code         string `json:"code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if (req.Code == "") == (req.RecoveryCode == "") {
		invalidInput(w, "exactly one of code and recovery_code required")
		return
	}
	if len(req.Code) > maxCodeLen || len(req.RecoveryCode) > maxCodeLen {
		invalidInput(w, "code too long")
		return
	}
	err := s.deps.Identity.VerifyMFA(ctx, a.user.ID, req.Code, req.RecoveryCode, clientProof(r, a.session.ClientID))
	if s.verifyCodeError(w, r, a, "auth.mfa_failed", err) {
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	if err := s.deps.Identity.ResetFailures(ctx, a.user.ID); err != nil {
		internalError(w, r, err)
		return
	}
	client, err := s.startSession(w, r, a.user, stageMFAPassed)
	if err != nil {
		internalError(w, r, err)
		return
	}
	method := "totp"
	if req.RecoveryCode != "" {
		method = "recovery_code"
	}
	s.record(ctx, securityEntry(a.auditActor(), "auth.mfa", "user", a.user.ID, a.user.DisplayName,
		map[string]any{"ip": ClientIP(ctx), "client_id": client.ID, "method": method}, audit.ResultOK))
	writeJSON(w, http.StatusOK, viewSession(a.user, a.mfa, true))
}

// beginTOTP starts a (re-)enrollment. The body is optional for a first
// enrollment; replacing an existing setup needs the current factor,
// {code} or {recovery_code}.
func (s *server) beginTOTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		Code         string `json:"code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Code) > maxCodeLen || len(req.RecoveryCode) > maxCodeLen {
		invalidInput(w, "code too long")
		return
	}
	en, err := s.deps.Identity.BeginTOTP(ctx, a.user.ID, req.Code, req.RecoveryCode)
	if errors.Is(err, identity.ErrTOTPAlreadyEnrolled) {
		s.record(ctx, securityEntry(a.auditActor(), "user.totp_begin", "user", a.user.ID, a.user.DisplayName,
			map[string]any{"ip": ClientIP(ctx)}, CodeTOTPAlreadyEnrolled))
		writeError(w, http.StatusConflict, CodeTOTPAlreadyEnrolled,
			"two-factor authentication is set up; give the current code or a recovery code to replace it")
		return
	}
	if s.verifyCodeError(w, r, a, "user.totp_begin", err) {
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "user.totp_begin", "user", a.user.ID, a.user.DisplayName,
		map[string]any{"ip": ClientIP(ctx)}, audit.ResultOK))
	// The secret goes to its owner only, once, to set up the app.
	writeJSON(w, http.StatusOK, map[string]string{"secret": en.Secret, "otpauth_url": en.URL})
}

type recoveryCodesView struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

func (s *server) confirmTOTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Code == "" || len(req.Code) > maxCodeLen {
		invalidInput(w, "code required")
		return
	}
	codes, err := s.deps.Identity.ConfirmTOTP(ctx, a.user.ID, req.Code)
	switch {
	case errors.Is(err, identity.ErrInvalidCode):
		s.record(ctx, securityEntry(a.auditActor(), "user.totp_enroll", "user", a.user.ID, a.user.DisplayName,
			map[string]any{"ip": ClientIP(ctx)}, CodeInvalidCredentials))
		writeError(w, http.StatusUnauthorized, CodeInvalidCredentials, "invalid code")
		return
	case errors.Is(err, identity.ErrTOTPNotPending):
		s.record(ctx, securityEntry(a.auditActor(), "user.totp_enroll", "user", a.user.ID, a.user.DisplayName,
			map[string]any{"ip": ClientIP(ctx)}, CodeConflict))
		writeError(w, http.StatusConflict, CodeConflict, "no two-factor setup in progress")
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	// Possession of the second factor was just shown: this session has
	// passed MFA (with a fresh token).
	if _, err := s.startSession(w, r, a.user, stageMFAPassed); err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "user.totp_enroll", "user", a.user.ID, a.user.DisplayName,
		map[string]any{"ip": ClientIP(ctx)}, audit.ResultOK))
	writeJSON(w, http.StatusOK, recoveryCodesView{RecoveryCodes: codes})
}

func (s *server) regenerateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Code == "" || len(req.Code) > maxCodeLen {
		invalidInput(w, "code required")
		return
	}
	err := s.deps.Identity.VerifyMFA(ctx, a.user.ID, req.Code, "", identity.ClientProof{})
	if errors.Is(err, identity.ErrTOTPNotEnrolled) {
		writeError(w, http.StatusConflict, CodeConflict, "two-factor authentication is not set up")
		return
	}
	if s.verifyCodeError(w, r, a, "user.totp_recovery_codes", err) {
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	codes, err := s.deps.Identity.RegenerateRecoveryCodes(ctx, a.user.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "user.totp_recovery_codes", "user", a.user.ID, a.user.DisplayName,
		map[string]any{"ip": ClientIP(ctx)}, audit.ResultOK))
	writeJSON(w, http.StatusOK, recoveryCodesView{RecoveryCodes: codes})
}

func (s *server) adminResetTOTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	u, err := s.deps.Identity.GetUser(ctx, chi.URLParam(r, "id"))
	if errors.Is(err, identity.ErrNotFound) {
		notFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	if err := s.deps.Identity.ResetTOTP(ctx, u.ID); err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "user.totp_reset", "user", u.ID, u.DisplayName,
		map[string]any{"ip": ClientIP(ctx)}, audit.ResultOK))
	w.WriteHeader(http.StatusNoContent)
}

// adminUnlock lifts an account lock and clears its failed attempts
// (recovery from a lockout, also one used to lock out an administrator).
func (s *server) adminUnlock(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	u, err := s.deps.Identity.GetUser(ctx, chi.URLParam(r, "id"))
	if errors.Is(err, identity.ErrNotFound) {
		notFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	if err := s.deps.Identity.ResetFailures(ctx, u.ID); err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "user.unlock", "user", u.ID, u.DisplayName,
		map[string]any{"ip": ClientIP(ctx)}, audit.ResultOK))
	w.WriteHeader(http.StatusNoContent)
}

// Handlers: API tokens.

// tokenView is a token without its secret. ScopeInvalid marks a stored
// scope that cannot be parsed; such a token is never accepted (see
// policy.IdentityTokens) and its scope is shown empty.
type tokenView struct {
	ID           string            `json:"id"`
	UserID       string            `json:"user_id"`
	Name         string            `json:"name"`
	Scope        policy.TokenScope `json:"scope"`
	ScopeInvalid bool              `json:"scope_invalid"`
	ExpiresAt    *time.Time        `json:"expires_at"`
	CreatedAt    time.Time         `json:"created_at"`
	LastUsedAt   *time.Time        `json:"last_used_at"`
}

func viewToken(t identity.Token) tokenView {
	scope, err := policy.ParseTokenScope(t.Scope)
	invalid := err != nil
	if invalid {
		scope = policy.TokenScope{}
	}
	if scope.Targets == nil {
		scope.Targets = []policy.ScopeTarget{}
	}
	return tokenView{ID: t.ID, UserID: t.UserID, Name: t.Name, Scope: scope, ScopeInvalid: invalid,
		ExpiresAt: t.ExpiresAt, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt}
}

func (s *server) listTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Identity.ListTokens(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Tokens []tokenView `json:"tokens"`
	}{Tokens: make([]tokenView, 0, len(list))}
	for _, t := range list { // created_at DESC by identity
		out.Tokens = append(out.Tokens, viewToken(t))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) createToken(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		UserID    string            `json:"user_id"`
		Name      string            `json:"name"`
		Scope     policy.TokenScope `json:"scope"`
		ExpiresAt *time.Time        `json:"expires_at"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name, ok := checkName(req.Name, maxTokenNameLen)
	if !ok {
		invalidInput(w, "invalid name")
		return
	}
	if err := req.Scope.Validate(); err != nil {
		if req.Scope.Admin && len(req.Scope.Targets) > 0 {
			invalidInput(w, "administration access cannot be limited to targets")
			return
		}
		invalidInput(w, "invalid scope")
		return
	}
	if req.Scope.Admin && !a.isAdmin() {
		writeError(w, http.StatusForbidden, CodeForbidden, "only administrators may grant administration access")
		return
	}
	scopeJSON, err := json.Marshal(req.Scope)
	if err != nil {
		internalError(w, r, err)
		return
	}
	u, err := s.deps.Identity.GetUser(ctx, req.UserID)
	if errors.Is(err, identity.ErrNotFound) {
		invalidInput(w, "unknown user")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	if req.Scope.Admin && (!u.IsAdmin || u.Disabled) {
		invalidInput(w, "administration access needs an administrator as the token's user")
		return
	}
	token, t, err := s.deps.Identity.CreateToken(ctx, u.ID, name, scopeJSON, req.ExpiresAt)
	if errors.Is(err, identity.ErrInvalidInput) {
		invalidInput(w, "expires_at must lie in the future")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	v := viewToken(t)
	s.record(ctx, securityEntry(a.auditActor(), "token.create", "token", t.ID, t.Name,
		map[string]any{"user_id": u.ID, "scope": v.Scope, "expires_at": t.ExpiresAt}, audit.ResultOK))
	// The token is shown this once; only its hash is stored.
	writeJSON(w, http.StatusCreated, struct {
		tokenView
		Token string `json:"token"`
	}{v, token})
}

func (s *server) deleteToken(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	t, err := s.deps.Identity.DeleteToken(ctx, chi.URLParam(r, "id"))
	if errors.Is(err, identity.ErrNotFound) {
		notFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "token.delete", "token", t.ID, t.Name,
		map[string]any{"user_id": t.UserID}, audit.ResultOK))
	w.WriteHeader(http.StatusNoContent)
}

// Handlers: invitations.

type inviteView struct {
	ID        string     `json:"id"`
	RoleIDs   []string   `json:"role_ids"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	CreatedBy *string    `json:"created_by"`
	UsedAt    *time.Time `json:"used_at"`
	UsedBy    *string    `json:"used_by"`
}

func optString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func viewInvite(inv identity.Invite) inviteView {
	return inviteView{ID: inv.ID, RoleIDs: inv.RoleIDs, CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt,
		CreatedBy: optString(inv.CreatedBy), UsedAt: inv.UsedAt, UsedBy: optString(inv.UsedBy)}
}

// requestOriginURL is the origin ("https://host:port") the request was
// made to, for links handed out to others.
func requestOriginURL(r *http.Request) string {
	scheme := "http"
	if requestIsHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *server) listInvites(w http.ResponseWriter, r *http.Request) {
	list, err := s.deps.Identity.ListInvites(r.Context())
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := struct {
		Invites []inviteView `json:"invites"`
	}{Invites: make([]inviteView, 0, len(list))}
	for _, inv := range list { // created_at DESC by identity
		out.Invites = append(out.Invites, viewInvite(inv))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) createInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	var req struct {
		RoleIDs        []string `json:"role_ids"`
		ExpiresInHours int      `json:"expires_in_hours"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.ExpiresInHours < 1 || req.ExpiresInHours > maxInviteHours {
		invalidInput(w, "expires_in_hours must be between 1 and 720")
		return
	}
	token, inv, err := s.deps.Identity.CreateInvite(ctx, a.user.ID, req.RoleIDs, time.Duration(req.ExpiresInHours)*time.Hour)
	if errors.Is(err, identity.ErrNotFound) {
		invalidInput(w, "unknown role")
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "invite.create", "invite", inv.ID, "",
		map[string]any{"role_ids": inv.RoleIDs, "expires_at": inv.ExpiresAt}, audit.ResultOK))
	writeJSON(w, http.StatusCreated, struct {
		inviteView
		URL string `json:"url"`
	}{viewInvite(inv), requestOriginURL(r) + "/invite/" + token})
}

func (s *server) deleteInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := authFrom(ctx)
	id := chi.URLParam(r, "id")
	err := s.deps.Identity.DeleteInvite(ctx, id)
	if errors.Is(err, identity.ErrNotFound) {
		notFound(w, r)
		return
	}
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(a.auditActor(), "invite.delete", "invite", id, "", nil, audit.ResultOK))
	w.WriteHeader(http.StatusNoContent)
}

func inviteToken(r *http.Request) string {
	t := chi.URLParam(r, "token")
	if len(t) > inviteTokenMaxChars {
		return ""
	}
	return t
}

func (s *server) lookupInvite(w http.ResponseWriter, r *http.Request) {
	_, require2FA, err := s.deps.Identity.LookupInvite(r.Context(), inviteToken(r))
	if err != nil && !errors.Is(err, identity.ErrInviteInvalid) {
		internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"valid": err == nil, "require_2fa": require2FA})
}

func (s *server) acceptInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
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
	if msg := s.checkNewPassword(ctx, req.Password); msg != "" {
		invalidInput(w, msg)
		return
	}
	u, inv, err := s.deps.Identity.AcceptInvite(ctx, inviteToken(r), identity.NewUser{Username: username,
		DisplayName: displayName, Password: req.Password})
	switch {
	case errors.Is(err, identity.ErrInviteInvalid):
		// The token is not recorded: it is a secret (for a still valid one).
		s.record(ctx, securityEntry(anonymousActor(username), "invite.accept_failed", "invite", "", "",
			map[string]any{"ip": ClientIP(ctx)}, CodeInviteInvalid))
		writeError(w, http.StatusGone, CodeInviteInvalid, "invitation invalid, used or expired")
		return
	case errors.Is(err, identity.ErrDuplicate):
		writeError(w, http.StatusConflict, CodeConflict, "username taken")
		return
	case err != nil:
		internalError(w, r, err)
		return
	}
	client, err := s.startSession(w, r, u, stageComplete)
	if err != nil {
		internalError(w, r, err)
		return
	}
	mfa, err := s.deps.Identity.MFAStatus(ctx, u.ID)
	if err != nil {
		internalError(w, r, err)
		return
	}
	s.record(ctx, securityEntry(userAuditActor(u), "invite.accept", "invite", inv.ID, "",
		map[string]any{"ip": ClientIP(ctx), "user_id": u.ID, "client_id": client.ID, "role_ids": u.RoleIDs}, audit.ResultOK))
	writeJSON(w, http.StatusCreated, viewSession(u, mfa, false))
}
