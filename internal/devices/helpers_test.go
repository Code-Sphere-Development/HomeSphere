package devices

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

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
	return &fixture{db, bus, ident, pst, eng, NewRegistry(db, bus, eng, pst)}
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

// device inserts a device directly (plugin ingestion arrives with Task 6).
func (f *fixture) device(t *testing.T, name, areaID, category string) string {
	t.Helper()
	id := ids.New()
	var area any
	if areaID != "" {
		area = areaID
	}
	f.exec(t, `INSERT INTO devices (id,name,area_id,category,created_at) VALUES (?,?,?,?,?)`,
		id, name, area, category, time.Now().UTC().Format(time.RFC3339Nano))
	return id
}

// capability inserts a capability with state row and plugin source "p"/ext.
func (f *fixture) capability(t *testing.T, deviceID, key string, typ CapType, ext string) string {
	t.Helper()
	id := ids.New()
	f.exec(t, `INSERT INTO capabilities (id,device_id,key,name,type) VALUES (?,?,?,?,?)`, id, deviceID, key, key, string(typ))
	f.exec(t, `INSERT INTO capability_state (capability_id) VALUES (?)`, id)
	f.exec(t, `INSERT INTO capability_sources VALUES (?,?,?,?)`, id, "p", "ext-dev", ext)
	return id
}

func (f *fixture) grant(t *testing.T, a policy.Actor, kind policy.TargetKind, id string, l policy.Level) {
	t.Helper()
	if _, err := f.pst.Create(context.Background(), policy.Grant{UserID: a.UserID, Target: kind, TargetID: id, Level: l}); err != nil {
		t.Fatal(err)
	}
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }
