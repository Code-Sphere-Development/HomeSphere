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
		_, err := s.Authenticate(ctx, "anna", "falsch", ClientProof{})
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
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ClientProof{}); !errors.Is(err, ErrAccountLocked) {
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
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ClientProof{}); err != nil {
		t.Fatalf("after lock expired: %v", err)
	}
}

func TestFailuresOutsideWindowDoNotCount(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	for i := 0; i < 4; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch", ClientProof{})
	}
	c.add(16 * time.Minute)
	for i := 0; i < 4; i++ {
		if _, err := s.Authenticate(ctx, "anna", "falsch", ClientProof{}); errors.Is(err, ErrAccountLocked) {
			t.Fatal("locked by failures outside the window")
		}
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ClientProof{}); err != nil {
		t.Fatalf("correct password: %v", err)
	}
}

func TestResetFailures(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	for i := 0; i < 4; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch", ClientProof{})
	}
	if err := s.ResetFailures(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		_, _ = s.Authenticate(ctx, "anna", "falsch", ClientProof{})
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ClientProof{}); err != nil {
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
		if lt, err := s.RecordFailure(ctx, u.ID, FailurePIN, ClientProof{}); err != nil || lt != nil {
			t.Fatalf("PIN failure %d: %v %v", i, lt, err)
		}
	}
	if err := s.VerifyMFA(ctx, u.ID, "000000", "", ClientProof{}); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("wrong code: %v", err)
	}
	err := s.VerifyMFA(ctx, u.ID, "000001", "", ClientProof{})
	var lt *LockoutTriggered
	if !errors.Is(err, ErrInvalidCode) || !errors.As(err, &lt) || lt.Kind != FailureTOTP {
		t.Fatalf("fifth failure: %v", err)
	}
	if err := s.VerifyMFA(ctx, u.ID, "000002", "", ClientProof{}); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("MFA while locked: %v", err)
	}
	// Failures while locked do not extend the lock.
	if lt, err := s.RecordFailure(ctx, u.ID, FailurePIN, ClientProof{}); err != nil || lt != nil {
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
	_, _ = s.Authenticate(ctx, "anna", "falsch", ClientProof{})
	_, _ = s.Authenticate(ctx, "anna", "falsch", ClientProof{})
	c.add(30 * time.Minute)
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ClientProof{}); !errors.Is(err, ErrAccountLocked) {
		t.Fatalf("threshold/duration from settings not used: %v", err)
	}
}

func TestUnknownUserFailuresNotRecorded(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	if _, err := s.Authenticate(ctx, "niemand", "x", ClientProof{}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM auth_failures`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("failures %d %v", n, err)
	}
}

// trustedClient creates a client of the user and makes it trusted.
func trustedClient(t *testing.T, s *Service, userID string) ClientProof {
	t.Helper()
	ctx := context.Background()
	c, err := s.CreateClient(ctx, userID, "Browser", "UA")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := s.MarkClientTrusted(ctx, userID, c.ID)
	if err != nil || secret == "" {
		t.Fatalf("mark trusted: %q %v", secret, err)
	}
	return ClientProof{ID: c.ID, TrustSecret: secret}
}

func lockAccount(t *testing.T, s *Service, userID string) {
	t.Helper()
	for i := 0; i < 5; i++ {
		if _, err := s.RecordFailure(context.Background(), userID, FailurePassword, ClientProof{}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestTrustedClientBypassesLock: a lock set off by someone guessing does
// not block the owner's trusted client, proven by client ID and trust
// secret together; the client ID alone, a wrong or outdated secret,
// foreign and revoked clients stay blocked, and a trusted client loses its
// trust after too many failures of its own during the lock.
func TestTrustedClientBypassesLock(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	other := mustUser(t, s, NewUser{Username: "berta", Password: "geheim-geheim"})
	trusted := trustedClient(t, s, u.ID)
	foreign := trustedClient(t, s, other.ID)
	revoked := trustedClient(t, s, u.ID)
	if err := s.RevokeClient(ctx, u.ID, revoked.ID); err != nil {
		t.Fatal(err)
	}
	rotated := trustedClient(t, s, u.ID)
	fresh, err := s.MarkClientTrusted(ctx, u.ID, rotated.ID) // a new full login replaces the secret
	if err != nil {
		t.Fatal(err)
	}
	if secret, err := s.MarkClientTrusted(ctx, u.ID, foreign.ID); err != nil || secret != "" {
		t.Fatalf("foreign client marked: %q %v", secret, err)
	}
	lockAccount(t, s, u.ID)
	for name, c := range map[string]ClientProof{
		"none":          {},
		"id only":       {ID: trusted.ID},
		"wrong secret":  {ID: trusted.ID, TrustSecret: foreign.TrustSecret},
		"foreign":       foreign,
		"revoked":       revoked,
		"replaced":      rotated,
		"secret, no id": {TrustSecret: trusted.TrustSecret},
	} {
		if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", c); !errors.Is(err, ErrAccountLocked) {
			t.Errorf("%s during lock: %v", name, err)
		}
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ClientProof{ID: rotated.ID, TrustSecret: fresh}); err != nil {
		t.Fatalf("current secret during lock: %v", err)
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

// TestCredentialChangesResetTrust: changing the password or the second
// factor (enrollment, replacement, admin reset) withdraws the trust of
// all the user's clients.
func TestCredentialChangesResetTrust(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	other := mustUser(t, s, NewUser{Username: "berta", Password: "geheim-geheim"})
	bystander := trustedClient(t, s, other.ID)
	check := func(event string, change func()) {
		t.Helper()
		proof := trustedClient(t, s, u.ID)
		change()
		if err := s.ResetFailures(ctx, u.ID); err != nil {
			t.Fatal(err)
		}
		lockAccount(t, s, u.ID)
		if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", proof); !errors.Is(err, ErrAccountLocked) {
			t.Errorf("%s: trust survived: %v", event, err)
		}
	}
	check("password change", func() {
		if err := s.SetPassword(ctx, u.ID, "geheim-geheim"); err != nil {
			t.Fatal(err)
		}
	})
	var secret string
	check("TOTP enrollment", func() { secret, _ = enroll(t, s, c, u.ID) })
	check("TOTP replacement", func() {
		if err := s.ResetFailures(ctx, u.ID); err != nil {
			t.Fatal(err)
		}
		c.add(time.Minute)
		en, err := s.BeginTOTP(ctx, u.ID, codeAt(t, secret, c.now()), "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ConfirmTOTP(ctx, u.ID, codeAt(t, en.Secret, c.now())); err != nil {
			t.Fatal(err)
		}
	})
	check("TOTP reset", func() {
		if err := s.ResetTOTP(ctx, u.ID); err != nil {
			t.Fatal(err)
		}
	})
	// Other users' clients are not touched.
	lockAccount(t, s, other.ID)
	if _, err := s.Authenticate(ctx, "berta", "geheim-geheim", bystander); err != nil {
		t.Fatalf("other user's trust withdrawn: %v", err)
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
			_, errs[i] = s.Authenticate(ctx, "anna", "falsch", ClientProof{})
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
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ClientProof{}); !errors.Is(err, ErrAccountLocked) {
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
		_, _ = s.Authenticate(ctx, "anna", "falsch", ClientProof{})
	}
	got, err := s.GetUserByUsername(ctx, "anna")
	if err != nil || got.ID != u.ID {
		t.Fatalf("by username: %+v %v", got, err)
	}
	if err := s.ResetFailures(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "anna", "geheim-geheim", ClientProof{}); err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	if _, err := s.GetUserByUsername(ctx, "niemand"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}
