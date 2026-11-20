package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"smarthome/internal/settings"
)

func TestAccountLockAfterFiveFailuresIdentity(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	var triggered *LockoutTriggered
	for i := 0; i < 5; i++ {
		_, err := s.Authenticate(ctx, "anna", "falsch")
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
		if errors.As(err, &triggered) != (i == 4) {
			t.Fatalf("attempt %d: lockout triggered = %v", i+1, triggered)
		}
	}
	if triggered.UserID != u.ID || !triggered.Until.Equal(c.now().Add(15*time.Minute)) || triggered.Kind != FailurePassword {
		t.Fatalf("triggered %+v", triggered)
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim"); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("correct password while locked: %v", err)
	}
	// While locked the PIN is not checked either.
	if err := s.SetPIN(ctx, u.ID, "1234"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CheckPIN(ctx, u.ID, "1234"); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("PIN while locked: %v", err)
	}
	c.add(15 * time.Minute)
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim"); err != nil {
		t.Fatalf("after lock expired: %v", err)
	}
}

func TestFailuresOutsideWindowDoNotCount(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	for i := 0; i < 4; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch")
	}
	c.add(16 * time.Minute)
	for i := 0; i < 4; i++ {
		if _, err := s.Authenticate(ctx, "anna", "falsch"); errors.Is(err, ErrAccountLocked) {
			t.Fatal("locked by failures outside the window")
		}
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim"); err != nil {
		t.Fatalf("correct password: %v", err)
	}
}

func TestResetFailures(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	for i := 0; i < 4; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch")
	}
	if err := s.ResetFailures(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch")
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim"); err != nil {
		t.Fatalf("locked although the counter was reset: %v", err)
	}
}

// TestPINAndTOTPFailuresCount: wrong PINs (via RecordFailure, the devices
// hook) and wrong TOTP codes count toward the same lock.
func TestPINAndTOTPFailuresCount(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	enroll(t, s, c, u.ID)
	for i := 0; i < 3; i++ {
		if lt, err := s.RecordFailure(ctx, u.ID, FailurePIN); err != nil || lt != nil {
			t.Fatalf("PIN failure %d: %v %v", i, lt, err)
		}
	}
	if err := s.VerifyMFA(ctx, u.ID, "000000", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("wrong code: %v", err)
	}
	err := s.VerifyMFA(ctx, u.ID, "000001", "")
	var lt *LockoutTriggered
	if !errors.Is(err, ErrInvalidCode) || !errors.As(err, &lt) || lt.Kind != FailureTOTP {
		t.Fatalf("fifth failure: %v", err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "000002", ""); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("MFA while locked: %v", err)
	}
	// Failures while locked do not extend the lock.
	if lt, err := s.RecordFailure(ctx, u.ID, FailurePIN); err != nil || lt != nil {
		t.Fatalf("failure while locked: %v %v", lt, err)
	}
	if until, locked, _ := s.LockedUntil(ctx, u.ID); !locked || !until.Equal(c.now().Add(15*time.Minute)) {
		t.Fatalf("lock until %v %v", until, locked)
	}
}

func TestLockoutSettings(t *testing.T) {
	s, c := newSecSvc(t)
	st := settings.New(s.db)
	RegisterSettings(st)
	s.UseSettings(st)
	ctx := context.Background()
	if err := st.Set(ctx, SettingLockoutThreshold, 2); err != nil {
		t.Fatal(err)
	}
	if err := st.Set(ctx, SettingLockoutDuration, time.Hour); err != nil {
		t.Fatal(err)
	}
	mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	_, _ = s.Authenticate(ctx, "anna", "falsch")
	_, _ = s.Authenticate(ctx, "anna", "falsch")
	c.add(30 * time.Minute)
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim"); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("threshold/duration from settings not used: %v", err)
	}
}

func TestUnknownUserFailuresNotRecorded(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	if _, err := s.Authenticate(ctx, "niemand", "x"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_failures`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("failures %d %v", n, err)
	}
}
