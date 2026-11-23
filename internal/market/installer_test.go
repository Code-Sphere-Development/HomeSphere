package market

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/dashboards"
	"smarthome/internal/plugins"
	"smarthome/internal/widgets"
)

// fakeHost is the plugin host: origins come from the disk like the real
// host's (market plugins from <market>/<id>/plugin.yaml).
type fakeHost struct {
	market  string
	bundled map[string]bool

	mu      sync.Mutex
	calls   []string
	gate    chan struct{} // if set, Stopped waits for it
	entered chan struct{} // if set, Stopped signals it before waiting
	crashes int
	// topics are the MQTT topic prefixes of other plugins (prefix → ID).
	topics map[string]string
}

func (h *fakeHost) TopicConflict(m plugins.Manifest) error {
	for _, t := range m.MQTTTopics {
		for prefix, id := range h.topics {
			if id != m.ID && (t == prefix || strings.HasPrefix(t, prefix+"/") || strings.HasPrefix(prefix, t+"/")) {
				return errors.New("mqtt_topics " + t + " overlaps " + prefix + " of plugin " + id)
			}
		}
	}
	return nil
}

func (h *fakeHost) record(c string) {
	h.mu.Lock()
	h.calls = append(h.calls, c)
	h.mu.Unlock()
}

func (h *fakeHost) callList() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.calls, ",")
}

func (h *fakeHost) Rescan(_ context.Context, id string) error { h.record("rescan:" + id); return nil }

func (h *fakeHost) Stopped(ctx context.Context, id string) error {
	h.mu.Lock()
	gate, entered := h.gate, h.entered
	h.mu.Unlock()
	if entered != nil {
		entered <- struct{}{}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	h.record("stopped:" + id)
	return nil
}

func (h *fakeHost) Origin(id string) (plugins.Origin, bool) {
	if h.bundled[id] {
		return plugins.OriginBundled, true
	}
	if _, err := os.Stat(filepath.Join(h.market, id, plugins.ManifestFile)); err == nil {
		return plugins.OriginMarket, true
	}
	return "", false
}

func (h *fakeHost) HasBundled(id string) bool { return h.bundled[id] }

func (h *fakeHost) RecentCrashes(string, time.Duration) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.crashes
}

type instEnv struct {
	*env
	host     *fakeHost
	inst     *Installer
	widgets  *widgets.Store
	tmpl     *dashboards.TemplateStore
	market   string // <data>/market/plugins
	dataDir  string // <data>/plugins
	staging  string
	notified int
	nmu      sync.Mutex
}

var admin = audit.Actor{Kind: "user", ID: "u1", Name: "admin"}

func newInstEnv(t *testing.T) *instEnv {
	t.Helper()
	e := &instEnv{env: newEnv(t)}
	base := t.TempDir()
	e.market = filepath.Join(base, "market", "plugins")
	e.dataDir = filepath.Join(base, "plugins")
	e.staging = filepath.Join(base, "core", "market", "staging")
	e.host = &fakeHost{market: e.market, bundled: map[string]bool{}}
	e.newWidgetStore(t, filepath.Join(base, "widgets"))
	e.tmpl = dashboards.NewTemplateStore(filepath.Join(base, "core", "market", "templates"))
	e.newInstaller(t)
	return e
}

func (e *instEnv) newWidgetStore(t *testing.T, dir string) {
	t.Helper()
	ws, err := widgets.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	e.widgets = ws
}

func (e *instEnv) newInstaller(t *testing.T) {
	e.inst = NewInstaller(InstallerDeps{
		DB: e.db, Sources: e.src, Plugins: e.host,
		PluginOps:     plugins.ExecInstaller{MarketDir: e.market, StagingDir: e.staging, DataDir: e.dataDir},
		Widgets:       e.widgets,
		BuiltinWidget: func(typ string) bool { return typ == "switch" },
		Templates:     e.tmpl,
		StagingDir:    e.staging, DownloadDir: filepath.Join(filepath.Dir(e.staging), "downloads"),
		Audit: audit.New(e.db),
		Notify: func() {
			e.nmu.Lock()
			e.notified++
			e.nmu.Unlock()
		},
	})
	e.widgets.IsMarket = e.inst.IsMarketWidget
	t.Cleanup(e.inst.Close)
}

