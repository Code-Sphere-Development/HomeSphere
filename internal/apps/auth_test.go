package apps

import (
	"context"
	"sync"
	"testing"
	"time"

	"smarthome/internal/dashboards"
	"smarthome/internal/policy"
)

type fakeSessions struct {
	mu    sync.Mutex
	valid bool
	calls int
}

func (f *fakeSessions) Subject(_ context.Context, _ string) (policy.Subject, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return policy.Subject{UserID: "u1"}, f.valid
}

type fakeAccess struct {
	mu    sync.Mutex
	allow bool
	calls int
	kind  string
}

func (f *fakeAccess) CanOpen(_ context.Context, kind, _ string, _ policy.Subject) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.kind = kind
	return f.allow
}

type authEnv struct {
	a   *Auth
	s   *fakeSessions
	acc *fakeAccess
	now time.Time
}

func newAuthEnv() *authEnv {
	e := &authEnv{s: &fakeSessions{valid: true}, acc: &fakeAccess{allow: true}, now: time.Unix(1_700_000_000, 0)}
	e.a = NewAuth(e.s, e.acc, func() time.Time { return e.now })
	return e
}

func (e *authEnv) session(t *testing.T) string {
	t.Helper()
	tk := e.a.IssueTicket("app1", "plat", "u1")
	sess, ok := e.a.Redeem("app1", tk, "")
	if !ok || sess == "" {
		t.Fatal("redeem failed")
	}
	return sess
}

func TestTicketSingleUse(t *testing.T) {
	e := newAuthEnv()
	tk := e.a.IssueTicket("app1", "plat", "u1")
	if _, ok := e.a.Redeem("app1", tk, ""); !ok {
		t.Fatal("first redeem should succeed")
	}
	if _, ok := e.a.Redeem("app1", tk, ""); ok {
		t.Fatal("second redeem should fail")
	}
}

func TestTicketExpires(t *testing.T) {
	e := newAuthEnv()
	tk := e.a.IssueTicket("app1", "plat", "u1")
	e.now = e.now.Add(61 * time.Second)
	if _, ok := e.a.Redeem("app1", tk, ""); ok {
		t.Fatal("expired ticket must fail")
	}
}

func TestTicketBoundToApp(t *testing.T) {
	e := newAuthEnv()
	tk := e.a.IssueTicket("app1", "plat", "u1")
	if _, ok := e.a.Redeem("app2", tk, ""); ok {
		t.Fatal("ticket for another app must fail")
	}
}

func TestTicketStoredHashed(t *testing.T) {
	e := newAuthEnv()
	tk := e.a.IssueTicket("app1", "plat", "u1")
	e.a.mu.Lock()
	defer e.a.mu.Unlock()
	if len(e.a.tickets) != 1 {
		t.Fatalf("tickets = %d", len(e.a.tickets))
	}
	for k := range e.a.tickets {
		if k == tk {
			t.Fatal("ticket stored in plaintext")
		}
	}
}

func TestCheckCachesWithinRecheck(t *testing.T) {
	e := newAuthEnv()
	sess := e.session(t)
	if !e.a.Check(context.Background(), "app1", sess) {
		t.Fatal("first check should pass")
	}
	e.now = e.now.Add(5 * time.Second)
	if !e.a.Check(context.Background(), "app1", sess) {
		t.Fatal("cached check should pass")
	}
	if e.acc.calls != 1 || e.s.calls != 1 {
		t.Fatalf("calls access=%d sessions=%d, want 1/1", e.acc.calls, e.s.calls)
	}
	if e.acc.kind != dashboards.KindApp {
		t.Fatalf("kind = %q", e.acc.kind)
	}
	e.now = e.now.Add(6 * time.Second)
	if !e.a.Check(context.Background(), "app1", sess) {
		t.Fatal("recheck should pass")
	}
	if e.acc.calls != 2 {
		t.Fatalf("access calls = %d, want 2", e.acc.calls)
	}
}

func TestRevokedRightBlocksWithinCache(t *testing.T) {
	e := newAuthEnv()
	sess := e.session(t)
	if !e.a.Check(context.Background(), "app1", sess) {
		t.Fatal("should pass")
	}
	e.acc.allow = false
	e.now = e.now.Add(11 * time.Second)
	if e.a.Check(context.Background(), "app1", sess) {
		t.Fatal("revoked right must block")
	}
	e.acc.allow = true
	if e.a.Check(context.Background(), "app1", sess) {
		t.Fatal("session must be deleted after failure")
	}
}

func TestSessionEndedBlocks(t *testing.T) {
	e := newAuthEnv()
	sess := e.session(t)
	e.s.valid = false
	e.now = e.now.Add(11 * time.Second)
	if e.a.Check(context.Background(), "app1", sess) {
		t.Fatal("ended platform session must block")
	}
}

func TestIdleExpiry(t *testing.T) {
	e := newAuthEnv()
	sess := e.session(t)
	e.now = e.now.Add(13 * time.Hour)
	if e.a.Check(context.Background(), "app1", sess) {
		t.Fatal("idle session must expire")
	}
}

func TestCheckWrongAppAndRevoke(t *testing.T) {
	e := newAuthEnv()
	sess := e.session(t)
	if e.a.Check(context.Background(), "app2", sess) {
		t.Fatal("session bound to app1")
	}
	e.a.Revoke(sess)
	if e.a.Check(context.Background(), "app1", sess) {
		t.Fatal("revoked session must fail")
	}
}

func TestAuthConcurrent(t *testing.T) {
	e := newAuthEnv()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tk := e.a.IssueTicket("app1", "plat", "u1")
			if s, ok := e.a.Redeem("app1", tk, ""); ok {
				e.a.Check(context.Background(), "app1", s)
				e.a.Revoke(s)
			}
		}()
	}
	wg.Wait()
}

// TestRedeemRejectsForeignPlatformSession: a ticket redeemed in a browser
// that presents a different platform session fails and is still consumed;
// the issuing session and an absent platform cookie are accepted.
func TestRedeemRejectsForeignPlatformSession(t *testing.T) {
	e := newAuthEnv()
	tk := e.a.IssueTicket("app1", "plat", "u1")
	if _, ok := e.a.Redeem("app1", tk, "other"); ok {
		t.Fatal("foreign platform session must fail")
	}
	if _, ok := e.a.Redeem("app1", tk, "plat"); ok {
		t.Fatal("ticket must be consumed by the failed redemption")
	}
	if _, ok := e.a.Redeem("app1", e.a.IssueTicket("app1", "plat", "u1"), "plat"); !ok {
		t.Fatal("issuing platform session must succeed")
	}
	if _, ok := e.a.Redeem("app1", e.a.IssueTicket("app1", "plat", "u1"), ""); !ok {
		t.Fatal("no platform cookie (hostname mode) must succeed")
	}
}
