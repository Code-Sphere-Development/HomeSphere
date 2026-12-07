package api

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const apnsAdminPath = "/api/v1/admin/notify/app"

func apnsTestKey(t *testing.T) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestApnsAdminAndKeyNeverReturned(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	anna, _ := e.signedIn("anna", false)
	key := apnsTestKey(t)
	body := map[string]any{"key": key, "key_id": "ABC1234567", "team_id": "TEAM123456", "topic": ""}

	if r := e.browser().do("GET", apnsAdminPath, nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", r.status)
	}
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		if r := anna.do(m, apnsAdminPath, body); r.status != http.StatusForbidden {
			t.Fatalf("user %s: %d", m, r.status)
		}
	}
	if r := admin.do("GET", apnsAdminPath, nil); r.status != 200 || r.body["configured"] != false {
		t.Fatalf("initial: %d %s", r.status, r.raw)
	}
	for name, bad := range map[string]map[string]any{
		"key":     {"key": "nope", "key_id": "ABC1234567", "team_id": "TEAM123456"},
		"key id":  {"key": key, "key_id": "x", "team_id": "TEAM123456"},
		"team id": {"key": key, "key_id": "ABC1234567", "team_id": "x"},
		"no key":  {"key_id": "ABC1234567", "team_id": "TEAM123456"},
	} {
		if r := admin.do("PUT", apnsAdminPath, bad); r.status != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, r.status, r.raw)
		}
	}
	var seen []string
	r := admin.do("PUT", apnsAdminPath, body)
	seen = append(seen, string(r.raw))
	if r.status != 200 || r.body["configured"] != true || r.body["key_id"] != "ABC1234567" || r.body["team_id"] != "TEAM123456" ||
		r.body["topic"] != "de.codesphere.homesphere" || r.body["invalid"] != false {
		t.Fatalf("put: %d %s", r.status, r.raw)
	}
	for _, b := range []*browser{admin, anna} {
		for _, p := range []string{apnsAdminPath, "/api/v1/me", "/api/v1/admin/settings"} {
			seen = append(seen, string(b.do("GET", p, nil).raw))
		}
	}
	// Changing the IDs without a key keeps the stored key.
	if r := admin.do("PUT", apnsAdminPath, map[string]any{"key_id": "ZZZ9999999", "team_id": "TEAM123456", "topic": "com.example.app"}); r.status != 200 || r.body["topic"] != "com.example.app" {
		t.Fatalf("keep key: %d %s", r.status, r.raw)
	}
	var sawSet bool
	for _, en := range e.auditEntries() {
		seen = append(seen, fmt.Sprintf("%+v", en))
		sawSet = sawSet || en.Action == "notify.app_push_set"
	}
	if !sawSet {
		t.Fatal("change not audited")
	}
	body64 := strings.Split(key, "\n")[1]
	for _, s := range seen {
		if strings.Contains(s, body64) || strings.Contains(s, "PRIVATE KEY") {
			t.Fatalf("key leaked: %s", s)
		}
	}
	var sealed string
	_ = e.db.QueryRow(`SELECT key_sealed FROM apns_config`).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, body64) {
		t.Fatalf("stored in plain: %q", sealed)
	}
	if r := admin.do("DELETE", apnsAdminPath, nil); r.status != http.StatusNoContent {
		t.Fatalf("clear: %d", r.status)
	}
	if r := admin.do("GET", apnsAdminPath, nil); r.body["configured"] != false {
		t.Fatalf("still configured: %s", r.raw)
	}
	var cleared bool
	for _, en := range e.auditEntries() {
		cleared = cleared || en.Action == "notify.app_push_cleared"
	}
	if !cleared {
		t.Fatal("clear not audited")
	}
}

