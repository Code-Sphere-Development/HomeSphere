package market

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"smarthome/internal/plugins"
)

// archiveJob serves data as the downloaded archive.
func archiveJob(data []byte) ArchiveJob {
	return ArchiveJob{Fetch: func(_ context.Context, w io.Writer) error {
		_, err := io.Copy(w, bytes.NewReader(data))
		return err
	}}
}

func (e *instEnv) putGitHubRow(t *testing.T, id string) {
	t.Helper()
	if _, err := e.db.Exec(`INSERT INTO plugin_github (plugin_id, repo, tag, version, sha256, installed_at)
		VALUES (?, 'acme/x', 'v1', '1.0.0', 'ab', '2026-01-01T00:00:00Z')`, id); err != nil {
		t.Fatal(err)
	}
}

func TestInstallArchiveFreshIsDisabledUpdateKeepsEnabled(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	m, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.0.0")))
	if err != nil || m.ID != "demo" || m.Version != "1.0.0" {
		t.Fatalf("install: %+v %v", m, err)
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.0.0" {
		t.Fatalf("files: %s", v)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 0`); n != 1 {
		t.Fatal("fresh install is not disabled")
	}
	if !e.inst.PluginPresent("demo") {
		t.Fatal("not present")
	}
	if got := e.host.callList(); got != "stopped:demo,rescan:demo" {
		t.Fatalf("host calls: %s", got)
	}
	// The admin enables it and configures it; an update keeps both.
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 1, config_json = '{"host":"a"}' WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.1.0"))); err != nil {
		t.Fatal(err)
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.1.0" {
		t.Fatalf("update: %s", v)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 1 AND config_json = '{"host":"a"}'`); n != 1 {
		t.Fatal("update lost enabled flag or configuration")
	}
	// Staging and downloads are empty afterwards.
	for _, dir := range []string{e.staging, filepath.Join(filepath.Dir(e.staging), "downloads")} {
		if ents, _ := os.ReadDir(dir); len(ents) != 0 {
			t.Fatalf("%s not empty: %v", dir, ents)
		}
	}
}

func TestInstallArchiveRefusals(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "fromshop", release{"1.0.0", pluginArtifact(t, "fromshop", "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "fromshop", "")
	e.mustSucceed(t, jobID, err)
	e.host.bundled["builtin"] = true

	// ID collisions: market plugin, bundled/manual plugin.
	for _, id := range []string{"fromshop", "builtin"} {
		if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, id, "2.0.0"))); !errors.Is(err, ErrIDTaken) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if v := manifestVersion(t, filepath.Join(e.market, "fromshop")); v != "1.0.0" {
		t.Errorf("market plugin overwritten: %s", v)
	}
	// Wrong ID on update.
	job := archiveJob(pluginArtifact(t, "other", "1.0.0"))
	job.WantID = "demo"
	if _, err := e.inst.InstallArchive(ctx, job); !errors.Is(err, ErrArtifact) {
		t.Errorf("want id: %v", err)
	}
	// Claim can refuse.
	job = archiveJob(pluginArtifact(t, "demo", "1.0.0"))
	job.Claim = func(context.Context, plugins.Manifest) error { return ErrIDTaken }
	if _, err := e.inst.InstallArchive(ctx, job); !errors.Is(err, ErrIDTaken) || e.inst.PluginPresent("demo") {
		t.Errorf("claim: %v", err)
	}
	// Not an archive; a failing download; topic conflict.
	if _, err := e.inst.InstallArchive(ctx, archiveJob([]byte("nope"))); !errors.Is(err, ErrArtifact) {
		t.Errorf("garbage: %v", err)
	}
	want := errors.New("boom")
	if _, err := e.inst.InstallArchive(ctx, ArchiveJob{Fetch: func(context.Context, io.Writer) error { return want }}); !errors.Is(err, want) {
		t.Errorf("fetch error: %v", err)
	}
	e.host.topics = map[string]string{"x/y": "someone"}
	extra := "needs: [mqtt]\nmqtt_topics: [x/y]\n"
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifactWith(t, "demo", "1.0.0", extra))); !errors.Is(err, ErrTopicConflict) {
		t.Errorf("topics: %v", err)
	}
	if ents, _ := os.ReadDir(e.staging); len(ents) != 0 {
		t.Errorf("staging not empty: %v", ents)
	}
}

func TestInstallArchiveBusy(t *testing.T) {
	e := newInstEnv(t)
	e.host.gate = make(chan struct{})
	e.host.entered = make(chan struct{}, 1)
	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		_, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.0.0")))
		done <- err
	}()
	<-e.host.entered
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.0.0"))); !errors.Is(err, ErrBusy) {
		t.Fatalf("second install: %v", err)
	}
	close(e.host.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestMarketRefusesGitHubPlugin(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.0.0"))); err != nil {
		t.Fatal(err)
	}
	e.putGitHubRow(t, "demo")
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.1.0", pluginArtifact(t, "demo", "1.1.0")})))
	src := e.add(t, p, "")
	if _, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", ""); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("market install over a GitHub plugin: %v", err)
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.0.0" {
		t.Fatalf("files changed: %s", v)
	}
}

func TestRemovePlugin(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.0.0"))); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 1, config_json = '{"host":"a"}' WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	forgotten := false
	if err := e.inst.RemovePlugin(ctx, "demo", func(context.Context) error { forgotten = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if !forgotten || e.inst.PluginPresent("demo") {
		t.Fatal("not removed")
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 0 AND config_json = '{"host":"a"}'`); n != 1 {
		t.Fatal("configuration not kept disabled")
	}
	e.host.bundled["builtin"] = true
	if err := e.inst.RemovePlugin(ctx, "builtin", nil); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("bundled plugin removed: %v", err)
	}
}

// TestRestoreLeavesGitHubPlugins: plugins from GitHub have no
// market_installed row; Restore touches neither them nor their files, and
// a market row whose ID belongs to GitHub now is failed with ErrorIDTaken.
func TestRestoreLeavesGitHubPlugins(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "ghplug", "1.0.0"))); err != nil {
		t.Fatal(err)
	}
	e.putGitHubRow(t, "ghplug")
	e.host.calls = nil
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if !e.inst.PluginPresent("ghplug") || e.host.callList() != "" {
		t.Fatalf("GitHub plugin touched: %s", e.host.callList())
	}
	data, _ := os.ReadFile(filepath.Join(e.market, "ghplug", "plugin.yaml"))
	if !strings.Contains(string(data), "ghplug") {
		t.Fatal("files gone")
	}
	// A stale market row of the same ID.
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "ghplug", release{"1.0.0", pluginArtifact(t, "ghplug", "1.0.0")})))
	src := e.add(t, p, "")
	if err := e.inst.saveInstalled(ctx, Installed{Type: TypePlugin, PackageID: "ghplug", SourceID: src.ID, Version: "1.0.0", State: StateInstalled}); err != nil {
		t.Fatal(err)
	}
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if in := e.installedRow(t, TypePlugin, "ghplug"); in.State != StateFailed || in.Error != ErrorIDTaken {
		t.Fatalf("row %+v", in)
	}
}
