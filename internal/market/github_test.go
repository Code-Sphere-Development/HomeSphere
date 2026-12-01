package market

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

// TestGitHubOwnershipBeatsStaleMarketRow: a market_installed row (any
// state) and a plugin_github row for one ID: the market neither installs,
// updates nor rolls back (the files are GitHub's); removing drops the row
// only. GitHub in turn refuses an ID with a market row.
func TestGitHubOwnershipBeatsStaleMarketRow(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo",
		release{"1.1.0", pluginArtifact(t, "demo", "1.1.0")}, release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "2.0.0"))); err != nil {
		t.Fatal(err)
	}
	e.putGitHubRow(t, "demo")
	for _, state := range []string{StateInstalled, StateFailed, StateRemoving} {
		if err := e.inst.saveInstalled(ctx, Installed{Type: TypePlugin, PackageID: "demo", SourceID: src.ID, Version: "1.0.0",
			PreviousVersion: "0.9.0", State: state}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", ""); !errors.Is(err, ErrIDTaken) {
			t.Errorf("%s install: %v", state, err)
		}
		if _, err := e.inst.Update(ctx, admin, TypePlugin, "demo", ""); !errors.Is(err, ErrIDTaken) {
			t.Errorf("%s update: %v", state, err)
		}
		if _, err := e.inst.Rollback(ctx, admin, TypePlugin, "demo"); !errors.Is(err, ErrIDTaken) {
			t.Errorf("%s rollback: %v", state, err)
		}
		if _, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, "demo", ""); !errors.Is(err, ErrIDTaken) {
			t.Errorf("%s prepare: %v", state, err)
		}
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "2.0.0" {
		t.Fatalf("GitHub files changed: %s", v)
	}
	// GitHub install over a market-owned ID (row in any state) is refused.
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "3.0.0"))); !errors.Is(err, ErrIDTaken) {
		t.Errorf("github over market row: %v", err)
	}
	// Remove drops the stale row, keeps the files.
	jobID, err := e.inst.Remove(ctx, admin, TypePlugin, "demo", false)
	e.mustSucceed(t, jobID, err)
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_installed WHERE package_id = 'demo'`); n != 0 {
		t.Fatal("row kept")
	}
	if !e.inst.PluginPresent("demo") {
		t.Fatal("GitHub files removed by the market")
	}
}

// TestInstallArchiveCommitFailureUndoes: if the record cannot be saved the
// files are put back, so no plugin stays installed without its record.
func TestInstallArchiveCommitFailureUndoes(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	boom := errors.New("database is locked")
	failing := func(data []byte) ArchiveJob {
		j := archiveJob(data)
		j.Commit = func(context.Context, plugins.Manifest) error { return boom }
		return j
	}
	// First install: uninstalled again.
	if _, err := e.inst.InstallArchive(ctx, failing(pluginArtifact(t, "demo", "1.0.0"))); !errors.Is(err, boom) {
		t.Fatalf("fresh: %v", err)
	}
	if e.inst.PluginPresent("demo") {
		t.Fatal("files left without a record")
	}
	// Update: the previous version is back.
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.0.0"))); err != nil {
		t.Fatal(err)
	}
	if _, err := e.inst.InstallArchive(ctx, failing(pluginArtifact(t, "demo", "1.1.0"))); !errors.Is(err, boom) {
		t.Fatalf("update: %v", err)
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.0.0" {
		t.Fatalf("version after a failed record: %s", v)
	}
	// And the slot is free again.
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.2.0"))); err != nil {
		t.Fatalf("after undo: %v", err)
	}
}

// TestInstallArchiveMissingFilesComeBackDisabled: a plugin whose files are
// missing (lost after a restore) comes back disabled with its stored
// configuration, as in the marketplace restore; an update in place keeps the
// enabled flag.
func TestInstallArchiveMissingFilesComeBackDisabled(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.0.0"))); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 1, config_json = '{"host":"a"}' WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	// In place: stays enabled.
	job := archiveJob(pluginArtifact(t, "demo", "1.1.0"))
	job.WantID = "demo"
	if _, err := e.inst.InstallArchive(ctx, job); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 1`); n != 1 {
		t.Fatal("update in place lost the enabled flag")
	}
	// Files gone: back disabled, configuration kept.
	if err := os.RemoveAll(filepath.Join(e.market, "demo")); err != nil {
		t.Fatal(err)
	}
	job = archiveJob(pluginArtifact(t, "demo", "1.1.0"))
	job.WantID = "demo"
	if _, err := e.inst.InstallArchive(ctx, job); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 0 AND config_json = '{"host":"a"}'`); n != 1 {
		t.Fatal("missing files: the plugin must come back disabled with its configuration")
	}
}

// opsStub wraps the real PluginOps: hooks run after the real operation,
// errors replace its result.
type opsStub struct {
	plugins.PluginInstaller
	afterUninstall func()
	uninstallErr   error
	rollbackErr    error
}

func (o *opsStub) Uninstall(ctx context.Context, id string) error {
	if o.uninstallErr != nil {
		return o.uninstallErr
	}
	err := o.PluginInstaller.Uninstall(ctx, id)
	if o.afterUninstall != nil {
		o.afterUninstall()
	}
	return err
}

func (o *opsStub) Rollback(ctx context.Context, id string) error {
	if o.rollbackErr != nil {
		return o.rollbackErr
	}
	return o.PluginInstaller.Rollback(ctx, id)
}

// TestInstallArchiveUndoRunsAfterCancel: the request ends while the record
// fails; the undo still puts the files back.
func TestInstallArchiveUndoRunsAfterCancel(t *testing.T) {
	e := newInstEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	j := archiveJob(pluginArtifact(t, "demo", "1.0.0"))
	j.Commit = func(context.Context, plugins.Manifest) error { cancel(); return errors.New("boom") }
	if _, err := e.inst.InstallArchive(ctx, j); err == nil {
		t.Fatal("no error")
	}
	if e.inst.PluginPresent("demo") {
		t.Fatal("files left after a cancelled request")
	}
}

// TestInstallArchiveUndoFailureFailsClosed: if the undo fails too, the
// plugin is stored disabled so the unrecorded tree cannot start.
func TestInstallArchiveUndoFailureFailsClosed(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	if _, err := e.inst.InstallArchive(ctx, archiveJob(pluginArtifact(t, "demo", "1.0.0"))); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 1 WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	e.inst.d.PluginOps = &opsStub{PluginInstaller: e.inst.d.PluginOps, rollbackErr: errors.New("rollback broken")}
	e.host.mu.Lock()
	before := len(e.host.calls)
	e.host.mu.Unlock()
	j := archiveJob(pluginArtifact(t, "demo", "1.1.0"))
	j.Commit = func(context.Context, plugins.Manifest) error { return errors.New("boom") }
	if _, err := e.inst.InstallArchive(ctx, j); err == nil {
		t.Fatal("no error")
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 0`); n != 1 {
		t.Fatal("the plugin stays enabled although its record is missing")
	}
	// Install and undo each stop and rescan; the undo's rescan ran while the
	// plugin was still enabled, so it is stopped a third time and rescanned
	// as disabled.
	e.host.mu.Lock()
	calls := append([]string(nil), e.host.calls[before:]...)
	e.host.mu.Unlock()
	want := []string{"stopped:demo", "rescan:demo", "stopped:demo", "rescan:demo", "stopped:demo", "rescan:demo"}
	if fmt.Sprint(calls) != fmt.Sprint(want) {
		t.Fatalf("host calls %v, want %v", calls, want)
	}
}

// TestRemovePluginFinishesAfterCancel: the context ends right after the
// uninstall; the disabled state and the record's removal still happen.
func TestRemovePluginFinishesAfterCancel(t *testing.T) {
	e := newInstEnv(t)
	if _, err := e.inst.InstallArchive(context.Background(), archiveJob(pluginArtifact(t, "demo", "1.0.0"))); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE plugins SET enabled = 1 WHERE id = 'demo'`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.inst.d.PluginOps = &opsStub{PluginInstaller: e.inst.d.PluginOps, afterUninstall: cancel}
	forgotten := false
	err := e.inst.RemovePlugin(ctx, "demo", func(ctx context.Context) error { forgotten = ctx.Err() == nil; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if !forgotten || e.inst.PluginPresent("demo") {
		t.Fatal("record not forgotten")
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM plugins WHERE id = 'demo' AND enabled = 0`); n != 1 {
		t.Fatal("plugin not stored disabled")
	}
}
