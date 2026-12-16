package dashboards

import (
	"context"
	"reflect"
	"testing"
)

func navIDs(n Navigation) []string {
	var out []string
	for _, it := range n.Items {
		out = append(out, it.Slug)
	}
	return out
}

func openAll(t *testing.T, f *fixture, u string, ds ...Dashboard) {
	t.Helper()
	for _, d := range ds {
		if err := f.svc.SetAccess(context.Background(), KindDashboard, d.ID, []AccessEntry{{UserID: u, Allowed: true}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNavigationResolution(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.svc.EnsureDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	zeta, alpha := f.dash("Zeta"), f.dash("Alpha")
	u := f.user("anna")
	cl := f.client(u.ID)
	all, _ := f.svc.List(ctx)
	openAll(t, f, u.ID, all...)
	s := sub(u)

	// Default: templates in spec order, then own ones alphabetically.
	n, err := f.svc.Navigation(ctx, s, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"beleuchtung", "energie", "aufgaben", "kalender", "medien", "sicherheit", "raumklima", "rolllaeden", "wartung-health", "karte", "alpha", "zeta"}
	if !reflect.DeepEqual(navIDs(n), want) {
		t.Fatalf("default order %v", navIDs(n))
	}
	for _, it := range n.Items {
		if !it.Visible {
			t.Errorf("%s hidden by default", it.Slug)
		}
		if it.NavIcon == "" {
			t.Errorf("%s: nav icon falls back to icon", it.Slug)
		}
	}

	// User value beats the default: hide Medien, Zeta to the front.
	if err := f.svc.SetNavPrefs(ctx, s, "", []NavPref{
		{DashboardID: byTemplate(all, "media").ID, Visible: ptr(false)},
		{DashboardID: zeta.ID, Position: ptr(-1)}}); err != nil {
		t.Fatal(err)
	}
	n, _ = f.svc.Navigation(ctx, s, "")
	if got := navIDs(n); got[0] != "zeta" || got[1] != "beleuchtung" {
		t.Fatalf("user order %v", got)
	}
	if it := item(n, "medien"); it.Visible {
		t.Error("user hides medien")
	}
	if it := item(n, "zeta"); !it.Visible {
		t.Error("unset field inherits the default (visible)")
	}

	// Client value beats user value, unset fields inherit the user value.
	if err := f.svc.SetNavPrefs(ctx, s, cl.ID, []NavPref{
		{DashboardID: byTemplate(all, "media").ID, Visible: ptr(true)},
		{DashboardID: alpha.ID, Position: ptr(-5)}}); err != nil {
		t.Fatal(err)
	}
	n, _ = f.svc.Navigation(ctx, s, cl.ID)
	if got := navIDs(n); got[0] != "alpha" || got[1] != "zeta" {
		t.Fatalf("client order %v", got)
	}
	if it := item(n, "medien"); !it.Visible {
		t.Error("client shows medien again")
	}
	if it := item(n, "zeta"); it.Position != -1 {
		t.Errorf("zeta inherits the user position, got %d", it.Position)
	}
	// Without the client the user values stay.
	n, _ = f.svc.Navigation(ctx, s, "")
	if item(n, "medien").Visible || navIDs(n)[0] != "zeta" {
		t.Error("user resolution changed by client prefs")
	}
	// Another user is unaffected.
	other := f.user("bob")
	openAll(t, f, other.ID, all...)
	n, _ = f.svc.Navigation(ctx, sub(other), "")
	if !item(n, "medien").Visible || navIDs(n)[0] != "beleuchtung" {
		t.Error("prefs leaked to another user")
	}
}

func byTemplate(ds []Dashboard, tpl string) Dashboard {
	for _, d := range ds {
		if d.Template == tpl {
			return d
		}
	}
	panic("no template " + tpl)
}

func item(n Navigation, slug string) NavItem {
	for _, it := range n.Items {
		if it.Slug == slug {
			return it
		}
	}
	return NavItem{}
}

func TestNavigationOnlyOpenable(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	open, closed := f.dash("Offen"), f.dash("Zu")
	u := f.user("anna")
	openAll(t, f, u.ID, open)
	n, _ := f.svc.Navigation(ctx, sub(u), "")
	if got := navIDs(n); !reflect.DeepEqual(got, []string{"offen"}) {
		t.Fatalf("%v", got)
	}
	// Prefs for a dashboard the user cannot open are refused like unknown ones.
	if err := f.svc.SetNavPrefs(ctx, sub(u), "", []NavPref{{DashboardID: closed.ID, Visible: ptr(true)}}); err == nil {
		t.Fatal("closed dashboard accepted")
	}
	if err := f.svc.SetStart(ctx, sub(u), "", closed.ID); err == nil {
		t.Fatal("closed start accepted")
	}
	// An admin sees all.
	n, _ = f.svc.Navigation(ctx, policyAdmin(), "")
	if len(n.Items) != 2 {
		t.Fatalf("admin: %v", navIDs(n))
	}
}

func TestStartDashboardWithoutAccessIgnored(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b, c := f.dash("A"), f.dash("B"), f.dash("C")
	u := f.user("anna")
	cl := f.client(u.ID)
	s := sub(u)
	openAll(t, f, u.ID, a, b, c)

	n, _ := f.svc.Navigation(ctx, s, cl.ID)
	if n.StartDashboardID != a.ID {
		t.Fatalf("default start is the first navigation entry, got %q", n.StartDashboardID)
	}
	if err := f.svc.SetStart(ctx, s, "", c.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetStart(ctx, s, cl.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	n, _ = f.svc.Navigation(ctx, s, cl.ID)
	if n.StartDashboardID != b.ID {
		t.Fatalf("client start wins, got %q", n.StartDashboardID)
	}
	n, _ = f.svc.Navigation(ctx, s, "")
	if n.StartDashboardID != c.ID {
		t.Fatalf("user start, got %q", n.StartDashboardID)
	}
	// Access to the client's start dashboard is withdrawn: the user value applies.
	if err := f.svc.SetAccess(ctx, KindDashboard, b.ID, nil); err != nil {
		t.Fatal(err)
	}
	n, _ = f.svc.Navigation(ctx, s, cl.ID)
	if n.StartDashboardID != c.ID {
		t.Fatalf("fallback to user start, got %q", n.StartDashboardID)
	}
	// And that one too: the next openable one in navigation order.
	if err := f.svc.SetAccess(ctx, KindDashboard, c.ID, nil); err != nil {
		t.Fatal(err)
	}
	n, _ = f.svc.Navigation(ctx, s, cl.ID)
	if n.StartDashboardID != a.ID {
		t.Fatalf("fallback to first openable, got %q", n.StartDashboardID)
	}
	// Nothing openable: no start.
	if err := f.svc.SetAccess(ctx, KindDashboard, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	if n, _ = f.svc.Navigation(ctx, s, ""); n.StartDashboardID != "" || len(n.Items) != 0 {
		t.Fatalf("%+v", n)
	}
	// null clears.
	if err := f.svc.SetStart(ctx, policyAdmin(), "", ""); err != nil {
		t.Fatal(err)
	}
}

// A dashboard that came later (no entry in the saved order) goes behind the
// dashboards the user arranged, not in among them.
func TestNavigationNewDashboardGoesLast(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, b := f.dash("Alpha"), f.dash("Beta")
	u := f.user("anna")
	openAll(t, f, u.ID, a, b)
	s := sub(u)
	// The user saved Beta before Alpha (positions are the indexes, as the web saves them).
	if err := f.svc.SetNavPrefs(ctx, s, "", []NavPref{
		{DashboardID: b.ID, Visible: ptr(true), Position: ptr(0)},
		{DashboardID: a.ID, Visible: ptr(true), Position: ptr(1)}}); err != nil {
		t.Fatal(err)
	}
	c := f.dash("Aaa new") // sorts first alphabetically and has the default position 0
	openAll(t, f, u.ID, c)
	n, err := f.svc.Navigation(ctx, s, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := navIDs(n), []string{"beta", "alpha", "aaa-new"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}
