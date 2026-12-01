package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"smarthome/internal/selfupdate"
	"smarthome/internal/sysinfo"
)

// fakeSysInfo detects on a fake host: no real file or command is read.
func fakeSysInfo() SystemInfo {
	return sysinfo.New(sysinfo.Config{
		ReadFile: func(p string) ([]byte, error) {
			if p == "/.dockerenv" {
				return nil, nil
			}
			return nil, errors.New("none")
		},
		Run:      func(context.Context, string, ...string) (string, error) { return "", errors.New("none") },
		Getenv:   func(k string) string { return map[string]string{"SMARTHOME_LISTEN": ":8080", "HOME": "/secret"}[k] },
		Hostname: func() (string, error) { return "box", nil },
		GOOS:     "linux", GOARCH: "arm64", NumCPU: 2, Version: "9.9.9", DataDir: "/data",
		Started: time.Now().Add(-time.Minute),
	})
}

func TestSystemInfoEndpoint(t *testing.T) {
	base := t.TempDir()
	svc := selfupdate.New(filepath.Join(base, "status"), filepath.Join(base, "request"), nil)
	e := newEnv(t, func(d *Deps) { d.SysInfo = fakeSysInfo(); d.SelfUpdate = svc })
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)

	if r := anna.do("GET", "/api/v1/admin/system/info", nil); r.status != http.StatusForbidden {
		t.Fatalf("as user: %d", r.status)
	}
	r := admin.do("GET", "/api/v1/admin/system/info", nil)
	if r.status != http.StatusOK {
		t.Fatalf("get: %d %s", r.status, r.raw)
	}
	core, _ := r.body["core"].(map[string]any)
	env, _ := r.body["environment"].(map[string]any)
	inst, _ := r.body["installation"].(map[string]any)
	if core["version"] != "9.9.9" || core["data_dir"] != "/data" || env["hostname"] != "box" || env["arch"] != "arm64" ||
		inst["method"] != "container" {
		t.Fatalf("body: %s", r.raw)
	}
	if agent, _ := inst["update_agent"].(map[string]any); agent["present"] != false {
		t.Fatalf("agent: %s", r.raw)
	}
	if got, _ := inst["env"].([]any); len(got) != 1 {
		t.Fatalf("only known env names: %s", r.raw)
	}
}

func TestSystemInfoWithoutServiceIs404(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	if r := admin.do("GET", "/api/v1/admin/system/info", nil); r.status != http.StatusNotFound {
		t.Fatalf("without service: %d", r.status)
	}
}
