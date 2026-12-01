package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"smarthome/internal/selfupdate"
)

func TestSystemUpdateChannel(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "status")
	reqDir := filepath.Join(base, "request")
	svc := selfupdate.New(dir, reqDir, nil)
	e := newEnv(t, func(d *Deps) { d.SelfUpdate = svc })
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	marker := filepath.Join(reqDir, "channel-beta")
	put := func(b *browser, channel string) result {
		return b.do("PUT", "/api/v1/admin/system/update/channel", map[string]any{"channel": channel})
	}

	// Admins only; nothing is written for a user.
	if r := put(anna, "beta"); r.status != http.StatusForbidden {
		t.Fatalf("user: %d", r.status)
	}
	if _, err := os.Lstat(marker); err == nil {
		t.Fatal("marker written for a user")
	}

	// Default: stable.
	if r := admin.do("GET", "/api/v1/admin/system/update", nil); r.body["channel_setting"] != "stable" {
		t.Fatalf("default: %s", r.raw)
	}
	// Invalid values.
	for _, c := range []string{"", "nightly", "BETA"} {
		if r := put(admin, c); r.status != http.StatusBadRequest {
			t.Fatalf("channel %q: %d %s", c, r.status, r.raw)
		}
	}

	// Beta: marker (regular file), audited; no agent, so no check request.
	if r := put(admin, "beta"); r.status != http.StatusOK || r.body["channel"] != "beta" {
		t.Fatalf("beta: %d %s", r.status, r.raw)
	}
	if fi, err := os.Lstat(marker); err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("marker: %v %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(reqDir, "check-request")); err == nil {
		t.Fatal("check requested without agent")
	}
	if r := admin.do("GET", "/api/v1/admin/system/update", nil); r.body["channel_setting"] != "beta" {
		t.Fatalf("after beta: %s", r.raw)
	}

	// With the agent a check follows the change.
	checked := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	writeFile(t, dir, "status.json", `{"checked_at":"`+checked+`","state":"idle","channel":"beta","current_version":"0.7.0",
		"latest_release":{"tag":"v0.7.0","date":"2026-11-30"},"release_url":"`+selfupdate.ReleaseURLPrefix+`v0.7.0"}`)
	if r := put(admin, "stable"); r.status != http.StatusOK {
		t.Fatalf("stable: %d %s", r.status, r.raw)
	}
	if _, err := os.Lstat(marker); err == nil {
		t.Fatal("marker kept for stable")
	}
	if _, err := os.Stat(filepath.Join(reqDir, "check-request")); err != nil {
		t.Fatalf("no check after the change: %v", err)
	}
	r := admin.do("GET", "/api/v1/admin/system/update", nil)
	rel, _ := r.body["latest_release"].(map[string]any)
	if r.body["channel"] != "beta" || r.body["channel_setting"] != "stable" || r.body["current_version"] != "0.7.0" ||
		rel["tag"] != "v0.7.0" || r.body["release_url"] != selfupdate.ReleaseURLPrefix+"v0.7.0" {
		t.Fatalf("view: %s", r.raw)
	}

	// Audit: one entry per change, with the channel.
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'system.update_channel'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audit: %d %v", n, err)
	}
	var details string
	if err := e.db.QueryRow(`SELECT details FROM audit_log WHERE action = 'system.update_channel' ORDER BY id DESC LIMIT 1`).Scan(&details); err != nil ||
		!strings.Contains(details, `"channel":"stable"`) {
		t.Fatalf("audit details: %q %v", details, err)
	}

	// A planted link is replaced, never followed.
	victim := filepath.Join(base, "victim")
	if err := os.WriteFile(victim, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, marker); err != nil {
		t.Fatal(err)
	}
	if r := admin.do("GET", "/api/v1/admin/system/update", nil); r.body["channel_setting"] != "stable" {
		t.Fatalf("link counts as beta: %s", r.raw)
	}
	if r := put(admin, "beta"); r.status != http.StatusOK {
		t.Fatalf("beta over link: %d", r.status)
	}
	if b, _ := os.ReadFile(victim); string(b) != "precious" {
		t.Fatalf("link target written: %q", b)
	}
	if fi, _ := os.Lstat(marker); !fi.Mode().IsRegular() {
		t.Fatal("link not replaced")
	}

	// Pinned by the host: refused, nothing changes.
	writeFile(t, dir, "status.json", `{"checked_at":"`+checked+`","state":"idle","channel":"stable","channel_pinned":true}`)
	if r := put(admin, "stable"); r.status != http.StatusConflict || r.errCode() != CodeChannelPinned {
		t.Fatalf("pinned: %d %s", r.status, r.raw)
	}
	if fi, err := os.Lstat(marker); err != nil || !fi.Mode().IsRegular() {
		t.Fatal("marker changed although pinned")
	}
	if r := admin.do("GET", "/api/v1/admin/system/update", nil); r.body["channel_pinned"] != true {
		t.Fatalf("pinned flag: %s", r.raw)
	}
}
