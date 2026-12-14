package api

import (
	"net/http"
	"slices"
	"testing"

	"smarthome/internal/plugins"
)

func auditActions(e *env) []string {
	var out []string
	for _, en := range e.auditEntries() {
		out = append(out, en.Action)
	}
	return out
}

func TestPluginRestartEndpoint(t *testing.T) {
	e := newEnv(t)
	e.plugins.addPlugin(plugins.PluginStatus{ID: "on", Enabled: true, Status: plugins.StatusReady})
	e.plugins.addPlugin(plugins.PluginStatus{ID: "off", Enabled: false, Status: plugins.StatusDisabled})
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	const base = "/api/v1/admin/plugins/"

	if r := e.browser().do("POST", base+"on/restart", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", r.status)
	}
	if r := anna.do("POST", base+"on/restart", nil); r.status != http.StatusForbidden {
		t.Fatalf("non-admin: %d", r.status)
	}
	if r := admin.do("POST", base+"nope/restart", nil); r.status != http.StatusNotFound {
		t.Fatalf("unknown: %d", r.status)
	}
	if r := admin.do("POST", base+"off/restart", nil); r.status != http.StatusConflict || r.errCode() != CodeConflict {
		t.Fatalf("disabled: %d %s", r.status, r.raw)
	}
	if slices.Contains(auditActions(e), "plugin.restart") || len(e.plugins.restarted) != 0 {
		t.Fatal("a refused restart was executed or audited")
	}

	r := admin.do("POST", base+"on/restart", nil)
	if r.status != http.StatusAccepted || r.body["id"] != "on" || r.body["status"] != plugins.StatusReady {
		t.Fatalf("restart: %d %s", r.status, r.raw)
	}
	if !slices.Equal(e.plugins.restarted, []string{"on"}) {
		t.Fatalf("restarted %v", e.plugins.restarted)
	}
	if !slices.Contains(auditActions(e), "plugin.restart") {
		t.Fatal("no audit entry plugin.restart")
	}
}
