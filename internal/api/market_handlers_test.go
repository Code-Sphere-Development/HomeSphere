package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/events"
	"smarthome/internal/market"
	"smarthome/internal/plugins"
	"smarthome/internal/store"
)

const marketPath = "/api/v1/admin/market"

// fakeSource is a marketplace source on 127.0.0.1: a signed index and its
// files.
type fakeSource struct {
	t     *testing.T
	sk    market.SecretKey
	pk    market.PublicKey
	srv   *httptest.Server
	mu    sync.Mutex
	index []byte
	sig   string
	files map[string][]byte
}

func newFakeSource(t *testing.T) *fakeSource {
	t.Helper()
	sk, pk, err := market.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSource{t: t, sk: sk, pk: pk, files: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/index.json":
			w.Write(f.index)
		case "/index.json.sig":
			w.Write([]byte(f.sig))
		default:
			if b, ok := f.files[r.URL.Path]; ok {
				w.Write(b)
				return
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeSource) publish(pkgs ...market.Package) {
	f.t.Helper()
	data, err := json.Marshal(market.Index{Format: 1, Serial: 1, Name: "Testquelle",
		Generated: time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC), Packages: pkgs})
	if err != nil {
		f.t.Fatal(err)
	}
	f.mu.Lock()
	f.index, f.sig = data, market.Sign(f.sk, data)
	f.mu.Unlock()
}

// media serves b and returns its index entry.
func (f *fakeSource) media(path string, b []byte) *market.Media {
	f.mu.Lock()
	f.files[path] = b
	f.mu.Unlock()
	sum := sha256.Sum256(b)
	return &market.Media{URL: f.srv.URL + path, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(b))}
}

// marketPkg is a package with one version for any platform.
func marketPkg(typ, id string, name map[string]string, versions ...string) market.Package {
	p := market.Package{Type: typ, ID: id, Name: name}
	for _, v := range versions {
		p.Versions = append(p.Versions, market.Version{Version: v, Released: "2026-11-20",
			Artifacts: []market.Artifact{{Platform: "any", URL: "https://example.invalid/a.tgz", SHA256: strings.Repeat("a", 64), Size: 10}}})
	}
	return p
}

// fakeInstaller records calls; busy makes every job call fail with ErrBusy.
type fakeInstaller struct {
	mu      sync.Mutex
	busy    bool
	calls   []string
	summary market.ManifestSummary
	prepErr error // returned by Prepare
}

func (f *fakeInstaller) call(c string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy {
		return "", market.ErrBusy
	}
	f.calls = append(f.calls, c)
	return "job-1", nil
}

func (f *fakeInstaller) Prepare(_ context.Context, _ audit.Actor, src, typ, id, v string) (market.ManifestSummary, error) {
	if _, err := f.call("prepare:" + src + "/" + typ + "/" + id + "@" + v); err != nil {
		return market.ManifestSummary{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.summary, f.prepErr
}

func (f *fakeInstaller) Install(_ context.Context, _ audit.Actor, src, typ, id, v string) (string, error) {
	return f.call("install:" + src + "/" + typ + "/" + id + "@" + v)
}

func (f *fakeInstaller) Update(_ context.Context, _ audit.Actor, typ, id, v string) (string, error) {
	return f.call("update:" + typ + "/" + id + "@" + v)
}

func (f *fakeInstaller) Rollback(_ context.Context, _ audit.Actor, typ, id string) (string, error) {
	return f.call("rollback:" + typ + "/" + id)
}

func (f *fakeInstaller) Remove(_ context.Context, _ audit.Actor, typ, id string, purge bool) (string, error) {
	if purge {
		return f.call("remove:" + typ + "/" + id + ":purge")
	}
	return f.call("remove:" + typ + "/" + id)
}

func (f *fakeInstaller) Job(id string) (market.Job, bool) {
	if id != "job-1" {
		return market.Job{}, false
	}
	return market.Job{ID: id, Type: "plugin", PackageID: "demo", Step: market.StepDone, Done: true}, true
}

func (f *fakeInstaller) Crashing(string) bool { return false }

func (f *fakeInstaller) callList() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, ",")
}

