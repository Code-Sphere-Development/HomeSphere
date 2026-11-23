package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
)

func totpCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	c, err := totp.GenerateCodeCustom(secret, at, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// enrollTOTP sets up two-factor authentication through the API for the
// user signed in on b and returns the TOTP secret. Afterwards the session
// of b has passed MFA.
func (e *env) enrollTOTP(b *browser) string {
	e.t.Helper()
	r := b.do("POST", "/api/v1/me/totp/begin", nil)
	if r.status != 200 {
		e.t.Fatalf("totp begin: %d %s", r.status, r.raw)
	}
	secret, _ := r.body["secret"].(string)
	if secret == "" || !strings.HasPrefix(r.body["otpauth_url"].(string), "otpauth://totp/") {
		e.t.Fatalf("totp begin body: %s", r.raw)
	}
	r = b.do("POST", "/api/v1/me/totp/confirm", map[string]string{"code": totpCode(e.t, secret, time.Now())})
	if r.status != 200 {
		e.t.Fatalf("totp confirm: %d %s", r.status, r.raw)
	}
	return secret
}

// enrollDirect enrolls the user through the identity service (no login,
// so no rate limit budget is used) and returns secret and recovery codes.
func (e *env) enrollDirect(userID string, now time.Time) (string, []string) {
	e.t.Helper()
	ctx := context.Background()
	en, err := e.ids.BeginTOTP(ctx, userID, "", "")
	if err != nil {
		e.t.Fatal(err)
	}
	codes, err := e.ids.ConfirmTOTP(ctx, userID, totpCode(e.t, en.Secret, now))
	if err != nil {
		e.t.Fatal(err)
	}
	return en.Secret, codes
}

// adminBrowser creates an admin, signs in and enrolls TOTP.
func (e *env) adminBrowser(username string) (*browser, identity.User) {
	e.t.Helper()
	u := e.user(username, pw, true)
	b := e.browser()
	b.login(username, pw)
	e.enrollTOTP(b)
	return b, u
}

func (e *env) hasAudit(action, result string) bool {
	e.t.Helper()
	for _, a := range e.auditEntries() {
		if a.Action == action && (result == "" || a.Result == result) {
			return true
		}
	}
	return false
}

func (e *env) failures(userID string) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM auth_failures WHERE user_id = ?`, userID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestAdminMustEnrollTOTP(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.requireAdmin2FA(true)
	e.user("admin", pw, true)
	b := e.browser()
	r := b.login("admin", pw)
	if r.body["totp_enrollment_required"] != true || r.body["mfa_pending"] != false {
		t.Fatalf("login body: %s", r.raw)
	}
	st := b.do("GET", "/api/v1/auth/state", nil)
	if st.body["totp_enrollment_required"] != true || st.body["mfa_pending"] != false || st.body["authenticated"] != true {
		t.Fatalf("state: %s", st.raw)
	}
	for _, p := range []string{"/api/v1/devices", "/api/v1/me/clients", "/api/v1/admin/tokens"} {
		if r := b.do("GET", p, nil); r.status != http.StatusForbidden || r.errCode() != "totp_enrollment_required" {
			t.Errorf("%s before enrollment: %d %s", p, r.status, r.raw)
		}
	}
	if r := b.do("PATCH", "/api/v1/me", map[string]string{"display_name": "X"}); r.status != 403 || r.errCode() != "totp_enrollment_required" {
		t.Errorf("PATCH /me before enrollment: %d %s", r.status, r.raw)
	}
	if r := b.do("GET", "/api/v1/me", nil); r.status != 200 {
		t.Fatalf("GET /me before enrollment: %d %s", r.status, r.raw)
	}
	e.enrollTOTP(b)
	for _, p := range []string{"/api/v1/me/clients", "/api/v1/admin/tokens"} {
		if r := b.do("GET", p, nil); r.status != 200 {
			t.Errorf("%s after enrollment: %d %s", p, r.status, r.raw)
		}
	}
	if st := b.do("GET", "/api/v1/auth/state", nil); st.body["totp_enrollment_required"] != false || st.body["mfa_pending"] != false {
		t.Fatalf("state after enrollment: %s", st.raw)
	}
	if !e.hasAudit("user.totp_enroll", "ok") {
		t.Fatal("enrollment not audited")
	}
}

// requireAdmin2FA switches security.require_admin_2fa (off by default).
func (e *env) requireAdmin2FA(on bool) {
	e.t.Helper()
	if err := e.settings.Set(context.Background(), identity.SettingRequireAdmin2FA, on); err != nil {
		e.t.Fatal(err)
	}
}

// TestAdminWithoutTOTPAllowedByDefault: with the setting off (default) an
// admin is not forced to enroll; roles with require_2fa still force it, and
// an enrolled user still has to pass the second factor at login.
func TestAdminWithoutTOTPAllowedByDefault(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("admin", pw, true)
	b := e.browser()
	r := b.login("admin", pw)
	if r.body["totp_enrollment_required"] != false || r.body["mfa_pending"] != false {
		t.Fatalf("login body: %s", r.raw)
	}
	if r := b.do("GET", "/api/v1/admin/tokens", nil); r.status != 200 {
		t.Fatalf("admin area without 2FA: %d %s", r.status, r.raw)
	}

	// Switching it on forces enrollment of the existing session at once.
	e.requireAdmin2FA(true)
	if r := b.do("GET", "/api/v1/admin/tokens", nil); r.status != http.StatusForbidden || r.errCode() != "totp_enrollment_required" {
		t.Fatalf("setting on: %d %s", r.status, r.raw)
	}
	e.requireAdmin2FA(false)

	// A role with require_2fa forces enrollment although the setting is off.
	anna := e.user("anna", pw, false)
	role, err := e.ids.CreateRole(context.Background(), "Sicherheit", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ids.SetUserRoles(context.Background(), anna.ID, []string{role.ID}); err != nil {
		t.Fatal(err)
	}
	ab := e.browser()
	if r := ab.login("anna", pw); r.body["totp_enrollment_required"] != true {
		t.Fatalf("role login body: %s", r.raw)
	}
	if r := ab.do("GET", "/api/v1/devices", nil); r.status != http.StatusForbidden || r.errCode() != "totp_enrollment_required" {
		t.Fatalf("role member: %d %s", r.status, r.raw)
	}

	// An enrolled admin still needs TOTP at login.
	root := e.user("root", pw, true)
	e.enrollDirect(root.ID, time.Now())
	if r := e.browser().login("root", pw); r.body["mfa_pending"] != true {
		t.Fatalf("enrolled admin login: %s", r.raw)
	}
}

func TestTOTPLoginFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	clock := e.useFakeClock()
	anna := e.user("anna", pw, false)
	secret, _ := e.enrollDirect(anna.ID, clock.now())
	clock.add(time.Minute)

	b := e.browser()
	r := b.login("anna", pw)
	if r.body["mfa_pending"] != true {
		t.Fatalf("login body: %s", r.raw)
	}
	pending := cookie(r, sessionCookie)
	for _, p := range []string{"/api/v1/me", "/api/v1/me/totp/begin", "/api/v1/devices"} {
		if r := b.do("GET", p, nil); r.status != http.StatusForbidden || r.errCode() != "totp_required" {
			t.Errorf("%s while MFA pending: %d %s", p, r.status, r.raw)
		}
	}
	if st := b.do("GET", "/api/v1/auth/state", nil); st.body["mfa_pending"] != true {
		t.Fatalf("state: %s", st.raw)
	}
	r = b.do("POST", "/api/v1/auth/mfa", map[string]string{"code": "000000"})
	if r.status != http.StatusUnauthorized || r.errCode() != "invalid_credentials" {
		t.Fatalf("wrong code: %d %s", r.status, r.raw)
	}
	if e.failures(anna.ID) != 1 || !e.hasAudit("auth.mfa_failed", "invalid_credentials") {
		t.Fatal("wrong code not counted or not audited")
	}
	r = b.do("POST", "/api/v1/auth/mfa", map[string]string{"code": totpCode(t, secret, clock.now())})
	if r.status != 200 || r.body["mfa_pending"] != false {
		t.Fatalf("correct code: %d %s", r.status, r.raw)
	}
	// The session is replaced on passing MFA; the pending token is dead.
	if c := cookie(r, sessionCookie); c == nil || c.Value == pending.Value {
		t.Fatal("session not rotated after MFA")
	}
	if _, _, _, err := e.ids.ValidateSession(context.Background(), pending.Value, time.Hour); err == nil {
		t.Fatal("pending session still valid")
	}
	if r := b.do("GET", "/api/v1/me", nil); r.status != 200 {
		t.Fatalf("me after MFA: %d %s", r.status, r.raw)
	}
	if e.failures(anna.ID) != 0 || !e.hasAudit("auth.mfa", "ok") {
		t.Fatal("success did not reset the counter or was not audited")
	}
	// Both fields or none is invalid; MFA on a passed session is a conflict.
	if r := b.do("POST", "/api/v1/auth/mfa", map[string]string{"code": "1"}); r.status != http.StatusConflict {
		t.Fatalf("MFA on passed session: %d %s", r.status, r.raw)
	}
}

func TestMFAPendingMayLogout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	anna := e.user("anna", pw, false)
	e.enrollDirect(anna.ID, time.Now())
	b := e.browser()
	b.login("anna", pw)
	if r := b.do("POST", "/api/v1/auth/logout", nil); r.status != 204 {
		t.Fatalf("logout while pending: %d %s", r.status, r.raw)
	}
	if r := b.do("POST", "/api/v1/auth/mfa", map[string]string{"code": "000000"}); r.status != 401 || r.errCode() != "unauthenticated" {
		t.Fatalf("MFA without session: %d %s", r.status, r.raw)
	}
}

func TestRecoveryCodeSingleUse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	anna := e.user("anna", pw, false)
	_, codes := e.enrollDirect(anna.ID, time.Now())
	b := e.browser()
	b.login("anna", pw)
	if r := b.do("POST", "/api/v1/auth/mfa", map[string]string{"recovery_code": codes[0]}); r.status != 200 {
		t.Fatalf("recovery code: %d %s", r.status, r.raw)
	}
	if !e.hasAudit("auth.mfa", "ok") {
		t.Fatal("not audited")
	}
	b.do("POST", "/api/v1/auth/logout", nil)
	b.login("anna", pw)
	if r := b.do("POST", "/api/v1/auth/mfa", map[string]string{"recovery_code": codes[0]}); r.status != 401 {
		t.Fatalf("reused recovery code: %d %s", r.status, r.raw)
	}
	if r := b.do("POST", "/api/v1/auth/mfa", map[string]string{"recovery_code": codes[1], "code": "123456"}); r.status != 400 {
		t.Fatalf("both fields: %d %s", r.status, r.raw)
	}
}

func TestRegenerateRecoveryCodes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	b.login("anna", pw)
	secret := e.enrollTOTP(b)
	if r := b.do("POST", "/api/v1/me/totp/recovery-codes", map[string]string{"code": "000000"}); r.status != 401 {
		t.Fatalf("wrong code: %d %s", r.status, r.raw)
	}
	// The confirm code of the current step was used; take the next step's.
	r := b.do("POST", "/api/v1/me/totp/recovery-codes", map[string]string{"code": totpCode(t, secret, time.Now().Add(30*time.Second))})
	if r.status != 200 || len(r.body["recovery_codes"].([]any)) != 10 {
		t.Fatalf("regenerate: %d %s", r.status, r.raw)
	}
	if !e.hasAudit("user.totp_recovery_codes", "ok") {
		t.Fatal("not audited")
	}
}

func TestAdminResetTOTP(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, _ := e.adminBrowser("admin")
	anna := e.user("anna", pw, false)
	e.enrollDirect(anna.ID, time.Now())
	if r := a.do("POST", "/api/v1/admin/users/"+anna.ID+"/totp/reset", nil); r.status != 204 {
		t.Fatalf("reset: %d %s", r.status, r.raw)
	}
	if st, _ := e.ids.MFAStatus(context.Background(), anna.ID); st.Enrolled {
		t.Fatal("still enrolled")
	}
	if r := a.do("POST", "/api/v1/admin/users/nope/totp/reset", nil); r.status != 404 {
		t.Fatalf("unknown user: %d %s", r.status, r.raw)
	}
	if !e.hasAudit("user.totp_reset", "ok") {
		t.Fatal("not audited")
	}
}

func TestAccountLockAfterFiveFailures(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	clock := e.useFakeClock()
	e.user("anna", pw, false)
	b := e.browser()
	for i := 0; i < 5; i++ {
		r := b.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": "falsch"})
		if r.status != http.StatusUnauthorized || r.errCode() != "invalid_credentials" {
			t.Fatalf("attempt %d: %d %s", i+1, r.status, r.raw)
		}
	}
	r := b.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw})
	if r.status != http.StatusForbidden || r.errCode() != "account_locked" {
		t.Fatalf("correct password while locked: %d %s", r.status, r.raw)
	}
	if !e.hasAudit("auth.lockout", "account_locked") {
		t.Fatal("lockout not audited")
	}
	clock.add(15 * time.Minute)
	b.login("anna", pw)
}

func TestIPRateLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	b := e.browser()
	for i := 0; i < 10; i++ {
		if r := b.do("POST", "/api/v1/auth/login", map[string]string{"username": "x", "password": "y"}); r.status != 401 {
			t.Fatalf("attempt %d: %d %s", i+1, r.status, r.raw)
		}
	}
	r := b.do("POST", "/api/v1/auth/login", map[string]string{"username": "x", "password": "y"})
	if r.status != http.StatusTooManyRequests || r.errCode() != "rate_limited" || r.header.Get("Retry-After") == "" {
		t.Fatalf("11th attempt: %d %s", r.status, r.raw)
	}
	// The same budget covers MFA and invitations; other paths are free.
	if r := b.do("GET", "/api/v1/auth/invite/abc", nil); r.status != http.StatusTooManyRequests {
		t.Fatalf("invite lookup: %d", r.status)
	}
	if r := b.do("GET", "/api/v1/auth/state", nil); r.status != 200 {
		t.Fatalf("state: %d", r.status)
	}
}

func TestRateLimiterRefillAndBound(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	l := newRateLimiter(func() time.Time { return now })
	l.maxEntries = 3
	for i := 0; i < 2; i++ {
		if ok, _, _ := l.allow("1.1.1.1", 2); !ok {
			t.Fatalf("attempt %d refused", i)
		}
	}
	ok, wait, _ := l.allow("1.1.1.1", 2)
	if ok || wait != time.Minute {
		t.Fatalf("third attempt: %v %v", ok, wait)
	}
	// Refilled after half a minute, but still throttled (and the
	// rejection restarts the minute).
	now = now.Add(30 * time.Second)
	if ok, _, _ := l.allow("1.1.1.1", 2); ok {
		t.Fatal("throttled client let through")
	}
	now = now.Add(time.Minute)
	if ok, _, _ := l.allow("1.1.1.1", 2); !ok {
		t.Fatal("still rejected a minute after the last rejection")
	}
	for _, ip := range []string{"2.2.2.2", "3.3.3.3", "4.4.4.4", "5.5.5.5"} {
		l.allow(ip, 2)
	}
	if n := l.size(); n > 3 {
		t.Fatalf("limiter holds %d entries, bound 3", n)
	}
}

func TestTokenShownOnceAndHashed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, _ := e.adminBrowser("admin")
	svc, err := e.ids.CreateUser(context.Background(), identity.NewUser{Username: "grafana", Kind: identity.KindService})
	if err != nil {
		t.Fatal(err)
	}
	r := a.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": svc.ID, "name": "Grafana",
		"scope": map[string]any{"read_only": true, "metrics": true}})
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	token, _ := r.body["token"].(string)
	if !regexp.MustCompile(`^sh_[0-9A-Za-z]{43}$`).MatchString(token) {
		t.Fatalf("token %q", token)
	}
	id := r.body["id"].(string)
	list := a.do("GET", "/api/v1/admin/tokens", nil)
	if list.status != 200 || strings.Contains(string(list.raw), token) || strings.Contains(string(list.raw), token[3:]) {
		t.Fatalf("list leaks token or failed: %d %s", list.status, list.raw)
	}
	tokens := list.body["tokens"].([]any)
	if len(tokens) != 1 || tokens[0].(map[string]any)["scope"].(map[string]any)["read_only"] != true {
		t.Fatalf("list: %s", list.raw)
	}
	api := e.browser()
	api.origin = ""
	if st := api.do("GET", "/api/v1/auth/state", nil, "Authorization", "Bearer "+token); st.body["authenticated"] != true {
		t.Fatalf("token not accepted: %s", st.raw)
	}
	// A token reaches neither admin nor personal nor auth write endpoints.
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/tokens"}, {"PATCH", "/api/v1/me"}, {"POST", "/api/v1/me/totp/begin"},
		{"POST", "/api/v1/auth/logout"}, {"POST", "/api/v1/auth/mfa"},
	} {
		if r := api.do(c.method, c.path, map[string]string{}, "Authorization", "Bearer "+token); r.status != 403 {
			t.Errorf("token %s %s: %d %s", c.method, c.path, r.status, r.raw)
		}
	}
	if r := a.do("DELETE", "/api/v1/admin/tokens/"+id, nil); r.status != 204 {
		t.Fatalf("delete: %d %s", r.status, r.raw)
	}
	if st := api.do("GET", "/api/v1/auth/state", nil, "Authorization", "Bearer "+token); st.body["authenticated"] != false {
		t.Fatalf("deleted token accepted: %s", st.raw)
	}
	if r := a.do("DELETE", "/api/v1/admin/tokens/"+id, nil); r.status != 404 {
		t.Fatalf("delete twice: %d", r.status)
	}
	if !e.hasAudit("token.create", "ok") || !e.hasAudit("token.delete", "ok") {
		t.Fatal("token changes not audited")
	}
	for _, body := range []map[string]any{
		{"user_id": "nope", "name": "x", "scope": map[string]any{}},
		{"user_id": svc.ID, "name": " ", "scope": map[string]any{}},
		{"user_id": svc.ID, "name": "x", "scope": map[string]any{"targets": []any{map[string]any{"kind": "planet", "id": "x"}}}},
		{"user_id": svc.ID, "name": "x", "scope": map[string]any{"targets": []any{map[string]any{"kind": "device"}}}},
	} {
		if r := a.do("POST", "/api/v1/admin/tokens", body); r.status != 400 {
			t.Errorf("%v: %d %s", body, r.status, r.raw)
		}
	}
	anna := e.user("anna", pw, false)
	nb := e.browser()
	nb.login("anna", pw)
	if r := nb.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": anna.ID, "name": "x", "scope": map[string]any{}}); r.status != 403 {
		t.Fatalf("non-admin create: %d", r.status)
	}
}

func TestReadOnlyTokenCannotControl(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, _ := e.adminBrowser("admin")
	anna := e.user("anna", pw, false)
	ctx := context.Background()
	grants := policy.NewStore(e.db, events.New())
	if _, err := grants.Create(ctx, policy.Grant{UserID: anna.ID, Target: policy.TargetAll, Level: policy.LevelControl}); err != nil {
		t.Fatal(err)
	}
	engine := policy.NewEngine(grants, policy.NewIdentityLookup(e.ids), nil)
	tokens := policy.NewIdentityTokens(e.ids)
	capRef := policy.CapRef{CapabilityID: "c1", DeviceID: "d1", AreaID: "a1"}
	level := func(scope map[string]any) policy.Level {
		t.Helper()
		r := a.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": anna.ID, "name": "t", "scope": scope})
		if r.status != 201 {
			t.Fatalf("create: %d %s", r.status, r.raw)
		}
		actor, err := tokens.AuthenticateToken(ctx, r.body["token"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if actor.Kind != policy.ActorToken || actor.UserID != anna.ID || actor.Scope == nil || actor.Subject.UserID != anna.ID {
			t.Fatalf("actor %+v", actor)
		}
		l, err := engine.Level(ctx, actor, capRef)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	if l := level(map[string]any{"read_only": true}); l != policy.LevelView {
		t.Fatalf("read-only token: level %d", l)
	}
	if l := level(map[string]any{}); l != policy.LevelControl {
		t.Fatalf("full token: level %d", l)
	}
	if l := level(map[string]any{"targets": []any{map[string]any{"kind": "device", "id": "d2"}}}); l != policy.LevelNone {
		t.Fatalf("token for another device: level %d", l)
	}
}

func TestExpiredTokenRejected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	clock := e.useFakeClock()
	a, _ := e.adminBrowser("admin")
	anna := e.user("anna", pw, false)
	exp := clock.now().Add(time.Hour).Format(time.RFC3339)
	r := a.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": anna.ID, "name": "t", "scope": map[string]any{}, "expires_at": exp})
	if r.status != 201 {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	token := r.body["token"].(string)
	api := e.browser()
	if st := api.do("GET", "/api/v1/auth/state", nil, "Authorization", "Bearer "+token); st.body["authenticated"] != true {
		t.Fatalf("fresh token: %s", st.raw)
	}
	clock.add(time.Hour)
	if r := api.do("GET", "/api/v1/me", nil, "Authorization", "Bearer "+token); r.status != 401 {
		t.Fatalf("expired token: %d %s", r.status, r.raw)
	}
	past := clock.now().Add(-time.Minute).Format(time.RFC3339)
	if r := a.do("POST", "/api/v1/admin/tokens", map[string]any{"user_id": anna.ID, "name": "t", "scope": map[string]any{}, "expires_at": past}); r.status != 400 {
		t.Fatalf("expiry in the past: %d %s", r.status, r.raw)
	}
}

func TestInviteCreatesUserWithRoles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, admin := e.adminBrowser("admin")
	ctx := context.Background()
	family, _ := e.ids.CreateRole(ctx, "Familie", false)
	secure, _ := e.ids.CreateRole(ctx, "Sicherheit", true)
	r := a.do("POST", "/api/v1/admin/invites", map[string]any{"role_ids": []string{family.ID, secure.ID}, "expires_in_hours": 24})
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %s", r.status, r.raw)
	}
	url, _ := r.body["url"].(string)
	if !strings.HasPrefix(url, e.srv.URL+"/invite/") {
		t.Fatalf("url %q", url)
	}
	token := strings.TrimPrefix(url, e.srv.URL+"/invite/")
	var stored int
	if err := e.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM invites WHERE token_hash = ?`, token).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("token stored in plain: %d %v", stored, err)
	}
	guest := e.browser()
	g := guest.do("GET", "/api/v1/auth/invite/"+token, nil)
	if g.status != 200 || g.body["valid"] != true || g.body["require_2fa"] != true {
		t.Fatalf("lookup: %d %s", g.status, g.raw)
	}
	r = guest.do("POST", "/api/v1/auth/invite/"+token, map[string]string{"username": "berta", "display_name": "Berta", "password": pw})
	if r.status != http.StatusCreated || r.body["totp_enrollment_required"] != true {
		t.Fatalf("accept: %d %s", r.status, r.raw)
	}
	user := r.body["user"].(map[string]any)
	if user["is_admin"] != false || len(user["role_ids"].([]any)) != 2 || user["display_name"] != "Berta" {
		t.Fatalf("user %s", r.raw)
	}
	if me := guest.do("GET", "/api/v1/me", nil); me.status != 200 || me.body["username"] != "berta" {
		t.Fatalf("session of new user: %d %s", me.status, me.raw)
	}
	list := a.do("GET", "/api/v1/admin/invites", nil)
	inv := list.body["invites"].([]any)[0].(map[string]any)
	if inv["used_by"] != user["id"] || inv["used_at"] == nil || inv["created_by"] != admin.ID {
		t.Fatalf("invite list: %s", list.raw)
	}
	if !e.hasAudit("invite.create", "ok") || !e.hasAudit("invite.accept", "ok") {
		t.Fatal("invites not audited")
	}
}

func TestInviteSingleUseAndExpiry(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	clock := e.useFakeClock()
	a, _ := e.adminBrowser("admin")
	create := func(hours int) (string, string) {
		t.Helper()
		r := a.do("POST", "/api/v1/admin/invites", map[string]any{"role_ids": []string{}, "expires_in_hours": hours})
		if r.status != 201 {
			t.Fatalf("create: %d %s", r.status, r.raw)
		}
		u := r.body["url"].(string)
		return u[strings.LastIndex(u, "/")+1:], r.body["id"].(string)
	}
	for _, h := range []int{0, 721} {
		if r := a.do("POST", "/api/v1/admin/invites", map[string]any{"role_ids": []string{}, "expires_in_hours": h}); r.status != 400 {
			t.Errorf("expires_in_hours %d: %d", h, r.status)
		}
	}
	if r := a.do("POST", "/api/v1/admin/invites", map[string]any{"role_ids": []string{"nope"}, "expires_in_hours": 1}); r.status != 400 {
		t.Errorf("unknown role: %d %s", r.status, r.raw)
	}
	accept := func(token, username string) result {
		return e.browser().do("POST", "/api/v1/auth/invite/"+token, map[string]string{"username": username, "password": pw})
	}
	used, _ := create(1)
	if r := accept(used, "berta"); r.status != 201 {
		t.Fatalf("first accept: %d %s", r.status, r.raw)
	}
	if r := accept(used, "carl"); r.status != http.StatusGone || r.errCode() != "invite_invalid" {
		t.Fatalf("second accept: %d %s", r.status, r.raw)
	}
	if g := e.browser().do("GET", "/api/v1/auth/invite/"+used, nil); g.body["valid"] != false {
		t.Fatalf("used invite valid: %s", g.raw)
	}
	expiring, _ := create(1)
	clock.add(time.Hour)
	if r := accept(expiring, "dora"); r.status != http.StatusGone {
		t.Fatalf("expired accept: %d %s", r.status, r.raw)
	}
	deleted, id := create(2)
	if r := a.do("DELETE", "/api/v1/admin/invites/"+id, nil); r.status != 204 {
		t.Fatalf("delete: %d", r.status)
	}
	if r := accept(deleted, "emil"); r.status != http.StatusGone {
		t.Fatalf("deleted accept: %d %s", r.status, r.raw)
	}
	if !e.hasAudit("invite.delete", "ok") {
		t.Fatal("delete not audited")
	}
	// A taken username does not consume the invitation.
	fresh, _ := create(2)
	if r := accept(fresh, "berta"); r.status != http.StatusConflict {
		t.Fatalf("duplicate username: %d %s", r.status, r.raw)
	}
	if r := accept(fresh, "fritz"); r.status != 201 {
		t.Fatalf("accept after conflict: %d %s", r.status, r.raw)
	}
	list := a.do("GET", "/api/v1/admin/invites", nil)
	invs := list.body["invites"].([]any)
	if len(invs) != 3 || invs[0].(map[string]any)["used_by"] == nil {
		t.Fatalf("list (newest first): %s", list.raw)
	}
}

func TestReplaceTOTPNeedsCurrentFactor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	b := e.browser()
	b.login("anna", pw)
	secret := e.enrollTOTP(b)
	r := b.do("POST", "/api/v1/me/totp/begin", nil)
	if r.status != http.StatusConflict || r.errCode() != "totp_already_enrolled" {
		t.Fatalf("begin without factor: %d %s", r.status, r.raw)
	}
	if r := b.do("POST", "/api/v1/me/totp/begin", map[string]string{"code": "000000"}); r.status != 401 {
		t.Fatalf("begin with wrong code: %d %s", r.status, r.raw)
	}
	r = b.do("POST", "/api/v1/me/totp/begin", map[string]string{"code": totpCode(t, secret, time.Now().Add(30*time.Second))})
	if r.status != 200 || r.body["secret"] == secret {
		t.Fatalf("begin with current code: %d %s", r.status, r.raw)
	}
	if !e.hasAudit("user.totp_begin", "ok") || !e.hasAudit("user.totp_begin", "invalid_credentials") ||
		!e.hasAudit("user.totp_begin", "totp_already_enrolled") {
		t.Fatal("begin attempts not audited")
	}
	if r := b.do("POST", "/api/v1/me/totp/confirm", map[string]string{"code": "000000"}); r.status != 401 {
		t.Fatalf("confirm with wrong code: %d %s", r.status, r.raw)
	}
	if !e.hasAudit("user.totp_enroll", "invalid_credentials") {
		t.Fatal("failed confirm not audited")
	}
}

