package market

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"smarthome/internal/plugins"
)

// TestRestoreFailsInterruptedJobs: rows a crash left installing or
// removing are failed with ErrorInterrupted; Restore leaves them alone
// then, and a new install of the same source may retry.
func TestRestoreFailsInterruptedJobs(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")}),
		offer(p, TypeWidget, "weather", release{"1.0.0", widgetArtifact(t, "1.0.0")})))
	src := e.add(t, p, "")
	for _, row := range []Installed{
		{Type: TypePlugin, PackageID: "demo", SourceID: src.ID, Version: "1.0.0", State: StateInstalling},
		{Type: TypeWidget, PackageID: "weather", SourceID: src.ID, Version: "1.0.0", State: StateRemoving},
	} {
		if err := e.inst.saveInstalled(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{TypePlugin, "demo"}, {TypeWidget, "weather"}} {
		if in := e.installedRow(t, c[0], c[1]); in.State != StateFailed || in.Error != ErrorInterrupted {
			t.Fatalf("%s row %+v", c[1], in)
		}
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM audit_log WHERE action = 'market.reinstall'`); n != 0 {
		t.Fatalf("reinstalled interrupted packages: %d", n)
	}
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
}

// TestRestoreLeavesShadowedPlugin: a market plugin whose ID now belongs
// to a bundled plugin is failed with ErrorIDTaken, not reinstalled on
// every start.
func TestRestoreLeavesShadowedPlugin(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	e.host.bundled["demo"] = true // the platform ships a plugin of this ID now
	e.host.calls = nil
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if in := e.installedRow(t, TypePlugin, "demo"); in.State != StateFailed || in.Error != ErrorIDTaken {
		t.Fatalf("row %+v", in)
	}
	if calls := e.host.callList(); calls != "" {
		t.Fatalf("host touched: %s", calls)
	}
}

// TestRollbackKeepsRecordedHash: rolling back to a version the source no
// longer lists records the hash it was installed with, so Restore still
// refuses other bytes under that version.
func TestRollbackKeepsRecordedHash(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	v1, v2 := pluginArtifact(t, "demo", "1.0.0"), pluginArtifact(t, "demo", "1.1.0")
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.1.0", v2}, release{"1.0.0", v1})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "1.0.0")
	e.mustSucceed(t, jobID, err)
	jobID, err = e.inst.Update(ctx, admin, TypePlugin, "demo", "1.1.0")
	e.mustSucceed(t, jobID, err)
	if in := e.installedRow(t, TypePlugin, "demo"); in.SHA256 != sumHex(v2) || in.PreviousSHA256 != sumHex(v1) {
		t.Fatalf("row after update %+v", in)
	}

	// The source drops 1.0.0; the rollback runs from the local copy.
	p.publish(indexOf(2, offer(p, TypePlugin, "demo", release{"1.1.0", v2})))
	if err := e.src.Refresh(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	jobID, err = e.inst.Rollback(ctx, admin, TypePlugin, "demo")
	e.mustSucceed(t, jobID, err)
	if in := e.installedRow(t, TypePlugin, "demo"); in.Version != "1.0.0" || in.SHA256 != sumHex(v1) || in.PreviousSHA256 != sumHex(v2) {
		t.Fatalf("row after rollback %+v", in)
	}

	// 1.0.0 comes back with other bytes; the disk is lost.
	p.publish(indexOf(3, offer(p, TypePlugin, "demo", release{"1.1.0", v2},
		release{"1.0.0", pluginArtifact(t, "demo", "1.0.0", "swapped")})))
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
		t.Fatalf("row after restore %+v", in)
	}
}

// failingOps fails Install with an error that names internal paths.
type failingOps struct{ plugins.PluginInstaller }

func (failingOps) Install(context.Context, string) error {
	return errors.New("launcher: copy of demo: open /var/lib/smarthome/core/market/staging/demo/x: permission denied")
}

// TestInternalErrorsNotShown: an unclassified error reaches the log, not
// the job or the row: they show a fixed text.
func TestInternalErrorsNotShown(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.1.0", pluginArtifact(t, "demo", "1.1.0")},
		release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "1.0.0")
	e.mustSucceed(t, jobID, err)

	e.inst.d.PluginOps = failingOps{e.inst.d.PluginOps}
	jobID, err = e.inst.Update(ctx, admin, TypePlugin, "demo", "")
	if j := e.wait(t, jobID, err); j.Step != StepFailed || j.Error != internalErrorText {
		t.Fatalf("job %+v", j)
	}
	if in := e.installedRow(t, TypePlugin, "demo"); in.State != StateInstalled || in.Error != internalErrorText {
		t.Fatalf("row %+v", in)
	}
}

// TestManifestErrorsWithoutPaths: the reason of an invalid manifest
// reaches the administrator without the staging directory.
func TestManifestErrorsWithoutPaths(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	head := "name: {de: Demo, en: Demo}\nversion: 1.0.0\nprotocol: 1\nexecutable: run.sh\n"
	missingExe := rawTarGz(t, map[string]string{"plugin.yaml": "id: demo\n" + head, "other": "x"})
	unknownField := rawTarGz(t, map[string]string{"plugin.yaml": "id: extra\n" + head + "unknown_field: 1\n", "run.sh": "#!/bin/sh\n"})
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", missingExe}),
		offer(p, TypePlugin, "extra", release{"1.0.0", unknownField})))
	src := e.add(t, p, "")
	for _, id := range []string{"demo", "extra"} {
		_, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, id, "")
		if !errors.Is(err, ErrArtifact) || !strings.Contains(err.Error(), "Manifest ungültig: ") {
			t.Fatalf("%s: %v", id, err)
		}
		if msg := err.Error(); strings.Contains(msg, e.staging) || strings.Contains(msg, "/") {
			t.Fatalf("%s: path in %q", id, msg)
		}
		t.Log(err)
	}
}

// rawTarGz packs files without checking them (packPlugin would refuse an
// invalid manifest).
func rawTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
