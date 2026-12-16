package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"smarthome/internal/apps"
	"smarthome/internal/audit"
	"smarthome/internal/automations"
	"smarthome/internal/backup"
	"smarthome/internal/calendar"
	"smarthome/internal/dashboards"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/hardware"
	"smarthome/internal/health"
	"smarthome/internal/helpers"
	"smarthome/internal/history"
	"smarthome/internal/identity"
	"smarthome/internal/maptiles"
	"smarthome/internal/mobile"
	"smarthome/internal/mqtt"
	"smarthome/internal/notify"
	"smarthome/internal/notify/apns"
	"smarthome/internal/notify/signal"
	"smarthome/internal/notify/telegram"
	"smarthome/internal/notify/webpush"
	"smarthome/internal/paths"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/provider/providertest"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
	"smarthome/internal/tasks"
	"smarthome/internal/widgets"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	// Hundreds of users are created and signed in: full-strength Argon2id
	// (64 MiB) made the package exceed go test's timeout under -race.
	identity.UseWeakHashingForTests()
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

	bus    *events.Bus
	notify *notify.Notifier
	// push is the Web Push service; pushSrv its fake push service (TLS on
	// 127.0.0.1, let through by the test guard), answering pushStatus.
	push       *webpush.Service
	telegram   *telegram.Service
	apns       *apns.Service
	signal     *signal.Service
	pushSrv    *httptest.Server
	pushStatus atomic.Int32
	grants     *policy.Store
	engine     *policy.Engine
	devices    *devices.Registry
	// policyClock is the policy engine's clock (grant validity).
	policyClock *fakeClock
	// timers are the WebSocket access boundary timers.
	timers *fakeTimers
	// plugins is the fake plugin host.
	plugins *fakeHost
	// dispatched records the commands sent to plugins.
	dispatched *fakeDispatcher
	// handler is the server (for CloseWebSockets).
	handler *Server
	// health is the health service (checks run by e.checkHealth), on
	// healthClock.
	health      *health.Service
	healthClock *fakeClock
	// layout is the data directory (database, secret key, backups).
	layout paths.Layout
	backup *backup.Service
	// hardware is the detection behind the hardware endpoints (no stick, no
	// network coordinators).
	hardware *hardware.Detector
	// mqtt is the broker behind the MQTT endpoints (not started).
	mqtt *mqtt.Broker
	// mobile is the HomeSphere app service behind the /mobile endpoints.
	mobile *mobile.Service
	// helpers is the helpers service behind the mode endpoints.
	helpers     *helpers.Service
	automations *automations.Service
	// restarts counts Deps.Restart calls.
	restarts atomic.Int32
	// widgets is the widget package store (in layout.Widgets()).
	widgets *widgets.Store
	// appSvc is the apps store and manager behind Deps.AppService.
	appSvc *AppService
	// tasks is the task store behind Deps.Tasks.
	tasks *tasks.Store
	// calendars and calendarSvc are the calendar store and service behind
	// Deps.Calendars and Deps.CalendarService.
	calendars   *calendar.Store
	calendarSvc *calendar.Service
	// prov is the fake plugin provider behind tasks and calendarSvc.
	prov *providertest.Fake
}

// hostWidgetCatalog is the widget catalog of the fake host's enabled
// plugins (as plugins.Host.WidgetCatalog).
type hostWidgetCatalog struct{ h *fakeHost }

