package identity

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"smarthome/internal/secrets"
	"smarthome/internal/settings"
)

// newSecSvc is a service with a secret box and a fake clock.
func newSecSvc(t *testing.T) (*Service, *fakeClock) {
	t.Helper()
	s, _, _ := newSvc(t)
	box, err := secrets.LoadOrCreate(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	s.UseSecretBox(box)
	return s, withClock(s)
}

func codeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	c, err := totp.GenerateCodeCustom(secret, at, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// enroll runs begin and confirm and returns the secret and recovery codes.
func enroll(t *testing.T, s *Service, c *fakeClock, userID string) (string, []string) {
	t.Helper()
	ctx := context.Background()
	en, err := s.BeginTOTP(ctx, userID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	codes, err := s.ConfirmTOTP(ctx, userID, codeAt(t, en.Secret, c.now()))
	if err != nil {
		t.Fatal(err)
	}
	return en.Secret, codes
}

var recoveryRe = regexp.MustCompile(`^[0-9abcdefghjkmnpqrstvwxyz]{4}-[0-9abcdefghjkmnpqrstvwxyz]{4}$`)

func TestTOTPEnrollment(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	if st, err := s.MFAStatus(ctx, u.ID); err != nil || st.Enrolled || st.Required {
		t.Fatalf("before: %+v %v", st, err)
	}
	en, err := s.BeginTOTP(ctx, u.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if en.Secret == "" || !strings.HasPrefix(en.URL, "otpauth://totp/") || !strings.Contains(en.URL, "anna") {
		t.Fatalf("enrollment %+v", en)
	}
	// Only a pending secret: not enrolled yet, a wrong code does not confirm.
	if st, _ := s.MFAStatus(ctx, u.ID); st.Enrolled {
		t.Fatal("enrolled before confirm")
	}
	if _, err := s.ConfirmTOTP(ctx, u.ID, "000000"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("wrong confirm code: %v", err)
	}
	codes, err := s.ConfirmTOTP(ctx, u.ID, codeAt(t, en.Secret, c.now()))
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 10 {
		t.Fatalf("%d recovery codes", len(codes))
	}
	seen := map[string]bool{}
	for _, rc := range codes {
		if !recoveryRe.MatchString(rc) || seen[rc] {
			t.Fatalf("recovery code %q", rc)
		}
		seen[rc] = true
	}
	if st, _ := s.MFAStatus(ctx, u.ID); !st.Enrolled {
		t.Fatal("not enrolled after confirm")
	}
	// The secret is sealed at rest, recovery codes are hashed.
	var stored string
	if err := s.db.QueryRowContext(ctx, `SELECT totp_secret FROM users WHERE id = ?`, u.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == "" || strings.Contains(stored, en.Secret) {
		t.Fatalf("secret not sealed: %q", stored)
	}
	var plain int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM totp_recovery_codes WHERE code_hash = ?`, codes[0]).Scan(&plain); err != nil || plain != 0 {
		t.Fatalf("recovery code stored in plain: %d %v", plain, err)
	}
}

func TestTOTPVerifyAndReplay(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	secret, _ := enroll(t, s, c, u.ID)
	c.add(time.Minute)
	code := codeAt(t, secret, c.now())
	if err := s.VerifyMFA(ctx, u.ID, code, "", ClientProof{}); err != nil {
		t.Fatalf("valid code: %v", err)
	}
	// The same code is not accepted twice.
	if err := s.VerifyMFA(ctx, u.ID, code, "", ClientProof{}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("replayed code: %v", err)
	}
	// ±1 step is accepted.
	c.add(time.Minute)
	if err := s.VerifyMFA(ctx, u.ID, codeAt(t, secret, c.now().Add(-30*time.Second)), "", ClientProof{}); err != nil {
		t.Fatalf("previous step: %v", err)
	}
	c.add(time.Minute)
	if err := s.VerifyMFA(ctx, u.ID, codeAt(t, secret, c.now().Add(-90*time.Second)), "", ClientProof{}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("three steps old: %v", err)
	}
}

func TestRecoveryCodeSingleUseIdentity(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	_, codes := enroll(t, s, c, u.ID)
	// Upper case and without the dash is the same code.
	in := strings.ToUpper(strings.ReplaceAll(codes[3], "-", ""))
	if err := s.VerifyMFA(ctx, u.ID, "", in, ClientProof{}); err != nil {
		t.Fatalf("recovery code: %v", err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "", codes[3], ClientProof{}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("reused recovery code: %v", err)
	}
	// Regenerating invalidates the old set.
	fresh, err := s.RegenerateRecoveryCodes(ctx, u.ID)
	if err != nil || len(fresh) != 10 {
		t.Fatalf("regenerate: %d %v", len(fresh), err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "", codes[4], ClientProof{}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("old set still valid: %v", err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "", fresh[0], ClientProof{}); err != nil {
		t.Fatalf("new set: %v", err)
	}
}

func TestTOTPRequiredByAdminOrRole(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	admin := mustUser(t, s, NewUser{Username: "admin", IsAdmin: true})
	anna := mustUser(t, s, NewUser{Username: "anna"})
	st := settings.New(s.db)
	RegisterSettings(st)
	s.UseSettings(st)
	if st, _ := s.MFAStatus(ctx, admin.ID); st.Required {
		t.Fatal("admin requires 2FA although security.require_admin_2fa is off")
	}
	if err := st.Set(ctx, SettingRequireAdmin2FA, true); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.MFAStatus(ctx, admin.ID); !st.Required {
		t.Fatal("admin does not require 2FA")
	}
	if err := st.Set(ctx, SettingRequireAdmin2FA, false); err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRole(ctx, "Sicherheit", true)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := s.MFAStatus(ctx, anna.ID); st.Required {
		t.Fatal("anna requires 2FA without role")
	}
	if err := s.SetUserRoles(ctx, anna.ID, []string{r.ID}); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.MFAStatus(ctx, anna.ID); !st.Required {
		t.Fatal("role require_2fa not applied")
	}
}

// TestAdminMFAFailsClosed: when the admin 2FA setting cannot be read, an
// administrator's status is an error, never "not required".
func TestAdminMFAFailsClosed(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	admin := mustUser(t, s, NewUser{Username: "admin", IsAdmin: true})
	anna := mustUser(t, s, NewUser{Username: "anna"})
	st := settings.New(s.db)
	RegisterSettings(st)
	s.UseSettings(st)
	// A stored value that is no boolean: the read fails.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)`, SettingRequireAdmin2FA, `"kaputt"`); err != nil {
		t.Fatal(err)
	}
	if mfa, err := s.MFAStatus(ctx, admin.ID); err == nil {
		t.Fatalf("unreadable setting gave %+v without error", mfa)
	}
	// Users who are no administrators do not depend on the setting.
	if _, err := s.MFAStatus(ctx, anna.ID); err != nil {
		t.Fatalf("non-admin: %v", err)
	}
	// Enrolling and new recovery codes only need the enrollment, not the
	// setting: the administrator can still set up a second factor.
	if _, err := s.RegenerateRecoveryCodes(ctx, admin.ID); !errors.Is(err, ErrTOTPNotEnrolled) {
		t.Fatalf("regenerate without enrollment: %v", err)
	}
	enroll(t, s, c, admin.ID) // BeginTOTP and ConfirmTOTP
	if codes, err := s.RegenerateRecoveryCodes(ctx, admin.ID); err != nil || len(codes) == 0 {
		t.Fatalf("regenerate: %d %v", len(codes), err)
	}
	if _, err := s.RegenerateRecoveryCodes(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("regenerate for an unknown user: %v", err)
	}
}

func TestResetTOTP(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna"})
	_, codes := enroll(t, s, c, u.ID)
	if err := s.ResetTOTP(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.MFAStatus(ctx, u.ID); st.Enrolled {
		t.Fatal("still enrolled after reset")
	}
	if err := s.VerifyMFA(ctx, u.ID, "", codes[0], ClientProof{}); !errors.Is(err, ErrTOTPNotEnrolled) {
		t.Fatalf("recovery code after reset: %v", err)
	}
	var left int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM totp_recovery_codes WHERE user_id = ?`, u.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("recovery codes left after reset: %d %v", left, err)
	}
	if err := s.ResetTOTP(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestTOTPWithoutBox(t *testing.T) {
	s, _, _ := newSvc(t)
	u := mustUser(t, s, NewUser{Username: "anna"})
	if _, err := s.BeginTOTP(context.Background(), u.ID, "", ""); err == nil {
		t.Fatal("begin without secret box succeeded")
	}
}

// TestBeginTOTPWhenEnrolledNeedsFactor: replacing an existing TOTP setup
// requires the current factor, so a hijacked session cannot take it over.
func TestBeginTOTPWhenEnrolledNeedsFactor(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna"})
	secret, codes := enroll(t, s, c, u.ID)
	if _, err := s.BeginTOTP(ctx, u.ID, "", ""); !errors.Is(err, ErrTOTPAlreadyEnrolled) {
		t.Fatalf("begin without factor: %v", err)
	}
	if _, err := s.BeginTOTP(ctx, u.ID, "000000", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("begin with wrong code: %v", err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_failures WHERE user_id = ?`, u.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("wrong code not counted: %d %v", n, err)
	}
	if _, err := s.BeginTOTP(ctx, u.ID, "", codes[0]); err != nil {
		t.Fatalf("begin with recovery code: %v", err)
	}
	c.add(time.Minute)
	en, err := s.BeginTOTP(ctx, u.ID, codeAt(t, secret, c.now()), "")
	if err != nil {
		t.Fatalf("begin with current code: %v", err)
	}
	// The old secret stays valid until the new one is confirmed.
	if st, _ := s.MFAStatus(ctx, u.ID); !st.Enrolled {
		t.Fatal("not enrolled during re-enrollment")
	}
	c.add(time.Minute)
	if _, err := s.ConfirmTOTP(ctx, u.ID, codeAt(t, en.Secret, c.now())); err != nil {
		t.Fatalf("confirm new secret: %v", err)
	}
}

// TestLockRecheckedAfterVerification: a lock that triggers while a
// (slow) verification runs wins over its success, and nothing is used up.
func TestLockRecheckedAfterVerification(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	secret, codes := enroll(t, s, c, u.ID)
	c.add(time.Minute)
	lockDuringVerify := func() {
		s.afterVerify = func() {
			s.afterVerify = nil
			for i := 0; i < 5; i++ {
				if _, err := s.RecordFailure(ctx, u.ID, FailurePassword, ClientProof{}); err != nil {
					t.Error(err)
				}
			}
		}
	}
	lockDuringVerify()
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ClientProof{}); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("password success after lock: %v", err)
	}
	if err := s.ResetFailures(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	code := codeAt(t, secret, c.now())
	lockDuringVerify()
	if err := s.VerifyMFA(ctx, u.ID, code, "", ClientProof{}); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("TOTP success after lock: %v", err)
	}
	if err := s.ResetFailures(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	lockDuringVerify()
	if err := s.VerifyMFA(ctx, u.ID, "", codes[0], ClientProof{}); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("recovery success after lock: %v", err)
	}
	if err := s.ResetFailures(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPIN(ctx, u.ID, "1234"); err != nil {
		t.Fatal(err)
	}
	lockDuringVerify()
	if _, err := s.CheckPIN(ctx, u.ID, "1234"); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("PIN success after lock: %v", err)
	}
	s.afterVerify = nil
	if err := s.ResetFailures(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	// Neither the TOTP step nor the recovery code was used up.
	if err := s.VerifyMFA(ctx, u.ID, code, "", ClientProof{}); err != nil {
		t.Fatalf("code after unlock: %v", err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "", codes[0], ClientProof{}); err != nil {
		t.Fatalf("recovery code after unlock: %v", err)
	}
}
