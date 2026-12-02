package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/notify"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

const testToken = "123456:ABCdefGhIJKlmNoPQRsTUVwxyZ-12345"

// fakeAPI is a Bot API: it serves queued updates, records sendMessage
// calls and answers them with sendStatus.
type fakeAPI struct {
	t   *testing.T
	srv *httptest.Server

	mu          sync.Mutex
	queue       []map[string]any
	sent        []map[string]any
	offsets     []int64
	pollStatus  int
	pollCalls   int
	sendStatus  func(n int) (int, map[string]any) // nth sendMessage (1-based)
	badTokenAll bool
	onPoll      func() // called during getUpdates (after reading the queue)
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{t: t, pollStatus: http.StatusOK}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeAPI) handle(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	if !strings.HasPrefix(r.URL.Path, "/bot"+testToken+"/") || f.badTokenAll {
		reply(w, 401, map[string]any{"ok": false, "error_code": 401, "description": "Unauthorized"})
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	switch method {
	case "getMe":
		reply(w, 200, map[string]any{"ok": true, "result": map[string]any{"username": "home_bot"}})
	case "getUpdates":
		f.mu.Lock()
		f.pollCalls++
		status := f.pollStatus
		off, _ := body["offset"].(float64)
		f.offsets = append(f.offsets, int64(off))
		// Like the Bot API: at most limit updates (default 100).
		limit := 100
		if l, ok := body["limit"].(float64); ok && l >= 1 && l < 100 {
			limit = int(l)
		}
		var out []map[string]any
		for _, u := range f.queue {
			if int64(u["update_id"].(int)) >= int64(off) && len(out) < limit {
				out = append(out, u)
			}
		}
		hook := f.onPoll
		f.mu.Unlock()
		if hook != nil {
			hook()
		}
		if status != http.StatusOK {
			reply(w, status, map[string]any{"ok": false, "error_code": status, "description": "boom"})
			return
		}
		if len(out) == 0 {
			select {
			case <-r.Context().Done():
			case <-time.After(30 * time.Millisecond):
			}
			out = []map[string]any{}
		}
		reply(w, 200, map[string]any{"ok": true, "result": out})
	case "sendMessage":
		f.mu.Lock()
		f.sent = append(f.sent, body)
		n := len(f.sent)
		sc := f.sendStatus
		f.mu.Unlock()
		if sc != nil {
			if st, resp := sc(n); st != 200 {
				reply(w, st, resp)
				return
			}
		}
		reply(w, 200, map[string]any{"ok": true, "result": map[string]any{}})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAPI) push(id int, chatID int64, chatType, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue = append(f.queue, map[string]any{"update_id": id, "message": map[string]any{
		"text": text, "chat": map[string]any{"id": chatID, "type": chatType}}})
}

func (f *fakeAPI) sentMessages() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.sent...)
}

type env struct {
	*Service
	db   *store.DB
	api  *fakeAPI
	box  *secrets.Box
	mu   sync.Mutex
	now  time.Time
	wait []time.Duration
	// waitHook, if set, replaces the default Wait.
	waitHook func(ctx context.Context, d time.Duration) error
}

func (e *env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.LoadOrCreate(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"anna", "bob"} {
		if _, err := db.Exec(`INSERT INTO users(id, username, display_name, kind, created_at) VALUES (?,?,?,'person','2026-01-01T00:00:00Z')`, u, u, u); err != nil {
			t.Fatal(err)
		}
	}
	e := &env{db: db, box: box, api: newFakeAPI(t), now: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)}
	e.Service = New(Config{DB: db, Box: box, BaseURL: e.api.srv.URL, Now: e.clock,
		Jitter: func() float64 { return 1 },
		Wait: func(ctx context.Context, d time.Duration) error {
			e.mu.Lock()
			e.wait = append(e.wait, d)
			hook := e.waitHook
			e.mu.Unlock()
			if hook != nil {
				return hook(ctx, d)
			}
			return ctx.Err()
		}})
	t.Cleanup(e.Close)
	return e
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

func (e *env) linkedChat(userID string) (int64, bool) {
	var c int64
	err := e.db.QueryRow(`SELECT chat_id FROM telegram_links WHERE user_id = ?`, userID).Scan(&c)
	return c, err == nil
}

