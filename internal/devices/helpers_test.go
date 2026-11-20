package devices

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

type fixture struct {
	db    *store.DB
	bus   *events.Bus
	ident *identity.Service
	pst   *policy.Store
	eng   *policy.Engine
	reg   *Registry

	plugDevs map[string]*PluginDevice // device ID -> report, for f.capability
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	ident := identity.NewService(db, bus)
	pst := policy.NewStore(db, bus)
	eng := policy.NewEngine(pst, policy.NewIdentityLookup(ident), nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { eng.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return &fixture{db: db, bus: bus, ident: ident, pst: pst, eng: eng, reg: NewRegistry(db, bus, eng, pst),
		plugDevs: map[string]*PluginDevice{}}
}

func (f *fixture) user(t *testing.T, name string, admin bool) policy.Actor {
	t.Helper()
	u, err := f.ident.CreateUser(context.Background(), identity.NewUser{Username: name, DisplayName: name, Kind: identity.KindPerson, IsAdmin: admin})
	if err != nil {
		t.Fatal(err)
	}
	return policy.Actor{Kind: policy.ActorUser, UserID: u.ID}
}

func (f *fixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(context.Background(), q, args...); err != nil {
		t.Fatal(err)
	}
}

// device creates a device through plugin ingestion (plugin "p", no
// capabilities yet), then sets area and category like an administrator.
func (f *fixture) device(t *testing.T, name, areaID, category string) string {
	t.Helper()
	ctx := context.Background()
	pd := &PluginDevice{ExternalID: "dev-" + ids.New(), Name: name}
	if err := f.reg.UpsertFromPlugin(ctx, "p", *pd); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := f.db.QueryRow(`SELECT device_id FROM plugin_devices WHERE plugin_id='p' AND external_device_id=?`,
		pd.ExternalID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	patch := DevicePatch{}
	if areaID != "" {
		patch.AreaID = &areaID
	}
	if category != "" {
		patch.Category = &category
	}
	if err := f.reg.UpdateDevice(ctx, id, patch); err != nil {
		t.Fatal(err)
	}
	f.plugDevs[id] = pd
	return id
}

// capability adds a capability with external id ext to a device made by
// f.device, by re-reporting the plugin device with it.
func (f *fixture) capability(t *testing.T, deviceID, key string, typ CapType, ext string) string {
	t.Helper()
	pd, ok := f.plugDevs[deviceID]
	if !ok {
		t.Fatalf("device %s not created by f.device", deviceID)
	}
	pd.Capabilities = append(pd.Capabilities, PluginCapability{ExternalID: ext, Key: key, Name: key, Type: typ})
	if err := f.reg.UpsertFromPlugin(context.Background(), "p", *pd); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := f.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id='p' AND external_capability_id=?`,
		ext).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) grant(t *testing.T, a policy.Actor, kind policy.TargetKind, id string, l policy.Level) {
	t.Helper()
	if _, err := f.pst.Create(context.Background(), policy.Grant{UserID: a.UserID, Target: kind, TargetID: id, Level: l}); err != nil {
		t.Fatal(err)
	}
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }
