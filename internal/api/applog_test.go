package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"smarthome/internal/applog"
)

// logEnv is an environment whose error log writes into the test database.
func logEnv(t *testing.T) (*env, *applog.Sink) {
	t.Helper()
	sink := applog.NewSink()
	e := newEnv(t, func(d *Deps) { d.AppLog = sink })
	ctx, cancel := context.WithCancel(context.Background())
	done := sink.Start(ctx, e.db.DB)
	t.Cleanup(func() { cancel(); <-done })
	return e, sink
}

func flushLog(t *testing.T, s *applog.Sink) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAppLogAdminOnly(t *testing.T) {
	e, _ := logEnv(t)
	b, _ := e.signedIn("anna", false)
	if r := b.do("GET", "/api/v1/admin/logs", nil); r.status != http.StatusForbidden {
		t.Errorf("GET as user: %d", r.status)
	}
	if r := b.do("DELETE", "/api/v1/admin/logs", nil); r.status != http.StatusForbidden {
		t.Errorf("DELETE as user: %d", r.status)
	}
	anon := e.browser()
	if r := anon.do("GET", "/api/v1/admin/logs", nil); r.status != http.StatusUnauthorized {
		t.Errorf("GET anonymous: %d", r.status)
	}
	if r := anon.do("POST", "/api/v1/client-errors", map[string]any{"message": "x"}); r.status != http.StatusUnauthorized {
		t.Errorf("client-errors anonymous: %d", r.status)
	}
}

func TestAppLogListFilterSortClear(t *testing.T) {
	e, sink := logEnv(t)
	admin, _ := e.signedIn("admin", true)
	base := time.Now().Add(-time.Hour)
	sink.Enqueue(applog.Entry{Time: base, Level: applog.LevelWarn, Source: applog.SourceCore, Message: "first"})
	sink.Enqueue(applog.Entry{Time: base.Add(time.Minute), Level: applog.LevelError, Source: applog.SourcePlugin, PluginID: "hue", Message: "second"})
	sink.Enqueue(applog.Entry{Time: base.Add(2 * time.Minute), Level: applog.LevelError, Source: applog.SourceWeb, Message: "third",
		Attrs: map[string]any{"token": "abc"}})
	flushLog(t, sink)

	r := admin.do("GET", "/api/v1/admin/logs", nil)
	if r.status != 200 {
		t.Fatalf("list: %d %s", r.status, r.raw)
	}
	var msgs []string
	for _, en := range listOf(r, "entries") {
		msgs = append(msgs, en["message"].(string))
	}
	if strings.Join(msgs, ",") != "third,second,first" {
		t.Fatalf("order: %v", msgs)
	}
	if r.body["dropped"] != float64(0) {
		t.Fatalf("dropped: %v", r.body["dropped"])
	}
	if got := listOf(r, "entries")[0]["attrs"].(map[string]any)["token"]; got != "[redacted]" {
		t.Fatalf("token: %v", got)
	}
	r = admin.do("GET", "/api/v1/admin/logs?level=error&source=plugin&plugin_id=hue", nil)
	if l := listOf(r, "entries"); len(l) != 1 || l[0]["message"] != "second" || l[0]["plugin_id"] != "hue" {
		t.Fatalf("filter: %s", r.raw)
	}
	r = admin.do("GET", "/api/v1/admin/logs?limit=2", nil)
	next, _ := r.body["next_cursor"].(string)
	if len(listOf(r, "entries")) != 2 || next == "" {
		t.Fatalf("page 1: %s", r.raw)
	}
	r = admin.do("GET", "/api/v1/admin/logs?limit=2&cursor="+next, nil)
	if l := listOf(r, "entries"); len(l) != 1 || l[0]["message"] != "first" || r.body["next_cursor"] != "" {
		t.Fatalf("page 2: %s", r.raw)
	}
	for _, p := range []string{"level=fatal", "source=x", "limit=0", "limit=201", "cursor=bogus"} {
		if r := admin.do("GET", "/api/v1/admin/logs?"+p, nil); r.status != 400 {
			t.Errorf("%s: %d", p, r.status)
		}
	}

	if r := admin.do("DELETE", "/api/v1/admin/logs", nil); r.status != 204 {
		t.Fatalf("clear: %d %s", r.status, r.raw)
	}
	if l := listOf(admin.do("GET", "/api/v1/admin/logs", nil), "entries"); len(l) != 0 {
		t.Fatalf("not cleared: %v", l)
	}
	found := false
	for _, a := range e.auditEntries() {
		found = found || a.Action == "log.clear"
	}
	if !found {
		t.Fatal("clear not audited")
	}
}

func TestClientErrorsRecorded(t *testing.T) {
	e, sink := logEnv(t)
	user, uid := e.signedIn("anna", false)
	admin, _ := e.signedIn("admin", true)
	r := user.do("POST", "/api/v1/client-errors", map[string]any{"message": "TypeError: x is undefined",
		"stack": "at foo (app.js:1:1)", "url": "https://home.example/devices/42?token=secret#frag", "user_agent": "UA"})
	if r.status != 204 {
		t.Fatalf("post: %d %s", r.status, r.raw)
	}
	flushLog(t, sink)
	l := listOf(admin.do("GET", "/api/v1/admin/logs?source=web", nil), "entries")
	if len(l) != 1 || l[0]["level"] != "error" || l[0]["message"] != "TypeError: x is undefined" {
		t.Fatalf("entries: %v", l)
	}
	attrs := l[0]["attrs"].(map[string]any)
	if attrs["url"] != "/devices/42" || attrs["user_id"] != uid || attrs["stack"] != "at foo (app.js:1:1)" || attrs["user_agent"] != "UA" {
		t.Fatalf("attrs: %v", attrs)
	}
}

func TestClientErrorsLimits(t *testing.T) {
	e, _ := logEnv(t)
	user, _ := e.signedIn("anna", false)
	for name, body := range map[string]map[string]any{
		"message": {"message": strings.Repeat("m", 1001)},
		"stack":   {"message": "x", "stack": strings.Repeat("s", 4001)},
		"url":     {"message": "x", "url": strings.Repeat("u", 501)},
		"ua":      {"message": "x", "user_agent": strings.Repeat("a", 301)},
		"empty":   {"message": " "},
		"unknown": {"message": "x", "extra": 1},
	} {
		if r := user.do("POST", "/api/v1/client-errors", body); r.status != 400 {
			t.Errorf("%s: %d", name, r.status)
		}
	}
	// A body beyond 8 KiB is refused as a whole.
	if r := user.do("POST", "/api/v1/client-errors", map[string]any{"message": "x", "stack": strings.Repeat("s", 9000)}); r.status != 400 {
		t.Errorf("big body: %d", r.status)
	}
	if r := user.do("POST", "/api/v1/client-errors", map[string]any{"message": strings.Repeat("m", 1000)}); r.status != 204 {
		t.Errorf("max message: %d", r.status)
	}
}

func TestClientErrorsRateLimited(t *testing.T) {
	e, _ := logEnv(t)
	user, _ := e.signedIn("anna", false)
	limited := false
	for i := 0; i < 60 && !limited; i++ {
		limited = user.do("POST", "/api/v1/client-errors", map[string]any{"message": "x"}).status == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("POST client-errors is not rate limited")
	}
}
