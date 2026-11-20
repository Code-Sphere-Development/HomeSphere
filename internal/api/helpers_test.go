package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// env is a running API server on a fresh database.
type env struct {
	t        *testing.T
	srv      *httptest.Server
	db       *store.DB
	ids      *identity.Service
	settings *settings.Service
	audit    *audit.Log
	// rateClock is the clock of the sign-in rate limit (stands still).
	rateClock *fakeClock
}

// fakeClock is a settable clock for the identity service.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// useFakeClock replaces the identity service's clock (sessions, lockout,
// TOTP, tokens, invitations) with a settable one.
func (e *env) useFakeClock() *fakeClock {
	c := &fakeClock{t: time.Now().UTC().Truncate(time.Second)}
	e.ids.SetClock(c.now)
	return c
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	st := settings.New(db)
	RegisterSettings(st)
	identity.RegisterSettings(st)
	audit.RegisterSettings(st)
	box, err := secrets.LoadOrCreate(filepath.Join(t.TempDir(), "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	ids := identity.NewService(db, events.New())
	ids.UseSettings(st)
	ids.UseSecretBox(box)
	al := audit.New(db)
	// The rate limit clock stands still unless a test moves it: slow
	// (race-instrumented) Argon2 must not refill the budget during a test.
	rl := &fakeClock{t: time.Now()}
	srv := httptest.NewServer(NewServer(Deps{Identity: ids, Settings: st, Audit: al, Tokens: policy.NewIdentityTokens(ids),
		Now: rl.now}))
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, db: db, ids: ids, settings: st, audit: al, rateClock: rl}
}

func (e *env) user(username, password string, admin bool) identity.User {
	e.t.Helper()
	u, err := e.ids.CreateUser(context.Background(), identity.NewUser{Username: username, Password: password, IsAdmin: admin})
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// browser is a cookie-holding client that sends the server's own Origin on
// unsafe requests, like a browser on the core's page.
type browser struct {
	e      *env
	client *http.Client
	origin string // "" sends no Origin header
}

func (e *env) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{e: e, client: &http.Client{Jar: jar}, origin: e.srv.URL}
}

type result struct {
	status int
	header http.Header
	body   map[string]any
	raw    []byte
	resp   *http.Response
}

func (r result) errCode() string {
	if e, ok := r.body["error"].(map[string]any); ok {
		c, _ := e["code"].(string)
		return c
	}
	return ""
}

func (b *browser) do(method, path string, body any, hdr ...string) result {
	b.e.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			b.e.t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, b.e.srv.URL+path, rd)
	if err != nil {
		b.e.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.origin != "" && method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", b.origin)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i+1] == "" {
			req.Header.Del(hdr[i])
		} else {
			req.Header.Set(hdr[i], hdr[i+1])
		}
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := result{status: resp.StatusCode, header: resp.Header, raw: raw, resp: resp}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func (b *browser) login(username, password string) result {
	b.e.t.Helper()
	r := b.do("POST", "/api/v1/auth/login", map[string]string{"username": username, "password": password})
	if r.status != http.StatusOK {
		b.e.t.Fatalf("login %s: %d %s", username, r.status, r.raw)
	}
	return r
}

func cookie(r result, name string) *http.Cookie {
	for _, c := range r.resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// auditActions returns the actions of all audit entries, newest first.
func (e *env) auditEntries() []audit.Entry {
	e.t.Helper()
	list, _, err := e.audit.List(context.Background(), audit.Filter{})
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}