// TestInternalErrorDoesNotLogInviteToken: request logging uses the route
// pattern, never the raw path with its secrets. Not parallel: it swaps
// the default logger.
func TestInternalErrorDoesNotLogInviteToken(t *testing.T) {
	e := newEnv(t)
	var buf syncBuffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	e.db.Close()
	const token = "SECRETINVITETOKEN"
	r := e.browser().do("GET", "/api/v1/auth/invite/"+token, nil)
	if r.status != 500 {
		t.Fatalf("closed db: %d %s", r.status, r.raw)
	}
	logged := buf.String()
	if strings.Contains(logged, token) || !strings.Contains(logged, "/api/v1/auth/invite/{token}") {
		t.Fatalf("log: %s", logged)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestAdminUnlock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, _ := e.adminBrowser("admin")
	anna := e.user("anna", pw, false)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if _, err := e.ids.RecordFailure(ctx, anna.ID, identity.FailurePassword, identity.ClientProof{}); err != nil {
			t.Fatal(err)
		}
	}
	if r := a.do("POST", "/api/v1/admin/users/"+anna.ID+"/unlock", nil); r.status != 204 {
		t.Fatalf("unlock: %d %s", r.status, r.raw)
	}
	e.browser().login("anna", pw)
	if r := a.do("POST", "/api/v1/admin/users/nope/unlock", nil); r.status != 404 {
		t.Fatalf("unknown user: %d", r.status)
	}
	if !e.hasAudit("user.unlock", "ok") {
		t.Fatal("unlock not audited")
	}
}

