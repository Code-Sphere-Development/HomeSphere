package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	appsup "smarthome/internal/apps/supervisor"
	"smarthome/internal/supervisor"
)

// fakeSupervisor is an in-memory supervisor API: it records imports and
// runs every job at once.
type fakeSupervisor struct {
	mu        sync.Mutex
	trusted   []string
	imports   map[string]int64 // key id -> serial
	pushes    []string         // key ids in push order
	installed map[string]supervisor.Installed
	calls     []string
	jobs      map[string]supervisor.JobResponse
	failNext  string // error of the next job
}

func newFakeSupervisor(trusted ...string) *fakeSupervisor {
	return &fakeSupervisor{trusted: trusted, imports: map[string]int64{},
		installed: map[string]supervisor.Installed{}, jobs: map[string]supervisor.JobResponse{}}
}

func (f *fakeSupervisor) Market(context.Context) (supervisor.MarketResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := supervisor.MarketResponse{Trusted: f.trusted}
	for k, s := range f.imports {
		r.Imports = append(r.Imports, supervisor.MarketImport{KeyID: k, Serial: s})
	}
	return r, nil
}

func (f *fakeSupervisor) ImportMarket(_ context.Context, keyID string, index []byte, sig string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Contains(f.trusted, keyID) {
		return &appsup.Error{Status: 403, Code: "unknown_key"}
	}
	idx, err := ParseIndex(index)
	if err != nil || sig == "" {
		return &appsup.Error{Status: 400, Code: "invalid"}
	}
	if s, ok := f.imports[keyID]; ok && s > idx.Serial {
		return &appsup.Error{Status: 409, Code: "serial_rollback"}
	}
	f.imports[keyID] = idx.Serial
	f.pushes = append(f.pushes, keyID)
	return nil
}

func (f *fakeSupervisor) Installed(context.Context) ([]supervisor.Installed, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []supervisor.Installed
	for _, in := range f.installed {
		out = append(out, in)
	}
	return out, nil
}

// job finishes a job at once: with failNext it fails, else apply runs.
func (f *fakeSupervisor) job(call string, apply func()) string {
	id := fmt.Sprintf("%x", len(f.jobs)+1)
	f.calls = append(f.calls, call)
	if f.failNext != "" {
		f.jobs[id] = supervisor.JobResponse{ID: id, State: supervisor.JobFailed, Error: f.failNext}
		f.failNext = ""
		return id
	}
	apply()
	f.jobs[id] = supervisor.JobResponse{ID: id, State: supervisor.JobDone}
	return id
}

func (f *fakeSupervisor) InstallMarket(_ context.Context, id, source, version string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.imports[source]; !ok {
		return "", appsup.ErrNotFound
	}
	return f.job("install "+id+" "+source+" "+version, func() {
		f.installed[id] = supervisor.Installed{CatalogID: id, Source: source, Version: version}
	}), nil
}

func (f *fakeSupervisor) UpdateTo(_ context.Context, id, version string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	in, ok := f.installed[id]
	if !ok {
		return "", appsup.ErrNotInstalled
	}
	return f.job("update "+id+" "+version, func() {
		in.Version = version
		f.installed[id] = in
	}), nil
}

func (f *fakeSupervisor) Remove(_ context.Context, id string, deleteData bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.installed[id]; !ok {
		return "", appsup.ErrNotInstalled
	}
	return f.job(fmt.Sprintf("remove %s %v", id, deleteData), func() { delete(f.installed, id) }), nil
}

func (f *fakeSupervisor) Job(_ context.Context, id string) (supervisor.JobResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	j, ok := f.jobs[id]
	if !ok {
		return supervisor.JobResponse{}, appsup.ErrNotFound
	}
	return j, nil
}

func (f *fakeSupervisor) state() (pushes, calls []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.pushes), slices.Clone(f.calls)
}

// appPkg is an app package with the versions (descending); the core does
// not look into the entries, the supervisor validates them.
func appPkg(id string, versions ...string) Package {
	p := Package{Type: TypeApp, ID: id, Name: map[string]string{"de": id}}
	for _, v := range versions {
		raw, _ := json.Marshal(map[string]any{"id": id, "image": "acme/" + id + "@sha256:" + hex64})
		p.Versions = append(p.Versions, Version{Version: v, Released: "2026-11-20", App: raw})
	}
	return p
}

// hangingSupervisor never answers an index push until its context ends.
type hangingSupervisor struct {
	*fakeSupervisor
	entered chan struct{}
}

func (h hangingSupervisor) ImportMarket(ctx context.Context, _ string, _ []byte, _ string) error {
	h.entered <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

// TestHungSupervisorBlocksNoRefresh: the push runs in the background, so
// a supervisor that never answers blocks neither Add nor Refresh, and
// Close cancels the push.
func TestHungSupervisorBlocksNoRefresh(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, appPkg("demo", "1.0.0")))
	sup := hangingSupervisor{newFakeSupervisor(p.pk.ID()), make(chan struct{}, 4)}
	apps := &SupervisorApps{Client: sup, Sources: e.src}
	e.src.OnIndex = apps.OnIndex
	src := e.add(t, p, "")
	<-sup.entered // the push hangs; Add has returned
	p.publish(indexOf(2, appPkg("demo", "1.1.0", "1.0.0")))
	done := make(chan error, 1)
	go func() { done <- e.src.Refresh(ctx, src.ID) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("refresh blocked by the supervisor")
	}
	closed := make(chan struct{})
	go func() { e.src.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close blocked by the supervisor")
	}
}

