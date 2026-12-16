package dashboards

import (
	"context"
	"testing"
)

// An installation from before the Karte dashboard gets it once, at the end of
// the standard dashboards; deleted, it stays deleted.
func TestMapDashboardAddedOnceOnExistingInstall(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.db.ExecContext(ctx, `INSERT INTO dashboard_flags(name) VALUES (?), (?), (?)`,
		flagDefaultsRun, "default_added:"+TemplateEnergy, "default_added:"+TemplateCovers); err != nil {
		t.Fatal(err)
	}
	own := f.dash("Mein")
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	d, err := f.svc.GetBySlug(ctx, "karte")
	if err != nil || d.Template != TemplateMap || !d.ShowInSidebar || d.Icon != "mdi:map" || d.Title != "Karte" {
		t.Fatalf("map dashboard %+v, %v", d, err)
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
	if _, err := f.svc.GetBySlug(ctx, "karte"); err != ErrNotFound {
		t.Fatalf("deleted map dashboard came back: %v", err)
	}
}

// A fresh installation has the Karte dashboard after all the others.
func TestMapDashboardLastOfTheDefaults(t *testing.T) {
	if got := defaultTemplates[len(defaultTemplates)-1]; got != TemplateMap {
		t.Fatalf("last default template %q", got)
	}
	if got := templates[len(templates)-1].ID; got != TemplateMap {
		t.Fatalf("last template %q", got)
	}
}

// The layout is one map widget over the full width; phones scroll, the
// others scale the rows to the window.
func TestGenerateMap(t *testing.T) {
	for _, tc := range []struct {
		ff   FormFactor
		fit  bool
		w, h int
	}{{FFPhone, false, 4, 12}, {FFTablet, true, 8, 9}, {FFDesktop, true, 12, 9}} {
		l := Generate(TemplateMap, nil, nil, tc.ff)
		secs := l.Tabs[0].Sections
		if l.Fit != tc.fit || len(secs) != 1 || len(secs[0].Widgets) != 1 {
			t.Fatalf("%s: %+v", tc.ff, l)
		}
		w := secs[0].Widgets[0]
		if w.Type != "map" || w.W != tc.w || w.H != tc.h || w.CapabilityID != "" || w.DeviceID != "" {
			t.Errorf("%s: %+v", tc.ff, w)
		}
		if len(l.Tabs[0].Subheader) != 0 {
			t.Errorf("%s: subheader %v", tc.ff, l.Tabs[0].Subheader)
		}
	}
}
