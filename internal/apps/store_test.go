package apps

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"smarthome/internal/dashboards"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

type fixture struct {
	t        *testing.T
	db       *store.DB
	dash     *dashboards.Service
	st       *Store
	platform string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: db, dash: dashboards.New(db), platform: "https://home.example.org"}
	f.st = NewStore(db, f.dash, DefaultPortRange, func(context.Context) string { return f.platform })
	return f
}

func (f *fixture) create(name string) App {
	f.t.Helper()
	a, err := f.st.Create(context.Background(), NewApp{Name: name, UpstreamURL: "http://10.0.0.5:3000"})
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

func TestCreateAssignsLowestFreePort(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b := f.create("One"), f.create("Two")
	if a.Port != 8100 || b.Port != 8101 {
		t.Fatalf("ports %d, %d", a.Port, b.Port)
	}
	if a.Slug != "one" || a.Kind != KindExternal || a.OpenMode != OpenFrame || a.Icon != "app" {
		t.Fatalf("defaults: %+v", a)
	}
	if err := f.st.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if c := f.create("Three"); c.Port != 8100 {
		t.Fatalf("freed port not reused: %d", c.Port)
	}
	if c := f.create("Two"); c.Slug != "two-2" {
		t.Fatalf("slug %q", c.Slug)
	}
}

func TestExactlyOneOfPortHostname(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: "http://h", Port: 8105, Hostname: "x.example.org"})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("both: %v", err)
	}
	a, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: "http://h", Hostname: "x.example.org"})
	if err != nil || a.Port != 0 || a.Hostname != "x.example.org" {
		t.Fatalf("hostname mode: %+v %v", a, err)
	}
	// Update must keep exactly one.
	zero, empty := 0, ""
	if _, err := f.st.Update(ctx, a.ID, Patch{Hostname: &empty}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("neither: %v", err)
	}
	port := 8110
	if _, err := f.st.Update(ctx, a.ID, Patch{Port: &port}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("both after update: %v", err)
	}
	u, err := f.st.Update(ctx, a.ID, Patch{Port: &port, Hostname: &empty})
	if err != nil || u.Port != 8110 || u.Hostname != "" {
		t.Fatalf("switch to port: %+v %v", u, err)
	}
	host := "Y.example.org"
	u, err = f.st.Update(ctx, a.ID, Patch{Port: &zero, Hostname: &host})
	if err != nil || u.Port != 0 || u.Hostname != "y.example.org" {
		t.Fatalf("switch to hostname: %+v %v", u, err)
	}
}

func TestUpstreamURLValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, u := range []string{"ftp://h", "http://user:pw@h", "http://", "http://h?q", "http://h/p#f", "h:80", ""} {
		if _, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: u}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", u, err)
		}
	}
	for _, u := range []string{"http://h", "https://h:8443/sub/path"} {
		if _, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: u}); err != nil {
			t.Errorf("%q: %v", u, err)
		}
	}
	a := f.create("y")
	bad := "http://h?q"
	if _, err := f.st.Update(ctx, a.ID, Patch{UpstreamURL: &bad}); !errors.Is(err, ErrInvalid) {
		t.Errorf("update: %v", err)
	}
}

func TestHostnameRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, h := range []string{"10.0.0.1", "::1", "home.example.org", "HOME.example.org", "a_b.example.org", "-a.example.org"} {
		if _, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: "http://h", Hostname: h}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", h, err)
		}
	}
	a, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: "http://h", Hostname: "Grafana.Example.org"})
	if err != nil || a.Hostname != "grafana.example.org" {
		t.Fatalf("lower-case: %+v %v", a, err)
	}
	if _, err := f.st.Create(ctx, NewApp{Name: "y", UpstreamURL: "http://h", Hostname: "grafana.example.org"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("taken: %v", err)
	}
	// Without a platform URL hostnames are refused.
	f.platform = ""
	if _, err := f.st.Create(ctx, NewApp{Name: "z", UpstreamURL: "http://h", Hostname: "z.example.org"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no platform url: %v", err)
	}
}

func TestPortOutOfRangeAndTaken(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, p := range []int{8099, 8200, 80} {
		if _, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: "http://h", Port: p}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d: %v", p, err)
		}
	}
	if _, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: "http://h", Port: 8150}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Create(ctx, NewApp{Name: "y", UpstreamURL: "http://h", Port: 8150}); !errors.Is(err, ErrConflict) {
		t.Fatalf("taken: %v", err)
	}
	b := f.create("b")
	taken := 8150
	if _, err := f.st.Update(ctx, b.ID, Patch{Port: &taken}); !errors.Is(err, ErrConflict) {
		t.Fatalf("update taken: %v", err)
	}
}

func TestListOrder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	mk := func(name string, pos int) {
		if _, err := f.st.Create(ctx, NewApp{Name: name, UpstreamURL: "http://h", Position: pos}); err != nil {
			t.Fatal(err)
		}
	}
	mk("zeta", 0)
	mk("Beta", 1)
	mk("alpha", 1)
	mk("Alpha", 1) // same lower-case name as "alpha": ID decides
	mk("first", -1)
	list, err := f.st.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range list {
		names = append(names, a.Name)
	}
	want := []string{"first", "zeta"}
	if names[0] != want[0] || names[1] != want[1] || names[4] != "Beta" {
		t.Fatalf("order %v", names)
	}
	if list[2].ID >= list[3].ID {
		t.Fatalf("ID tie-break: %v", names)
	}
}

