package market

import (
	"context"
	"testing"
)

func names(v []PackageView) []string {
	var out []string
	for _, x := range v {
		out = append(out, x.Package.ID)
	}
	return out
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCatalogSortDefaultNameThenRating(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	ctx := context.Background()
	mk := func(id, de, en string, avg float64, count int, released string) Package {
		x := pkg(id, de, "1.0.0")
		x.Name = map[string]string{"de": de, "en": en}
		x.Rating = &Rating{Average: avg, Count: count}
		x.Versions[0].Released = released
		return x
	}
	empty := Package{Type: "plugin", ID: "no-versions", Name: map[string]string{"de": "A"}}
	p.publish(indexOf(1,
		mk("p-b", "Zebra", "Alpha", 4.0, 3, "2026-01-01"),
		mk("p-a", "apfel", "Zulu", 4.0, 10, "2026-03-01"),
		mk("p-c", "Mango", "Mango", 5.0, 1, "2026-02-01"),
		empty,
	))
	e.add(t, p, "q")

	got, err := e.src.Catalog(ctx, Filter{}, "de")
	if err != nil || !eq(names(got), []string{"p-a", "p-c", "p-b"}) {
		t.Fatalf("name de: %v %v", names(got), err)
	}
	got, _ = e.src.Catalog(ctx, Filter{}, "en")
	if !eq(names(got), []string{"p-b", "p-c", "p-a"}) {
		t.Fatalf("name en: %v", names(got))
	}
	got, _ = e.src.Catalog(ctx, Filter{Sort: "rating"}, "de")
	if !eq(names(got), []string{"p-c", "p-a", "p-b"}) {
		t.Fatalf("rating: %v", names(got))
	}
	got, _ = e.src.Catalog(ctx, Filter{Sort: "updated"}, "de")
	if !eq(names(got), []string{"p-a", "p-c", "p-b"}) {
		t.Fatalf("updated: %v", names(got))
	}
	got, _ = e.src.Catalog(ctx, Filter{Query: "MANG"}, "de")
	if !eq(names(got), []string{"p-c"}) {
		t.Fatalf("query: %v", names(got))
	}
	got, _ = e.src.Catalog(ctx, Filter{Type: "widget"}, "de")
	if len(got) != 0 {
		t.Fatalf("type: %v", names(got))
	}
}

func TestCatalogLanguageFallback(t *testing.T) {
	if got := localized(map[string]string{"en": "E"}, "fr", "id"); got != "E" {
		t.Fatalf("en fallback: %q", got)
	}
	if got := localized(map[string]string{"de": "D", "en": "E"}, "fr", "id"); got != "D" {
		t.Fatalf("de fallback: %q", got)
	}
	if got := localized(map[string]string{"xx": "X"}, "fr", "id"); got != "id" {
		t.Fatalf("id fallback: %q", got)
	}
}

func TestCatalogIncompatibleMinPlatform(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	old := platform
	platform = "linux/amd64"
	t.Cleanup(func() { platform = old })

	future := pkg("future", "Future", "1.0.0")
	future.Versions[0].MinPlatform = "99.0.0"
	arm := pkg("armonly", "Arm", "1.0.0")
	arm.Versions[0].Artifacts[0].Platform = "linux/arm64"
	ok := pkg("fine", "Fine", "1.0.0")
	app := Package{Type: "app", ID: "demo", Name: map[string]string{"de": "Demo"}, Versions: []Version{
		{Version: "1.0.0", Released: "2026-11-20", MinPlatform: "0.6.0", App: []byte(`{"image":"x"}`)}}}
	futureApp := Package{Type: "app", ID: "future-app", Name: map[string]string{"de": "FA"}, Versions: []Version{
		{Version: "1.0.0", Released: "2026-11-20", MinPlatform: "99.0.0", App: []byte(`{"image":"x"}`)}}}
	p.publish(indexOf(1, future, arm, ok, app, futureApp))
	e.add(t, p, "q")

	got, err := e.src.Catalog(context.Background(), Filter{}, "de")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]any{
		"future": {false, ReasonMinPlatform}, "armonly": {false, ReasonNoArtifact},
		"fine": {true, ""}, "demo": {true, ""}, "future-app": {false, ReasonMinPlatform},
	}
	if len(got) != 5 {
		t.Fatalf("got %v", names(got))
	}
	for _, v := range got {
		w := want[v.Package.ID]
		if v.Compatible != w[0] || v.Incompatible != w[1] {
			t.Errorf("%s: compatible=%v reason=%q", v.Package.ID, v.Compatible, v.Incompatible)
		}
	}
}

