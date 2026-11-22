package supervisor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	kumaName    = "smarthome-app-uptime-kuma"
	kumaOldName = kumaName + "-old"
)

func oldLabels() map[string]string {
	return map[string]string{LabelManaged: "true", LabelCatalogID: kuma, LabelImage: "louislam/uptime-kuma:1"}
}

func TestReconcileRemovesOldNextToRunningPrimary(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	f.AddContainer(kumaOldName, "exited", oldLabels())
	if err := m.Reconcile(context.Background(), kuma); err != nil {
		t.Fatal(err)
	}
	if f.Container(kumaOldName) != nil || f.Container(kumaName).State != "running" {
		t.Error("old not removed or primary changed")
	}
}

func TestReconcileKeepsOldWhenPrimaryIsCreated(t *testing.T) {
	m, f := newTestManager(t)
	good := f.AddContainer(kumaOldName, "running", oldLabels())
	f.AddContainer(kumaName, "created", oldLabels())
	if err := m.Reconcile(context.Background(), kuma); err != nil {
		t.Fatal(err)
	}
	c := f.Container(kumaName)
	if c == nil || c.ID != good.ID || c.State != "running" || len(f.containers) != 1 {
		t.Errorf("container = %+v (%d total)", c, len(f.containers))
	}
}

func TestReconcileRestoresOldWhenPrimaryExited(t *testing.T) {
	m, f := newTestManager(t)
	good := f.AddContainer(kumaOldName, "exited", oldLabels())
	f.AddContainer(kumaName, "exited", oldLabels())
	if err := m.Reconcile(context.Background(), kuma); err != nil {
		t.Fatal(err)
	}
	c := f.Container(kumaName)
	if c == nil || c.ID != good.ID || c.State != "running" || len(f.containers) != 1 {
		t.Errorf("container = %+v (%d total)", c, len(f.containers))
	}
}

func TestReconcileStartFailureDoesNotBlock(t *testing.T) {
	m, f := newTestManager(t)
	f.AddContainer(kumaOldName, "exited", oldLabels())
	f.FailStart[kumaName] = true
	if err := m.Reconcile(context.Background(), kuma); err != nil {
		t.Fatalf("err = %v", err)
	}
	if f.Container(kumaName) == nil || f.Container(kumaOldName) != nil {
		t.Error("old was not renamed back")
	}
	if _, err := m.Remove(context.Background(), kuma, false); err != nil {
		t.Errorf("remove after failed restore start: %v", err)
	}
}

func TestStartStopRestartReconcileFirst(t *testing.T) {
	for name, op := range map[string]func(*Manager, context.Context) (string, error){
		"start":   func(m *Manager, c context.Context) (string, error) { return m.Start(c, kuma) },
		"stop":    func(m *Manager, c context.Context) (string, error) { return m.Stop(c, kuma) },
		"restart": func(m *Manager, c context.Context) (string, error) { return m.Restart(c, kuma) },
	} {
		m, f := newTestManager(t)
		mustInstall(t, m, kuma)
		f.AddContainer(kumaOldName, "exited", oldLabels())
		if _, err := op(m, context.Background()); err != nil || f.Container(kumaOldName) != nil {
			t.Errorf("%s: err %v, old present %v", name, err, f.Container(kumaOldName) != nil)
		}
	}
}

func TestUpdateOfRestartingAppCountsAsRunning(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	f.Container(kumaName).State = "restarting"
	f.NewImageOnPull = true
	if _, err := m.Update(context.Background(), kuma); err != nil {
		t.Fatal(err)
	}
	if c := f.Container(kumaName); c == nil || c.State != "running" {
		t.Errorf("container = %+v", c)
	}
}

func TestReconcileRestoresOldWithoutPrimary(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	id := f.Container(kumaName).ID
	ctx := context.Background()
	_ = m.d.Stop(ctx, kumaName)
	if err := m.d.Rename(ctx, kumaName, kumaOldName); err != nil {
		t.Fatal(err)
	}
	if err := m.Reconcile(ctx, kuma); err != nil {
		t.Fatal(err)
	}
	c := f.Container(kumaName)
	if c == nil || c.ID != id || c.State != "running" || f.Container(kumaOldName) != nil {
		t.Errorf("not restored: %+v", c)
	}
}