func TestDeleteRemovesAccessEntries(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	ids := identity.NewService(f.db, events.New())
	role, err := ids.CreateRole(ctx, "family", false)
	if err != nil {
		t.Fatal(err)
	}
	a, b := f.create("a"), f.create("b")
	for _, app := range []App{a, b} {
		if err := f.dash.SetAccess(ctx, dashboards.KindApp, app.ID, []dashboards.AccessEntry{{RoleID: role.ID, Allowed: true}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.st.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if e, _ := f.dash.Access(ctx, dashboards.KindApp, a.ID); len(e) != 0 {
		t.Fatalf("entries left: %v", e)
	}
	if e, _ := f.dash.Access(ctx, dashboards.KindApp, b.ID); len(e) != 1 {
		t.Fatalf("other app's entries touched: %v", e)
	}
	if _, err := f.st.Get(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get: %v", err)
	}
	if err := f.st.Delete(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestDeleteInstalledRefused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: "http://h", Kind: KindInstalled}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("installed without catalog id: %v", err)
	}
	a, err := f.st.Create(ctx, NewApp{Name: "Mealie", UpstreamURL: "http://127.0.0.1:18100", Kind: KindInstalled, CatalogID: "mealie"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Create(ctx, NewApp{Name: "M2", UpstreamURL: "http://h", Kind: KindInstalled, CatalogID: "mealie"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("catalog id twice: %v", err)
	}
	if err := f.st.Delete(ctx, a.ID); !errors.Is(err, ErrInstalled) {
		t.Fatalf("delete: %v", err)
	}
	if _, err := f.st.Get(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.st.DeleteInstalled(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Get(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get: %v", err)
	}
}

func TestSetOrderRequiresAll(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b, c := f.create("a"), f.create("b"), f.create("c")
	for _, bad := range [][]string{{a.ID, b.ID}, {a.ID, b.ID, c.ID, c.ID}, {a.ID, a.ID, b.ID}, {a.ID, b.ID, "nope"}, nil} {
		if err := f.st.SetOrder(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v", bad, err)
		}
	}
	if err := f.st.SetOrder(ctx, []string{c.ID, a.ID, b.ID}); err != nil {
		t.Fatal(err)
	}
	list, _ := f.st.List(ctx)
	if list[0].ID != c.ID || list[1].ID != a.ID || list[2].ID != b.ID {
		t.Fatalf("order: %+v", list)
	}
}

func TestPlatformURLSetting(t *testing.T) {
	f := newFixture(t)
	s := settings.New(f.db)
	RegisterSettings(s)
	for _, ok := range []string{`"https://home.example.org"`, `"http://192.168.1.2:8080"`, `""`, `"https://home.example.org/"`} {
		if err := s.Check(SettingPlatformURL, json.RawMessage(ok)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{`"https://h/x"`, `"https://h//"`, `"https://h/x/"`, `"ftp://h"`, `"https://u:p@h"`, `"https://h?q=1"`, `"home.example.org"`, `5`, `null`} {
		if err := s.Check(SettingPlatformURL, json.RawMessage(bad)); !errors.Is(err, settings.ErrInvalidValue) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

// A lone trailing slash of apps.platform_url is accepted and normalized
// away for every reader of the store.
func TestPlatformURLTrailingSlashNormalized(t *testing.T) {
	f := newFixture(t)
	f.platform = "https://home.example.org/"
	if got := f.st.platformHost(context.Background()); got != "https://home.example.org" {
		t.Fatalf("platform host %q", got)
	}
	if _, err := f.st.Create(context.Background(), NewApp{Name: "x", UpstreamURL: "http://h", Hostname: "home.example.org"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("platform host as app hostname: %v", err)
	}
}

func TestUpdateTrimsName(t *testing.T) {
	f := newFixture(t)
	a := f.create("One")
	name := "  " + strings.Repeat("n", maxNameLen) + "  "
	got, err := f.st.Update(context.Background(), a.ID, Patch{Name: &name})
	if err != nil || got.Name != strings.Repeat("n", maxNameLen) {
		t.Fatalf("%q %v", got.Name, err)
	}
}

func TestSlugFallbackIsApp(t *testing.T) {
	f := newFixture(t)
	if a := f.create("!!!"); a.Slug != "app" {
		t.Fatalf("slug %q", a.Slug)
	}
	if a := f.create("Dashboard"); a.Slug != "dashboard" {
		t.Fatalf("slug %q", a.Slug)
	}
}

func TestCreateAppendsAtEnd(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b := f.create("Zed"), f.create("Yak")
	if err := f.st.SetOrder(ctx, []string{a.ID, b.ID}); err != nil {
		t.Fatal(err)
	}
	c := f.create("Alpha")
	list, _ := f.st.List(ctx)
	if len(list) != 3 || list[2].ID != c.ID || c.Position != 2 {
		t.Fatalf("new app not last: %+v", list)
	}
}

func TestHostnameInUse(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.st.Create(ctx, NewApp{Name: "g", UpstreamURL: "http://h", Hostname: "grafana.example.org"}); err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]bool{
		"https://Grafana.Example.org": true, "http://grafana.example.org:8080/": true,
		"https://home.example.org": false, "": false,
	} {
		if got, err := f.st.HostnameInUse(ctx, raw); err != nil || got != want {
			t.Errorf("%q: %v %v", raw, got, err)
		}
	}
}

// A trailing dot names the same host: it neither lets the platform take an
// app's host nor an app the platform's.
func TestTrailingDotHostsCompareEqual(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.st.Create(ctx, NewApp{Name: "g", UpstreamURL: "http://h", Hostname: "grafana.example.org"}); err != nil {
		t.Fatal(err)
	}
	if used, err := f.st.HostnameInUse(ctx, "https://grafana.example.org./"); err != nil || !used {
		t.Fatalf("platform url with trailing dot: %v %v", used, err)
	}
	f.platform = "https://home.example.org./"
	for _, h := range []string{"home.example.org", "home.example.org."} {
		if _, err := f.st.Create(ctx, NewApp{Name: "x", UpstreamURL: "http://h", Hostname: h}); !errors.Is(err, ErrInvalid) {
			t.Errorf("app hostname %q next to a dotted platform url: %v", h, err)
		}
	}
}