// pluginArtifact packs plugin "id" in version v; note varies the bytes.
func pluginArtifact(t *testing.T, id, v string, note ...string) []byte {
	t.Helper()
	return pluginArtifactWith(t, id, v, "", note...)
}

// pluginArtifactWith is pluginArtifact with further manifest lines.
func pluginArtifactWith(t *testing.T, id, v, extra string, note ...string) []byte {
	t.Helper()
	dir := filepath.Join(t.TempDir(), id)
	write(t, filepath.Join(dir, "plugin.yaml"), "id: "+id+"\nname: {de: Demo, en: Demo}\nversion: "+v+"\nprotocol: 1\nexecutable: run.sh\n"+extra, 0o644)
	write(t, filepath.Join(dir, "run.sh"), "#!/bin/sh\n# "+v+" "+strings.Join(note, " ")+"\n", 0o755)
	data, err := packPlugin(dir, filepath.Join(t.TempDir(), "out.tgz"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// widgetArtifact packs widget "weather" in version v.
func widgetArtifact(t *testing.T, v string) []byte {
	t.Helper()
	dir := widgetDir(t)
	raw, err := os.ReadFile(filepath.Join(dir, "widget.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "widget.yaml"), strings.Replace(string(raw), "version: 1.0.0", "version: "+v, 1), 0o644)
	data, err := packWidget(dir)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// release is one version of a package with its artifact bytes.
type release struct {
	version string
	data    []byte
}

// offer builds the index package typ/id with the releases (descending),
// serving each artifact from p.
func offer(p *publisher, typ, id string, rels ...release) Package {
	pk := Package{Type: typ, ID: id, Name: map[string]string{"de": id}}
	for _, r := range rels {
		path := "/" + typ + "/" + id + "-" + r.version
		p.serve(path, r.data)
		pk.Versions = append(pk.Versions, Version{Version: r.version, Released: "2026-11-20",
			Artifacts: []Artifact{{Platform: "any", URL: p.srv.URL + path, SHA256: sumHex(r.data), Size: int64(len(r.data))}}})
	}
	return pk
}

// wait runs a job to its end and returns it.
func (e *instEnv) wait(t *testing.T, jobID string, err error) Job {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	e.inst.wg.Wait()
	j, ok := e.inst.Job(jobID)
	if !ok || !j.Done {
		t.Fatalf("job %+v %v", j, ok)
	}
	return j
}

func (e *instEnv) mustSucceed(t *testing.T, jobID string, err error) {
	t.Helper()
	if j := e.wait(t, jobID, err); j.Step != StepDone || j.Error != "" {
		t.Fatalf("job failed: %+v", j)
	}
}

func (e *instEnv) installedRow(t *testing.T, typ, id string) Installed {
	t.Helper()
	in, err := e.src.GetInstalled(context.Background(), typ, id)
	if err != nil {
		t.Fatalf("installed %s/%s: %v", typ, id, err)
	}
	return in
}

func manifestVersion(t *testing.T, dir string) string {
	t.Helper()
	m, err := plugins.LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m.Version
}

func emptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%s not empty: %v", dir, entries)
	}
}

func TestInstallPluginEndToEnd(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	art := pluginArtifact(t, "demo", "1.0.0")
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", art})))
	src := e.add(t, p, "")

	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)

	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.0.0" {
		t.Fatalf("installed version %s", v)
	}
	emptyDir(t, e.staging)
	emptyDir(t, e.inst.d.DownloadDir)
	if got := e.host.callList(); got != "stopped:demo,rescan:demo" {
		t.Fatalf("host calls %s", got)
	}
	// A first install leaves the plugin disabled.
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 0`); n != 1 {
		t.Fatalf("plugins row disabled: %d", n)
	}
	in := e.installedRow(t, TypePlugin, "demo")
	if in.State != StateInstalled || in.Version != "1.0.0" || in.PreviousVersion != "" || in.SHA256 != sumHex(art) || in.SourceID != src.ID {
		t.Fatalf("row %+v", in)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM audit_log WHERE action = 'market.install' AND target_id = 'demo'`); n != 1 {
		t.Fatalf("audit entries %d", n)
	}
	if e.notified == 0 {
		t.Fatal("not notified")
	}
	if _, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", ""); !errors.Is(err, ErrInstalled) {
		t.Fatalf("second install: %v", err)
	}
}

