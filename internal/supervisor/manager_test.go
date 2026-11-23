package supervisor

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

const kuma = "uptime-kuma"

func newTestManager(t *testing.T) (*Manager, *fakeDocker) {
	t.Helper()
	f := newFakeDocker(t)
	cat, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	return NewManager(NewDocker(f.Socket), cat), f
}

func mustInstall(t *testing.T, m *Manager, id string) {
	t.Helper()
	if _, err := m.Install(context.Background(), id); err != nil {
		t.Fatal(err)
	}
}

func TestInstallCreatesAndStarts(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	c := f.Container("smarthome-app-uptime-kuma")
	if c == nil || c.State != "running" {
		t.Fatalf("container = %+v", c)
	}
	if c.Image != "louislam/uptime-kuma:1" || c.HostPort != 18100 {
		t.Errorf("image/port = %s/%d", c.Image, c.HostPort)
	}
	want := map[string]string{"smarthome.managed": "true", "smarthome.catalog_id": kuma, "smarthome.image": "louislam/uptime-kuma:1"}
	for k, v := range want {
		if c.Labels[k] != v {
			t.Errorf("label %s = %q", k, c.Labels[k])
		}
	}
	if _, ok := f.volumes["smarthome-app-uptime-kuma-data"]; !ok {
		t.Error("volume not created")
	}
	list, err := m.Installed(context.Background())
	if err != nil || len(list) != 1 || list[0].CatalogID != kuma || list[0].Name != "Uptime Kuma" ||
		list[0].State != "running" || list[0].HostPort != 18100 || list[0].UpdateAvailable {
		t.Errorf("installed = %+v, %v", list, err)
	}
}

func TestInstallFailureCleansContainerKeepsVolume(t *testing.T) {
	m, f := newTestManager(t)
	f.FailStart["smarthome-app-uptime-kuma"] = true
	if _, err := m.Install(context.Background(), kuma); err == nil {
		t.Fatal("expected an error")
	}
	if f.Container("smarthome-app-uptime-kuma") != nil {
		t.Error("container was not removed")
	}
	if _, ok := f.volumes["smarthome-app-uptime-kuma-data"]; !ok {
		t.Error("volume must be kept")
	}
}

func TestSecondInstall409(t *testing.T) {
	m, _ := newTestManager(t)
	mustInstall(t, m, kuma)
	srv := newTestAPI(t, m, NewJobs())
	status, body := srv.do(t, "POST", "/v1/apps", `{"catalog_id":"uptime-kuma"}`)
	if status != http.StatusConflict || !strings.Contains(body, `"already_installed"`) {
		t.Errorf("status %d body %s", status, body)
	}
	if _, err := m.Install(context.Background(), kuma); !errors.Is(err, ErrAlreadyInstalled) {
		t.Errorf("err = %v", err)
	}
}

func TestUpdateUpToDate(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	before := f.Container("smarthome-app-uptime-kuma").ID
	res, err := m.Update(context.Background(), kuma)
	if err != nil || res != ResultUpToDate {
		t.Fatalf("res %q err %v", res, err)
	}
	if f.Container("smarthome-app-uptime-kuma").ID != before {
		t.Error("container was replaced")
	}
}

func TestUpdateReplacesContainer(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	oldID := f.Container("smarthome-app-uptime-kuma").ID
	f.NewImageOnPull = true
	res, err := m.Update(context.Background(), kuma)
	if err != nil || res != "updated" {
		t.Fatalf("res %q err %v", res, err)
	}
	c := f.Container("smarthome-app-uptime-kuma")
	if c == nil || c.ID == oldID || c.State != "running" || c.HostPort != 18100 {
		t.Fatalf("new container = %+v", c)
	}
	if f.Container("smarthome-app-uptime-kuma-old") != nil {
		t.Error("old container was not removed")
	}
	if _, ok := f.volumes["smarthome-app-uptime-kuma-data"]; !ok {
		t.Error("volume must be kept")
	}
}

func TestUpdateRollsBack(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	oldID := f.Container("smarthome-app-uptime-kuma").ID
	f.NewImageOnPull = true
	f.FailStartOnce["smarthome-app-uptime-kuma"] = true
	_, err := m.Update(context.Background(), kuma)
	if err == nil || strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("err = %v", err)
	}
	c := f.Container("smarthome-app-uptime-kuma")
	if c == nil || c.ID != oldID || c.State != "running" {
		t.Fatalf("old container not restored: %+v", c)
	}
	if f.Container("smarthome-app-uptime-kuma-old") != nil {
		t.Error("-old name still present")
	}
	if len(f.containers) != 1 {
		t.Errorf("%d containers, want 1", len(f.containers))
	}
	if _, ok := f.volumes["smarthome-app-uptime-kuma-data"]; !ok {
		t.Error("volume must be kept")
	}
	for _, r := range f.Mutating() {
		if r.Method == http.MethodDelete && strings.HasPrefix(r.Path, "/volumes/") {
			t.Error("a volume was deleted")
		}
	}
}