type marketEnv struct {
	*env
	sources *market.Sources
	mdb     *store.DB
	inst    *fakeInstaller
	media   string
}

// newMarketEnv starts the API with real marketplace sources (on their own
// database) and a fake installer.
func newMarketEnv(t *testing.T) *marketEnv {
	t.Helper()
	mdb, err := store.Open(filepath.Join(t.TempDir(), "market.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mdb.Close() })
	if err := store.Migrate(mdb); err != nil {
		t.Fatal(err)
	}
	m := &marketEnv{mdb: mdb, inst: &fakeInstaller{}, media: t.TempDir()}
	m.sources = market.NewSources(mdb, nil, m.media, nil)
	t.Cleanup(m.sources.Close)
	m.env = newEnv(t, func(d *Deps) { d.Market, d.MarketInstaller = m.sources, m.inst })
	return m
}

func (m *marketEnv) addSource(f *fakeSource) string {
	m.t.Helper()
	src, err := m.sources.Add(context.Background(), "", f.srv.URL, f.pk.String())
	if err != nil {
		m.t.Fatal(err)
	}
	m.sources.Wait() // media prefetch
	return src.ID
}

func (m *marketEnv) setInstalled(typ, id, source, version string) {
	m.t.Helper()
	now := store.FormatTime(time.Now())
	if _, err := m.mdb.Exec(`INSERT INTO market_installed (type, package_id, source_id, version, previous_version, sha256,
		state, error, installed_at, updated_at) VALUES (?, ?, ?, ?, '', '', 'installed', '', ?, ?)`,
		typ, id, source, version, now, now); err != nil {
		m.t.Fatal(err)
	}
}

func TestMarketRoutesAdminOnly(t *testing.T) {
	m := newMarketEnv(t)
	user, _ := m.signedIn("anna", false)
	admin, _ := m.signedIn("admin", true)
	anon := m.browser()
	routes := []struct{ method, path string }{
		{"GET", "/sources"}, {"GET", "/sources/unofficial"}, {"POST", "/sources"}, {"PATCH", "/sources/x"}, {"DELETE", "/sources/x"},
		{"POST", "/sources/x/refresh"}, {"POST", "/refresh"}, {"GET", "/packages"},
		{"GET", "/packages/x/plugin/demo"}, {"GET", "/media/x/" + strings.Repeat("a", 64)},
		{"GET", "/installed"}, {"POST", "/installed"}, {"POST", "/installed/plugin/demo/update"},
		{"POST", "/installed/plugin/demo/rollback"}, {"DELETE", "/installed/plugin/demo"}, {"GET", "/jobs/job-1"},
	}
	for _, rt := range routes {
		var body any
		if rt.method == "POST" || rt.method == "PATCH" {
			body = map[string]any{}
		}
		if r := anon.do(rt.method, marketPath+rt.path, body); r.status != 401 {
			t.Errorf("%s %s anonymous: %d", rt.method, rt.path, r.status)
		}
		if r := user.do(rt.method, marketPath+rt.path, body); r.status != 403 {
			t.Errorf("%s %s as user: %d", rt.method, rt.path, r.status)
		}
		if r := admin.do(rt.method, marketPath+rt.path, body); r.status == 401 || r.status == 403 || r.status == 405 {
			t.Errorf("%s %s as admin: %d", rt.method, rt.path, r.status)
		}
	}
	if m.inst.callList() != "update:plugin/demo@,rollback:plugin/demo,remove:plugin/demo" {
		t.Fatalf("installer calls %s", m.inst.callList())
	}
}

func TestAddSourceBadKey400(t *testing.T) {
	m := newMarketEnv(t)
	admin, _ := m.signedIn("admin", true)
	f := newFakeSource(t)
	f.publish(marketPkg("plugin", "demo", map[string]string{"de": "Demo"}, "1.0.0"))

	r := admin.do("POST", marketPath+"/sources", map[string]any{"url": f.srv.URL, "public_key": "smarthome-market-v1:kaputt"})
	if r.status != 400 || r.errCode() != CodeInvalidInput {
		t.Fatalf("bad key: %d %s", r.status, r.raw)
	}
	// A valid key of someone else: the signature check fails.
	_, other, _ := market.GenerateKey()
	r = admin.do("POST", marketPath+"/sources", map[string]any{"url": f.srv.URL, "public_key": other.String()})
	if r.status != 400 || r.errCode() != CodeSourceCheckFailed {
		t.Fatalf("foreign key: %d %s", r.status, r.raw)
	}
	if list := listOf(admin.do("GET", marketPath+"/sources", nil), "sources"); len(list) != 0 {
		t.Fatalf("sources stored: %v", list)
	}
	// The right key: stored, listed with key ID and the HTTP hint, audited.
	r = admin.do("POST", marketPath+"/sources", map[string]any{"url": f.srv.URL, "public_key": f.pk.String()})
	if r.status != 201 || r.body["key_id"] != f.pk.ID() || r.body["insecure_http"] != true || r.body["name"] != "Testquelle" {
		t.Fatalf("add: %d %s", r.status, r.raw)
	}
	var n int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'market.source_add'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit %d %v", n, err)
	}
}

func TestInstallBusy409(t *testing.T) {
	m := newMarketEnv(t)
	admin, _ := m.signedIn("admin", true)
	body := map[string]any{"source": "s1", "type": "plugin", "id": "demo"}
	r := admin.do("POST", marketPath+"/installed", body)
	if r.status != 202 || r.body["job_id"] != "job-1" {
		t.Fatalf("install: %d %s", r.status, r.raw)
	}
	if j := admin.do("GET", marketPath+"/jobs/job-1", nil); j.status != 200 || j.body["step"] != "done" || j.body["done"] != true {
		t.Fatalf("job: %d %s", j.status, j.raw)
	}
	m.inst.mu.Lock()
	m.inst.busy = true
	m.inst.mu.Unlock()
	for _, c := range []struct{ method, path string }{
		{"POST", "/installed"}, {"POST", "/installed/plugin/demo/update"},
		{"POST", "/installed/plugin/demo/rollback"}, {"DELETE", "/installed/plugin/demo?purge=true"},
	} {
		var b any
		if c.path == "/installed" {
			b = body
		}
		if r := admin.do(c.method, marketPath+c.path, b); r.status != 409 || r.errCode() != CodeBusy {
			t.Errorf("%s %s: %d %s", c.method, c.path, r.status, r.raw)
		}
	}
	if r := admin.do("POST", marketPath+"/installed", map[string]any{"source": "s1", "type": "plugin", "id": "Bad!"}); r.status != 400 {
		t.Fatalf("invalid id: %d", r.status)
	}
}

func TestDryRunReturnsManifestSummary(t *testing.T) {
	m := newMarketEnv(t)
	admin, _ := m.signedIn("admin", true)
	m.inst.summary = market.ManifestSummary{Version: "1.0.0",
		Pages:      []market.SummaryPage{{ID: "main", Title: map[string]string{"de": "Übersicht"}}},
		Widgets:    []market.SummaryWidget{},
		Actions:    []market.SummaryAction{{ID: "scan", Min: "control"}},
		MQTTTopics: []string{"demo"}, Runtime: "node", Needs: []string{"mqtt"}}
	r := admin.do("POST", marketPath+"/installed", map[string]any{"source": "s1", "type": "plugin", "id": "demo",
		"version": "1.0.0", "dry_run": true})
	if r.status != 200 {
		t.Fatalf("dry run: %d %s", r.status, r.raw)
	}
	sum, _ := r.body["summary"].(map[string]any)
	actions, _ := sum["actions"].([]any)
	pages, _ := sum["pages"].([]any)
	if sum["version"] != "1.0.0" || sum["runtime"] != "node" || len(actions) != 1 || len(pages) != 1 ||
		actions[0].(map[string]any)["min"] != "control" || pages[0].(map[string]any)["id"] != "main" {
		t.Fatalf("summary %s", r.raw)
	}
	// Nothing was installed: only the dry run ran.
	if got := m.inst.callList(); got != "prepare:s1/plugin/demo@1.0.0" {
		t.Fatalf("calls %s", got)
	}
}

func TestMediaHeaders(t *testing.T) {
	m := newMarketEnv(t)
	admin, _ := m.signedIn("admin", true)
	f := newFakeSource(t)
	img := image.NewGray(image.Rect(0, 0, 2, 2))
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	p := marketPkg("widget", "weather", map[string]string{"de": "Wetter"}, "1.0.0")
	p.Icon = f.media("/icon.png", b.Bytes())
	f.publish(p)
	src := m.addSource(f)

	list := listOf(admin.do("GET", marketPath+"/packages", nil), "packages")
	if len(list) != 1 {
		t.Fatalf("packages %v", list)
	}
	icon, _ := list[0]["icon"].(string)
	if icon != marketPath+"/media/"+src+"/"+p.Icon.SHA256 {
		t.Fatalf("icon url %q", icon)
	}
	r := admin.do("GET", icon, nil)
	if r.status != 200 || !bytes.Equal(r.raw, b.Bytes()) {
		t.Fatalf("media: %d", r.status)
	}
	h := r.header
	if h.Get("Content-Type") != "image/png" || h.Get("Cache-Control") != "private, max-age=86400" ||
		h.Get("Content-Security-Policy") != "sandbox; default-src 'none'; frame-ancestors 'none'" || h.Get("X-Frame-Options") != "DENY" ||
		h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers %v", h)
	}
	// Only hashes the source's index lists.
	if r := admin.do("GET", marketPath+"/media/"+src+"/"+strings.Repeat("b", 64), nil); r.status != 404 {
		t.Fatalf("unknown hash: %d", r.status)
	}
}

func TestMarketChangedEvent(t *testing.T) {
	m := newMarketEnv(t)
	admin, _ := m.signedIn("admin", true)
	user, _ := m.signedIn("user", false)
	f := newFakeSource(t)
	f.publish(marketPkg("plugin", "demo", map[string]string{"de": "Demo"}, "1.0.0"))
	sub := m.bus.SubscribeWithStats(16, events.KindMarketChanged)
	defer sub.Cancel()
	ws := admin.ws()
	ws.subscribe(1)
	uws := user.ws()
	uws.subscribe(1)

	r := admin.do("POST", marketPath+"/sources", map[string]any{"url": f.srv.URL, "public_key": f.pk.String()})
	if r.status != 201 {
		t.Fatalf("add: %d %s", r.status, r.raw)
	}
	select {
	case <-sub.C:
	case <-time.After(2 * time.Second):
		t.Fatal("no market_changed on the bus")
	}
	msg := ws.expect("market_changed")
	if len(msg) != 1 {
		t.Fatalf("market_changed carries a payload: %v", msg)
	}
	id, _ := r.body["id"].(string)
	if r := admin.do("PATCH", marketPath+"/sources/"+id, map[string]any{"enabled": false}); r.status != 200 || r.body["enabled"] != false {
		t.Fatalf("patch: %d %s", r.status, r.raw)
	}
	ws.expect("market_changed")
	// Only administrators get the signal.
	for _, msg := range uws.collect(300 * time.Millisecond) {
		if msg["type"] == "market_changed" {
			t.Fatalf("non-admin got %v", msg)
		}
	}
}