// TestThrottledClientRejectedWithoutCheck: once throttled, a client gets
// 429 for every attempt during the following minute, without any check
// (so without a counted failure), even after its bucket has refilled.
func TestThrottledClientRejectedWithoutCheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	anna := e.user("anna", pw, false)
	if err := e.settings.Set(context.Background(), SettingLoginRatePerMinute, 3); err != nil {
		t.Fatal(err)
	}
	b := e.browser()
	attempt := func(password string) result {
		return b.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": password})
	}
	for i := 0; i < 3; i++ {
		if r := attempt("falsch"); r.status != 401 {
			t.Fatalf("attempt %d: %d", i+1, r.status)
		}
	}
	if r := attempt("falsch"); r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") != "60" {
		t.Fatalf("4th attempt: %d %v", r.status, r.header)
	}
	e.rateClock.add(30 * time.Second) // bucket partly refilled, client still throttled
	for _, p := range []string{"falsch", pw} {
		if r := attempt(p); r.status != http.StatusTooManyRequests {
			t.Fatalf("throttled attempt (%s): %d %s", p, r.status, r.raw)
		}
	}
	if n := e.failures(anna.ID); n != 3 {
		t.Fatalf("%d failures counted, want 3 (throttled attempts are not checked)", n)
	}
	e.rateClock.add(61 * time.Second)
	b.login("anna", pw)
	// Rate limit rejections are audited at most once per IP and minute.
	n := 0
	for _, a := range e.auditEntries() {
		if a.Action == "auth.rate_limited" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d rate limit audit entries, want 1", n)
	}
}