func (c hostWidgetCatalog) Lookup(t string) (dashboards.WidgetSpec, bool) {
	var mans []plugins.Manifest
	for _, p := range c.h.List(context.Background()) {
		if p.Enabled {
			mans = append(mans, p.Manifest)
		}
	}
	return plugins.WidgetCatalog(mans).Lookup(t)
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

// newEnv starts the API on a fresh database; opts may adjust the
// dependencies (e.g. add Streams) before the server is created.
func newEnv(t *testing.T, opts ...func(*Deps)) *env {
	t.Helper()
	layout := paths.New(t.TempDir())
	if err := os.MkdirAll(layout.Backups(), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(layout.DB())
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
	backup.RegisterSettings(st)
	mqtt.RegisterSettings(st)
	webpush.RegisterSettings(st)
	box, err := secrets.LoadOrCreate(layout.SecretKey())
	if err != nil {
		t.Fatal(err)
	}
	devices.RegisterSettings(st)
	automations.RegisterSettings(st)
	mobile.RegisterSettings(st)
	maptiles.RegisterSettings(st)
	bus := events.New()
	ids := identity.NewService(db, bus)
	ids.UseSettings(st)
	ids.UseSecretBox(box)
	al := audit.New(db)
	grants := policy.NewStore(db, bus)
	pc := &fakeClock{t: time.Now().UTC().Truncate(time.Second)}
	eng := policy.NewEngine(grants, policy.NewIdentityLookup(ids), pc.now)
	engCtx, stopEngine := context.WithCancel(context.Background())
	engDone := make(chan struct{})
	go func() { eng.Run(engCtx); close(engDone) }()
	t.Cleanup(func() { stopEngine(); <-engDone })
	reg := devices.NewRegistry(db, bus, eng, grants)
	host := newFakeHost()
	hc := &fakeClock{t: time.Now().UTC().Truncate(time.Second)}
	hs := health.New(health.Config{DB: db, Devices: reg, Bus: bus, Plugins: host, Admins: ids, Audit: al,
		DropCounters: []func() uint64{bus.DroppedTotal}, Now: hc.now})
	disp := &fakeDispatcher{}
	reg.ConfigureCommands(devices.CommandConfig{Dispatcher: disp, Audit: al, PINs: ids, Settings: st,
		AfterFunc: func(time.Duration, func()) {}, OnResult: hs.CommandResult})
	timers := &fakeTimers{}
	// The rate limit clock stands still unless a test moves it: slow
	// (race-instrumented) Argon2 must not refill the budget during a test.
	rl := &fakeClock{t: time.Now()}
	bk := backup.New(backup.Config{DB: db, Layout: layout, Settings: st, Box: box,
		SecretKey: func() ([]byte, error) { return secrets.ReadKeyFile(layout.SecretKey()) }})
	mq, err := mqtt.New(db, mqtt.Options{LocalAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	hw := hardware.NewDetector(hardware.DetectorOptions{SerialDir: t.TempDir(), SysfsRoot: t.TempDir(),
		Browse: func(context.Context, string) ([]string, error) { return nil, nil }})
	ws, err := widgets.NewStore(layout.Widgets())
	if err != nil {
		t.Fatal(err)
	}
	dash := dashboards.New(db)
	dash.SetBackgroundDir(layout.DashboardBackgrounds())
	apps.RegisterSettings(st)
	dash.SetCatalog(dashboards.Catalogs{dashboards.BuiltinCatalog(), hostWidgetCatalog{host}, ws})
	e := &env{t: t, db: db, mqtt: mq, widgets: ws, hardware: hw, ids: ids, settings: st, audit: al, rateClock: rl,
		bus: bus, grants: grants, engine: eng, devices: reg, policyClock: pc, timers: timers, plugins: host,
		dispatched: disp, health: hs, healthClock: hc, layout: layout, backup: bk}
	e.helpers = helpers.New(db, reg, bus)
	e.mobile = mobile.New(db, reg, grants, st)
	e.mobile.Presence = e.helpers
	autos := automations.New(db, automations.NewRegistryRefs(reg, e.helpers, ids, nil, nil))
	e.automations = autos
	reg.OnDeviceMerged(autos.HandleDeviceMerged)
	e.notify = notify.New(notify.Config{DB: db, Users: ids, Access: reg, Bus: bus})
	e.pushStatus.Store(http.StatusCreated)
	e.pushSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(int(e.pushStatus.Load()))
	}))
	t.Cleanup(e.pushSrv.Close)
	pool := x509.NewCertPool()
	pool.AddCert(e.pushSrv.Certificate())
	pg := &webpush.Guard{Allow: func(a netip.Addr) bool { return a.IsLoopback() }}
	e.push, err = webpush.NewService(context.Background(), webpush.Config{DB: db, Box: box, Settings: st, Guard: pg,
		Client: pg.Client(&tls.Config{RootCAs: pool}, 5*time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	// Telegram: a Bot API that knows no updates.
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getUpdates") {
			select {
			case <-r.Context().Done():
			case <-time.After(50 * time.Millisecond):
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"username":"home_bot"}}`))
	}))
	t.Cleanup(tgSrv.Close)
	e.signal = signal.New(db)
	e.telegram = telegram.New(telegram.Config{DB: db, Box: box, BaseURL: tgSrv.URL,
		Wait: func(ctx context.Context, d time.Duration) error { return ctx.Err() }})
	t.Cleanup(e.telegram.Close)
	e.apns = apns.New(apns.Config{DB: db, Box: box})
	appStore := apps.NewStore(db, dash, apps.PortRange{From: 8100, To: 8199}, func(ctx context.Context) string {
		v, _ := st.GetString(ctx, apps.SettingPlatformURL)
		return v
	})
	appAuth := apps.NewAuth(NewAppSessions(ids, st), dash, time.Now)
	appMgr := apps.NewManager(appStore, appAuth, "127.0.0.1",
		apps.ProxyOptions{IsHTTPS: RequestIsHTTPS})
	// App ports are opened on free ports of the machine, never the real ones.
	appMgr.Listen = func(network, _ string) (net.Listener, error) { return net.Listen(network, "127.0.0.1:0") }
	t.Cleanup(appMgr.Close)
	tasks.RegisterSettings(st)
	e.tasks = tasks.NewStore(db, nil)
	e.tasks.UseSettings(st)
	e.prov = providertest.New()
	e.tasks.UseProvider(e.prov)
	e.tasks.SetBus(bus)
	e.calendars = calendar.NewStore(db, box, time.Now)
	e.calendarSvc = calendar.NewService(e.calendars, bus, wallClock{}, nil, nil)
	e.calendarSvc.UseProvider(e.prov)
	e.appSvc = &AppService{Store: appStore, Auth: appAuth, Manager: appMgr, Checker: apps.NewChecker(appStore, nil, time.Now), Bus: bus}
	deps := Deps{Tasks: e.tasks, Calendars: e.calendars, CalendarService: e.calendarSvc, AppService: e.appSvc, Telegram: e.telegram, Apns: e.apns, Signal: e.signal, Push: e.push, Notify: e.notify, Automations: autos, Helpers: e.helpers, Mobile: e.mobile, Identity: ids, Settings: st, Audit: al, Tokens: policy.NewIdentityTokens(ids),
		Now: rl.now, Bus: bus, Grants: grants, Engine: eng, Devices: reg, Dashboards: dash, Widgets: ws, History: history.NewReader(db), Plugins: host, NewTimer: timers.newTimer,
		Health: hs, Metrics: health.MetricsHandler(hs, bus.DroppedTotal),
		Backup: bk, MQTT: mq, Hardware: hw, Restart: func() { e.restarts.Add(1) }}
	for _, o := range opts {
		o(&deps)
	}
	h := NewServer(deps)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	t.Cleanup(h.CloseWebSockets)
	e.srv, e.handler = srv, h
	return e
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
