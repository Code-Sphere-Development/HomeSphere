package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func newTestDocker(t *testing.T) (*Docker, *fakeDocker) {
	t.Helper()
	f := newFakeDocker(t)
	return NewDocker(f.Socket), f
}

func testSpec() ContainerSpec {
	return ContainerSpec{
		Image:    "louislam/uptime-kuma:1",
		Labels:   map[string]string{"smarthome.catalog_id": "uptime-kuma", "smarthome.image": "louislam/uptime-kuma:1"},
		Env:      []string{"FOO=bar"},
		WebPort:  3001,
		HostPort: 18100,
		Volumes:  map[string]string{"smarthome-app-uptime-kuma-data": "/app/data"},
		CapAdd:   []string{"CHOWN", "SETUID"},
		MemoryMB: 512,
	}
}

func TestCreateRequestShape(t *testing.T) {
	d, f := newTestDocker(t)
	ctx := context.Background()
	id, err := d.Create(ctx, "smarthome-app-uptime-kuma", testSpec())
	if err != nil || id == "" {
		t.Fatalf("Create: %q %v", id, err)
	}
	c := f.Container("smarthome-app-uptime-kuma")
	if c == nil {
		t.Fatal("container not created")
	}
	body := c.Create
	for _, k := range []string{"Privileged", "Binds", "Devices", "NetworkMode"} {
		if _, ok := body[k]; ok {
			t.Errorf("top-level key %s present", k)
		}
	}
	hc, _ := body["HostConfig"].(map[string]any)
	for _, k := range []string{"Privileged", "Binds", "Devices", "NetworkMode", "PidMode", "UsernsMode"} {
		if _, ok := hc[k]; ok {
			t.Errorf("HostConfig key %s present", k)
		}
	}
	if !reflect.DeepEqual(hc["CapDrop"], []any{"ALL"}) {
		t.Errorf("CapDrop = %v", hc["CapDrop"])
	}
	if !reflect.DeepEqual(hc["CapAdd"], []any{"CHOWN", "SETUID"}) {
		t.Errorf("CapAdd = %v", hc["CapAdd"])
	}
	if !reflect.DeepEqual(hc["SecurityOpt"], []any{"no-new-privileges"}) {
		t.Errorf("SecurityOpt = %v", hc["SecurityOpt"])
	}
	if hc["Memory"] != float64(512*1024*1024) {
		t.Errorf("Memory = %v", hc["Memory"])
	}
	if rp, _ := hc["RestartPolicy"].(map[string]any); rp["Name"] != "unless-stopped" {
		t.Errorf("RestartPolicy = %v", hc["RestartPolicy"])
	}
	pb, _ := hc["PortBindings"].(map[string]any)
	b, _ := pb["3001/tcp"].([]any)
	if len(b) != 1 || !reflect.DeepEqual(b[0], map[string]any{"HostIp": "127.0.0.1", "HostPort": "18100"}) {
		t.Errorf("PortBindings = %v", pb)
	}
	if ep, _ := body["ExposedPorts"].(map[string]any); ep["3001/tcp"] == nil {
		t.Errorf("ExposedPorts = %v", body["ExposedPorts"])
	}
	mounts, _ := hc["Mounts"].([]any)
	if len(mounts) != 1 || !reflect.DeepEqual(mounts[0], map[string]any{"Type": "volume", "Source": "smarthome-app-uptime-kuma-data", "Target": "/app/data"}) {
		t.Errorf("Mounts = %v", mounts)
	}
	labels, _ := body["Labels"].(map[string]any)
	if labels["smarthome.managed"] != "true" {
		t.Errorf("managed label missing: %v", labels)
	}
	// Marshalled JSON must not contain any forbidden key anywhere.
	raw, _ := json.Marshal(body)
	for _, k := range []string{`"Privileged"`, `"Binds"`, `"Devices"`, `"NetworkMode"`} {
		if strings.Contains(string(raw), k) {
			t.Errorf("body contains %s", k)
		}
	}
}

