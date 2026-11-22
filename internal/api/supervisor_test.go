package api

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"smarthome/internal/apps"
	appsup "smarthome/internal/apps/supervisor"
	"smarthome/internal/supervisor"
)

const adminSuperPath = "/api/v1/admin/supervisor"

// fakeSuper is a SupervisorClient with fixed answers.
type fakeSuper struct {
	mu        sync.Mutex
	installed []supervisor.Installed
	jobState  string
	err       error
	removeErr error
	jobErr    error
	calls     []string
	tail      int
}

func (f *fakeSuper) rec(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }

func (f *fakeSuper) Status(context.Context) (supervisor.StatusResponse, error) {
	return supervisor.StatusResponse{Docker: true, DockerVersion: "27"}, f.err
}
func (f *fakeSuper) Catalog(context.Context) ([]supervisor.CatalogEntry, error) {
	return []supervisor.CatalogEntry{{ID: "uptime-kuma", Name: "Uptime Kuma", Icon: "activity", Env: map[string]string{"SECRET": "x"}}}, f.err
}
func (f *fakeSuper) Installed(context.Context) ([]supervisor.Installed, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]supervisor.Installed(nil), f.installed...), nil
}
func (f *fakeSuper) job(s string) (string, error) { f.rec(s); return "abc123", f.err }
func (f *fakeSuper) Install(_ context.Context, id string) (string, error) {
	return f.job("install " + id)
}
func (f *fakeSuper) Start(_ context.Context, id string) (string, error) { return f.job("start " + id) }
func (f *fakeSuper) Stop(_ context.Context, id string) (string, error)  { return f.job("stop " + id) }
func (f *fakeSuper) Restart(_ context.Context, id string) (string, error) {
	return f.job("restart " + id)
}
func (f *fakeSuper) Update(_ context.Context, id string) (string, error) {
	return f.job("update " + id)
}
func (f *fakeSuper) Remove(_ context.Context, id string, del bool) (string, error) {
	if f.removeErr != nil {
		return "", f.removeErr
	}
	if del {
		return f.job("remove+data " + id)
	}
	return f.job("remove " + id)
}
func (f *fakeSuper) Logs(_ context.Context, _ string, tail int) ([]string, error) {
	f.mu.Lock()
	f.tail = tail
	f.mu.Unlock()
	return []string{"line"}, f.err
}
func (f *fakeSuper) Job(context.Context, string) (supervisor.JobResponse, error) {
	if f.jobErr != nil {
		return supervisor.JobResponse{}, f.jobErr
	}
	return supervisor.JobResponse{ID: "abc123", State: f.jobState}, f.err
}

func (e *env) withSuper(f *fakeSuper) {
	e.appSvc.Super = f
	e.appSvc.PollInterval = time.Millisecond
	e.t.Cleanup(e.appSvc.WaitJobs)
}

func TestAdminSupervisor503WithoutSocket(t *testing.T) {
	e := newEnv(t)
	admin, _ := e.signedIn("admin", true)
	// Not wired at all, and wired with a socket that does not exist.
	for _, withClient := range []bool{false, true} {
		if withClient {
			e.appSvc.Super = appsup.NewClient(filepath.Join(t.TempDir(), "none.sock"))
		}
		for _, c := range []struct{ method, path string }{
			{"GET", adminSuperPath}, {"GET", adminSuperPath + "/apps"}, {"POST", adminSuperPath + "/apps"},
			{"POST", adminSuperPath + "/apps/uptime-kuma/start"}, {"DELETE", adminSuperPath + "/apps/uptime-kuma"},
			{"GET", adminSuperPath + "/apps/uptime-kuma/logs"}, {"GET", adminSuperPath + "/jobs/abc"},
		} {
			r := admin.do(c.method, c.path, map[string]any{"catalog_id": "uptime-kuma"})
			if r.status != 503 || r.errCode() != "supervisor_unavailable" {
				t.Fatalf("withClient=%v %s %s: %d %s", withClient, c.method, c.path, r.status, r.raw)
			}
		}
	}
}

