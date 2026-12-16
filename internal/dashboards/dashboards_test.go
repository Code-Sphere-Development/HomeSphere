package dashboards

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDefaultDashboardsCreatedOnce(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := f.svc.EnsureDefaults(ctx); err != nil {
			t.Fatal(err)
		}
	}
	list, err := f.svc.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range list {
		got = append(got, d.Template+"/"+d.Title+"/"+d.Slug)
		if !d.ShowInSidebar {
			t.Errorf("%s not in sidebar", d.Title)
		}
	}
	want := []string{"lighting/Beleuchtung/beleuchtung", "energy/Energie/energie", "todo/Aufgaben/aufgaben", "calendar/Kalender/kalender", "media/Medien/medien",
		"security/Sicherheit/sicherheit", "climate/Raumklima/raumklima", "covers/Rollläden/rolllaeden", "health/Wartung/Health/wartung-health", "map/Karte/karte"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] got %q want %q", i, got[i], want[i])
		}
	}
	// Only admins may open them until access is given.
	if f.svc.CanOpen(ctx, KindDashboard, list[0].ID, sub(f.user("anna"))) {
		t.Fatal("defaults are admin-only")
	}
	// A deleted default stays deleted across restarts.
	if err := f.svc.Delete(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ = f.svc.List(ctx); len(list) != 9 {
		t.Fatalf("deleted default came back: %d", len(list))
	}
}