func TestInstallRejectsHashMismatch(t *testing.T) {
	e := newInstEnv(t)
	p := newPublisher(t)
	art := pluginArtifact(t, "demo", "1.0.0")
	pk := offer(p, TypePlugin, "demo", release{"1.0.0", art})
	tampered := append([]byte{}, art...)
	tampered[len(tampered)-1] ^= 0xff
	p.serve("/plugin/demo-1.0.0", tampered) // same size, other bytes
	p.publish(indexOf(1, pk))
	src := e.add(t, p, "")

	jobID, err := e.inst.Install(context.Background(), admin, src.ID, TypePlugin, "demo", "1.0.0")
	j := e.wait(t, jobID, err)
	if j.Step != StepFailed || !strings.Contains(j.Error, "Prüfsumme") {
		t.Fatalf("job %+v", j)
	}
	emptyDir(t, e.market)
	emptyDir(t, e.staging)
	emptyDir(t, e.inst.d.DownloadDir)
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_installed`); n != 0 {
		t.Fatalf("rows %d", n)
	}
	if e.host.callList() != "" {
		t.Fatalf("host touched: %s", e.host.callList())
	}
}

func TestInstallRefusesBundledID(t *testing.T) {
	e := newInstEnv(t)
	e.host.bundled["demo"] = true
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	if _, err := e.inst.Install(context.Background(), admin, src.ID, TypePlugin, "demo", ""); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("got %v", err)
	}
	// The slot is free again.
	if _, err := e.inst.Install(context.Background(), admin, src.ID, TypePlugin, "nope", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestInstallRefusesUploadedWidgetID(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	up := widgetArtifact(t, "0.9.0")
	if _, err := e.widgets.Install(ctx, bytes.NewReader(up), int64(len(up)), "admin"); err != nil {
		t.Fatal(err)
	}
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypeWidget, "weather", release{"1.0.0", widgetArtifact(t, "1.0.0")}),
		offer(p, TypeWidget, "switch", release{"1.0.0", widgetArtifact(t, "1.0.0")})))
	src := e.add(t, p, "")
	if _, err := e.inst.Install(ctx, admin, src.ID, TypeWidget, "weather", ""); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("uploaded id: %v", err)
	}
	if _, err := e.inst.Install(ctx, admin, src.ID, TypeWidget, "switch", ""); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("built-in id: %v", err)
	}
}

func TestUpdateOnlyFromOwningSource(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	a := newPublisher(t)
	a.publish(indexOf(1, offer(a, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	srcA := e.add(t, a, "A")
	b := newPublisher(t)
	b.publish(indexOf(1, offer(b, TypePlugin, "demo", release{"2.0.0", pluginArtifact(t, "demo", "2.0.0")})))
	srcB := e.add(t, b, "B")

	jobID, err := e.inst.Install(ctx, admin, srcA.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	if _, err := e.inst.Install(ctx, admin, srcB.ID, TypePlugin, "demo", ""); !errors.Is(err, ErrWrongSource) {
		t.Fatalf("install from other source: %v", err)
	}
	if _, err := e.inst.Update(ctx, admin, TypePlugin, "demo", ""); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("update without newer version in own source: %v", err)
	}
	if _, err := e.inst.Update(ctx, admin, TypePlugin, "demo", "2.0.0"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update to other source's version: %v", err)
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.0.0" {
		t.Fatalf("version changed to %s", v)
	}

	// The owning source publishes 1.1.0 and an incompatible 1.2.0.
	pk := offer(a, TypePlugin, "demo", release{"1.1.0", pluginArtifact(t, "demo", "1.1.0")}, release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})
	pk.Versions = append([]Version{{Version: "1.2.0", Released: "2026-11-21", MinPlatform: "99.0.0",
		Artifacts: pk.Versions[0].Artifacts}}, pk.Versions...)
	a.publish(indexOf(2, pk))
	if err := e.src.Refresh(ctx, srcA.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.inst.Update(ctx, admin, TypePlugin, "demo", "1.2.0"); !errors.Is(err, ErrIncompatible) {
		t.Fatalf("incompatible: %v", err)
	}
	jobID, err = e.inst.Update(ctx, admin, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	in := e.installedRow(t, TypePlugin, "demo")
	if in.Version != "1.1.0" || in.PreviousVersion != "1.0.0" || in.SourceID != srcA.ID {
		t.Fatalf("row %+v", in)
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.1.0" {
		t.Fatalf("version %s", v)
	}
}

func TestRollbackRestoresPrevious(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.1.0", pluginArtifact(t, "demo", "1.1.0")},
		release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "1.0.0")
	e.mustSucceed(t, jobID, err)
	if _, err := e.inst.Rollback(ctx, admin, TypePlugin, "demo"); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("rollback without previous: %v", err)
	}
	// The admin enables and configures it.
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 1, config_json = '{"host":"a"}', secret_fields = '{"/pw":"sealed"}' WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	jobID, err = e.inst.Update(ctx, admin, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	jobID, err = e.inst.Rollback(ctx, admin, TypePlugin, "demo")
	e.mustSucceed(t, jobID, err)

	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.0.0" {
		t.Fatalf("version after rollback %s", v)
	}
	in := e.installedRow(t, TypePlugin, "demo")
	if in.Version != "1.0.0" || in.PreviousVersion != "1.1.0" || in.SHA256 != sumHex(pluginArtifact(t, "demo", "1.0.0")) {
		t.Fatalf("row %+v", in)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 1
		AND config_json = '{"host":"a"}' AND secret_fields = '{"/pw":"sealed"}'`); n != 1 {
		t.Fatal("config or enabled flag changed")
	}
	if got := e.host.callList(); got != strings.Repeat("stopped:demo,rescan:demo,", 2)+"stopped:demo,rescan:demo" {
		t.Fatalf("host calls %s", got)
	}
	// Once more: back to 1.1.0.
	jobID, err = e.inst.Rollback(ctx, admin, TypePlugin, "demo")
	e.mustSucceed(t, jobID, err)
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.1.0" {
		t.Fatalf("version after second rollback %s", v)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM audit_log WHERE action = 'market.rollback'`); n != 2 {
		t.Fatalf("audit %d", n)
	}
}

func TestRemoveKeepsDataUnlessPurge(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	install := func() {
		t.Helper()
		jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
		e.mustSucceed(t, jobID, err)
	}
	install()
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 1, config_json = '{"host":"a"}' WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.dataDir, "demo", "state.json"), "{}", 0o600)

	jobID, err := e.inst.Remove(ctx, admin, TypePlugin, "demo", false)
	e.mustSucceed(t, jobID, err)
	emptyDir(t, e.market)
	if _, err := os.Stat(filepath.Join(e.dataDir, "demo", "state.json")); err != nil {
		t.Fatalf("data removed: %v", err)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 0 AND config_json = '{"host":"a"}'`); n != 1 {
		t.Fatal("config not kept disabled")
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_installed`); n != 0 {
		t.Fatalf("rows %d", n)
	}
	if _, err := e.inst.Remove(ctx, admin, TypePlugin, "demo", false); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("second remove: %v", err)
	}

	// Reinstalled it starts disabled with the kept configuration.
	install()
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 0 AND config_json = '{"host":"a"}'`); n != 1 {
		t.Fatal("reinstall not disabled")
	}
	jobID, err = e.inst.Remove(ctx, admin, TypePlugin, "demo", true)
	e.mustSucceed(t, jobID, err)
	if _, err := os.Stat(filepath.Join(e.dataDir, "demo")); !os.IsNotExist(err) {
		t.Fatalf("data kept: %v", err)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo'`); n != 0 {
		t.Fatal("plugins row kept")
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM audit_log WHERE action = 'market.remove'`); n != 2 {
		t.Fatalf("audit %d", n)
	}
}

func TestOneJobAtATime(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")}),
		offer(p, TypeWidget, "weather", release{"1.0.0", widgetArtifact(t, "1.0.0")})))
	src := e.add(t, p, "")
	gate := make(chan struct{})
	e.host.gate = gate

	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	if j, ok := e.inst.Job(jobID); !ok || j.Done || j.Type != TypePlugin || j.PackageID != "demo" {
		t.Fatalf("running job %+v %v", j, ok)
	}
	if _, err := e.inst.Install(ctx, admin, src.ID, TypeWidget, "weather", ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("second job: %v", err)
	}
	if err := e.inst.Restore(ctx); !errors.Is(err, ErrBusy) {
		t.Fatalf("restore while busy: %v", err)
	}
	close(gate)
	e.mustSucceed(t, jobID, nil)
	jobID, err = e.inst.Install(ctx, admin, src.ID, TypeWidget, "weather", "")
	e.mustSucceed(t, jobID, err)
	if _, ok := e.inst.Job("unknown"); ok {
		t.Fatal("unknown job found")
	}

	// Finished jobs are dropped after an hour.
	e.inst.now = func() time.Time { return time.Now().Add(jobRetention + time.Minute) }
	if _, ok := e.inst.Job(jobID); ok {
		t.Fatal("old job kept")
	}
}

func TestRestoreReinstallsMissing(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.1.0", pluginArtifact(t, "demo", "1.1.0")},
		release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")}),
		offer(p, TypeWidget, "weather", release{"1.0.0", widgetArtifact(t, "1.0.0")})))
	src := e.add(t, p, "")
	for _, c := range [][3]string{{TypePlugin, "demo", "1.0.0"}, {TypePlugin, "demo", "1.1.0"}, {TypeWidget, "weather", "1.0.0"}} {
		var jobID string
		var err error
		if c[1] == "demo" && c[2] == "1.1.0" {
			jobID, err = e.inst.Update(ctx, admin, c[0], c[1], c[2])
		} else {
			jobID, err = e.inst.Install(ctx, admin, src.ID, c[0], c[1], c[2])
		}
		e.mustSucceed(t, jobID, err)
	}
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 1, config_json = '{"host":"a"}' WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	// Restore with nothing missing changes nothing.
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM audit_log WHERE action = 'market.reinstall'`); n != 0 {
		t.Fatalf("reinstalled present packages: %d", n)
	}

	// The database comes back from a backup on an empty disk.
	if err := os.RemoveAll(e.market); err != nil {
		t.Fatal(err)
	}
	e.newWidgetStore(t, filepath.Join(t.TempDir(), "widgets"))
	e.newInstaller(t)
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.1.0" {
		t.Fatalf("plugin version %s", v)
	}
	if _, ok := e.widgets.Lookup("x-weather"); !ok {
		t.Fatal("widget not reinstalled")
	}
	plugin := e.installedRow(t, TypePlugin, "demo")
	if plugin.State != StateInstalled || plugin.Version != "1.1.0" || plugin.PreviousVersion != "" {
		t.Fatalf("plugin row %+v", plugin)
	}
	// The restored configuration stays, enabled.
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 1 AND config_json = '{"host":"a"}'`); n != 1 {
		t.Fatal("restored plugin config changed")
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM audit_log WHERE action = 'market.reinstall' AND actor_kind = 'system'`); n != 2 {
		t.Fatalf("audit %d", n)
	}
	emptyDir(t, e.staging)
}