func TestCreateRejectsBadSpec(t *testing.T) {
	d, f := newTestDocker(t)
	bad := testSpec()
	bad.HostPort = 0
	if _, err := d.Create(context.Background(), "x", bad); err == nil {
		t.Error("host port 0 accepted")
	}
	bad = testSpec()
	bad.Volumes = map[string]string{"my-host-volume": "/data"}
	if _, err := d.Create(context.Background(), "x", bad); err == nil {
		t.Error("foreign volume name accepted")
	}
	bad = testSpec()
	bad.CapAdd = []string{"SYS_ADMIN"}
	if _, err := d.Create(context.Background(), "x", bad); err == nil {
		t.Error("SYS_ADMIN accepted")
	}
	if len(f.Mutating()) != 0 {
		t.Errorf("requests sent for invalid specs: %v", f.Mutating())
	}
}

func TestForeignContainerNeverTouched(t *testing.T) {
	d, f := newTestDocker(t)
	ctx := context.Background()
	f.AddContainer("smarthome-app-uptime-kuma", "running", map[string]string{"other": "x"})
	f.AddContainer("lookalike", "running", map[string]string{"smarthome.managed": "yes"})

	for _, ref := range []string{"smarthome-app-uptime-kuma", "lookalike"} {
		checks := map[string]error{
			"stop":    d.Stop(ctx, ref),
			"restart": d.Restart(ctx, ref),
			"start":   d.Start(ctx, ref),
			"rename":  d.Rename(ctx, ref, "other-name"),
			"remove":  d.Remove(ctx, ref),
		}
		_, logsErr := d.Logs(ctx, ref, 10)
		checks["logs"] = logsErr
		_, inspErr := d.requireManaged(ctx, ref)
		checks["requireManaged"] = inspErr
		for op, err := range checks {
			if !errors.Is(err, ErrNotManaged) {
				t.Errorf("%s(%s) = %v, want ErrNotManaged", op, ref, err)
			}
		}
	}
	if m := f.Mutating(); len(m) != 0 {
		t.Fatalf("mutating calls on foreign containers: %v", m)
	}
	if f.Container("smarthome-app-uptime-kuma") == nil || f.Container("lookalike") == nil {
		t.Fatal("foreign container was changed")
	}
}