// jarCookie returns the value of the named cookie b holds for the server.
func (b *browser) jarCookie(name string) string {
	u, _ := url.Parse(b.e.srv.URL)
	for _, c := range b.client.Jar.Cookies(u) {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

func (e *env) lock(userID string) {
	e.t.Helper()
	for i := 0; i < 5; i++ {
		if _, err := e.ids.RecordFailure(context.Background(), userID, identity.FailurePassword, identity.ClientProof{}); err != nil {
			e.t.Fatal(err)
		}
	}
}

// TestTrustedClientLogsInDuringLock: an attacker locking the account does
// not lock out its owner's trusted browser (sh_client plus its sh_trust
// secret); an unknown browser, and one that only copied the visible client
// ID, stay blocked. The trust secret is never shown by the API or audit.
func TestTrustedClientLogsInDuringLock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("anna", pw, false)
	owner := e.browser()
	r := owner.login("anna", pw) // full login: this browser becomes trusted
	tc := cookie(r, trustCookie)
	if tc == nil || tc.Value == "" || !tc.HttpOnly || tc.SameSite != http.SameSiteLaxMode || tc.Path != "/" ||
		tc.MaxAge != int((400*24*time.Hour).Seconds()) {
		t.Fatalf("trust cookie %+v", tc)
	}
	secret := tc.Value
	clientID := owner.jarCookie(clientCookie)
	if list := owner.do("GET", "/api/v1/me/clients", nil); strings.Contains(string(list.raw), secret) {
		t.Fatal("trust secret in client list")
	}
	if r := owner.do("POST", "/api/v1/auth/logout", nil); r.status != 204 {
		t.Fatalf("logout: %d", r.status)
	}
	attacker := e.browser()
	for i := 0; i < 5; i++ {
		attacker.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": "falsch"})
	}
	if r := attacker.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw}); r.status != 403 || r.errCode() != "account_locked" {
		t.Fatalf("untrusted client during lock: %d %s", r.status, r.raw)
	}
	// Knowing the client ID (visible in lists and audit) is not enough.
	copycat := e.browser()
	r = copycat.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw},
		"Cookie", clientCookie+"="+clientID)
	if r.errCode() != "account_locked" {
		t.Fatalf("client ID without trust secret during lock: %d %s", r.status, r.raw)
	}
	owner.login("anna", pw)
	if r := owner.do("GET", "/api/v1/me", nil); r.status != 200 {
		t.Fatalf("owner after login during lock: %d", r.status)
	}
	for _, a := range e.auditEntries() {
		if raw, _ := json.Marshal(a); strings.Contains(string(raw), secret) {
			t.Fatalf("trust secret in audit: %s", raw)
		}
	}
}

