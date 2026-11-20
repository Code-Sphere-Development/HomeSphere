package identity

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
)

var tokenRe = regexp.MustCompile(`^sh_[0-9A-Za-z]{43}$`)

func TestTokenShownOnceAndHashedIdentity(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "skript", Kind: KindService})
	plain, tok, err := s.CreateToken(ctx, u.ID, "Grafana", json.RawMessage(`{"read_only":true}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !tokenRe.MatchString(plain) {
		t.Fatalf("token format %q", plain)
	}
	if tok.ID == "" || tok.UserID != u.ID || tok.Name != "Grafana" || tok.ExpiresAt != nil || tok.LastUsedAt != nil {
		t.Fatalf("token %+v", tok)
	}
	var hash string
	if err := s.db.QueryRowContext(ctx, `SELECT token_hash FROM api_tokens WHERE id = ?`, tok.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash == plain || strings.Contains(hash, plain[3:]) {
		t.Fatal("token stored in plain")
	}
	got, gu, err := s.AuthenticateToken(ctx, plain)
	if err != nil || got.ID != tok.ID || gu.ID != u.ID || string(got.Scope) != `{"read_only":true}` {
		t.Fatalf("authenticate: %+v %+v %v", got, gu, err)
	}
	list, err := s.ListTokens(ctx)
	if err != nil || len(list) != 1 || list[0].LastUsedAt == nil || !list[0].LastUsedAt.Equal(c.now()) {
		t.Fatalf("list %+v %v", list, err)
	}
	for _, bad := range []string{"", "sh_", plain + "x", "Bearer " + plain} {
		if _, _, err := s.AuthenticateToken(ctx, bad); !errors.Is(err, ErrTokenInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestTokenLastUsedThrottled(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "skript", Kind: KindService})
	plain, _, err := s.CreateToken(ctx, u.ID, "t", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	first := c.now()
	if _, _, err := s.AuthenticateToken(ctx, plain); err != nil {
		t.Fatal(err)
	}
	c.add(30 * time.Second)
	if _, _, err := s.AuthenticateToken(ctx, plain); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.ListTokens(ctx); !l[0].LastUsedAt.Equal(first) {
		t.Fatalf("last_used_at written within a minute: %v", l[0].LastUsedAt)
	}
	c.add(31 * time.Second)
	if _, _, err := s.AuthenticateToken(ctx, plain); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.ListTokens(ctx); !l[0].LastUsedAt.Equal(c.now()) {
		t.Fatalf("last_used_at not written after a minute: %v", l[0].LastUsedAt)
	}
}

func TestExpiredTokenRejectedIdentity(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "skript", Kind: KindService})
	exp := c.now().Add(time.Hour)
	plain, _, err := s.CreateToken(ctx, u.ID, "t", json.RawMessage(`{}`), &exp)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AuthenticateToken(ctx, plain); err != nil {
		t.Fatal(err)
	}
	c.add(time.Hour)
	if _, _, err := s.AuthenticateToken(ctx, plain); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("expired: %v", err)
	}
	past := c.now().Add(-time.Second)
	if _, _, err := s.CreateToken(ctx, u.ID, "t", json.RawMessage(`{}`), &past); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expiry in the past: %v", err)
	}
}

func TestTokenOfDisabledOrDeletedUser(t *testing.T) {
	s, _ := newSecSvc(t)
	ctx := context.Background()
	mustUser(t, s, NewUser{Username: "admin", IsAdmin: true})
	u := mustUser(t, s, NewUser{Username: "anna"})
	plain, tok, err := s.CreateToken(ctx, u.ID, "t", json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	u.Disabled = true
	if err := s.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AuthenticateToken(ctx, plain); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("disabled user: %v", err)
	}
	u.Disabled = false
	if err := s.UpdateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AuthenticateToken(ctx, plain); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("deleted token: %v", err)
	}
	if _, err := s.DeleteToken(ctx, tok.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	if _, _, err := s.CreateToken(ctx, "nope", "t", json.RawMessage(`{}`), nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestTokensSortedNewestFirst(t *testing.T) {
	s, c := newSecSvc(t)
	ctx := context.Background()
	u := mustUser(t, s, NewUser{Username: "skript", Kind: KindService})
	for _, n := range []string{"a", "b", "c"} {
		if _, _, err := s.CreateToken(ctx, u.ID, n, json.RawMessage(`{}`), nil); err != nil {
			t.Fatal(err)
		}
		c.add(time.Second)
	}
	l, err := s.ListTokens(ctx)
	if err != nil || len(l) != 3 || l[0].Name != "c" || l[2].Name != "a" {
		t.Fatalf("order %+v %v", l, err)
	}
}