func TestReconcileRestoresKnownStoppedState(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	ctx := context.Background()
	_ = m.d.Stop(ctx, kumaName)
	_ = m.d.Rename(ctx, kumaName, kumaOldName)
	m.setPrior(kuma, false)
	if err := m.Reconcile(ctx, kuma); err != nil {
		t.Fatal(err)
	}
	if c := f.Container(kumaName); c == nil || c.State != "exited" {
		t.Errorf("container = %+v", c)
	}
}

func TestReconcileRunsBeforeInstallUpdateRemove(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	ctx := context.Background()
	f.AddContainer(kumaOldName, "exited", oldLabels())
	if _, err := m.Update(ctx, kuma); err != nil || f.Container(kumaOldName) != nil {
		t.Fatalf("update: %v", err)
	}
	f.AddContainer(kumaOldName, "exited", oldLabels())
	if _, err := m.Remove(ctx, kuma, false); err != nil || f.Container(kumaOldName) != nil || f.Container(kumaName) != nil {
		t.Fatalf("remove: %v", err)
	}
	// Only -old left: Install restores it and then reports it as installed.
	f.AddContainer(kumaOldName, "exited", oldLabels())
	if _, err := m.Install(ctx, kuma); err != ErrAlreadyInstalled {
		t.Errorf("install err = %v", err)
	}
	if f.Container(kumaName) == nil {
		t.Error("old container was not restored")
	}
}

func TestInstalledListsAppDuringSwap(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	f.NewImageOnPull = true
	var during []Installed
	var derr error
	f.BeforeCreate = func() { // only the -old container exists now
		during, derr = m.Installed(context.Background())
	}
	if _, err := m.Update(context.Background(), kuma); err != nil {
		t.Fatal(err)
	}
	if derr != nil || len(during) != 1 || during[0].CatalogID != kuma || !during[0].Updating {
		t.Fatalf("during swap: %+v %v", during, derr)
	}
	after, _ := m.Installed(context.Background())
	if len(after) != 1 || after[0].Updating {
		t.Errorf("after swap: %+v", after)
	}
}

func TestUpdateKeepsStoppedAppStopped(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	mustInstall(t, m, kuma)
	_, _ = m.Stop(ctx, kuma)
	f.NewImageOnPull = true
	if res, err := m.Update(ctx, kuma); err != nil || res != "updated" {
		t.Fatalf("%q %v", res, err)
	}
	if c := f.Container(kumaName); c == nil || c.State == "running" {
		t.Errorf("container = %+v", c)
	}
	if f.Container(kumaOldName) != nil {
		t.Error("old left over")
	}
}

func TestUpdateFailureRestoresStoppedState(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	mustInstall(t, m, kuma)
	_, _ = m.Stop(ctx, kuma)
	f.NewImageOnPull = true
	f.FailCreate = true
	if _, err := m.Update(ctx, kuma); err == nil || !strings.Contains(err.Error(), "previous version restored") {
		t.Fatalf("err = %v", err)
	}
	if c := f.Container(kumaName); c == nil || c.State != "exited" || f.Container(kumaOldName) != nil {
		t.Errorf("container = %+v", c)
	}
}

func TestUpdateCreateFailureRestoresRunning(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	id := f.Container(kumaName).ID
	f.NewImageOnPull = true
	f.FailCreate = true
	if _, err := m.Update(context.Background(), kuma); err == nil {
		t.Fatal("expected error")
	}
	if c := f.Container(kumaName); c == nil || c.ID != id || c.State != "running" || len(f.containers) != 1 {
		t.Errorf("container = %+v", c)
	}
}

func TestUpdateStopFailureRestartsOld(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	f.NewImageOnPull = true
	f.FailStop[kumaName] = true
	if _, err := m.Update(context.Background(), kuma); err == nil {
		t.Fatal("expected error")
	}
	if c := f.Container(kumaName); c == nil || c.State != "running" || len(f.containers) != 1 {
		t.Errorf("container = %+v", c)
	}
}

func TestUpdateRenameFailureRestartsOld(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	f.NewImageOnPull = true
	f.FailRenameTo[kumaOldName] = true
	if _, err := m.Update(context.Background(), kuma); err == nil {
		t.Fatal("expected error")
	}
	if c := f.Container(kumaName); c == nil || c.State != "running" || len(f.containers) != 1 {
		t.Errorf("container = %+v", c)
	}
}

