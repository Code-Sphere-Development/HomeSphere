package applog

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"smarthome/internal/store"
)

func TestRedactString(t *testing.T) {
	for in, want := range map[string]string{
		"GET /x?token=abc123&b=1":                   "GET /x?token=[redacted]&b=1",
		"refresh_token=zzz":                         "refresh_token=[redacted]",
		"url https://h/p?api_key=K&x=2":             "url https://h/p?api_key=[redacted]&x=2",
		"Authorization: Bearer abc.def-1":           "Authorization: Bearer [redacted]",
		"dial https://user:pass@host:8080/path":     "dial https://[redacted]@host:8080/path",
		"monkey=1 code=42":                          "monkey=1 code=[redacted]",
		"nothing secret here":                       "nothing secret here",
		"https://host/a?email=a@b.de":               "https://host/a?email=a@b.de",
		"password=hunter2 sig=xx signature=yy k=1":  "password=[redacted] sig=[redacted] signature=[redacted] k=1",
		`body {"password": "hunter2", "user": "a"}`: `body {"password": [redacted], "user": "a"}`,
		"Proxy-Authorization: Basic dXNlcjpwYXNz":   "Proxy-Authorization: Basic [redacted]",
		"sent Basic dXNlcjpwYXNz to host":           "sent Basic [redacted] to host",
		"Cookie: sid=abc; theme=dark":               "Cookie: [redacted]; theme=dark",
		"x-api-key: K1 next":                        "x-api-key: [redacted] next",
		"login pin=1234":                            "login pin=[redacted]",
	} {
		if got := RedactString(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestRedactAttrs(t *testing.T) {
	in := map[string]any{
		"API_Key": "x", "Authorization": "Bearer y", "cookie": "c", "client_secret": "s",
		"err": errors.New("fail token=abc"), "url": "http://u:p@h/", "n": 3,
		"long": strings.Repeat("ä", 3000),
	}
	out := RedactAttrs(in)
	for _, k := range []string{"API_Key", "Authorization", "cookie", "client_secret"} {
		if out[k] != "[redacted]" {
			t.Errorf("%s = %v", k, out[k])
		}
	}
	if out["err"] != "fail token=[redacted]" || out["url"] != "http://[redacted]@h/" || out["n"] != 3 {
		t.Errorf("out = %v", out)
	}
	if n := len([]rune(out["long"].(string))); n != maxValue+1 {
		t.Errorf("long has %d runes", n)
	}
	many := map[string]any{}
	for i := 0; i < 100; i++ {
		many[strings.Repeat("a", i+1)] = i
	}
	if n := len(RedactAttrs(many)); n != maxAttrCount {
		t.Errorf("attrs = %d", n)
	}
	if n := len([]rune(RedactMessage(strings.Repeat("x", 5000)))); n != maxMessage+1 {
		t.Errorf("message = %d", n)
	}
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db.DB
}

func start(t *testing.T) (*Sink, *sql.DB) {
	t.Helper()
	db := openDB(t)
	s := NewSink()
	ctx, cancel := context.WithCancel(context.Background())
	done := s.Start(ctx, db)
	t.Cleanup(func() { cancel(); <-done })
	return s, db
}

func flush(t *testing.T, s *Sink) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestHandlerCapturesWarnAndAbove(t *testing.T) {
	var buf bytes.Buffer
	s := NewSink()
	lg := slog.New(NewHandler(slog.NewTextHandler(&buf, nil), s))
	lg.Info("just info")
	lg.Warn("core warn", "a", 1)
	lg.With("plugin", "hue", "token", "sekret").WithGroup("g").Error("plugin: bridge down", "err", errors.New("boom"))
	if !strings.Contains(buf.String(), "just info") || !strings.Contains(buf.String(), "core warn") {
		t.Fatalf("inner not served: %s", buf.String())
	}
	// Started later: queued entries are kept.
	db := openDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := s.Start(ctx, db)
	defer func() { cancel(); <-done }()
	flush(t, s)
	rows, _, err := s.List(context.Background(), Filter{})
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %v, %v", rows, err)
	}
	// Newest first: the plugin error.
	p := rows[0]
	if p.Source != SourcePlugin || p.PluginID != "hue" || p.Level != LevelError || p.Message != "bridge down" {
		t.Fatalf("plugin row: %+v", p)
	}
	if !strings.Contains(string(p.Attrs), `"g.err":"boom"`) || !strings.Contains(string(p.Attrs), `"token":"[redacted]"`) {
		t.Fatalf("attrs: %s", p.Attrs)
	}
	if rows[1].Source != SourceCore || rows[1].Level != LevelWarn {
		t.Fatalf("core row: %+v", rows[1])
	}
}

func TestDropsWhenFull(t *testing.T) {
	s := NewSink()
	for i := 0; i < bufferSize+5; i++ {
		s.Enqueue(Entry{Level: LevelWarn, Source: SourceCore, Message: "m"})
	}
	if s.Dropped() != 5 {
		t.Fatalf("dropped = %d", s.Dropped())
	}
}

func TestDedup(t *testing.T) {
	s, db := start(t)
	now := time.Now()
	e := Entry{Time: now, Level: LevelError, Source: SourceWeb, Message: "x", Attrs: map[string]any{"v": "1"}}
	s.Enqueue(e)
	e.Time = now.Add(5 * time.Minute)
	e.Attrs = map[string]any{"v": "2"}
	s.Enqueue(e)
	e.Time = now.Add(20 * time.Minute) // outside the window of the last one? within 10 of 5min? no: 15 later
	s.Enqueue(e)
	other := e
	other.Level = LevelWarn
	s.Enqueue(other)
	flush(t, s)
	rows, _, err := List(context.Background(), db, Filter{})
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	var merged *Row
	for i := range rows {
		if rows[i].Count == 2 {
			merged = &rows[i]
		}
	}
	if merged == nil || string(merged.Attrs) != `{"v":"2"}` || merged.LastTS <= merged.FirstTS {
		t.Fatalf("merged = %+v", merged)
	}
}

func TestListFilterOrderPaging(t *testing.T) {
	s, db := start(t)
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 5; i++ {
		s.Enqueue(Entry{Time: base.Add(time.Duration(i) * time.Minute), Level: LevelWarn, Source: SourceCore, Message: string(rune('a' + i))})
	}
	s.Enqueue(Entry{Time: base, Level: LevelError, Source: SourcePlugin, PluginID: "p", Message: "z"})
	flush(t, s)
	var got []string
	cur := ""
	for {
		rows, next, err := List(context.Background(), db, Filter{Level: LevelWarn, Limit: 2, Before: cur})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			got = append(got, r.Message)
		}
		if next == "" {
			break
		}
		cur = next
	}
	if strings.Join(got, "") != "edcba" {
		t.Fatalf("order = %v", got)
	}
	rows, _, _ := List(context.Background(), db, Filter{Source: SourcePlugin, PluginID: "p"})
	if len(rows) != 1 || rows[0].Message != "z" {
		t.Fatalf("plugin filter: %+v", rows)
	}
	if _, _, err := List(context.Background(), db, Filter{Before: "junk"}); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("cursor: %v", err)
	}
	n, err := Clear(context.Background(), db)
	if err != nil || n != 6 {
		t.Fatalf("clear = %d, %v", n, err)
	}
}

