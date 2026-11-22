package apps

import (
	"context"
	"testing"

	"smarthome/internal/dashboards"
	"smarthome/internal/supervisor"
)

var kumaCatalog = []supervisor.CatalogEntry{{ID: "uptime-kuma", Name: "Uptime Kuma", Icon: "activity", WebPort: 3001}}

func TestReconcileCreatesInstalledApp(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	inst := []supervisor.Installed{{CatalogID: "uptime-kuma", Name: "Uptime Kuma", State: "running", HostPort: 18100}}
	changed, err := f.st.Reconcile(ctx, inst, kumaCatalog)
	if err != nil || !changed {
		t.Fatalf("reconcile = %v, %v", changed, err)
	}
	list, _ := f.st.List(ctx)
	if len(list) != 1 {
		t.Fatalf("apps: %+v", list)
	}
	a := list[0]
	if a.Kind != KindInstalled || a.CatalogID != "uptime-kuma" || a.UpstreamURL != "http://127.0.0.1:18100" ||
		a.Name != "Uptime Kuma" || a.Icon != "activity" || a.OpenMode != OpenFrame || a.Port != 8100 {
		t.Fatalf("app: %+v", a)
	}
	// The access list is empty: admins only.
	acc, err := f.dash.Access(ctx, dashboards.KindApp, a.ID)
	if err != nil || len(acc) != 0 {
		t.Fatalf("access = %v, %v", acc, err)
	}
	// A second run changes nothing.
	if changed, err := f.st.Reconcile(ctx, inst, kumaCatalog); err != nil || changed {
		t.Fatalf("second reconcile = %v, %v", changed, err)
	}
}

func TestReconcileUpdatesPort(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	inst := []supervisor.Installed{{CatalogID: "uptime-kuma", HostPort: 18100}}
	if _, err := f.st.Reconcile(ctx, inst, kumaCatalog); err != nil {
		t.Fatal(err)
	}
	inst[0].HostPort = 18105
	changed, err := f.st.Reconcile(ctx, inst, kumaCatalog)
	if err != nil || !changed {
		t.Fatalf("reconcile = %v, %v", changed, err)
	}
	list, _ := f.st.List(ctx)
	if len(list) != 1 || list[0].UpstreamURL != "http://127.0.0.1:18105" {
		t.Fatalf("apps: %+v", list)
	}
}

func TestReconcileKeepsAppsWhenSupervisorDown(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.st.Reconcile(ctx, []supervisor.Installed{{CatalogID: "uptime-kuma", HostPort: 18100}}, kumaCatalog); err != nil {
		t.Fatal(err)
	}
	// Nothing installed, nothing in the catalog: the record stays.
	changed, err := f.st.Reconcile(ctx, nil, nil)
	if err != nil || changed {
		t.Fatalf("reconcile = %v, %v", changed, err)
	}
	if list, _ := f.st.List(ctx); len(list) != 1 {
		t.Fatalf("apps: %+v", list)
	}
}

func TestReconcileInstalledOutsideCatalog(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	inst := []supervisor.Installed{{CatalogID: "old-app", Name: "Old App", HostPort: 18101}}
	if changed, err := f.st.Reconcile(ctx, inst, nil); err != nil || !changed {
		t.Fatalf("reconcile = %v, %v", changed, err)
	}
	list, _ := f.st.List(ctx)
	if len(list) != 1 || list[0].Name != "Old App" || list[0].Icon != "app" {
		t.Fatalf("apps: %+v", list)
	}
}
