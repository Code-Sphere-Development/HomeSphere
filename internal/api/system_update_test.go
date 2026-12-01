package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"smarthome/internal/selfupdate"
	"smarthome/internal/version"
)

func TestSystemUpdateEndpoints(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "status")
	reqDir := filepath.Join(base, "request")
	svc := selfupdate.New(dir, reqDir, nil)
	e := newEnv(t, func(d *Deps) { d.SelfUpdate = svc })
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)

	// Admins only.
	for _, c := range [][2]string{{"GET", ""}, {"POST", ""}, {"POST", "/check"}} {
		if r := anna.do(c[0], "/api/v1/admin/system/update"+c[1], nil); r.status != http.StatusForbidden {
			t.Fatalf("%s %s as user: %d", c[0], c[1], r.status)
		}
	}

	// Without status.json: no agent, nothing is requested.
	r := admin.do("GET", "/api/v1/admin/system/update", nil)
	if r.status != http.StatusOK || r.body["agent"] != false || r.body["version"] != version.Version {
		t.Fatalf("get without agent: %d %s", r.status, r.raw)
	}
	for _, p := range []string{"", "/check"} {
		if r := admin.do("POST", "/api/v1/admin/system/update"+p, nil); r.status != http.StatusConflict || r.errCode() != CodeNoAgent {
			t.Fatalf("POST %q without agent: %d %s", p, r.status, r.raw)
		}
	}
	if _, err := os.Stat(filepath.Join(reqDir, "request")); err == nil {
		t.Fatal("request written without agent")
	}

	// With the agent: status as validated JSON.
	checked := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	writeFile(t, dir, "status.json", `{"checked_at":"`+checked+`","state":"idle","available":true,"current":{"HomeSphere":"abcdef123456"},
		"commits":[{"repo":"HomeSphere","sha":"123456abcdef","date":"2026-11-30","subject":"neu"}]}`)
	r = admin.do("GET", "/api/v1/admin/system/update", nil)
	commits, _ := r.body["commits"].([]any)
	if r.status != http.StatusOK || r.body["agent"] != true || r.body["available"] != true || len(commits) != 1 ||
		commits[0].(map[string]any)["subject"] != "neu" {
		t.Fatalf("get: %d %s", r.status, r.raw)
	}

	// Check: 202, file written, audited.
	if r := admin.do("POST", "/api/v1/admin/system/update/check", nil); r.status != http.StatusAccepted {
		t.Fatalf("check: %d %s", r.status, r.raw)
	}
	if fi, err := os.Stat(filepath.Join(reqDir, "check-request")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("check-request: %v %v", fi, err)
	}
	// Update: 202, file written, audited.
	if r := admin.do("POST", "/api/v1/admin/system/update", nil); r.status != http.StatusAccepted {
		t.Fatalf("update: %d %s", r.status, r.raw)
	}
	if _, err := os.Stat(filepath.Join(reqDir, "request")); err != nil {
		t.Fatalf("request: %v", err)
	}
	for _, action := range []string{"system.update_check", "system.update_request"} {
		var n int
		if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ?`, action).Scan(&n); err != nil || n != 1 {
			t.Fatalf("audit %s: %d %v", action, n, err)
		}
	}

	// While an update runs: 409 busy, but a check is still accepted.
	started := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	writeFile(t, dir, "status.json", `{"checked_at":"`+checked+`","state":"running","step":"build","started_at":"`+started+`"}`)
	if r := admin.do("POST", "/api/v1/admin/system/update", nil); r.status != http.StatusConflict || r.errCode() != CodeBusy {
		t.Fatalf("update while running: %d %s", r.status, r.raw)
	}
	if r := admin.do("GET", "/api/v1/admin/system/update", nil); r.body["state"] != "running" || r.body["step"] != "build" {
		t.Fatalf("running: %s", r.raw)
	}

	// An invalid status.json counts as no agent.
	writeFile(t, dir, "status.json", `{"state":"exploding"}`)
	if r := admin.do("GET", "/api/v1/admin/system/update", nil); r.status != http.StatusOK || r.body["agent"] != false {
		t.Fatalf("invalid status: %d %s", r.status, r.raw)
	}
}

func TestSystemUpdateWithoutServiceIs404(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	if r := admin.do("GET", "/api/v1/admin/system/update", nil); r.status != http.StatusNotFound {
		t.Fatalf("without service: %d", r.status)
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