func TestPrune(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	now := time.Now()
	ins := func(ts time.Time, msg string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO app_log (first_ts, last_ts, level, source, message) VALUES (?, ?, 'warn', 'core', ?)`,
			store.FormatTime(ts), store.FormatTime(ts), msg); err != nil {
			t.Fatal(err)
		}
	}
	ins(now.Add(-31*24*time.Hour), "old")
	for i := 0; i < retentionRows+3; i++ {
		ins(now.Add(-time.Duration(i)*time.Second), "n")
	}
	if err := Prune(ctx, db, now); err != nil {
		t.Fatal(err)
	}
	var n int
	var old int
	_ = db.QueryRow(`SELECT COUNT(*) FROM app_log`).Scan(&n)
	_ = db.QueryRow(`SELECT COUNT(*) FROM app_log WHERE message = 'old'`).Scan(&old)
	if n != retentionRows || old != 0 {
		t.Fatalf("rows = %d, old = %d", n, old)
	}
}

// A noisy plugin or the web UI never evicts the core's or another plugin's rows.
func TestPruneQuotasPerSource(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	now := time.Now()
	ins := func(n int, source, plugin string, base time.Duration) {
		t.Helper()
		for i := 0; i < n; i++ {
			ts := store.FormatTime(now.Add(-base - time.Duration(i)*time.Millisecond))
			if _, err := db.Exec(`INSERT INTO app_log (first_ts, last_ts, level, source, plugin_id, message) VALUES (?, ?, 'warn', ?, ?, 'm')`,
				ts, ts, source, plugin); err != nil {
				t.Fatal(err)
			}
		}
	}
	ins(10, "core", "", time.Hour) // older than all the spam
	ins(5, "plugin", "quiet", time.Hour)
	ins(quotaPlugin+50, "plugin", "noisy", 0)
	ins(quotaWeb+20, "web", "", 0)
	if err := Prune(ctx, db, now); err != nil {
		t.Fatal(err)
	}
	count := func(source, plugin string) (n int) {
		_ = db.QueryRow(`SELECT COUNT(*) FROM app_log WHERE source = ? AND plugin_id = ?`, source, plugin).Scan(&n)
		return n
	}
	if c, q, n, w := count("core", ""), count("plugin", "quiet"), count("plugin", "noisy"), count("web", ""); c != 10 || q != 5 || n != quotaPlugin || w != quotaWeb {
		t.Fatalf("core %d, quiet %d, noisy %d, web %d", c, q, n, w)
	}
}

func TestRateLimitPerSource(t *testing.T) {
	s := NewSink()
	now := time.Now()
	plugin := Entry{Source: SourcePlugin, PluginID: "noisy"}
	for i := 0; i < rateBurst; i++ {
		if !s.allow(plugin, now) {
			t.Fatalf("entry %d refused", i)
		}
	}
	if s.allow(plugin, now) {
		t.Fatal("burst exceeded but allowed")
	}
	if !s.allow(Entry{Source: SourcePlugin, PluginID: "other"}, now) || !s.allow(Entry{Source: SourceWeb}, now) {
		t.Fatal("other sources must have their own budget")
	}
	for i := 0; i < 2*rateBurst; i++ {
		if !s.allow(Entry{Source: SourceCore}, now) {
			t.Fatal("core must not be limited")
		}
	}
	if !s.allow(plugin, now.Add(time.Second)) {
		t.Fatal("budget must refill over time")
	}
}