func TestAdminSupervisorNonAdmin403(t *testing.T) {
	e := newEnv(t)
	e.withSuper(&fakeSuper{})
	anna, _ := e.signedIn("anna", false)
	for _, c := range []struct{ method, path string }{
		{"GET", adminSuperPath}, {"GET", adminSuperPath + "/apps"}, {"POST", adminSuperPath + "/apps"},
		{"POST", adminSuperPath + "/apps/uptime-kuma/start"}, {"POST", adminSuperPath + "/apps/uptime-kuma/stop"},
		{"POST", adminSuperPath + "/apps/uptime-kuma/restart"}, {"POST", adminSuperPath + "/apps/uptime-kuma/update"},
		{"DELETE", adminSuperPath + "/apps/uptime-kuma"}, {"GET", adminSuperPath + "/apps/uptime-kuma/logs"},
		{"GET", adminSuperPath + "/jobs/abc"},
	} {
		if r := anna.do(c.method, c.path, map[string]any{}); r.status != 403 {
			t.Fatalf("%s %s: %d %s", c.method, c.path, r.status, r.raw)
		}
	}
}

func TestAdminSupervisorInfo(t *testing.T) {
	e := newEnv(t)
	e.withSuper(&fakeSuper{})
	admin, _ := e.signedIn("admin", true)
	r := admin.do("GET", adminSuperPath, nil)
	cat := listOf(r, "catalog")
	if r.status != 200 || r.body["available"] != true || len(cat) != 1 || cat[0]["id"] != "uptime-kuma" {
		t.Fatalf("info: %d %s", r.status, r.raw)
	}
	if _, leaked := cat[0]["env"]; leaked {
		t.Fatalf("catalog leaks env: %s", r.raw)
	}
}

func TestAdminInstallAudited(t *testing.T) {
	e := newEnv(t)
	f := &fakeSuper{jobState: supervisor.JobDone, installed: []supervisor.Installed{{CatalogID: "uptime-kuma", Name: "Uptime Kuma", HostPort: 18100}}}
	e.withSuper(f)
	admin, _ := e.signedIn("admin", true)

	for _, body := range []any{map[string]any{}, map[string]any{"catalog_id": "../x"}, map[string]any{"catalog_id": "uptime-kuma", "x": 1}} {
		if r := admin.do("POST", adminSuperPath+"/apps", body); r.status != 400 {
			t.Fatalf("body %v: %d %s", body, r.status, r.raw)
		}
	}
	r := admin.do("POST", adminSuperPath+"/apps", map[string]any{"catalog_id": "uptime-kuma"})
	if r.status != 202 || r.body["job_id"] != "abc123" {
		t.Fatalf("install: %d %s", r.status, r.raw)
	}
	if !e.hasAudit("app.install", "") {
		t.Fatal("audit app.install missing")
	}
	for _, en := range e.auditEntries() {
		if en.Action == "app.install" && (en.TargetKind != "app" || en.TargetID != "uptime-kuma") {
			t.Fatalf("audit target: %+v", en)
		}
	}
	// The follow-up reconciles: the app record appears.
	e.appSvc.waitIdle()
	list, err := e.appSvc.Store.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Kind != apps.KindInstalled || list[0].UpstreamURL != "http://127.0.0.1:18100" {
		t.Fatalf("apps: %+v, %v", list, err)
	}
}

