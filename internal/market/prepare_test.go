package market

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// richPluginArtifact packs plugin "demo" with actions and MQTT access.
func richPluginArtifact(t *testing.T, v string) []byte {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	write(t, filepath.Join(dir, "plugin.yaml"), "id: demo\nname: {de: Demo, en: Demo}\nversion: "+v+
		"\nprotocol: 1\nexecutable: run.sh\nneeds: [mqtt]\nmqtt_topics: [demo]\n"+
		"ui:\n  actions:\n    - {id: scan, min: control}\n    - {id: reset, min: admin}\n", 0o644)
	write(t, filepath.Join(dir, "run.sh"), "#!/bin/sh\n", 0o755)
	data, err := packPlugin(dir, filepath.Join(t.TempDir(), "out.tgz"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPrepareStagesAndInstallReuses(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	art := richPluginArtifact(t, "1.0.0")
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", art})))
	src := e.add(t, p, "")

	hits := p.hitCount()
	sum, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Version != "1.0.0" || len(sum.Actions) != 2 || sum.Actions[0] != (SummaryAction{"scan", "control"}) ||
		sum.Actions[1] != (SummaryAction{"reset", "admin"}) || len(sum.MQTTTopics) != 1 || sum.MQTTTopics[0] != "demo" ||
		len(sum.Needs) != 1 || sum.Runtime != "" || len(sum.Pages) != 0 {
		t.Fatalf("summary %+v", sum)
	}
	if p.hitCount() != hits+1 {
		t.Fatalf("downloads %d", p.hitCount()-hits)
	}
	// Nothing is activated by the dry run.
	emptyDir(t, e.market)
	if e.host.callList() != "" || count(t, e.db, `SELECT COUNT(*) FROM market_installed`) != 0 {
		t.Fatal("dry run activated something")
	}
	if _, err := os.Stat(filepath.Join(e.staging, "demo", "plugin.yaml")); err != nil {
		t.Fatalf("not staged: %v", err)
	}

	// The real install uses the staged tree: no second download.
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "1.0.0")
	e.mustSucceed(t, jobID, err)
	if p.hitCount() != hits+1 {
		t.Fatalf("install downloaded again")
	}
	if v := manifestVersion(t, filepath.Join(e.market, "demo")); v != "1.0.0" {
		t.Fatalf("installed %s", v)
	}
	if in := e.installedRow(t, TypePlugin, "demo"); in.SHA256 != sumHex(art) {
		t.Fatalf("row %+v", in)
	}
	emptyDir(t, e.staging)
}

func TestPrepareDroppedByOtherJobOrAge(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1,
		offer(p, TypePlugin, "demo", release{"1.0.0", richPluginArtifact(t, "1.0.0")}),
		offer(p, TypeWidget, "weather", release{"1.0.0", widgetArtifact(t, "1.0.0")})))
	src := e.add(t, p, "")

	if _, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, "demo", ""); err != nil {
		t.Fatal(err)
	}
	// Another job drops the staged tree.
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypeWidget, "weather", "")
	e.mustSucceed(t, jobID, err)
	emptyDir(t, e.staging)

	// Too old: downloaded again.
	if _, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, "demo", ""); err != nil {
		t.Fatal(err)
	}
	e.inst.now = func() time.Time { return time.Now().Add(stagedTTL + time.Minute) }
	hits := p.hitCount()
	jobID, err = e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	if p.hitCount() != hits+1 {
		t.Fatalf("expired tree reused (downloads %d)", p.hitCount()-hits)
	}
	emptyDir(t, e.staging)
}

func TestPrepareValidatesAndHoldsSlot(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	e.host.bundled["demo"] = true
	p := newPublisher(t)
	p.publish(indexOf(1,
		offer(p, TypePlugin, "demo", release{"1.0.0", richPluginArtifact(t, "1.0.0")}),
		offer(p, TypeWidget, "weather", release{"1.0.0", widgetArtifact(t, "1.0.0")})))
	src := e.add(t, p, "")
	if _, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, "demo", ""); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("taken id: %v", err)
	}
	// Other types: validation only, empty summary.
	sum, err := e.inst.Prepare(ctx, admin, src.ID, TypeWidget, "weather", "")
	if err != nil || sum.Version != "1.0.0" || sum.Actions == nil || len(sum.Actions) != 0 {
		t.Fatalf("widget dry run %+v %v", sum, err)
	}
	if err := e.inst.acquire(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.inst.Prepare(ctx, admin, src.ID, TypeWidget, "weather", ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy: %v", err)
	}
	e.inst.release()
}