// TestPasswordChangeResetsTrust: after a password change no client keeps
// its trust, the current one included; it re-earns it with the next full
// login.
func TestPasswordChangeResetsTrust(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	anna := e.user("anna", pw, false)
	other := e.browser()
	other.login("anna", pw)
	other.do("POST", "/api/v1/auth/logout", nil)
	b := e.browser()
	b.login("anna", pw)
	const newPW = "ganz-neues-passwort"
	if r := b.do("POST", "/api/v1/me/password", map[string]string{"current": pw, "new": newPW}); r.status != 204 {
		t.Fatalf("password change: %d %s", r.status, r.raw)
	}
	b.do("POST", "/api/v1/auth/logout", nil)
	e.lock(anna.ID)
	for name, br := range map[string]*browser{"other": other, "current": b} {
		r := br.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": newPW})
		if r.errCode() != "account_locked" {
			t.Errorf("%s client after password change: %d %s", name, r.status, r.raw)
		}
	}
	if err := e.ids.ResetFailures(context.Background(), anna.ID); err != nil {
		t.Fatal(err)
	}
	b.login("anna", newPW) // re-earns trust
	e.lock(anna.ID)
	b.login("anna", newPW)
}

// TestTOTPEnrollmentResetsTrust: setting up 2FA withdraws the trust other
// clients earned before; the enrolling client earns it anew.
func TestTOTPEnrollmentResetsTrust(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	anna := e.user("anna", pw, false)
	other := e.browser()
	other.login("anna", pw)
	other.do("POST", "/api/v1/auth/logout", nil)
	b := e.browser()
	b.login("anna", pw)
	e.enrollTOTP(b)
	b.do("POST", "/api/v1/auth/logout", nil)
	e.lock(anna.ID)
	if r := other.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw}); r.errCode() != "account_locked" {
		t.Fatalf("client trusted before enrollment: %d %s", r.status, r.raw)
	}
	if r := b.login("anna", pw); r.body["mfa_pending"] != true {
		t.Fatalf("enrolling client during lock: %s", r.raw)
	}
}