func TestManagedLifecycle(t *testing.T) {
	d, f := newTestDocker(t)
	ctx := context.Background()
	id, err := d.Create(ctx, "smarthome-app-a", testSpec())
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := d.Start(ctx, "smarthome-app-a"); err != nil { // 304 already running
		t.Fatalf("start of running container: %v", err)
	}
	c, err := d.Inspect(ctx, "smarthome-app-a")
	if err != nil || c.State != "running" || c.HostPort != 18100 || c.Name != "smarthome-app-a" || c.Image != "louislam/uptime-kuma:1" {
		t.Fatalf("Inspect = %+v %v", c, err)
	}
	if err := d.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := d.Stop(ctx, id); err != nil { // 304 already stopped
		t.Fatalf("stop of stopped container: %v", err)
	}
	if err := d.Rename(ctx, id, "smarthome-app-a-old"); err != nil {
		t.Fatal(err)
	}
	if f.Container("smarthome-app-a-old") == nil {
		t.Fatal("rename not applied")
	}
	if err := d.Restart(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := d.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	if f.Container("smarthome-app-a-old") != nil {
		t.Fatal("not removed")
	}
	if _, err := d.Inspect(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Inspect after remove = %v, want ErrNotFound", err)
	}
}

func TestListManagedFiltersAndDoubleChecks(t *testing.T) {
	d, f := newTestDocker(t)
	ctx := context.Background()
	if _, err := d.Create(ctx, "smarthome-app-b", testSpec()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Create(ctx, "smarthome-app-a", testSpec()); err != nil {
		t.Fatal(err)
	}
	f.AddContainer("foreign", "running", nil)

	for _, ignore := range []bool{false, true} {
		f.IgnoreFilter = ignore
		got, err := d.ListManaged(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Name != "smarthome-app-a" || got[1].Name != "smarthome-app-b" {
			t.Fatalf("ignoreFilter=%v: ListManaged = %+v", ignore, got)
		}
		if got[0].HostPort != 18100 {
			t.Errorf("HostPort = %d", got[0].HostPort)
		}
	}
	var q string
	for _, r := range f.Requests() {
		if r.Path == "/containers/json" {
			q = r.Query
		}
	}
	if !strings.Contains(q, "smarthome.managed%3Dtrue") && !strings.Contains(q, "smarthome.managed=true") {
		t.Errorf("filter missing in query %q", q)
	}
}

func TestPullErrorSurfaced(t *testing.T) {
	d, f := newTestDocker(t)
	ctx := context.Background()
	if err := d.Pull(ctx, "louislam/uptime-kuma:1"); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	var q string
	for _, r := range f.Requests() {
		if r.Path == "/images/create" {
			q = r.Query
		}
	}
	if !strings.Contains(q, "fromImage=louislam%2Fuptime-kuma") || !strings.Contains(q, "tag=1") {
		t.Errorf("pull query %q", q)
	}
	id, err := d.ImageID(ctx, "louislam/uptime-kuma:1")
	if err != nil || id != fakeImageID("louislam/uptime-kuma:1") {
		t.Fatalf("ImageID = %q %v", id, err)
	}
	if _, err := d.ImageID(ctx, "nope/none:1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ImageID missing = %v", err)
	}
	f.FailPull = true
	err = d.Pull(ctx, "louislam/uptime-kuma:2")
	if err == nil || !strings.Contains(err.Error(), "pull access denied") {
		t.Fatalf("Pull error = %v", err)
	}
}

func TestLogsDemux(t *testing.T) {
	d, f := newTestDocker(t)
	ctx := context.Background()
	id, err := d.Create(ctx, "smarthome-app-a", testSpec())
	if err != nil {
		t.Fatal(err)
	}
	c := f.Container("smarthome-app-a")
	f.mu.Lock()
	c.Logs = append(c.Logs, muxFrame(1, "first line\nsecond ")...)
	c.Logs = append(c.Logs, muxFrame(1, "line\r\n")...)
	c.Logs = append(c.Logs, muxFrame(2, "oops\n")...)
	f.mu.Unlock()
	lines, err := d.Logs(ctx, id, 50)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"first line", "second line", "oops"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
	var q string
	for _, r := range f.Requests() {
		if strings.HasSuffix(r.Path, "/logs") {
			q = r.Query
		}
	}
	for _, s := range []string{"stdout=1", "stderr=1", "tail=50"} {
		if !strings.Contains(q, s) {
			t.Errorf("logs query %q lacks %s", q, s)
		}
	}
}

func TestVolumes(t *testing.T) {
	d, f := newTestDocker(t)
	ctx := context.Background()
	name := "smarthome-app-x-data"
	if err := d.CreateVolume(ctx, name, map[string]string{"smarthome.managed": "true"}); err != nil {
		t.Fatal(err)
	}
	if f.volumes[name]["smarthome.managed"] != "true" {
		t.Fatalf("volume labels = %v", f.volumes[name])
	}
	if err := d.RemoveVolume(ctx, "postgres-data"); err == nil {
		t.Fatal("foreign volume removal accepted")
	}
	if err := d.RemoveVolume(ctx, name); err != nil {
		t.Fatal(err)
	}
	if err := d.RemoveVolume(ctx, name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove = %v", err)
	}
}

func TestAPIErrorCarriesStatusAndMessage(t *testing.T) {
	d, f := newTestDocker(t)
	ctx := context.Background()
	if _, err := d.Create(ctx, "smarthome-app-a", testSpec()); err != nil {
		t.Fatal(err)
	}
	_, err := d.Create(ctx, "smarthome-app-a", testSpec())
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 409 || !strings.Contains(ae.Message, "already in use") {
		t.Fatalf("err = %v", err)
	}
	f.FailStart["smarthome-app-a"] = true
	err = d.Start(ctx, "smarthome-app-a")
	if !errors.As(err, &ae) || ae.Status != 500 {
		t.Fatalf("start err = %v", err)
	}
	v, err := d.Version(ctx)
	if err != nil || v.APIVersion == "" {
		t.Fatalf("Version = %+v %v", v, err)
	}
}