// An installation from before the Energie dashboard gets it once; deleted,
// it stays deleted.
func TestLateDefaultCreatedOnceOnExistingInstall(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// As an older version left it: defaults done, no Energie dashboard.
	if _, err := f.svc.db.ExecContext(ctx, `INSERT INTO dashboard_flags(name) VALUES (?)`, flagDefaultsRun); err != nil {
		t.Fatal(err)
	}
	energy := func() []Dashboard {
		list, err := f.svc.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []Dashboard
		for _, d := range list {
			if d.Template == TemplateEnergy {
				out = append(out, d)
			}
		}
		return out
	}
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	got := energy()
	if len(got) != 1 || !got[0].ShowInSidebar {
		t.Fatalf("energy dashboards %+v", got)
	}
	if err := f.svc.Delete(ctx, got[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if got := energy(); len(got) != 0 {
		t.Fatalf("deleted energy dashboard came back: %+v", got)
	}
}

func TestDeletedTemplateStillOffered(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := f.svc.GetBySlug(ctx, "medien")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	tpls, err := f.svc.Templates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	byID := map[string]TemplateInfo{}
	for _, tp := range tpls {
		ids = append(ids, tp.ID)
		byID[tp.ID] = tp
	}
	wantIDs := []string{"lighting", "energy", "todo", "calendar", "media", "security", "climate", "covers", "health", "map"}
	if len(ids) != len(wantIDs) {
		t.Fatalf("templates %v", ids)
	}
	for i := range wantIDs {
		if ids[i] != wantIDs[i] {
			t.Fatalf("order %v", ids)
		}
	}
	if byID["media"].Exists || !byID["lighting"].Exists {
		t.Errorf("exists flags wrong: %+v", byID)
	}
	for _, id := range []string{"energy", "todo", "calendar"} {
		if !byID[id].Available {
			t.Errorf("%s must be available", id)
		}
	}
	// Creatable again from the template; an unknown one is not.
	if _, err := f.svc.Create(ctx, NewDashboard{Template: "media", ShowInSidebar: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Create(ctx, NewDashboard{Template: "media", ShowInSidebar: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second media: %v", err)
	}
	if _, err := f.svc.Create(ctx, NewDashboard{Template: "energy", ShowInSidebar: true}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second energy: %v", err)
	}
	if _, err := f.svc.Create(ctx, NewDashboard{Template: "nonexistent", ShowInSidebar: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown template: %v", err)
	}
}

func TestSlugUniqueness(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b := f.dash("Wohnzimmer"), f.dash("Wohnzimmer")
	k := f.dash("Küche")
	if a.Slug != "wohnzimmer" || b.Slug != "wohnzimmer-2" || k.Slug != "kueche" {
		t.Fatalf("slugs %q %q %q", a.Slug, b.Slug, k.Slug)
	}
	if c := f.dash("Wohnzimmer"); c.Slug != "wohnzimmer-3" {
		t.Fatalf("third: %q", c.Slug)
	}
	// Reserved slugs are never generated and never accepted.
	if d := f.dash("Admin"); d.Slug != "admin-2" {
		t.Fatalf("admin: %q", d.Slug)
	}
	for _, s := range []string{"new", "admin", "templates", "Bad Slug", "-x", ""} {
		_, err := f.svc.Create(ctx, NewDashboard{Title: "T", Slug: s, ShowInSidebar: true})
		if s == "" {
			if err != nil {
				t.Errorf("empty slug means generate: %v", err)
			}
			continue
		}
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("slug %q: %v", s, err)
		}
	}
	// Changing the slug must stay unique.
	if _, err := f.svc.Update(ctx, b.ID, Patch{Slug: ptr("kueche")}); !errors.Is(err, ErrConflict) {
		t.Fatalf("slug clash: %v", err)
	}
	u, err := f.svc.Update(ctx, b.ID, Patch{Slug: ptr("wz"), Title: ptr("WZ")})
	if err != nil || u.Slug != "wz" || u.Title != "WZ" {
		t.Fatalf("update: %+v %v", u, err)
	}
	// Keeping the own slug is not a clash.
	if _, err := f.svc.Update(ctx, b.ID, Patch{Slug: ptr("wz")}); err != nil {
		t.Fatal(err)
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Wohnzimmer": "wohnzimmer", "Küche": "kueche", "Äpfel & Öl über Straße": "aepfel-oel-ueber-strasse",
		"  --Hi!!  ": "hi", "Wartung/Health": "wartung-health", "日本": "dashboard",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
	long := Slugify("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if len(long) != 48 {
		t.Errorf("len %d", len(long))
	}
}

func TestDeleteDashboardRemovesDependents(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user("anna")
	c := f.client(u.ID)
	d := f.dash("X")
	if err := f.svc.SetAccess(ctx, KindDashboard, d.ID, []AccessEntry{{UserID: u.ID, Allowed: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetLayout(ctx, d.ID, FFPhone, 0, EmptyLayout(), noRefs{}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetNavPrefs(ctx, sub(u), "", []NavPref{{DashboardID: d.ID, Visible: ptr(false)}}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetStart(ctx, sub(u), c.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Delete(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"access_entries", "dashboard_layouts", "nav_prefs", "start_prefs"} {
		var n int
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM ` + tbl).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows left (%v)", tbl, n, err)
		}
	}
	if err := f.svc.Delete(ctx, d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestDeviceMergedRewritesLayouts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := f.dash("X")
	lay := singleTab(false, []SectionV2{{ID: "s1", Widgets: []WidgetV2{
		{ID: "w1", Type: "tile", W: 2, H: 1, CapabilityID: "c1", DeviceID: "from"},
		{ID: "w2", Type: "tile", W: 2, H: 1, CapabilityID: "c2", DeviceID: "other"}}}})
	lay.Tabs[0].Subheader = []SubWidget{{ID: "i1", Type: "info_value", CapabilityID: "c1", DeviceID: "from"}}
	if _, err := f.svc.SetLayout(ctx, d.ID, FFDesktop, 0, lay, noRefs{}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.HandleDeviceMerged(ctx, "from", "into"); err != nil {
		t.Fatal(err)
	}
	got, ok, err := f.svc.StoredLayout(ctx, d.ID, FFDesktop)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	w := got.Layout.Tabs[0].Sections[0].Widgets
	if w[0].DeviceID != "into" || w[1].DeviceID != "other" || got.Revision != 2 {
		t.Fatalf("%+v rev %d", w, got.Revision)
	}
	if sub := got.Layout.Tabs[0].Subheader; len(sub) != 1 || sub[0].DeviceID != "into" {
		t.Fatalf("subheader not rewritten: %+v", sub)
	}
}

// TestDeviceMergedReportsUnreadableLayout: a broken stored layout is
// reported (not swallowed) but does not stop the others.
func TestDeviceMergedReportsUnreadableLayout(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	bad, good := f.dash("Kaputt"), f.dash("Gut")
	// A v1 layout of the good dashboard is converted while rewriting.
	if _, err := f.db.Exec(`INSERT INTO dashboard_layouts(dashboard_id, form_factor, layout_json) VALUES (?,?,?), (?,?,?)`,
		bad.ID, "desktop", `{"sections": from}`,
		good.ID, "desktop", `{"sections":[{"title":"","area_id":"","compact":false,"widgets":[{"kind":"capability","capability_id":"c1","device_id":"from","read_only":false}]}]}`); err != nil {
		t.Fatal(err)
	}
	err := f.svc.HandleDeviceMerged(ctx, "from", "into")
	if err == nil || !strings.Contains(err.Error(), bad.ID) {
		t.Fatalf("error %v should name the broken layout", err)
	}
	got, ok, serr := f.svc.StoredLayout(ctx, good.ID, FFDesktop)
	if serr != nil || !ok || got.Layout.Tabs[0].Sections[0].Widgets[0].DeviceID != "into" || got.Layout.Version != 3 {
		t.Fatalf("good layout not rewritten: %+v %v %v", got, ok, serr)
	}
}

func ptr[T any](v T) *T { return &v }

// An installation from before the Rollläden dashboard gets it once; deleted,
// it stays deleted. Existing dashboards stay untouched.
func TestCoversDashboardAddedOnceOnExistingInstall(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.db.ExecContext(ctx, `INSERT INTO dashboard_flags(name) VALUES (?), (?), (?)`, flagDefaultsRun, "default_added:"+TemplateEnergy, "default_added:"+TemplateMap); err != nil {
		t.Fatal(err)
	}
	own := f.dash("Mein")
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := f.svc.GetBySlug(ctx, "rolllaeden")
	if err != nil || d.Template != TemplateCovers || !d.ShowInSidebar || d.Icon != "mdi:window-shutter" {
		t.Fatalf("covers dashboard %+v, %v", d, err)
	}
	if list, _ := f.svc.List(ctx); len(list) != 2 || list[0].ID != d.ID || list[1].ID != own.ID {
		t.Fatalf("list %+v", list)
	}
	if err := f.svc.Delete(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.GetBySlug(ctx, "rolllaeden"); err != ErrNotFound {
		t.Fatalf("deleted covers dashboard came back: %v", err)
	}
}