func TestMobilePushToken(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	idA, tokA := e.registerApp(anna, "A", mobileApp1)
	idB, tokB := e.registerApp(bob, "B", mobileApp2)
	app := e.appClient()
	path := func(id string) string { return "/api/v1/mobile/devices/" + id + "/push" }
	hex64 := strings.Repeat("ab", 32)

	if r := app.do("PUT", path(idA), map[string]any{"token": hex64, "environment": "sandbox"}, bearer(tokA)...); r.status != http.StatusNoContent {
		t.Fatalf("put: %d %s", r.status, r.raw)
	}
	var tok, env string
	if err := e.db.QueryRow(`SELECT push_token, push_env FROM mobile_devices WHERE id = ?`, idA).Scan(&tok, &env); err != nil || tok != hex64 || env != "sandbox" {
		t.Fatalf("stored %q %q %v", tok, env, err)
	}
	// Replacing works; re-registering keeps the token.
	if r := app.do("PUT", path(idA), map[string]any{"token": strings.Repeat("cd", 32), "environment": "production"}, bearer(tokA)...); r.status != http.StatusNoContent {
		t.Fatalf("replace: %d", r.status)
	}
	idA2, tokA2 := e.registerApp(anna, "A", mobileApp1)
	tokA = tokA2 // re-registering rotates the device token
	if idA2 != idA {
		t.Fatal("device changed on re-registration")
	}
	_ = e.db.QueryRow(`SELECT push_token FROM mobile_devices WHERE id = ?`, idA).Scan(&tok)
	if tok != strings.Repeat("cd", 32) {
		t.Fatalf("token lost on re-registration: %q", tok)
	}
	// Validation.
	for name, b := range map[string]map[string]any{
		"short":    {"token": "abcd", "environment": "sandbox"},
		"not hex":  {"token": strings.Repeat("zz", 32), "environment": "sandbox"},
		"too long": {"token": strings.Repeat("a", 201), "environment": "sandbox"},
		"env":      {"token": hex64, "environment": "prod"},
		"no env":   {"token": hex64},
	} {
		if r := app.do("PUT", path(idB), b, bearer(tokB)...); r.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	// A token only works for its own device; sessions and no token do not.
	if r := app.do("PUT", path(idB), map[string]any{"token": hex64, "environment": "sandbox"}, bearer(tokA)...); r.status != http.StatusUnauthorized {
		t.Errorf("A's token on B: %d", r.status)
	}
	if r := app.do("DELETE", path(idB), nil, bearer(tokA)...); r.status != http.StatusUnauthorized {
		t.Errorf("A's token deletes B's push: %d", r.status)
	}
	if r := anna.do("PUT", path(idA), map[string]any{"token": hex64, "environment": "sandbox"}); r.status == http.StatusNoContent {
		t.Errorf("session accepted: %d", r.status)
	}
	// Clearing.
	if r := app.do("DELETE", path(idA), nil, bearer(tokA)...); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d", r.status)
	}
	var n int
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM mobile_devices WHERE id = ? AND push_token IS NULL AND push_env IS NULL AND push_updated_at IS NULL`, idA).Scan(&n)
	if n != 1 {
		t.Fatal("push token not cleared")
	}
}

// A push token belongs to one device: pairing it again clears it elsewhere.
func TestMobilePushTokenMovesToTheNewestDevice(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.signedIn("anna", false)
	bob, _ := e.signedIn("bob", false)
	idA, tokA := e.registerApp(anna, "A", mobileApp1)
	idB, tokB := e.registerApp(bob, "B", mobileApp2)
	app := e.appClient()
	hex64 := strings.Repeat("ab", 32)
	for _, c := range []struct{ id, tok string }{{idA, tokA}, {idB, tokB}} {
		if r := app.do("PUT", "/api/v1/mobile/devices/"+c.id+"/push", map[string]any{"token": hex64, "environment": "production"}, bearer(c.tok)...); r.status != http.StatusNoContent {
			t.Fatalf("put: %d", r.status)
		}
	}
	var a, b *string
	_ = e.db.QueryRow(`SELECT push_token FROM mobile_devices WHERE id = ?`, idA).Scan(&a)
	_ = e.db.QueryRow(`SELECT push_token FROM mobile_devices WHERE id = ?`, idB).Scan(&b)
	if a != nil || b == nil || *b != hex64 {
		t.Fatalf("old device kept the token: %v %v", a, b)
	}
}