func TestPackagesDefaultSort(t *testing.T) {
	m := newMarketEnv(t)
	admin, _ := m.signedIn("admin", true)
	f := newFakeSource(t)
	f.publish(
		marketPkg("plugin", "zeta", map[string]string{"de": "Zentrale", "en": "Hub"}, "1.0.0"),
		marketPkg("widget", "clock", map[string]string{"de": "Uhr", "en": "Clock"}, "2.0.0", "1.0.0"),
		marketPkg("plugin", "alpha", map[string]string{"de": "Anlage", "en": "Plant"}, "1.0.0"),
	)
	src := m.addSource(f)

	ids := func(list []map[string]any) string {
		var out []string
		for _, p := range list {
			out = append(out, p["id"].(string))
		}
		return strings.Join(out, ",")
	}
	// Name A–Z in the user's language (German by default).
	if got := ids(listOf(admin.do("GET", marketPath+"/packages", nil), "packages")); got != "alpha,clock,zeta" {
		t.Fatalf("default order %s", got)
	}
	if r := admin.do("GET", marketPath+"/packages?sort=bogus", nil); r.status != 400 {
		t.Fatalf("bad sort: %d", r.status)
	}

	// Installed: update available first, then name.
	m.setInstalled("plugin", "alpha", src, "1.0.0")
	m.setInstalled("widget", "clock", src, "1.0.0")
	m.setInstalled("plugin", "zeta", src, "1.0.0")
	inst := listOf(admin.do("GET", marketPath+"/installed", nil), "installed")
	if got := ids(inst); got != "clock,alpha,zeta" {
		t.Fatalf("installed order %s", got)
	}
	if inst[0]["update_available"] != true || inst[0]["update_version"] != "2.0.0" || inst[0]["source_name"] != "Testquelle" {
		t.Fatalf("installed entry %v", inst[0])
	}
	// Package JSON carries the source's key ID, the HTTP hint and the
	// installed state.
	pkgs := listOf(admin.do("GET", marketPath+"/packages?type=widget", nil), "packages")
	if len(pkgs) != 1 || pkgs[0]["source_key_id"] != f.pk.ID() || pkgs[0]["insecure_http"] != true ||
		pkgs[0]["update_available"] != true || pkgs[0]["installed"].(map[string]any)["version"] != "1.0.0" {
		t.Fatalf("package %v", pkgs)
	}
	d := admin.do("GET", marketPath+"/packages/"+src+"/widget/clock", nil)
	if vs, _ := d.body["versions"].([]any); d.status != 200 || len(vs) != 2 {
		t.Fatalf("detail: %d %s", d.status, d.raw)
	}
}