func TestUpdateRollbackFailureIsReported(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	f.NewImageOnPull = true
	f.FailStart["smarthome-app-uptime-kuma"] = true // the old container fails too after the rename back
	_, err := m.Update(context.Background(), kuma)
	if err == nil || !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateAvailableFromLabelAndSeen(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	// Label image differs from the catalog image.
	f.Container("smarthome-app-uptime-kuma").Labels["smarthome.image"] = "louislam/uptime-kuma:0"
	list, _ := m.Installed(context.Background())
	if !list[0].UpdateAvailable {
		t.Error("label mismatch must report an update")
	}
	f.Container("smarthome-app-uptime-kuma").Labels["smarthome.image"] = "louislam/uptime-kuma:1"
	m.setSeen(kuma, true)
	if list, _ = m.Installed(context.Background()); !list[0].UpdateAvailable {
		t.Error("seen state must report an update")
	}
}

func TestRemoveKeepsDataByDefault(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	if _, err := m.Remove(context.Background(), kuma, false); err != nil {
		t.Fatal(err)
	}
	if f.Container("smarthome-app-uptime-kuma") != nil {
		t.Error("container still present")
	}
	if _, ok := f.volumes["smarthome-app-uptime-kuma-data"]; !ok {
		t.Error("volume was removed")
	}
}

func TestRemoveDeleteData(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, kuma)
	if _, err := m.Remove(context.Background(), kuma, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.volumes["smarthome-app-uptime-kuma-data"]; ok {
		t.Error("volume still present")
	}
}

func TestHostPortAllocation(t *testing.T) {
	m, f := newTestManager(t)
	mustInstall(t, m, "node-red")
	mustInstall(t, m, kuma)
	if p := f.Container("smarthome-app-node-red").HostPort; p != 18100 {
		t.Errorf("first port = %d", p)
	}
	if p := f.Container("smarthome-app-uptime-kuma").HostPort; p != 18101 {
		t.Errorf("second port = %d", p)
	}
	// A freed port is reused.
	if _, err := m.Remove(context.Background(), "node-red", false); err != nil {
		t.Fatal(err)
	}
	f.AddContainer("foreign", "running", nil) // unmanaged: ignored
	port, err := m.freePort(context.Background())
	if err != nil || port != 18100 {
		t.Errorf("port %d err %v", port, err)
	}
}

func TestUnknownAndNotInstalled(t *testing.T) {
	m, _ := newTestManager(t)
	if _, err := m.Start(context.Background(), "nope"); !errors.Is(err, ErrUnknownCatalog) {
		t.Errorf("err = %v", err)
	}
	if _, err := m.Start(context.Background(), kuma); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("err = %v", err)
	}
}

// Docker lists ports only for running containers: a stopped or created app
// must still hold its host port.
func TestPortOfStoppedAppIsNotReused(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	mustInstall(t, m, "node-red")
	if _, err := m.Stop(ctx, "node-red"); err != nil {
		t.Fatal(err)
	}
	mustInstall(t, m, kuma)
	a, b := f.Container("smarthome-app-node-red").HostPort, f.Container(kumaName).HostPort
	if a == b {
		t.Errorf("both apps got port %d", a)
	}
}

func TestPortOfCreatedContainerIsNotReused(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	e, _ := m.entry("node-red")
	if _, err := m.createContainer(ctx, containerName("node-red"), app{CatalogEntry: e}, 0); err != nil {
		t.Fatal(err)
	}
	mustInstall(t, m, kuma)
	c := f.Container("smarthome-app-node-red")
	if c.State != "created" || c.HostPort == f.Container(kumaName).HostPort {
		t.Errorf("node-red %s on %d, kuma on %d", c.State, c.HostPort, f.Container(kumaName).HostPort)
	}
}

func TestUpdateOfStoppedAppKeepsHostPort(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	mustInstall(t, m, "node-red") // 18100
	mustInstall(t, m, kuma)       // 18101
	if _, err := m.Remove(ctx, "node-red", false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Stop(ctx, kuma); err != nil {
		t.Fatal(err)
	}
	f.NewImageOnPull = true
	if res, err := m.Update(ctx, kuma); err != nil || res != "updated" {
		t.Fatalf("%q %v", res, err)
	}
	if p := f.Container(kumaName).HostPort; p != 18101 {
		t.Errorf("port after update = %d, want 18101", p)
	}
}