func TestAdminSupervisorOpsAudited(t *testing.T) {
	e := newEnv(t)
	f := &fakeSuper{jobState: supervisor.JobFailed}
	e.withSuper(f)
	admin, _ := e.signedIn("admin", true)
	for _, c := range []struct{ path, action, call string }{
		{"/apps/uptime-kuma/start", "app.start", "start uptime-kuma"},
		{"/apps/uptime-kuma/stop", "app.stop", "stop uptime-kuma"},
		{"/apps/uptime-kuma/restart", "app.restart", "restart uptime-kuma"},
		{"/apps/uptime-kuma/update", "app.update_image", "update uptime-kuma"},
	} {
		if r := admin.do("POST", adminSuperPath+c.path, nil); r.status != 202 {
			t.Fatalf("%s: %d %s", c.path, r.status, r.raw)
		}
		if !e.hasAudit(c.action, "") {
			t.Fatalf("audit %s missing", c.action)
		}
	}
	if r := admin.do("DELETE", adminSuperPath+"/apps/uptime-kuma?delete_data=true", nil); r.status != 202 {
		t.Fatalf("remove: %d %s", r.status, r.raw)
	}
	if r := admin.do("DELETE", adminSuperPath+"/apps/uptime-kuma?delete_data=maybe", nil); r.status != 400 {
		t.Fatalf("bad delete_data: %d", r.status)
	}
	if r := admin.do("POST", adminSuperPath+"/apps/Bad_ID/start", nil); r.status != 400 {
		t.Fatalf("bad id: %d", r.status)
	}
	if !e.hasAudit("app.remove", "") {
		t.Fatal("audit app.remove missing")
	}
	e.appSvc.waitIdle()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls[len(f.calls)-1] != "remove+data uptime-kuma" {
		t.Fatalf("calls: %v", f.calls)
	}
}

func TestAdminSupervisorErrorMapping(t *testing.T) {
	e := newEnv(t)
	f := &fakeSuper{}
	e.withSuper(f)
	admin, _ := e.signedIn("admin", true)
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{appsup.ErrNotFound, 404, "not_found"},
		{appsup.ErrBusy, 409, "busy"},
		{appsup.ErrAlreadyInstalled, 409, "already_installed"},
		{appsup.ErrNotInstalled, 409, "not_installed"},
		{appsup.ErrUnavailable, 503, "supervisor_unavailable"},
		{&appsup.Error{Status: 500, Code: "internal", Message: "x"}, 502, "supervisor_error"},
	} {
		f.err = c.err
		r := admin.do("POST", adminSuperPath+"/apps/uptime-kuma/start", nil)
		if r.status != c.status || r.errCode() != c.code {
			t.Fatalf("%v: %d %s", c.err, r.status, r.raw)
		}
	}
}

func TestAdminSupervisorLogsTailClamped(t *testing.T) {
	e := newEnv(t)
	f := &fakeSuper{}
	e.withSuper(f)
	admin, _ := e.signedIn("admin", true)
	for q, want := range map[string]int{"": 200, "?tail=5": 5, "?tail=0": 1, "?tail=99999": 1000} {
		if r := admin.do("GET", adminSuperPath+"/apps/uptime-kuma/logs"+q, nil); r.status != 200 {
			t.Fatalf("%q: %d %s", q, r.status, r.raw)
		}
		f.mu.Lock()
		got := f.tail
		f.mu.Unlock()
		if got != want {
			t.Fatalf("tail %q = %d, want %d", q, got, want)
		}
	}
	if r := admin.do("GET", adminSuperPath+"/apps/uptime-kuma/logs?tail=x", nil); r.status != 400 {
		t.Fatalf("bad tail: %d", r.status)
	}
}

func TestRemoveJobDeletesInstalledApp(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	f := &fakeSuper{jobState: supervisor.JobDone}
	e.withSuper(f)
	admin, _ := e.signedIn("admin", true)
	a, err := e.appSvc.Store.Create(ctx, apps.NewApp{Name: "Kuma", UpstreamURL: "http://h", Kind: apps.KindInstalled, CatalogID: "uptime-kuma"})
	if err != nil {
		t.Fatal(err)
	}
	// A failed remove job keeps the record.
	f.jobState = supervisor.JobFailed
	f.installed = []supervisor.Installed{{CatalogID: "uptime-kuma", HostPort: 18100}}
	if r := admin.do("DELETE", adminSuperPath+"/apps/uptime-kuma", nil); r.status != 202 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	e.appSvc.waitIdle()
	if _, err := e.appSvc.Store.Get(ctx, a.ID); err != nil {
		t.Fatalf("record gone after failed job: %v", err)
	}
	// A successful one deletes it, and the reconcile does not bring it back.
	f.jobState = supervisor.JobDone
	f.installed = nil
	if r := admin.do("DELETE", adminSuperPath+"/apps/uptime-kuma", nil); r.status != 202 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	e.appSvc.waitIdle()
	if list, _ := e.appSvc.Store.List(ctx); len(list) != 0 {
		t.Fatalf("apps: %+v", list)
	}
}