func TestMarketWidgetRemovedOnlyThroughMarket(t *testing.T) {
	m := newMarketEnv(t)
	admin, _ := m.signedIn("admin", true)
	if r := admin.upload("package", widgetZip(t, testWidgetManifest, nil)); r.status != 200 {
		t.Fatalf("upload: %d %s", r.status, r.raw)
	}
	origin := func() (any, any) {
		t.Helper()
		ws := listOf(admin.do("GET", "/api/v1/admin/widgets", nil), "widgets")
		if len(ws) != 1 {
			t.Fatalf("widgets %v", ws)
		}
		return ws[0]["origin"], ws[0]["market_source"]
	}
	if o, src := origin(); o != "upload" || src != "" {
		t.Fatalf("uploaded widget: origin %v source %v", o, src)
	}
	wsrc := m.addSourceFor("widget", "weather")
	m.setInstalled("widget", "weather", wsrc, "1.0.0")
	if o, src := origin(); o != "market" || src != wsrc {
		t.Fatalf("market widget: origin %v source %v", o, src)
	}
	if r := admin.do("DELETE", "/api/v1/admin/widgets/weather", nil); r.status != 409 || r.errCode() != CodeMarketManaged {
		t.Fatalf("remove market widget: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", "/api/v1/admin/widgets/other", nil); r.status != 404 {
		t.Fatalf("remove unknown widget: %d", r.status)
	}
	// The plugin list names the source of a market plugin.
	src := m.addSourceFor("plugin", "demo")
	m.setInstalled("plugin", "demo", src, "1.0.0")
	m.plugins.addPlugin(plugins.PluginStatus{ID: "demo", Name: plugins.LocalizedText{"de": "Demo"}, Version: "1.0.0",
		Origin: plugins.OriginMarket, Manifest: plugins.Manifest{ID: "demo"}})
	m.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: plugins.LocalizedText{"de": "Sim"}, Version: "1.0.0",
		Origin: plugins.OriginBundled, Builtin: true, Manifest: plugins.Manifest{ID: "sim"}})
	for _, p := range listOf(admin.do("GET", "/api/v1/admin/plugins", nil), "plugins") {
		want := ""
		if p["id"] == "demo" {
			want = src
		}
		if p["market_source"] != want {
			t.Fatalf("plugin %v: market_source %v", p["id"], p["market_source"])
		}
	}
}