func TestRestoreVersionGone(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)

	p.publish(indexOf(2, offer(p, TypePlugin, "demo", release{"2.0.0", pluginArtifact(t, "demo", "2.0.0")})))
	if err := e.src.Refresh(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(e.market); err != nil {
		t.Fatal(err)
	}
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	in := e.installedRow(t, TypePlugin, "demo")
	if in.State != StateFailed || in.Error != ErrorVersionGone || in.Version != "1.0.0" {
		t.Fatalf("row %+v", in)
	}
	if _, err := os.Stat(filepath.Join(e.market, "demo")); !os.IsNotExist(err) {
		t.Fatalf("installed anyway: %v", err)
	}
	// Updating repairs it, keeping the restored configuration's flag.
	jobID, err = e.inst.Update(ctx, admin, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	if in := e.installedRow(t, TypePlugin, "demo"); in.State != StateInstalled || in.Version != "2.0.0" || in.Error != "" || in.PreviousVersion != "" {
		t.Fatalf("row after update %+v", in)
	}
}

func TestWidgetInstallAndRollback(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypeWidget, "weather", release{"1.1.0", widgetArtifact(t, "1.1.0")},
		release{"1.0.0", widgetArtifact(t, "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypeWidget, "weather", "1.0.0")
	e.mustSucceed(t, jobID, err)
	// An upload cannot replace a market widget.
	up := widgetArtifact(t, "1.0.5")
	if _, err := e.widgets.Install(ctx, bytes.NewReader(up), int64(len(up)), "admin"); !errors.Is(err, widgets.ErrInvalidPackage) {
		t.Fatalf("upload over market widget: %v", err)
	}
	jobID, err = e.inst.Update(ctx, admin, TypeWidget, "weather", "")
	e.mustSucceed(t, jobID, err)
	if l, _ := e.widgets.List(ctx); len(l) != 1 || l[0].Version != "1.1.0" {
		t.Fatalf("after update %+v", l)
	}
	jobID, err = e.inst.Rollback(ctx, admin, TypeWidget, "weather")
	e.mustSucceed(t, jobID, err)
	if l, _ := e.widgets.List(ctx); len(l) != 1 || l[0].Version != "1.0.0" {
		t.Fatalf("after rollback %+v", l)
	}
	in := e.installedRow(t, TypeWidget, "weather")
	if in.Version != "1.0.0" || in.PreviousVersion != "1.1.0" {
		t.Fatalf("row %+v", in)
	}
	jobID, err = e.inst.Remove(ctx, admin, TypeWidget, "weather", false)
	e.mustSucceed(t, jobID, err)
	if _, ok := e.widgets.Lookup("x-weather"); ok {
		t.Fatal("widget not removed")
	}
}

func TestInstallTemplate(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	good := offer(p, TypeTemplate, "wohnzimmer", release{"1.1.0", []byte(templateJSON("wohnzimmer", "x-weather"))},
		release{"1.0.0", []byte(templateJSON("wohnzimmer", "x-weather"))})
	good.Requires = []Ref{{Type: TypeWidget, ID: "weather"}}
	undeclared := offer(p, TypeTemplate, "flur", release{"1.0.0", []byte(templateJSON("flur", "x-weather"))})
	mismatch := offer(p, TypeTemplate, "kueche", release{"1.0.0", []byte(templateJSON("bad", "clock"))})
	builtin := offer(p, TypeTemplate, dashboards.TemplateLighting, release{"1.0.0", []byte(templateJSON(dashboards.TemplateLighting, "clock"))})
	p.publish(indexOf(1, good, undeclared, mismatch, builtin))
	src := e.add(t, p, "")

	jobID, err := e.inst.Install(ctx, admin, src.ID, TypeTemplate, "wohnzimmer", "1.0.0")
	e.mustSucceed(t, jobID, err)
	if !e.tmpl.Has("wohnzimmer") {
		t.Fatal("template file missing")
	}
	if in := e.installedRow(t, TypeTemplate, "wohnzimmer"); in.State != StateInstalled || in.SHA256 != good.Versions[1].Artifacts[0].SHA256 {
		t.Fatalf("row %+v", in)
	}
	// An undeclared foreign widget type and a wrong template id fail; nothing stays.
	for _, id := range []string{"flur", "kueche"} {
		jobID, err := e.inst.Install(ctx, admin, src.ID, TypeTemplate, id, "")
		if j := e.wait(t, jobID, err); j.Step != StepFailed || !strings.Contains(j.Error, "Vorlage") {
			t.Fatalf("%s: %+v", id, j)
		}
		if e.tmpl.Has(id) {
			t.Fatalf("%s stored", id)
		}
		if _, err := e.src.GetInstalled(ctx, TypeTemplate, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s row: %v", id, err)
		}
	}
	if _, err := e.inst.Install(ctx, admin, src.ID, TypeTemplate, dashboards.TemplateLighting, ""); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("built-in id: %v", err)
	}
	// Update keeps no previous version: there is no rollback for templates.
	jobID, err = e.inst.Update(ctx, admin, TypeTemplate, "wohnzimmer", "")
	e.mustSucceed(t, jobID, err)
	if in := e.installedRow(t, TypeTemplate, "wohnzimmer"); in.Version != "1.1.0" || in.PreviousVersion != "" {
		t.Fatalf("after update %+v", in)
	}
	if _, err := e.inst.Rollback(ctx, admin, TypeTemplate, "wohnzimmer"); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("rollback: %v", err)
	}
	// A missing file is reinstalled by Restore.
	if err := os.Remove(filepath.Join(e.tmpl.Dir, "wohnzimmer.json")); err != nil {
		t.Fatal(err)
	}
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if !e.tmpl.Has("wohnzimmer") {
		t.Fatal("template not restored")
	}
	jobID, err = e.inst.Remove(ctx, admin, TypeTemplate, "wohnzimmer", false)
	e.mustSucceed(t, jobID, err)
	if e.tmpl.Has("wohnzimmer") {
		t.Fatal("template file not removed")
	}
	if _, err := e.src.GetInstalled(ctx, TypeTemplate, "wohnzimmer"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("row after remove: %v", err)
	}
}

func TestCrashingAfterUpdate(t *testing.T) {
	e := newInstEnv(t)
	e.host.crashes = 2
	if e.inst.Crashing("demo") {
		t.Fatal("2 crashes reported")
	}
	e.host.crashes = 3
	if !e.inst.Crashing("demo") {
		t.Fatal("3 crashes not reported")
	}
}

func TestUpdateNeverDowngradesWithoutVersion(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	v100 := pluginArtifact(t, "demo", "1.0.0")
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.1.0", pluginArtifact(t, "demo", "1.1.0")}, release{"1.0.0", v100})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)

	// The source drops the installed version: its newest is older now.
	p.publish(indexOf(2, offer(p, TypePlugin, "demo", release{"1.0.0", v100})))
	if err := e.src.Refresh(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.inst.Update(ctx, admin, TypePlugin, "demo", ""); !errors.Is(err, ErrUpToDate) {
		t.Fatalf("update without version: %v", err)
	}
	if in := e.installedRow(t, TypePlugin, "demo"); in.Version != "1.1.0" {
		t.Fatalf("row %+v", in)
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.1.0" {
		t.Fatalf("version %s", v)
	}
	// Asked for explicitly, the older version is installed.
	jobID, err = e.inst.Update(ctx, admin, TypePlugin, "demo", "1.0.0")
	e.mustSucceed(t, jobID, err)
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.0.0" {
		t.Fatalf("explicit downgrade: %s", v)
	}
}

func TestCloseRefusesNewJobs(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	gate, entered := make(chan struct{}), make(chan struct{}, 1)
	e.host.gate, e.host.entered = gate, entered
	defer close(gate)
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	<-entered // the job waits for the plugin to stop
	// Close cancels the running job and waits for it to end.
	e.inst.Close()
	if j, _ := e.inst.Job(jobID); !j.Done || j.Step != StepFailed || !strings.Contains(j.Error, "context canceled") {
		t.Fatalf("job %+v", j)
	}
	// A failed first install leaves nothing behind.
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_installed`); n != 0 {
		t.Fatalf("rows %d", n)
	}
	emptyDir(t, e.market)
	emptyDir(t, e.staging)
	if _, err := e.inst.Remove(ctx, admin, TypePlugin, "demo", false); !errors.Is(err, ErrClosed) {
		t.Fatalf("job after Close: %v", err)
	}
	if err := e.inst.Restore(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("restore after Close: %v", err)
	}
}

// purgeFails is ExecInstaller with a failing Purge.
type purgeFails struct{ plugins.ExecInstaller }

func (purgeFails) Purge(context.Context, string) error { return errors.New("purge kaputt") }

func TestRemoveIncompleteNotReinstalled(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	ops := e.inst.d.PluginOps.(plugins.ExecInstaller)
	e.inst.d.PluginOps = purgeFails{ops}

	jobID, err = e.inst.Remove(ctx, admin, TypePlugin, "demo", true)
	if j := e.wait(t, jobID, err); j.Step != StepFailed {
		t.Fatalf("job %+v", j)
	}
	if in := e.installedRow(t, TypePlugin, "demo"); in.State != StateFailed || in.Error != ErrorRemoveIncomplete {
		t.Fatalf("row %+v", in)
	}
	emptyDir(t, e.market)
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	emptyDir(t, e.market) // not reinstalled

	e.inst.d.PluginOps = ops
	jobID, err = e.inst.Remove(ctx, admin, TypePlugin, "demo", true)
	e.mustSucceed(t, jobID, err)
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_installed`); n != 0 {
		t.Fatalf("rows %d", n)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo'`); n != 0 {
		t.Fatal("plugins row kept")
	}
}

