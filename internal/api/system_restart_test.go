package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestSystemRestartEndpoint(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.adminBrowser("admin")
	e.user("anna", pw, false)
	anna := e.browser()
	anna.login("anna", pw)
	const path = "/api/v1/admin/system/restart"

	if r := e.browser().do("POST", path, nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", r.status)
	}
	if r := anna.do("POST", path, nil); r.status != http.StatusForbidden {
		t.Fatalf("non-admin: %d", r.status)
	}
	if e.restarts.Load() != 0 {
		t.Fatal("refused request restarted")
	}
	r := admin.do("POST", path, nil)
	if r.status != http.StatusAccepted || r.body["restarting"] != true {
		t.Fatalf("restart: %d %s", r.status, r.raw)
	}
	if e.restarts.Load() != 1 {
		t.Fatalf("restarts %d", e.restarts.Load())
	}
	if !slices.Contains(auditActions(e), "system.restart") {
		t.Fatal("no audit entry system.restart")
	}
}

// Deps.Restart runs only after the response is written; without it the
// answer says that nothing restarts.
func TestAnswerAndRestart(t *testing.T) {
	rec := httptest.NewRecorder()
	calls := 0
	s := &server{deps: Deps{Restart: func() {
		calls++
		if rec.Code != http.StatusAccepted || rec.Body.Len() == 0 || !rec.Flushed {
			t.Errorf("Restart before the response was sent: %d %q flushed=%v", rec.Code, rec.Body.String(), rec.Flushed)
		}
	}}}
	s.answerAndRestart(rec)
	if calls != 1 {
		t.Fatalf("Restart called %d times", calls)
	}

	rec = httptest.NewRecorder()
	(&server{}).answerAndRestart(rec)
	if rec.Code != http.StatusAccepted || rec.Body.String() != "{\"restarting\":false}\n" {
		t.Fatalf("without Restart: %d %q", rec.Code, rec.Body.String())
	}
}
