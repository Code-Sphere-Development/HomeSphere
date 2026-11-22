package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const tgPath = "/api/v1/me/telegram"
const tgToken = "123456:ABCdefGhIJKlmNoPQRsTUVwxyZ-12345"

func TestTelegramLinkSessionOnlyOwnOnlyAndNeedsToken(t *testing.T) {
	e := newEnv(t)
	bAnna, _ := e.signedIn("anna", false)
	admin, _ := e.signedIn("admin", true)
	anon := e.browser()

	for _, c := range []struct{ method, path string }{{"GET", tgPath}, {"POST", tgPath + "/link"}, {"DELETE", tgPath}} {
		if r := anon.do(c.method, c.path, nil); r.status != http.StatusUnauthorized {
			t.Fatalf("anonymous %s %s: %d", c.method, c.path, r.status)
		}
	}
	if r := bAnna.do("POST", tgPath+"/link", nil); r.status != http.StatusConflict {
		t.Fatalf("link without token: %d %s", r.status, r.raw)
	}
	if r := bAnna.do("GET", tgPath, nil); r.status != 200 || r.body["configured"] != false || r.body["linked"] != false {
		t.Fatalf("state: %d %s", r.status, r.raw)
	}
	// Only admins set the token, and it must look like one.
	if r := bAnna.do("PUT", "/api/v1/admin/notify/telegram", map[string]any{"bot_token": tgToken}); r.status != http.StatusForbidden {
		t.Fatalf("user sets token: %d", r.status)
	}
	if r := admin.do("PUT", "/api/v1/admin/notify/telegram", map[string]any{"bot_token": "nope"}); r.status != http.StatusBadRequest {
		t.Fatalf("bad token: %d", r.status)
	}
	r := admin.do("PUT", "/api/v1/admin/notify/telegram", map[string]any{"bot_token": tgToken})
	if r.status != 200 || r.body["configured"] != true {
		t.Fatalf("set token: %d %s", r.status, r.raw)
	}
	r = bAnna.do("POST", tgPath+"/link", nil)
	code, _ := r.body["code"].(string)
	if r.status != http.StatusCreated || len(code) != 10 || r.body["expires_at"] == "" {
		t.Fatalf("link: %d %s", r.status, r.raw)
	}
	// A link row of anna is invisible to bob, and deleting is own-only.
	if _, err := e.db.Exec(`INSERT INTO telegram_links(user_id, chat_id, linked_at) SELECT id, 7, '2026-01-01T00:00:00Z' FROM users WHERE username = 'anna'`); err != nil {
		t.Fatal(err)
	}
	bBob, _ := e.signedIn("bob", false)
	if r := bBob.do("GET", tgPath, nil); r.body["linked"] != false {
		t.Fatalf("bob sees anna's link: %s", r.raw)
	}
	if r := bBob.do("DELETE", tgPath, nil); r.status != http.StatusNoContent {
		t.Fatalf("bob unlink: %d", r.status)
	}
	if r := bAnna.do("GET", tgPath, nil); r.body["linked"] != true || r.body["linked_at"] == nil {
		t.Fatalf("anna lost her link: %s", r.raw)
	}
	// Signing out another client of anna's does not matter: Telegram is per user.
	if r := bAnna.do("DELETE", tgPath, nil); r.status != http.StatusNoContent {
		t.Fatalf("unlink: %d", r.status)
	}
	if r := bAnna.do("GET", tgPath, nil); r.body["linked"] != false {
		t.Fatalf("still linked: %s", r.raw)
	}
	// The pending code was stored hashed.
	var n int
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM telegram_link_codes WHERE code_hash = ?`, code).Scan(&n)
	if n != 0 {
		t.Fatal("code stored in plain")
	}

	if r := admin.do("DELETE", "/api/v1/admin/notify/telegram", nil); r.status != http.StatusNoContent {
		t.Fatalf("clear: %d", r.status)
	}
	if r := admin.do("GET", "/api/v1/admin/notify/telegram", nil); r.body["configured"] != false {
		t.Fatalf("still configured: %s", r.raw)
	}
}

func TestTelegramTokenNeverReturned(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	bAnna, _ := e.signedIn("anna", false)
	var seen []string
	rec := func(r result) { seen = append(seen, string(r.raw)) }
	r := admin.do("PUT", "/api/v1/admin/notify/telegram", map[string]any{"bot_token": tgToken})
	rec(r)
	for _, path := range []string{"/api/v1/admin/notify/telegram", tgPath, "/api/v1/me", "/api/v1/admin/settings"} {
		for _, b := range []*browser{admin, bAnna} {
			rec(b.do("GET", path, nil))
		}
	}
	rec(bAnna.do("POST", tgPath+"/link", nil))
	for _, en := range e.auditEntries() {
		seen = append(seen, fmt.Sprintf("%+v", en))
	}
	var sawAudit bool
	for _, en := range e.auditEntries() {
		sawAudit = sawAudit || en.Action == "notify.telegram_token_set"
	}
	if !sawAudit {
		t.Fatal("token change not audited")
	}
	for _, s := range seen {
		if strings.Contains(s, tgToken) || strings.Contains(s, "ABCdefGhIJ") {
			t.Fatalf("token leaked: %s", s)
		}
	}
	// Not in the database in plain either.
	var sealed string
	_ = e.db.QueryRow(`SELECT token_sealed FROM telegram_config`).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, "ABCdefGhIJ") {
		t.Fatalf("stored in plain: %q", sealed)
	}
}

// TestTelegramLinkHasItsOwnRateBucket: issuing codes neither uses up nor
// shares the budget of sign-in attempts.
func TestTelegramLinkHasItsOwnRateBucket(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	admin.do("PUT", "/api/v1/admin/notify/telegram", map[string]any{"bot_token": tgToken})
	b, _ := e.signedIn("anna", false)
	limited := false
	for i := 0; i < DefaultLoginRatePerMinute+2; i++ {
		if r := b.do("POST", tgPath+"/link", nil); r.status == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("link route is not rate limited")
	}
	r := e.browser().do("POST", "/api/v1/auth/login", map[string]string{"username": "anna", "password": "falsch-falsch-123"})
	if r.status == http.StatusTooManyRequests {
		t.Fatal("link attempts used up the sign-in bucket")
	}
}