func TestIndexPushedOnRefresh(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	withApps, pluginsOnly, untrusted := newPublisher(t), newPublisher(t), newPublisher(t)
	withApps.publish(indexOf(3, appPkg("demo", "1.0.0"), pkg("shelly", "Shelly", "1.0.0")))
	pluginsOnly.publish(indexOf(1, pkg("hue", "Hue", "1.0.0")))
	untrusted.publish(indexOf(1, appPkg("other", "1.0.0")))
	sup := newFakeSupervisor(withApps.pk.ID(), pluginsOnly.pk.ID())
	apps := &SupervisorApps{Client: sup, Sources: e.src}
	e.src.OnIndex = apps.OnIndex

	src := e.add(t, withApps, "")
	e.add(t, pluginsOnly, "")
	e.add(t, untrusted, "")
	e.src.Wait() // the hook runs in the background
	if pushes, _ := sup.state(); !slices.Equal(pushes, []string{withApps.pk.ID()}) {
		t.Fatalf("pushes after add = %v", pushes)
	}
	// A refresh with a new serial pushes again.
	withApps.publish(indexOf(4, appPkg("demo", "1.1.0", "1.0.0")))
	if err := e.src.Refresh(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	e.src.Wait()
	if pushes, _ := sup.state(); len(pushes) != 2 || sup.imports[withApps.pk.ID()] != 4 {
		t.Fatalf("pushes after refresh = %v %v", pushes, sup.imports)
	}
	// Up to date: the checker round pushes nothing.
	apps.Sync(ctx)
	if pushes, _ := sup.state(); len(pushes) != 2 {
		t.Fatalf("pushes after sync = %v", pushes)
	}
	// The supervisor restarts with an empty state directory: re-pushed.
	sup.mu.Lock()
	sup.imports = map[string]int64{}
	sup.mu.Unlock()
	apps.Sync(ctx)
	if pushes, _ := sup.state(); len(pushes) != 3 || sup.imports[withApps.pk.ID()] != 4 || len(sup.imports) != 1 {
		t.Fatalf("pushes after restart = %v %v", pushes, sup.imports)
	}
}

func TestInstallerAppInstallUpdate(t *testing.T) {
	e := newInstEnv(t)
	ctx := context.Background()
	p := newPublisher(t)
	p.publish(indexOf(1, appPkg("demo", "1.1.0", "1.0.0"), appPkg("uptime-kuma", "1.0.0")))
	sup := newFakeSupervisor(p.pk.ID())
	var synced []string
	var smu sync.Mutex
	e.inst.d.Apps = &SupervisorApps{Client: sup, Sources: e.src, PollInterval: 1,
		Catalog: []supervisor.CatalogEntry{{ID: "uptime-kuma"}},
		AfterChange: func(_ context.Context, removed string) error {
			smu.Lock()
			synced = append(synced, removed)
			smu.Unlock()
			return nil
		}}
	src := e.add(t, p, "") // no OnIndex hook: Install pushes the index itself
	kid := p.pk.ID()

	// An ID of the embedded catalog is refused before any job runs.
	if _, err := e.inst.Install(ctx, admin, src.ID, TypeApp, "uptime-kuma", ""); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("catalog id: %v", err)
	}
	jobID, err := e.inst.Install(ctx, admin, src.ID, TypeApp, "demo", "1.0.0")
	e.mustSucceed(t, jobID, err)
	if in := e.installedRow(t, TypeApp, "demo"); in.Version != "1.0.0" || in.SourceID != src.ID || in.State != StateInstalled {
		t.Fatalf("row after install %+v", in)
	}
	jobID, err = e.inst.Update(ctx, admin, TypeApp, "demo", "")
	e.mustSucceed(t, jobID, err)
	if in := e.installedRow(t, TypeApp, "demo"); in.Version != "1.1.0" || in.PreviousVersion != "1.0.0" {
		t.Fatalf("row after update %+v", in)
	}
	jobID, err = e.inst.Rollback(ctx, admin, TypeApp, "demo")
	e.mustSucceed(t, jobID, err)
	if in := e.installedRow(t, TypeApp, "demo"); in.Version != "1.0.0" || in.PreviousVersion != "1.1.0" {
		t.Fatalf("row after rollback %+v", in)
	}
	// A failed supervisor job leaves the installed version recorded.
	sup.mu.Lock()
	sup.failNext = "start new container: kaputt"
	sup.mu.Unlock()
	jobID, err = e.inst.Update(ctx, admin, TypeApp, "demo", "1.1.0")
	// The supervisor's reason reaches the job (ErrApp), not the generic text.
	if j := e.wait(t, jobID, err); !strings.Contains(j.Error, "start new container: kaputt") {
		t.Fatalf("failed update reported %+v", j)
	}
	if in := e.installedRow(t, TypeApp, "demo"); in.Version != "1.0.0" || in.State != StateInstalled {
		t.Fatalf("row after failed update %+v", in)
	}
	jobID, err = e.inst.Remove(ctx, admin, TypeApp, "demo", false)
	e.mustSucceed(t, jobID, err)
	if _, err := e.src.GetInstalled(ctx, TypeApp, "demo"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("row after remove: %v", err)
	}
	_, calls := sup.state()
	want := []string{"install demo " + kid + " 1.0.0", "update demo 1.1.0", "update demo 1.0.0",
		"update demo 1.1.0", "remove demo false"}
	if !slices.Equal(calls, want) {
		t.Errorf("supervisor calls = %q", calls)
	}
	smu.Lock()
	defer smu.Unlock()
	if len(synced) != 5 || synced[4] != "demo" || synced[0] != "" {
		t.Errorf("app records synced = %q", synced)
	}
}