// TestTrustedClientNeedsCompleteLogin: with 2FA, a client becomes trusted
// only by passing the second factor, and the MFA step is not blocked by
// the lock for it.
func TestTrustedClientNeedsCompleteLogin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	clock := e.useFakeClock()
	anna := e.user("anna", pw, false)
	secret, _ := e.enrollDirect(anna.ID, clock.now())
	clock.add(time.Minute)
	pendingOnly := e.browser()
	pendingOnly.login("anna", pw) // password only, MFA never passed
	pendingOnly.do("POST", "/api/v1/auth/logout", nil)
	owner := e.browser()
	owner.login("anna", pw)
	if r := owner.do("POST", "/api/v1/auth/mfa", map[string]string{"code": totpCode(t, secret, clock.now())}); r.status != 200 {
		t.Fatalf("mfa: %d %s", r.status, r.raw)
	}
	owner.do("POST", "/api/v1/auth/logout", nil)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		if _, err := e.ids.RecordFailure(ctx, anna.ID, identity.FailurePassword, identity.ClientProof{}); err != nil {
			t.Fatal(err)
		}
	}
	if r := pendingOnly.do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": pw}); r.errCode() != "account_locked" {
		t.Fatalf("client without complete login during lock: %d %s", r.status, r.raw)
	}
	owner.login("anna", pw)
	clock.add(time.Minute)
	if r := owner.do("POST", "/api/v1/auth/mfa", map[string]string{"code": totpCode(t, secret, clock.now())}); r.status != 200 {
		t.Fatalf("trusted mfa during lock: %d %s", r.status, r.raw)
	}
}

func TestRateLimitAuditedOncePerMinute(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	l := newRateLimiter(func() time.Time { return now })
	l.allow("1.1.1.1", 1)
	_, _, first := l.allow("1.1.1.1", 1)
	_, _, second := l.allow("1.1.1.1", 1)
	if !first || second {
		t.Fatalf("first %v second %v", first, second)
	}
	now = now.Add(61 * time.Second)
	l.allow("1.1.1.1", 1)
	if _, _, again := l.allow("1.1.1.1", 1); !again {
		t.Fatal("no audit after a minute")
	}
}

func TestRateKeyIPv6Prefix(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7":                 "192.0.2.7",
		"2001:db8:1:2:aaaa::1":      "2001:db8:1:2::/64",
		"2001:db8:1:2:bbbb:cccc::9": "2001:db8:1:2::/64",
		"::ffff:192.0.2.7":          "192.0.2.7",
		"not-an-ip":                 "not-an-ip",
	} {
		if got := rateKey(in); got != want {
			t.Errorf("rateKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInvalidInviteAcceptAudited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const token = "nosuchinvitetoken"
	r := e.browser().do("POST", "/api/v1/auth/invite/"+token, map[string]string{"username": "x", "password": pw})
	if r.status != http.StatusGone {
		t.Fatalf("accept: %d %s", r.status, r.raw)
	}
	found := false
	for _, a := range e.auditEntries() {
		if a.Action == "invite.accept_failed" && a.Result == "invite_invalid" {
			found = true
			if raw, _ := json.Marshal(a); strings.Contains(string(raw), token) {
				t.Fatalf("token in audit entry: %s", raw)
			}
		}
	}
	if !found {
		t.Fatal("failed accept not audited")
	}
}

func TestTokenListShowsInvalidScope(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, _ := e.adminBrowser("admin")
	anna := e.user("anna", pw, false)
	ctx := context.Background()
	token, tok, err := e.ids.CreateToken(ctx, anna.ID, "kaputt", json.RawMessage(`{"read_only":true,"bogus":1}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.ids.CreateToken(ctx, anna.ID, "gut", json.RawMessage(`{}`), nil); err != nil {
		t.Fatal(err)
	}
	r := a.do("GET", "/api/v1/admin/tokens", nil)
	if r.status != 200 {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	for _, v := range r.body["tokens"].([]any) {
		m := v.(map[string]any)
		if (m["id"] == tok.ID) != (m["scope_invalid"] == true) {
			t.Fatalf("scope_invalid wrong: %s", r.raw)
		}
	}
	if st := e.browser().do("GET", "/api/v1/auth/state", nil, "Authorization", "Bearer "+token); st.body["authenticated"] != false {
		t.Fatalf("token with invalid scope accepted: %s", st.raw)
	}
}