func TestRestoreRefusesDisabledSource(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	off := false
	if err := e.src.Update(ctx, src.ID, Patch{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(e.market); err != nil {
		t.Fatal(err)
	}
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if in := e.installedRow(t, TypePlugin, "demo"); in.State != StateFailed || in.Error != ErrorSourceDisabled {
		t.Fatalf("row %+v", in)
	}
	emptyDir(t, e.market)
}

func TestRestoreRefusesChangedArtifact(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)

	// The source now serves other (validly signed) bytes for 1.0.0.
	p.publish(indexOf(2, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0", "swapped")})))
	if err := e.src.Refresh(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(e.market); err != nil {
		t.Fatal(err)
	}
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if in := e.installedRow(t, TypePlugin, "demo"); in.State != StateFailed || in.Error != ErrorArtifactChanged {
		t.Fatalf("row %+v", in)
	}
	emptyDir(t, e.market)
	if n := count(t, e.db, `SELECT COUNT(*) FROM audit_log WHERE action = 'market.reinstall'`); n != 0 {
		t.Fatalf("audit %d", n)
	}
}

// closeReturns runs Close and reports on the channel when it returned.
func closeReturns(e *instEnv) <-chan struct{} {
	done := make(chan struct{})
	go func() { e.inst.Close(); close(done) }()
	return done
}

func assertBlocked(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
		t.Fatal("Close returned while the slot was held")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestCloseWaitsForJobBeingValidated(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	reached, proceed := make(chan struct{}), make(chan struct{})
	e.inst.afterAcquire = func() { close(reached); <-proceed }
	type result struct {
		id  string
		err error
	}
	res := make(chan result, 1)
	go func() {
		id, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
		res <- result{id, err}
	}()
	<-reached
	done := closeReturns(e)
	assertBlocked(t, done)
	close(proceed)
	<-done
	r := <-res
	if r.err != nil {
		t.Fatal(r.err)
	}
	// Close returned only after the job, started already cancelled, had
	// failed and cleaned up.
	if j, ok := e.inst.Job(r.id); !ok || !j.Done || j.Step != StepFailed {
		t.Fatalf("job %+v %v", j, ok)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_installed`); n != 0 {
		t.Fatalf("rows %d", n)
	}
	emptyDir(t, e.market)
}

func TestCloseWaitIsBounded(t *testing.T) {
	e := newInstEnv(t)
	e.inst.closeWait = 50 * time.Millisecond
	if err := e.inst.acquire(); err != nil { // a holder that ignores cancellation
		t.Fatal(err)
	}
	defer e.inst.release()
	start := time.Now()
	e.inst.Close()
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Close waited %v", d)
	}
}

func TestCloseWaitsForRestore(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	if err := os.RemoveAll(e.market); err != nil {
		t.Fatal(err)
	}
	gate, entered := make(chan struct{}), make(chan struct{})
	e.host.mu.Lock()
	e.host.gate, e.host.entered = gate, entered
	e.host.mu.Unlock()
	restored := make(chan error, 1)
	go func() { restored <- e.inst.Restore(ctx) }()
	<-entered // Restore is reinstalling
	defer close(gate)
	// Close interrupts Restore and waits for it to give the slot back.
	e.inst.Close()
	if err := <-restored; err != nil {
		t.Fatal(err)
	}
	// Interrupted, not failed: the next start tries again.
	if in := e.installedRow(t, TypePlugin, "demo"); in.State != StateInstalled || in.Error != "" {
		t.Fatalf("row %+v", in)
	}
}