func TestCatalogMarksUpdateAvailable(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p1, p2 := newPublisher(t), newPublisher(t)
	newer := pkg("shelly", "Shelly", "1.2.0", "1.1.0", "1.0.0")
	p1.publish(indexOf(1, newer, pkg("same", "Same", "1.0.0"), pkg("pre", "Pre", "2.0.0-rc.1", "1.0.0")))
	p2.publish(indexOf(1, pkg("shelly", "Shelly", "9.0.0"))) // other source, must not count
	s1, s2 := e.add(t, p1, "one"), e.add(t, p2, "two")
	insertInstalled(t, e, "plugin", "shelly", s1.ID, "1.0.0")
	insertInstalled(t, e, "plugin", "same", s1.ID, "1.0.0")
	insertInstalled(t, e, "plugin", "pre", s1.ID, "1.0.0")

	got, err := e.src.Catalog(ctx, Filter{}, "de")
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]PackageView{}
	for _, v := range got {
		byKey[v.SourceID+"/"+v.Package.ID] = v
	}
	if v := byKey[s1.ID+"/shelly"]; v.Installed == nil || !v.UpdateAvailable || v.Latest.Version != "1.2.0" {
		t.Errorf("shelly@s1: %+v", v)
	}
	if v := byKey[s2.ID+"/shelly"]; v.Installed != nil || v.UpdateAvailable {
		t.Errorf("shelly@s2 matched installed of other source: %+v", v)
	}
	if v := byKey[s1.ID+"/same"]; v.Installed == nil || v.UpdateAvailable {
		t.Errorf("same: %+v", v)
	}
	if v := byKey[s1.ID+"/pre"]; v.Installed == nil || v.UpdateAvailable || v.Latest.Version != "1.0.0" {
		t.Errorf("pre (prerelease hidden): %+v", v)
	}
	// Disabled sources leave the catalog.
	off := false
	e.src.Update(ctx, s2.ID, Patch{Enabled: &off})
	if got, _ = e.src.Catalog(ctx, Filter{}, "de"); len(got) != 3 {
		t.Fatalf("disabled source listed: %v", names(got))
	}
	in, err := e.src.GetInstalled(ctx, "plugin", "shelly")
	if err != nil || in.Version != "1.0.0" || in.InstalledAt.IsZero() {
		t.Fatalf("GetInstalled = %+v %v", in, err)
	}
	if _, err := e.src.GetInstalled(ctx, "plugin", "nope"); err != ErrNotFound {
		t.Fatalf("GetInstalled missing: %v", err)
	}
}

// TestCatalogSkipsUnreadableIndex: a stored index that no longer parses
// hides only its own source, which records the error.
func TestCatalogSkipsUnreadableIndex(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	good, bad := newPublisher(t), newPublisher(t)
	good.publish(indexOf(1, pkg("p-good", "Gut", "1.0.0")))
	bad.publish(indexOf(1, pkg("p-bad", "Schlecht", "1.0.0")))
	e.add(t, good, "")
	broken := e.add(t, bad, "")
	if _, err := e.db.Exec(`UPDATE market_sources SET index_json = '{"serial":1}' WHERE id = ?`, broken.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.src.Catalog(ctx, Filter{}, "de")
	if err != nil || !eq(names(got), []string{"p-good"}) {
		t.Fatalf("catalog %v %v", names(got), err)
	}
	src, err := e.src.Get(ctx, broken.ID)
	if err != nil || src.LastError == "" {
		t.Fatalf("source error not recorded: %+v %v", src, err)
	}
}

func TestCatalogHidesTemplates(t *testing.T) {
	e := newEnv(t)
	p := newPublisher(t)
	tpl := pkg("t-one", "Vorlage", "1.0.0")
	tpl.Type = TypeTemplate
	p.publish(indexOf(1, pkg("p-one", "Plugin", "1.0.0"), tpl))
	e.add(t, p, "q")
	for _, f := range []Filter{{}, {Type: TypeTemplate}} {
		got, err := e.src.Catalog(context.Background(), f, "de")
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range got {
			if v.Package.Type == TypeTemplate {
				t.Fatalf("template listed for %+v: %v", f, names(got))
			}
		}
	}
}