func TestStopAndRemoveWorkForUnknownCatalogID(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	labels := map[string]string{LabelManaged: "true", LabelCatalogID: "gone", LabelImage: "gone:1"}
	f.AddContainer("smarthome-app-gone", "running", labels)
	f.volumes["smarthome-app-gone-data"] = labels
	f.volumes["smarthome-app-other-data"] = map[string]string{LabelManaged: "true", LabelCatalogID: "other"}
	a := newTestAPI(t, m, NewJobs())

	list, _ := m.Installed(ctx)
	if len(list) != 1 || list[0].CatalogID != "gone" {
		t.Fatalf("installed = %+v", list)
	}
	status, body := a.do(t, "POST", "/v1/apps/gone/stop", "")
	if status != http.StatusAccepted {
		t.Fatalf("stop: %d %s", status, body)
	}
	if j := a.waitJob(t, body); j.State != JobDone {
		t.Fatalf("job = %+v", j)
	}
	if f.Container("smarthome-app-gone").State != "exited" {
		t.Error("not stopped")
	}
	if status, _ := a.do(t, "POST", "/v1/apps/gone/start", ""); status != http.StatusNotFound {
		t.Errorf("start of an unknown id: %d", status)
	}
	status, body = a.do(t, "DELETE", "/v1/apps/gone?delete_data=true", "")
	if status != http.StatusAccepted {
		t.Fatalf("remove: %d %s", status, body)
	}
	if j := a.waitJob(t, body); j.State != JobDone {
		t.Fatalf("job = %+v", j)
	}
	if f.Container("smarthome-app-gone") != nil {
		t.Error("container still present")
	}
	if _, ok := f.volumes["smarthome-app-gone-data"]; ok {
		t.Error("labeled volume still present")
	}
	if _, ok := f.volumes["smarthome-app-other-data"]; !ok {
		t.Error("foreign app volume was removed")
	}
	// Neither a container nor a catalog entry: 404.
	if status, _ := a.do(t, "DELETE", "/v1/apps/nothing", ""); status != http.StatusNotFound {
		t.Errorf("remove of nothing: %d", status)
	}
}

func TestWrongMethodIs405(t *testing.T) {
	m, _ := newTestManager(t)
	a := newTestAPI(t, m, NewJobs())
	for _, c := range [][2]string{{"GET", "/v1/apps/uptime-kuma/start"}, {"PUT", "/v1/apps"}, {"POST", "/v1/status"}, {"POST", "/v1/jobs/x"}} {
		if status, body := a.do(t, c[0], c[1], ""); status != http.StatusMethodNotAllowed || !strings.Contains(body, "method_not_allowed") {
			t.Errorf("%s %s: %d %s", c[0], c[1], status, body)
		}
	}
	for path, want := range map[string]string{"/v1/apps": "GET, HEAD, POST", "/v1/apps/x": "DELETE", "/v1/apps/x/start": "POST"} {
		req := httptest.NewRequest("PUT", path, nil)
		rec := httptest.NewRecorder()
		a.h.ServeHTTP(rec, req)
		if got := rec.Header().Get("Allow"); got != want {
			t.Errorf("Allow for %s = %q, want %q", path, got, want)
		}
	}
	if status, _ := a.do(t, "GET", "/v1/nope", ""); status != http.StatusNotFound {
		t.Errorf("unknown route: %d", status)
	}
}