func (e *env) code(t *testing.T, user string) string {
	t.Helper()
	c, _, err := e.CreateLinkCode(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTelegramLinkByCode(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, _, err := e.CreateLinkCode(ctx, "anna"); err != ErrNotConfigured {
		t.Fatalf("without token: %v", err)
	}
	if err := e.SetToken(ctx, testToken); err != nil {
		t.Fatal(err)
	}
	eventually(t, "bot username", func() bool { return e.Status().BotUsername == "home_bot" })

	code := e.code(t, "anna")
	var stored string
	if err := e.db.QueryRow(`SELECT code_hash FROM telegram_link_codes WHERE user_id = 'anna'`).Scan(&stored); err != nil || stored == code || strings.Contains(stored, code) {
		t.Fatalf("code stored in plain: %q %v", stored, err)
	}

	e.api.push(1, -500, "group", "/start "+code)      // a group never links
	e.api.push(2, 10, "private", "/start WRONGCODE2") // wrong code: silence
	e.api.push(3, 10, "private", "hello")             // chatter: silence
	e.api.push(4, 10, "private", "/start "+strings.ToLower(code))
	eventually(t, "link", func() bool { _, ok := e.linkedChat("anna"); return ok })
	if c, _ := e.linkedChat("anna"); c != 10 {
		t.Fatalf("bound chat %d", c)
	}
	eventually(t, "confirmation", func() bool { return len(e.api.sentMessages()) == 1 })
	if m := e.api.sentMessages()[0]; m["chat_id"] != float64(10) {
		t.Fatalf("confirmation went to %v", m["chat_id"])
	}

	// Single use: the same code from another chat links nothing.
	e.api.push(5, 11, "private", code)
	// The persisted offset moves past what was handled.
	eventually(t, "offset", func() bool {
		var o int64
		_ = e.db.QueryRow(`SELECT update_offset FROM telegram_config`).Scan(&o)
		return o == 6
	})
	if _, ok := e.linkedChat("bob"); ok || len(e.api.sentMessages()) != 1 {
		t.Fatal("a used code did something")
	}
	// The next getUpdates asks from there (it may still be on its way).
	lastOffset := func() int64 {
		e.api.mu.Lock()
		defer e.api.mu.Unlock()
		return e.api.offsets[len(e.api.offsets)-1]
	}
	eventually(t, "next getUpdates offset 6", func() bool { return lastOffset() == 6 })
	if last := lastOffset(); last != 6 {
		t.Fatalf("next getUpdates offset %d, handled updates must not return", last)
	}

	// Linking again replaces the chat.
	code2 := e.code(t, "anna")
	e.api.push(6, 12, "private", code2)
	eventually(t, "relink", func() bool { c, _ := e.linkedChat("anna"); return c == 12 })
	// The confirmation follows the stored link: wait for it, or it may land
	// after "before" below is taken.
	eventually(t, "relink confirmation", func() bool { return len(e.api.sentMessages()) == 2 })

	// A chat of another user is never taken over; the code is consumed, silence.
	before := len(e.api.sentMessages())
	bob := e.code(t, "bob")
	e.api.push(7, 12, "private", bob)
	eventually(t, "offset 8", func() bool {
		var o int64
		_ = e.db.QueryRow(`SELECT update_offset FROM telegram_config`).Scan(&o)
		return o == 8
	})
	if _, ok := e.linkedChat("bob"); ok {
		t.Fatal("chat of anna was taken over")
	}
	if c, _ := e.linkedChat("anna"); c != 12 {
		t.Fatal("anna lost her chat")
	}
	var n int
	_ = e.db.QueryRow(`SELECT COUNT(*) FROM telegram_link_codes WHERE user_id = 'bob'`).Scan(&n)
	if n != 0 || len(e.api.sentMessages()) != before {
		t.Fatal("refused binding must consume the code and stay silent")
	}

	// An expired code does not link.
	code3 := e.code(t, "bob")
	e.advance(CodeTTL + time.Second)
	e.api.push(8, 13, "private", code3)
	eventually(t, "offset 9", func() bool {
		var o int64
		_ = e.db.QueryRow(`SELECT update_offset FROM telegram_config`).Scan(&o)
		return o == 9
	})
	if _, ok := e.linkedChat("bob"); ok {
		t.Fatal("expired code linked")
	}

	// Unlink.
	if had, err := e.Unlink(ctx, "anna"); err != nil || !had {
		t.Fatalf("unlink: %v %v", had, err)
	}
	if l, _ := e.GetLink(ctx, "anna"); l != nil {
		t.Fatal("still linked")
	}
}

func TestTelegramSendEscapes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.SetToken(ctx, testToken); err != nil {
		t.Fatal(err)
	}
	e.code(t, "anna")
	if _, err := e.db.Exec(`INSERT INTO telegram_links(user_id, chat_id, linked_at) VALUES ('anna', 42, ?)`, store.FormatTime(e.clock())); err != nil {
		t.Fatal(err)
	}
	title := "*bold* _it_ [click](http://evil.example) `code` <b>x</b> \\ ~s~ ||spoiler||"
	body := "MarkdownV2 _ * [ ] ( ) ~ ` > # + - = | { } . ! <a href=\"http://evil\">x</a>\n" + strings.Repeat("ä", 5000)
	if err := e.Deliver(ctx, "anna", notify.Delivered{Level: notify.LevelCritical, Title: title, Body: body, Count: 3}); err != nil {
		t.Fatal(err)
	}
	m := e.api.sentMessages()
	if len(m) != 1 {
		t.Fatalf("sent %d", len(m))
	}
	if _, has := m[0]["parse_mode"]; has {
		t.Fatal("a parse_mode would interpret user text")
	}
	text, _ := m[0]["text"].(string)
	if !strings.Contains(text, title) || !strings.Contains(text, "(3×)") {
		t.Fatalf("title must arrive verbatim as plain text: %q", text)
	}
	if n := len([]rune(text)); n > 4096 {
		t.Fatalf("message of %d runes exceeds Telegram's limit", n)
	}
	if m[0]["disable_notification"] != false || m[0]["chat_id"] != float64(42) {
		t.Fatalf("critical must make a sound: %v", m[0])
	}
	_ = e.Deliver(ctx, "anna", notify.Delivered{Level: notify.LevelInfo, Title: "t"})
	_ = e.Deliver(ctx, "anna", notify.Delivered{Level: notify.LevelWarning, Title: "t"})
	m = e.api.sentMessages()
	if m[1]["disable_notification"] != true || m[2]["disable_notification"] != false {
		t.Fatalf("levels: info %v warning %v", m[1]["disable_notification"], m[2]["disable_notification"])
	}
	// A user without link: nothing sent, no error.
	if err := e.Deliver(ctx, "bob", notify.Delivered{Level: notify.LevelCritical, Title: "t"}); err != nil || len(e.api.sentMessages()) != 3 {
		t.Fatalf("unlinked user: %v", err)
	}
}

func TestTelegramBackoffOnError(t *testing.T) {
	e := newEnv(t)
	e.api.pollStatus = http.StatusInternalServerError
	// After six waits block, so the loop does not run away.
	e.waitHook = func(ctx context.Context, d time.Duration) error {
		e.mu.Lock()
		n := len(e.wait)
		e.mu.Unlock()
		if n >= 6 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	if err := e.SetToken(context.Background(), testToken); err != nil {
		t.Fatal(err)
	}
	eventually(t, "six backoffs", func() bool { e.mu.Lock(); defer e.mu.Unlock(); return len(e.wait) >= 6 })
	e.mu.Lock()
	got := append([]time.Duration(nil), e.wait[:6]...)
	e.mu.Unlock()
	for i, want := range []time.Duration{1, 2, 4, 8, 16, 32} {
		if got[i] != want*time.Second {
			t.Fatalf("backoff %v", got)
		}
	}
	// Capped, and jittered downwards only.
	if d := e.backoff(40); d != backoffMax {
		t.Fatalf("cap: %v", d)
	}
	e.cfg.Jitter = func() float64 { return 0 }
	if d := e.backoff(3); d != 4*time.Second {
		t.Fatalf("jitter floor: %v", d)
	}
	if d := e.backoff(40); d != backoffMax/2 {
		t.Fatalf("jittered cap: %v", d)
	}
	// Close is bounded even though the loop waits.
	done := make(chan struct{})
	go func() { e.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close hangs")
	}
}

func TestTelegramBadTokenStopsPolling(t *testing.T) {
	e := newEnv(t)
	e.api.badTokenAll = true
	if err := e.SetToken(context.Background(), testToken); err != nil {
		t.Fatal(err)
	}
	eventually(t, "invalid", func() bool { return e.Status().TokenInvalid })
	e.api.mu.Lock()
	calls := e.api.pollCalls
	e.api.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	e.mu.Lock()
	waits := len(e.wait)
	e.mu.Unlock()
	if calls != 0 || waits != 0 {
		t.Fatalf("polling goes on after 401: polls %d waits %d", calls, waits)
	}
	if !e.Status().Configured {
		t.Fatal("token still configured")
	}
	// The health problem is raised while the token is rejected and clears
	// with a new token.
	if ps := e.Problems(context.Background()); len(ps) != 1 || ps[0].Kind != KindTokenInvalid || ps[0].IsDevice() {
		t.Fatalf("problems: %+v", ps)
	}
	e.api.badTokenAll = false
	if err := e.SetToken(context.Background(), testToken); err != nil {
		t.Fatal(err)
	}
	if ps := e.Problems(context.Background()); len(ps) != 0 {
		t.Fatalf("problem after a new token: %+v", ps)
	}
}

func TestTelegramUnlinkOnBlockedNotOnTransport(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.SetToken(ctx, testToken); err != nil {
		t.Fatal(err)
	}
	link := func() {
		if _, err := e.db.Exec(`INSERT OR REPLACE INTO telegram_links(user_id, chat_id, linked_at) VALUES ('anna', 42, ?)`, store.FormatTime(e.clock())); err != nil {
			t.Fatal(err)
		}
	}
	link()
	d := notify.Delivered{Level: notify.LevelWarning, Title: "t"}

	// 500 and 400 (other reason) keep the link.
	for _, st := range []struct {
		code int
		desc string
	}{{500, "oops"}, {400, "message is too long"}} {
		e.api.sendStatus = func(int) (int, map[string]any) {
			return st.code, map[string]any{"ok": false, "error_code": st.code, "description": st.desc}
		}
		if err := e.Deliver(ctx, "anna", d); err == nil {
			t.Fatalf("%d: no error", st.code)
		}
		if _, ok := e.linkedChat("anna"); !ok {
			t.Fatalf("%d unlinked the user", st.code)
		}
	}
	// A transport error keeps it too.
	srv := e.api.srv
	e.cfg.BaseURL = "http://127.0.0.1:1"
	if err := e.Deliver(ctx, "anna", d); err == nil {
		t.Fatal("no transport error")
	}
	if _, ok := e.linkedChat("anna"); !ok {
		t.Fatal("transport error unlinked the user")
	}
	e.cfg.BaseURL = srv.URL

	for _, st := range []struct {
		code int
		desc string
	}{{403, "Forbidden: bot was blocked by the user"}, {400, "Bad Request: chat not found"}} {
		link()
		e.api.sendStatus = func(int) (int, map[string]any) {
			return st.code, map[string]any{"ok": false, "error_code": st.code, "description": st.desc}
		}
		_ = e.Deliver(ctx, "anna", d)
		if _, ok := e.linkedChat("anna"); ok {
			t.Fatalf("%d %q did not unlink", st.code, st.desc)
		}
	}
}

func TestTelegramRetryAfter(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.SetToken(ctx, testToken); err != nil {
		t.Fatal(err)
	}
	e.waitHook = func(context.Context, time.Duration) error { return nil }
	_, _ = e.db.Exec(`INSERT INTO telegram_links(user_id, chat_id, linked_at) VALUES ('anna', 42, ?)`, store.FormatTime(e.clock()))
	e.api.sendStatus = func(n int) (int, map[string]any) {
		if n == 1 {
			return 429, map[string]any{"ok": false, "error_code": 429, "description": "Too Many Requests", "parameters": map[string]any{"retry_after": 3}}
		}
		return 200, nil
	}
	e.mu.Lock()
	e.wait = nil
	e.mu.Unlock()
	if err := e.Deliver(ctx, "anna", notify.Delivered{Level: notify.LevelWarning, Title: "t"}); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.api.sentMessages()) != 2 || len(e.wait) == 0 || e.wait[len(e.wait)-1] != 3*time.Second {
		t.Fatalf("sent %d waits %v", len(e.api.sentMessages()), e.wait)
	}
	// A retry_after beyond the context's budget is not waited for.
	e.api.sendStatus = func(int) (int, map[string]any) {
		return 429, map[string]any{"ok": false, "error_code": 429, "parameters": map[string]any{"retry_after": 20}}
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	n := len(e.api.sentMessages())
	e.mu.Unlock()
	err := e.Deliver(cctx, "anna", notify.Delivered{Level: notify.LevelWarning, Title: "t"})
	e.mu.Lock()
	if err == nil || len(e.api.sentMessages()) != n+1 {
		t.Fatalf("budget: %v sent %d", err, len(e.api.sentMessages())-n)
	}
}

// TestTelegramErrorsNeverContainToken: a transport error quotes the request
// URL, which holds the token; neither the returned errors nor the log may.
func TestTelegramErrorsNeverContainToken(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	e := newEnv(t)
	ctx := context.Background()
	_ = e.SetToken(ctx, testToken)
	e.Close()
	_, _ = e.db.Exec(`INSERT INTO telegram_links(user_id, chat_id, linked_at) VALUES ('anna', 42, ?)`, store.FormatTime(e.clock()))
	e.cfg.BaseURL = "http://127.0.0.1:1"
	e.mu.Lock()
	e.token, e.closed = testToken, false
	e.mu.Unlock()

	err := e.Deliver(ctx, "anna", notify.Delivered{Level: notify.LevelWarning, Title: "t"})
	if err == nil {
		t.Fatal("expected a transport error")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	err2 := e.call(cctx, testToken, "getMe", struct{}{}, nil)
	for _, got := range []string{err.Error(), fmt.Sprint(err2), logs.String()} {
		if strings.Contains(got, testToken) || strings.Contains(got, "ABCdefGhIJ") {
			t.Fatalf("token leaked: %s", got)
		}
	}
	// Even a token inside an error that is not a *url.Error is masked.
	if got := redact(fmt.Errorf("x %s y", testToken), testToken).Error(); strings.Contains(got, testToken) {
		t.Fatal("redact")
	}
	// The sealed token in the database is not the token.
	var sealed string
	_ = e.db.QueryRow(`SELECT token_sealed FROM telegram_config`).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, "ABCdefGhIJ") {
		t.Fatalf("token stored in plain: %q", sealed)
	}
	if raw, err := e.box.Open(sealed); err != nil || string(raw) != testToken {
		t.Fatalf("sealed token does not open: %v", err)
	}
}

func TestTelegramSetTokenValidatesAndClears(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, bad := range []string{"", "nope", "123:short", "abc:ABCdefGhIJKlmNoPQRsTUVwxyZ-12345"} {
		if err := e.SetToken(ctx, bad); err != ErrInvalidToken {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if err := e.SetToken(ctx, " "+testToken+"\n"); err != nil || !e.Status().Configured {
		t.Fatalf("set: %v", err)
	}
	if err := e.ClearToken(ctx); err != nil || e.Status().Configured {
		t.Fatalf("clear: %v", err)
	}
	if err := e.Deliver(ctx, "anna", notify.Delivered{Title: "t"}); err != nil {
		t.Fatalf("deliver without token: %v", err)
	}
	_ = io.Discard
}

// N4: many long messages do not stall polling: a batch is limited to
// pollLimit updates, whose response stays readable, so the offset advances.
func TestTelegramPollLimitKeepsAdvancing(t *testing.T) {
	e := newEnv(t)
	huge := strings.Repeat("\U0001F600", 4096) // 4096 emoji: 16 KB each, 100 of them exceed maxResponse
	for i := 1; i <= 100; i++ {
		e.api.push(i, int64(1000+i), "private", huge)
	}
	if err := e.SetToken(context.Background(), testToken); err != nil {
		t.Fatal(err)
	}
	eventually(t, "offset past all updates", func() bool {
		var o int64
		_ = e.db.QueryRow(`SELECT update_offset FROM telegram_config`).Scan(&o)
		return o == 101
	})
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	if len(e.api.offsets) < 100/pollLimit {
		t.Fatalf("%d polls for 100 updates", len(e.api.offsets))
	}
}

// The persisted offset is written compare-and-set: a reset by a new token
// in between is not overwritten with the old bot's offset.
func TestTelegramOffsetCompareAndSet(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.SetToken(ctx, testToken); err != nil {
		t.Fatal(err)
	}
	eventually(t, "bot username", func() bool { return e.Status().BotUsername == "home_bot" })
	e.Close()
	if _, err := e.db.Exec(`UPDATE telegram_config SET update_offset = 0`); err != nil {
		t.Fatal(err)
	}
	e.api.push(5, 1, "private", "hello")
	// The offset was 3 when this poll read it; meanwhile it was reset.
	if _, err := e.db.Exec(`UPDATE telegram_config SET update_offset = 3`); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	e.api.mu.Lock()
	e.api.onPoll = func() {
		_, _ = e.db.Exec(`UPDATE telegram_config SET update_offset = 0`)
		close(done)
	}
	e.api.mu.Unlock()
	if n, err := e.pollOnce(ctx, testToken); err != nil || n != 1 {
		t.Fatalf("poll: %d %v", n, err)
	}
	<-done
	var o int64
	_ = e.db.QueryRow(`SELECT update_offset FROM telegram_config`).Scan(&o)
	if o != 0 {
		t.Fatalf("offset %d overwrote the reset", o)
	}
}

// No link code is issued while the Bot API rejects the token.
func TestTelegramNoCodeWhileTokenInvalid(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.api.badTokenAll = true
	if err := e.SetToken(ctx, testToken); err != nil {
		t.Fatal(err)
	}
	eventually(t, "token invalid", func() bool { return e.Status().TokenInvalid })
	if _, _, err := e.CreateLinkCode(ctx, "anna"); err != ErrTokenInvalid {
		t.Fatalf("code with a rejected token: %v", err)
	}
}
