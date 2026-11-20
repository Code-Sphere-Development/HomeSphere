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
	en, err := s.BeginTOTP(ctx, userID)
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
	en, err := s.BeginTOTP(ctx, u.ID)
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
	if err := s.VerifyMFA(ctx, u.ID, code, ""); err != nil {
		t.Fatalf("valid code: %v", err)
	}
	// The same code is not accepted twice.
	if err := s.VerifyMFA(ctx, u.ID, code, ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("replayed code: %v", err)
	}
	// ±1 step is accepted.
	c.add(time.Minute)
	if err := s.VerifyMFA(ctx, u.ID, codeAt(t, secret, c.now().Add(-30*time.Second)), ""); err != nil {
		t.Fatalf("previous step: %v", err)
	}
	c.add(time.Minute)
	if err := s.VerifyMFA(ctx, u.ID, codeAt(t, secret, c.now().Add(-90*time.Second)), ""); !errors.Is(err, ErrInvalidCode) {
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
	if err := s.VerifyMFA(ctx, u.ID, "", in); err != nil {
		t.Fatalf("recovery code: %v", err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "", codes[3]); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("reused recovery code: %v", err)
	}
	// Regenerating invalidates the old set.
	fresh, err := s.RegenerateRecoveryCodes(ctx, u.ID)
	if err != nil || len(fresh) != 10 {
		t.Fatalf("regenerate: %d %v", len(fresh), err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "", codes[4]); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("old set still valid: %v", err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "", fresh[0]); err != nil {
		t.Fatalf("new set: %v", err)
	}
}

func TestTOTPRequiredByAdminOrRole(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	admin := mustUser(t, s, NewUser{Username: "admin", IsAdmin: true})
	anna := mustUser(t, s, NewUser{Username: "anna"})
	if st, _ := s.MFAStatus(ctx, admin.ID); !st.Required {
		t.Fatal("admin does not require 2FA")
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
	if err := s.VerifyMFA(ctx, u.ID, "", codes[0]); !errors.Is(err, ErrTOTPNotEnrolled) {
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
	if _, err := s.BeginTOTP(context.Background(), u.ID); err == nil {
		t.Fatal("begin without secret box succeeded")
	}
}