func TestJobsShutdownWaitsThenCancels(t *testing.T) {
	j := NewJobs()
	id, _ := j.Start("quick", func(context.Context, func(string)) (string, error) {
		time.Sleep(50 * time.Millisecond)
		return "ok", nil
	})
	j.Shutdown(5 * time.Second)
	if g, _ := j.Get(id); g.State != JobDone {
		t.Errorf("quick job = %+v", g)
	}
	if _, err := j.Start("x", nil); err != ErrShuttingDown {
		t.Errorf("err = %v", err)
	}

	j2 := NewJobs()
	id2, _ := j2.Start("slow", func(ctx context.Context, _ func(string)) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	j2.Shutdown(50 * time.Millisecond)
	if g, _ := j2.Get(id2); g.State != JobFailed {
		t.Errorf("slow job = %+v", g)
	}
}

func TestSocketRefusesSharedDirs(t *testing.T) {
	for _, p := range []string{"/s.sock", "/run/s.sock", "/tmp/s.sock", "/var/run/s.sock"} {
		if _, err := ListenSocket(p, os.Getegid()); err == nil || !strings.Contains(err.Error(), "shared") {
			t.Errorf("%s: err = %v", p, err)
		}
	}
	if _, err := os.Stat("/tmp/s.sock"); err == nil {
		t.Error("socket created in /tmp")
	}
}

const kumaRetiredName = kumaName + "-retired"

func TestUpdateRetiresOldWhenRemoveFails(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	mustInstall(t, m, kuma)
	oldID := f.Container(kumaName).ID
	f.NewImageOnPull = true
	f.FailRemove[kumaOldName] = true
	if res, err := m.Update(ctx, kuma); err != nil || res != "updated" {
		t.Fatalf("%q %v", res, err)
	}
	r := f.Container(kumaRetiredName)
	if r == nil || r.ID != oldID || f.Container(kumaOldName) != nil {
		t.Fatalf("old not retired: %+v", r)
	}
	if list, _ := m.Installed(ctx); len(list) != 1 || list[0].Name != "Uptime Kuma" {
		t.Errorf("installed = %+v", list)
	}
	// Even with the primary stopped, Reconcile keeps it and drops -retired.
	newID := f.Container(kumaName).ID
	_ = m.d.Stop(ctx, kumaName)
	if err := m.Reconcile(ctx, kuma); err != nil {
		t.Fatal(err)
	}
	if c := f.Container(kumaName); c == nil || c.ID != newID || f.Container(kumaRetiredName) != nil {
		t.Errorf("container = %+v", c)
	}
}

func TestUpdateRetireFailureIsReported(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	f.NewImageOnPull = true
	f.FailRemove[kumaOldName] = true
	f.FailRenameTo[kumaRetiredName] = true
	_, err := m.Update(context.Background(), kuma)
	if err == nil || !strings.Contains(err.Error(), "neither removed") {
		t.Fatalf("err = %v", err)
	}
	if f.Container(kumaOldName) == nil {
		t.Error("-old must stay")
	}
}

func TestRetiredCountsForPortAndIsRemovedByRemove(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	mustInstall(t, m, kuma)
	f.NewImageOnPull = true
	f.FailRemove[kumaOldName] = true
	if _, err := m.Update(ctx, kuma); err != nil {
		t.Fatal(err)
	}
	if p, _ := m.freePort(ctx); p != 18101 { // the retired container still counts
		t.Errorf("free port = %d", p)
	}
	if _, err := m.Remove(ctx, kuma, false); err != nil || len(f.containers) != 0 {
		t.Errorf("remove: %v, %d containers left", err, len(f.containers))
	}
}

func TestReconcileRetiredRemoveFailureDoesNotBlock(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	mustInstall(t, m, kuma)
	f.AddContainer(kumaRetiredName, "exited", oldLabels())
	f.FailRemove[kumaRetiredName] = true
	if res, err := m.Stop(ctx, kuma); err != nil || res != "stopped" {
		t.Fatalf("stop: %q %v", res, err)
	}
	if f.Container(kumaName).State != "exited" || f.Container(kumaRetiredName) == nil {
		t.Error("primary not stopped or retired container vanished")
	}
}

func TestReconcileOldRemoveFailureRetiresAndContinues(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	mustInstall(t, m, kuma)
	old := f.AddContainer(kumaOldName, "exited", oldLabels())
	f.FailRemove[kumaOldName] = true
	if err := m.Reconcile(ctx, kuma); err != nil {
		t.Fatalf("err = %v", err)
	}
	if r := f.Container(kumaRetiredName); r == nil || r.ID != old.ID || f.Container(kumaName).State != "running" {
		t.Errorf("old not retired: %+v", r)
	}

	// Neither removable nor renamable: a warning, and the job goes on.
	f.AddContainer(kumaOldName, "exited", oldLabels())
	f.FailRenameTo[kumaRetiredName] = true
	if res, err := m.Restart(ctx, kuma); err != nil || res != "restarted" {
		t.Fatalf("restart: %q %v", res, err)
	}
	if f.Container(kumaOldName) == nil {
		t.Error("-old must stay")
	}
}

func TestRemoveOrRetireSurvivesCancelledJob(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	id := f.Container(kumaName).ID
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.removeOrRetire(ctx, id, kuma); err != nil {
		t.Fatalf("err = %v", err)
	}
	if f.Container(kumaName) != nil {
		t.Error("old container not removed")
	}
}
