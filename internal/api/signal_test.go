package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"
)

func TestSignalLinkFlow(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	var messages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		messages = append(messages, m.Message)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)

	if r := user.do("PUT", "/api/v1/admin/notify/signal", map[string]any{"api_url": srv.URL, "sender": "+491700000000"}); r.status != http.StatusForbidden {
		t.Fatalf("user sets service: %d", r.status)
	}
	if r := user.do("POST", "/api/v1/me/signal", map[string]any{"number": "+491701234567"}); r.status != http.StatusConflict {
		t.Fatalf("unconfigured: %d %s", r.status, r.raw)
	}
	if r := admin.do("PUT", "/api/v1/admin/notify/signal", map[string]any{"api_url": srv.URL, "sender": "+491700000000"}); r.status != http.StatusOK {
		t.Fatalf("set: %d %s", r.status, r.raw)
	}
	if r := user.do("POST", "/api/v1/me/signal", map[string]any{"number": "0170"}); r.status != http.StatusBadRequest {
		t.Fatalf("bad number: %d", r.status)
	}
	if r := user.do("POST", "/api/v1/me/signal", map[string]any{"number": "+49 170 1234567"}); r.status != http.StatusAccepted {
		t.Fatalf("start: %d %s", r.status, r.raw)
	}
	mu.Lock()
	code := regexp.MustCompile(`\d{6}`).FindString(messages[0])
	mu.Unlock()
	if r := user.do("POST", "/api/v1/me/signal/confirm", map[string]any{"code": "nope"}); r.status != http.StatusBadRequest {
		t.Fatalf("wrong code: %d", r.status)
	}
	if r := user.do("POST", "/api/v1/me/signal/confirm", map[string]any{"code": code}); r.status != http.StatusOK {
		t.Fatalf("confirm: %d %s", r.status, r.raw)
	}
	if r := user.do("GET", "/api/v1/me/signal", nil); r.body["configured"] != true || r.body["link"].(map[string]any)["number"] != "+491701234567" {
		t.Fatalf("status: %s", r.raw)
	}
	if r := user.do("DELETE", "/api/v1/me/signal", nil); r.status != http.StatusNoContent {
		t.Fatalf("unlink: %d", r.status)
	}
}
