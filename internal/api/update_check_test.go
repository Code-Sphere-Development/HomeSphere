package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"smarthome/internal/market"
	"smarthome/internal/plugingh"
	"smarthome/internal/widgetgh"
)

// checkMarket stands in for the marketplace sources: it counts the refreshes
// and answers a fixed catalog.
type checkMarket struct {
	MarketSources
	refreshed int
	views     []market.PackageView
	srcs      []market.Source
}

func (m *checkMarket) RefreshAll(context.Context) { m.refreshed++ }
func (m *checkMarket) List(context.Context) ([]market.Source, error) {
	return m.srcs, nil
}
func (m *checkMarket) Catalog(context.Context, market.Filter, string) ([]market.PackageView, error) {
	return m.views, nil
}

// checkGitHub fails the check of "bad" and can hold a check of "slow".
type checkGitHub struct {
	*fakePluginGitHub
	started, release chan struct{}
	checked          []string
}

func (c *checkGitHub) Check(ctx context.Context, id string) (plugingh.Record, error) {
	c.checked = append(c.checked, id)
	if id == "bad" {
		return plugingh.Record{}, errors.New("boom https://x:secret@host")
	}
	if id == "slow" && c.started != nil {
		c.started <- struct{}{}
		<-c.release
	}
	return c.fakePluginGitHub.Check(ctx, id)
}

func TestCheckUpdates(t *testing.T) {
	pgh := &checkGitHub{fakePluginGitHub: &fakePluginGitHub{recs: map[string]plugingh.Record{
		"alpha": {PluginID: "alpha", Version: "1.0.0", Tag: "v1.0.0"},
		"bad":   {PluginID: "bad", Version: "1.0.0", Tag: "v1.0.0"},
		"omega": {PluginID: "omega", Version: "1.1.0", Tag: "v1.1.0"}, // already newest
	}}}
	wgh := &fakeWidgetGitHub{t: t, recs: map[string]widgetgh.Record{"w1": {PackageID: "w1", Version: "1.0.0", Tag: "v1.0.0"}}}
	mk := &checkMarket{
		srcs: []market.Source{{ID: "src", Enabled: true, LastError: "source unreachable"}},
		views: []market.PackageView{
			{Package: market.Package{Type: "plugin", ID: "m1", Name: map[string]string{"de": "Markt"}}, Installed: &market.Installed{Version: "1.0.0"}, UpdateAvailable: true, UpdateVersion: "2.0.0"},
			{Package: market.Package{Type: "plugin", ID: "m2"}, Installed: &market.Installed{Version: "1.0.0"}},
			{Package: market.Package{Type: "plugin", ID: "notinstalled"}},
		},
	}
	e := newEnv(t, func(d *Deps) { d.PluginGitHub, d.WidgetGitHub, d.Market = pgh, wgh, mk })
	admin, _ := e.signedIn("admin", true)
	user, _ := e.signedIn("anna", false)
	const path = "/api/v1/admin/plugins/check-updates"

	if r := user.do("POST", path, nil); r.status != http.StatusForbidden {
		t.Fatalf("user: %d", r.status)
	}
	if r := e.browser().do("POST", path, nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anon: %d", r.status)
	}
	r := admin.do("POST", path, nil)
	if r.status != http.StatusOK {
		t.Fatalf("check: %d %s", r.status, r.raw)
	}
	// All three kinds were checked; the failing plugin did not stop the others.
	if mk.refreshed != 1 || len(pgh.checked) != 3 || wgh.checked != "w1" {
		t.Fatalf("refreshed %d, plugins %v, widget %q", mk.refreshed, pgh.checked, wgh.checked)
	}
	if n := r.body["checked"]; n != float64(3+1+2) {
		t.Fatalf("checked = %v (%s)", n, r.raw)
	}
	ups := listOf(r, "updates")
	var got []string
	for _, u := range ups {
		got = append(got, u["type"].(string)+"/"+u["id"].(string)+"="+u["installed"].(string)+">"+u["latest"].(string))
	}
	want := []string{"plugin/alpha=1.0.0>1.1.0", "plugin/m1=1.0.0>2.0.0", "widget/w1=1.0.0>9.0.0"}
	if len(got) != len(want) {
		t.Fatalf("updates = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("updates = %v, want %v", got, want)
		}
	}
	errs := listOf(r, "errors")
	if len(errs) != 2 || errs[0]["id"] != "bad" || errs[1]["id"] != "src" {
		t.Fatalf("errors = %v", errs)
	}
	if s := errs[0]["error"].(string); s != "check failed" {
		t.Fatalf("raw error leaked: %q", s)
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'plugin.check_updates'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit: %d %v", n, err)
	}
}

func TestCheckUpdatesNotTwiceAtOnce(t *testing.T) {
	pgh := &checkGitHub{
		fakePluginGitHub: &fakePluginGitHub{recs: map[string]plugingh.Record{"slow": {PluginID: "slow", Version: "1.0.0", Tag: "v1.0.0"}}},
		started:          make(chan struct{}),
		release:          make(chan struct{}),
	}
	e := newEnv(t, func(d *Deps) { d.PluginGitHub = pgh })
	admin, _ := e.signedIn("admin", true)
	const path = "/api/v1/admin/plugins/check-updates"
	done := make(chan int, 1)
	go func() { done <- admin.do("POST", path, nil).status }()
	<-pgh.started
	if r := admin.do("POST", path, nil); r.status != http.StatusConflict || r.errCode() != CodeBusy {
		t.Fatalf("second run: %d %s", r.status, r.raw)
	}
	close(pgh.release)
	if st := <-done; st != http.StatusOK {
		t.Fatalf("first run: %d", st)
	}
	pgh.started = nil // the check no longer holds
	if r := admin.do("POST", path, nil); r.status != http.StatusOK {
		t.Fatalf("after the run: %d", r.status)
	}
}
