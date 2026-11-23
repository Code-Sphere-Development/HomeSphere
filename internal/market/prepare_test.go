package market

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

// stallServer accepts requests and never answers them (until the test
// ends); arrived gets a value per request.
func stallServer(t *testing.T) (url string, arrived chan struct{}) {
	t.Helper()
	arrived, release := make(chan struct{}, 8), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) }) // runs first
	return srv.URL, arrived
}

// stalledOffer is plugin demo 1.0.0 whose artifact URL stalls.
func stalledOffer(t *testing.T, p *publisher, art []byte) Package {
	t.Helper()
	url, _ := stallServer(t)
	pk := offer(p, TypePlugin, "demo", release{"1.0.0", art})
	pk.Versions[0].Artifacts[0].URL = url + "/demo.tgz"
	return pk
}

func TestRestoreStallingSourceTimesOut(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	art := pluginArtifact(t, "demo", "1.0.0")
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", art})))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	e.mustSucceed(t, jobID, err)
	if err := os.RemoveAll(e.market); err != nil {
		t.Fatal(err)
	}
	// The same bytes, now from a server that accepts and stalls.
	p.publish(indexOf(2, stalledOffer(t, p, art)))
	if err := e.src.Refresh(ctx, src.ID); err != nil {
		t.Fatal(err)
	}

	// Shutdown during Restore: it returns and leaves the row for the next start.
	e.inst.restoreTimeout = time.Hour
	sctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := e.inst.Restore(sctx); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Restore took %v after shutdown", d)
	}
	if in := e.installedRow(t, TypePlugin, "demo"); in.State != StateInstalled || in.Error != "" {
		t.Fatalf("interrupted row %+v", in)
	}

	// The per-package deadline: the package fails, the start goes on.
	e.inst.restoreTimeout = 200 * time.Millisecond
	start = time.Now()
	if err := e.inst.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Restore took %v", d)
	}
	if in := e.installedRow(t, TypePlugin, "demo"); in.State != StateFailed || !strings.Contains(in.Error, "deadline") {
		t.Fatalf("timed out row %+v", in)
	}
	emptyDir(t, e.staging)
}

func TestCloseDuringSlowDownload(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	url, arrived := stallServer(t)
	pk := offer(p, TypePlugin, "demo", release{"1.0.0", pluginArtifact(t, "demo", "1.0.0")})
	pk.Versions[0].Artifacts[0].URL = url + "/demo.tgz"
	p.publish(indexOf(1, pk))
	src := e.add(t, p, "")
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	if err != nil {
		t.Fatal(err)
	}
	<-arrived // the download hangs
	start := time.Now()
	e.inst.Close()
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Close took %v", d)
	}
	if j, _ := e.inst.Job(jobID); !j.Done || j.Step != StepFailed {
		t.Fatalf("job %+v", j)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_installed`); n != 0 {
		t.Fatalf("rows %d", n)
	}
	emptyDir(t, e.market)
	emptyDir(t, e.staging)
	emptyDir(t, e.inst.d.DownloadDir)
}

func TestPrepareClassifiesArtifactErrors(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	art := pluginArtifact(t, "demo", "1.0.0")
	pk := offer(p, TypePlugin, "demo", release{"1.0.0", art})
	tampered := append([]byte{}, art...)
	tampered[len(tampered)-1] ^= 0xff
	p.serve("/plugin/demo-1.0.0", tampered)
	gone := offer(p, TypePlugin, "gone", release{"1.0.0", pluginArtifact(t, "gone", "1.0.0")})
	gone.Versions[0].Artifacts[0].URL = p.srv.URL + "/missing.tgz"
	wrong := offer(p, TypePlugin, "wrong", release{"1.0.0", pluginArtifact(t, "other", "1.0.0")})
	p.publish(indexOf(1, pk, gone, wrong))
	src := e.add(t, p, "")

	if _, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, "demo", ""); !errors.Is(err, ErrArtifact) || !strings.Contains(err.Error(), "Prüfsumme") {
		t.Fatalf("hash mismatch: %v", err)
	}
	if _, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, "gone", ""); !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("missing artifact: %v", err)
	}
	if _, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, "wrong", ""); !errors.Is(err, ErrArtifact) || !strings.Contains(err.Error(), "Manifest") {
		t.Fatalf("manifest mismatch: %v", err)
	}
	emptyDir(t, e.staging)
}

// TestTopicConflictRefused: a plugin whose mqtt_topics overlap another
// plugin's is refused by the dry run (ErrTopicConflict) and fails the
// install job; nothing is installed.
func TestTopicConflictRefused(t *testing.T) {
	e := newInstEnv(t)
	e.host.topics = map[string]string{"zigbee2mqtt": "zigbee"}
	ctx := context.Background()
	p := newPublisher(t)
	art := pluginArtifactWith(t, "demo", "1.0.0", "needs: [mqtt]\nmqtt_topics: [zigbee2mqtt/demo]\n")
	p.publish(indexOf(1, offer(p, TypePlugin, "demo", release{"1.0.0", art})))
	src := e.add(t, p, "")

	_, err := e.inst.Prepare(ctx, admin, src.ID, TypePlugin, "demo", "")
	if !errors.Is(err, ErrTopicConflict) || !strings.Contains(err.Error(), `plugin zigbee`) {
		t.Fatalf("prepare: %v", err)
	}
	emptyDir(t, e.staging)
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypePlugin, "demo", "")
	if j := e.wait(t, jobID, err); j.Step != StepFailed || !strings.Contains(j.Error, "overlaps") {
		t.Fatalf("install job %+v", j)
	}
	emptyDir(t, e.market)
	if n := count(t, e.db, `SELECT COUNT(*) FROM market_installed`); n != 0 {
		t.Fatalf("rows %d", n)
	}
}
