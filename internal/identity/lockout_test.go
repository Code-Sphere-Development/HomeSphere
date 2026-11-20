package identity

import (
	"context"
	"errors"
	"sync"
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
		_, err := s.Authenticate(ctx, "anna", "falsch", "")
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
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ""); !errors.Is(err, ErrAccountLocked) {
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
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ""); err != nil {
		t.Fatalf("after lock expired: %v", err)
	}
}

func TestFailuresOutsideWindowDoNotCount(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	for i := 0; i < 4; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch", "")
	}
	c.add(16 * time.Minute)
	for i := 0; i < 4; i++ {
		if _, err := s.Authenticate(ctx, "anna", "falsch", ""); errors.Is(err, ErrAccountLocked) {
			t.Fatal("locked by failures outside the window")
		}
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ""); err != nil {
		t.Fatalf("correct password: %v", err)
	}
}

func TestResetFailures(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	for i := 0; i < 4; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch", "")
	}
	if err := s.ResetFailures(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch", "")
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ""); err != nil {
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
		if lt, err := s.RecordFailure(ctx, u.ID, FailurePIN, ""); err != nil || lt != nil {
			t.Fatalf("PIN failure %d: %v %v", i, lt, err)
		}
	}
	if err := s.VerifyMFA(ctx, u.ID, "000000", "", ""); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("wrong code: %v", err)
	}
	err := s.VerifyMFA(ctx, u.ID, "000001", "", "")
	var lt *LockoutTriggered
	if !errors.Is(err, ErrInvalidCode) || !errors.As(err, &lt) || lt.Kind != FailureTOTP {
		t.Fatalf("fifth failure: %v", err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "000002", "", ""); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("MFA while locked: %v", err)
	}
	// Failures while locked do not extend the lock.
	if lt, err := s.RecordFailure(ctx, u.ID, FailurePIN, ""); err != nil || lt != nil {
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
	_, _ = s.Authenticate(ctx, "anna", "falsch", "")
	_, _ = s.Authenticate(ctx, "anna", "falsch", "")
	c.add(30 * time.Minute)
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ""); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("threshold/duration from settings not used: %v", err)
	}
}

func TestUnknownUserFailuresNotRecorded(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	if _, err := s.Authenticate(ctx, "niemand", "x", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_failures`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("failures %d %v", n, err)
	}
}

// TestTrustedClientBypassesLock: a lock set off by someone guessing does
// not block the owner's trusted client; untrusted, foreign and revoked
// clients stay blocked, and a trusted client loses its trust after too
// many failures of its own during the lock.
func TestTrustedClientBypassesLock(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	other := mustUser(t, s, NewUser{Username: "berta", Password: "geheim-geheim"})
	client := func(userID string, trusted bool) string {
		c, err := s.CreateClient(ctx, userID, "Browser", "UA")
		if err != nil {
			t.Fatal(err)
		}
		if trusted {
			if err := s.MarkClientTrusted(ctx, userID, c.ID); err != nil {
				t.Fatal(err)
			}
		}
		return c.ID
	}
	trusted, untrusted, foreign, revoked := client(u.ID, true), client(u.ID, false), client(other.ID, true), client(u.ID, true)
	if err := s.RevokeClient(ctx, u.ID, revoked); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch", "")
	}
	for name, id := range map[string]string{"none": "", "untrusted": untrusted, "foreign": foreign, "revoked": revoked} {
		if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", id); !errors.Is(err, ErrAccountLocked) {
			t.Errorf("%s client during lock: %v", name, err)
		}
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", trusted); err != nil {
		t.Fatalf("trusted client during lock: %v", err)
	}
	// Failures of the trusted client still count: after five it is
	// blocked like any other.
	for i := 0; i < 5; i++ {
		if _, err := s.Authenticate(ctx, "anna", "falsch", trusted); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("trusted wrong password %d: %v", i+1, err)
		}
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", trusted); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("trusted client after five failures: %v", err)
	}
}

// TestParallelAttemptsLockOnce: concurrent wrong passwords lock the
// account exactly once (no attempt beyond the threshold triggers or
// extends it), and a correct password afterwards is rejected. The race of
// a correct password with the triggering failure is covered
// deterministically by TestLockRecheckedAfterVerification.
func TestParallelAttemptsLockOnce(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	const wrong = 6
	errs := make([]error, wrong)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range errs {
		wg.Go(func() {
			<-start
			_, errs[i] = s.Authenticate(ctx, "anna", "falsch", "")
		})
	}
	close(start)
	wg.Wait()
	triggers := 0
	for _, err := range errs {
		var lt *LockoutTriggered
		if errors.As(err, &lt) {
			triggers++
		}
		if !errors.Is(err, ErrInvalidCredentials) && !errors.Is(err, ErrAccountLocked) {
			t.Fatalf("unexpected error %v", err)
		}
	}
	if triggers != 1 {
		t.Fatalf("%d lockout triggers, want 1", triggers)
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ""); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("correct password after parallel lock: %v", err)
	}
	if _, locked, _ := s.LockedUntil(ctx, u.ID); !locked {
		t.Fatal("not locked")
	}
}

func TestUnlockByName(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "Anna", Password: "geheim-geheim"})
	for i := 0; i < 5; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch", "")
	}
	got, err := s.GetUserByUsername(ctx, "anna")
	if err != nil || got.ID != u.ID {
		t.Fatalf("by username: %+v %v", got, err)
	}
	if err := s.ResetFailures(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ""); err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	if _, err := s.GetUserByUsername(ctx, "niemand"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}