func TestRemoveOrphanRecordRetry(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	f := &fakeSuper{removeErr: appsup.ErrNotInstalled}
	e.withSuper(f)
	admin, _ := e.signedIn("admin", true)
	a, err := e.appSvc.Store.Create(ctx, apps.NewApp{Name: "Kuma", UpstreamURL: "http://h", Kind: apps.KindInstalled, CatalogID: "uptime-kuma"})
	if err != nil {
		t.Fatal(err)
	}
	// The supervisor still lists the app: the 409 stays, the record too.
	f.installed = []supervisor.Installed{{CatalogID: "uptime-kuma", HostPort: 18100}}
	if r := admin.do("DELETE", adminSuperPath+"/apps/uptime-kuma", nil); r.status != 409 || r.errCode() != "not_installed" {
		t.Fatalf("listed: %d %s", r.status, r.raw)
	}
	if _, err := e.appSvc.Store.Get(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	// Gone from the supervisor: the retry clears the record.
	f.installed = nil
	r := admin.do("DELETE", adminSuperPath+"/apps/uptime-kuma", nil)
	if r.status != 200 || r.body["removed"] != true {
		t.Fatalf("orphan: %d %s", r.status, r.raw)
	}
	if _, err := e.appSvc.Store.Get(ctx, a.ID); err == nil {
		t.Fatal("record kept")
	}
	if !e.hasAudit("app.remove", "") {
		t.Fatal("audit app.remove missing")
	}
	// Nothing left to clear: plain 409 again.
	if r := admin.do("DELETE", adminSuperPath+"/apps/uptime-kuma", nil); r.status != 409 {
		t.Fatalf("again: %d %s", r.status, r.raw)
	}
}

func TestLostRemoveJobClearsOnlyUnlistedApp(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	f := &fakeSuper{jobErr: appsup.ErrNotFound}
	e.withSuper(f)
	admin, _ := e.signedIn("admin", true)
	a, err := e.appSvc.Store.Create(ctx, apps.NewApp{Name: "Kuma", UpstreamURL: "http://h", Kind: apps.KindInstalled, CatalogID: "uptime-kuma"})
	if err != nil {
		t.Fatal(err)
	}
	f.installed = []supervisor.Installed{{CatalogID: "uptime-kuma", HostPort: 18100}}
	if r := admin.do("DELETE", adminSuperPath+"/apps/uptime-kuma", nil); r.status != 202 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	e.appSvc.waitIdle()
	if _, err := e.appSvc.Store.Get(ctx, a.ID); err != nil {
		t.Fatalf("listed app lost its record: %v", err)
	}
	f.mu.Lock()
	f.installed = nil
	f.mu.Unlock()
	if r := admin.do("DELETE", adminSuperPath+"/apps/uptime-kuma", nil); r.status != 202 {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	e.appSvc.waitIdle()
	if _, err := e.appSvc.Store.Get(ctx, a.ID); err == nil {
		t.Fatal("record kept although the app is gone")
	}
}

func TestWaitJobsRefusesNewFollowers(t *testing.T) {
	e := newEnv(t)
	f := &fakeSuper{jobState: supervisor.JobDone}
	e.withSuper(f)
	e.appSvc.WaitJobs()
	ran := false
	e.appSvc.goFollower(func() { ran = true })
	e.appSvc.waitIdle()
	if ran {
		t.Fatal("follower started after WaitJobs")
	}
}
