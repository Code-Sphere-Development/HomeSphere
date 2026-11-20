package identity

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

const lifetime = 30 * 24 * time.Hour

// fakeClock is a settable clock for Service.now.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func withClock(s *Service) *fakeClock {
	c := &fakeClock{t: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)}
	s.now = c.now
	return c
}

func TestSessionStoredHashed(t *testing.T) {
	s, _, db := newSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna", Password: "geheim-geheim"})
	c, err := s.CreateClient(ctx, u.ID, "Safari auf iPhone", "UA")
	if err != nil {
		t.Fatal(err)
	}
	token, sess, err := s.CreateSession(ctx, u.ID, c.ID, lifetime, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(token) < 43 { // 32 bytes base64url
		t.Fatalf("token %q too short", token)
	}
	var stored string
	if err := db.QueryRow(`SELECT id_hash FROM sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, token) || stored == token {
		t.Fatal("database holds the cookie token")
	}
	if stored != HashSessionToken(token) || sess.IDHash != stored {
		t.Fatalf("stored %q, want SHA-256 of the token", stored)
	}
	got, gu, _, err := s.ValidateSession(ctx, token, lifetime)
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID != u.ID || got.ClientID != c.ID || gu.ID != u.ID {
		t.Fatalf("session %+v user %+v", got, gu)
	}
	if _, _, _, err := s.ValidateSession(ctx, token+"x", lifetime); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("wrong token: %v", err)
	}
}

func TestSessionSlidingAndThrottled(t *testing.T) {
	s, _, db := newSvc(t)
	clk := withClock(s)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna"})
	c, _ := s.CreateClient(ctx, u.ID, "x", "")
	token, sess, err := s.CreateSession(ctx, u.ID, c.ID, lifetime, false)
	if err != nil {
		t.Fatal(err)
	}
	clk.add(30 * time.Second)
	got, _, touched, err := s.ValidateSession(ctx, token, lifetime)
	if err != nil {
		t.Fatal(err)
	}
	if touched || !got.ExpiresAt.Equal(sess.ExpiresAt) {
		t.Fatalf("touched within a minute: %v %v", touched, got.ExpiresAt)
	}
	clk.add(31 * time.Second)
	got, _, touched, err = s.ValidateSession(ctx, token, lifetime)
	if err != nil {
		t.Fatal(err)
	}
	if !touched || !got.ExpiresAt.Equal(clk.now().Add(lifetime)) {
		t.Fatalf("not slid: %v %v", touched, got.ExpiresAt)
	}
	var seen string
	if err := db.QueryRow(`SELECT last_seen_at FROM clients WHERE id = ?`, c.ID).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if want := clk.now().UTC().Format("2006-01-02T15:04:05.000000000Z"); seen != want {
		t.Fatalf("client last_seen_at %s, want %s", seen, want)
	}
	// Expiry: lifetime without use.
	clk.add(lifetime + time.Second)
	if _, _, _, err := s.ValidateSession(ctx, token, lifetime); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("expired session: %v", err)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n)
	if n != 0 {
		t.Fatalf("expired session kept (%d rows)", n)
	}
}

func TestSessionInvalidForDisabledUserAndRevokedClient(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	mustUser(t, s, NewUser{Username: "admin", IsAdmin: true})
	u := mustUser(t, s, NewUser{Username: "anna"})
	c, _ := s.CreateClient(ctx, u.ID, "x", "")
	token, _, _ := s.CreateSession(ctx, u.ID, c.ID, lifetime, false)
	u.Disabled = true
	if err := s.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.ValidateSession(ctx, token, lifetime); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("disabled user: %v", err)
	}
	u.Disabled = false
	_ = s.UpdateUser(ctx, u)
	token, _, _ = s.CreateSession(ctx, u.ID, c.ID, lifetime, false)
	if err := s.RevokeClient(ctx, u.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.ValidateSession(ctx, token, lifetime); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("revoked client: %v", err)
	}
	if _, _, err := s.CreateSession(ctx, u.ID, c.ID, lifetime, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session on revoked client: %v", err)
	}
}

func TestDeleteOtherSessions(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna"})
	c, _ := s.CreateClient(ctx, u.ID, "x", "")
	keep, _, _ := s.CreateSession(ctx, u.ID, c.ID, lifetime, false)
	other, _, _ := s.CreateSession(ctx, u.ID, c.ID, lifetime, false)
	if err := s.DeleteOtherSessions(ctx, u.ID, keep); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.ValidateSession(ctx, keep, lifetime); err != nil {
		t.Fatalf("kept session: %v", err)
	}
	if _, _, _, err := s.ValidateSession(ctx, other, lifetime); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("other session: %v", err)
	}
	if err := s.DeleteSession(ctx, keep); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.ValidateSession(ctx, keep, lifetime); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("deleted session: %v", err)
	}
}

func TestClientsListedByLastSeen(t *testing.T) {
	s, _, _ := newSvc(t)
	clk := withClock(s)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna"})
	a, _ := s.CreateClient(ctx, u.ID, "a", "")
	clk.add(time.Minute)
	b, _ := s.CreateClient(ctx, u.ID, "b", "")
	clk.add(time.Minute)
	tok, _, _ := s.CreateSession(ctx, u.ID, a.ID, lifetime, false)
	clk.add(2 * time.Minute)
	if _, _, _, err := s.ValidateSession(ctx, tok, lifetime); err != nil { // a seen last
		t.Fatal(err)
	}
	other := mustUser(t, s, NewUser{Username: "ben"})
	_, _ = s.CreateClient(ctx, other.ID, "fremd", "")
	list, err := s.ListClients(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != a.ID || list[1].ID != b.ID {
		t.Fatalf("order %+v", list)
	}
}

func TestClientPatchAndOwnership(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna"})
	other := mustUser(t, s, NewUser{Username: "ben"})
	c, _ := s.CreateClient(ctx, u.ID, "a", "")
	name, ff := "iPad Küche", "tablet"
	if err := s.UpdateClient(ctx, other.ID, c.ID, ClientPatch{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign client: %v", err)
	}
	if err := s.UpdateClient(ctx, u.ID, c.ID, ClientPatch{Name: &name, FormFactorOverride: &ff}); err != nil {
		t.Fatal(err)
	}
	bad := "watch"
	if err := s.UpdateClient(ctx, u.ID, c.ID, ClientPatch{FormFactorOverride: &bad}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("bad form factor: %v", err)
	}
	empty := " "
	if err := s.UpdateClient(ctx, u.ID, c.ID, ClientPatch{Name: &empty}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty name: %v", err)
	}
	got, _ := s.GetClient(ctx, c.ID)
	if got.Name != name || got.FormFactorOverride != "tablet" {
		t.Fatalf("got %+v", got)
	}
	// Copy settings to another client of the same user.
	d, _ := s.CreateClient(ctx, u.ID, "d", "")
	if err := s.CopyClientSettings(ctx, u.ID, c.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetClient(ctx, d.ID); got.FormFactorOverride != "tablet" || got.Name != "d" {
		t.Fatalf("copied %+v", got)
	}
	foreign, _ := s.CreateClient(ctx, other.ID, "f", "")
	if err := s.CopyClientSettings(ctx, u.ID, c.ID, foreign.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("copy to foreign client: %v", err)
	}
	clear := ""
	if err := s.UpdateClient(ctx, u.ID, c.ID, ClientPatch{FormFactorOverride: &clear}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetClient(ctx, c.ID); got.FormFactorOverride != "" {
		t.Fatalf("not cleared: %+v", got)
	}
}

func TestClientForLogin(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "anna"})
	other := mustUser(t, s, NewUser{Username: "ben"})
	ua := "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"
	c, err := s.ClientForLogin(ctx, u.ID, "", ua, "de")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "Safari auf iPhone" || c.UserAgent != ua {
		t.Fatalf("new client %+v", c)
	}
	again, _ := s.ClientForLogin(ctx, u.ID, c.ID, ua, "de")
	if again.ID != c.ID {
		t.Fatal("own client not reused")
	}
	foreign, _ := s.ClientForLogin(ctx, other.ID, c.ID, ua, "en")
	if foreign.ID == c.ID || foreign.UserID != other.ID || foreign.Name != "Safari on iPhone" {
		t.Fatalf("other user's client reused: %+v", foreign)
	}
	_ = s.RevokeClient(ctx, u.ID, c.ID)
	fresh, _ := s.ClientForLogin(ctx, u.ID, c.ID, ua, "de")
	if fresh.ID == c.ID {
		t.Fatal("revoked client reused")
	}
	if list, _ := s.ListClients(ctx, u.ID); len(list) != 2 || !list[1].Revoked && !list[0].Revoked {
		t.Fatalf("revoked client not listed as revoked: %+v", list)
	}
}

func TestDescribeUserAgent(t *testing.T) {
	for _, tc := range []struct{ ua, locale, want string }{
		{"Mozilla/5.0 (iPad; CPU OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1", "de", "Safari auf iPad"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36", "de", "Chrome auf Mac"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36 Edg/130.0", "en", "Edge on Windows"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0", "de", "Firefox auf Linux"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Mobile Safari/537.36", "de", "Chrome auf Android"},
		{"curl/8.0", "de", "Unbekanntes Endgerät"},
		{"", "en", "Unknown device"},
	} {
		if got := DescribeUserAgent(tc.ua, tc.locale); got != tc.want {
			t.Errorf("%q (%s) = %q, want %q", tc.ua, tc.locale, got, tc.want)
		}
	}
}

func TestSetupOnlyWithoutUsers(t *testing.T) {
	s, _, _ := newSvc(t)
	ctx := context.Background()
	if req, err := s.SetupRequired(ctx); err != nil || !req {
		t.Fatalf("setup required = %v, %v", req, err)
	}
	u, err := s.Setup(ctx, NewUser{Username: "admin", Password: "sehr-geheim-1", DisplayName: "Collin"})
	if err != nil {
		t.Fatal(err)
	}
	if !u.IsAdmin || u.Kind != KindPerson || u.DisplayName != "Collin" {
		t.Fatalf("admin %+v", u)
	}
	if ok, _ := s.CheckPassword(ctx, u.ID, "sehr-geheim-1"); !ok {
		t.Fatal("password not set")
	}
	if ok, _ := s.CheckPassword(ctx, u.ID, "falsch"); ok {
		t.Fatal("wrong password accepted")
	}
	if _, err := s.Setup(ctx, NewUser{Username: "zwei", Password: "sehr-geheim-2"}); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("second setup: %v", err)
	}
	if req, _ := s.SetupRequired(ctx); req {
		t.Fatal("setup still required")
	}
}