// addSourceFor adds a fresh source offering typ/id.
func (m *marketEnv) addSourceFor(typ, id string) string {
	m.t.Helper()
	f := newFakeSource(m.t)
	f.publish(marketPkg(typ, id, map[string]string{"de": id}, "1.0.0"))
	return m.addSource(f)
}

func TestDryRunArtifactErrors(t *testing.T) {
	m := newMarketEnv(t)
	admin, _ := m.signedIn("admin", true)
	body := map[string]any{"source": "s1", "type": "plugin", "id": "demo", "dry_run": true}
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("%w: Prüfsumme stimmt nicht", market.ErrArtifact), 422, CodeArtifactInvalid},
		{fmt.Errorf("%w: http://127.0.0.1/a.tgz: HTTP 404", market.ErrUnreachable), 502, CodeSourceUnreachable},
		{fmt.Errorf("%w: mqtt_topics \"a\" overlaps \"a\" of plugin \"b\"", market.ErrTopicConflict), 409, CodeTopicConflict},
	} {
		m.inst.mu.Lock()
		m.inst.prepErr = c.err
		m.inst.mu.Unlock()
		r := admin.do("POST", marketPath+"/installed", body)
		if msg, _ := r.body["error"].(map[string]any); r.status != c.status || r.errCode() != c.code || msg["message"] != c.err.Error() {
			t.Errorf("%v: %d %s", c.err, r.status, r.raw)
		}
	}
}

func TestPatchSourceKey(t *testing.T) {
	m := newMarketEnv(t)
	admin, _ := m.signedIn("admin", true)
	f := newFakeSource(t)
	f.publish(marketPkg("plugin", "demo", map[string]string{"de": "Demo"}, "1.0.0"))
	id := m.addSource(f)
	oldKey := f.pk.String()

	// The publisher rotates its key and re-signs the same index.
	sk, pk, err := market.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.sk, f.pk = sk, pk
	f.mu.Unlock()
	f.publish(marketPkg("plugin", "demo", map[string]string{"de": "Demo"}, "1.0.0"))

	_, other, _ := market.GenerateKey()
	if r := admin.do("PATCH", marketPath+"/sources/"+id, map[string]any{"public_key": other.String()}); r.status != 400 || r.errCode() != CodeSourceCheckFailed {
		t.Fatalf("wrong key: %d %s", r.status, r.raw)
	}
	if r := admin.do("PATCH", marketPath+"/sources/"+id, map[string]any{"public_key": "kaputt"}); r.status != 400 || r.errCode() != CodeInvalidInput {
		t.Fatalf("malformed key: %d %s", r.status, r.raw)
	}
	if src, _ := m.sources.Get(context.Background(), id); src.PublicKey != oldKey {
		t.Fatalf("key changed after failures: %s", src.PublicKey)
	}
	r := admin.do("PATCH", marketPath+"/sources/"+id, map[string]any{"public_key": pk.String()})
	if r.status != 200 || r.body["public_key"] != pk.String() || r.body["key_id"] != pk.ID() {
		t.Fatalf("rotate: %d %s", r.status, r.raw)
	}
	// The official source keeps its built-in key.
	if r := admin.do("PATCH", marketPath+"/sources/official", map[string]any{"public_key": pk.String()}); r.status != 409 || r.errCode() != CodeOfficialSource {
		t.Fatalf("official: %d %s", r.status, r.raw)
	}
}
