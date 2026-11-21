package dashboards

import (
	"context"
	"path/filepath"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

type fixture struct {
	t   *testing.T
	db  *store.DB
	svc *Service
	ids *identity.Service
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
	return &fixture{t: t, db: db, svc: New(db), ids: identity.NewService(db, events.New())}
}

func (f *fixture) user(name string) identity.User {
	f.t.Helper()
	u, err := f.ids.CreateUser(context.Background(), identity.NewUser{Username: name, Password: "correct horse battery staple"})
	if err != nil {
		f.t.Fatal(err)
	}
	return u
}

func (f *fixture) role(name string) identity.Role {
	f.t.Helper()
	r, err := f.ids.CreateRole(context.Background(), name, false)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fixture) client(userID string) identity.Client {
	f.t.Helper()
	c, err := f.ids.CreateClient(context.Background(), userID, "Test", "ua")
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func (f *fixture) dash(title string) Dashboard {
	f.t.Helper()
	d, err := f.svc.Create(context.Background(), NewDashboard{Title: title, ShowInSidebar: true})
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

func sub(u identity.User, roles ...string) policy.Subject {
	return policy.Subject{UserID: u.ID, RoleIDs: roles}
}

// capView builds a visible capability.
func capView(id, name string, typ devices.CapType, display devices.DisplayType, lvl policy.Level) devices.CapabilityView {
	return devices.CapabilityView{Capability: devices.Capability{ID: id, Name: name, Type: typ}, Level: lvl, DisplayType: display}
}

func devView(id, name string, area *devices.Area, caps ...devices.CapabilityView) devices.DeviceView {
	return devices.DeviceView{Device: devices.Device{ID: id, Name: name}, Area: area, Capabilities: caps}
}

func policyAdmin() policy.Subject { return policy.Subject{UserID: "admin", IsAdmin: true} }

// noRefs accepts every reference.
type noRefs struct{}

func (noRefs) CapabilityExists(context.Context, string) (bool, error) { return true, nil }
func (noRefs) DeviceExists(context.Context, string) (bool, error)     { return true, nil }
func (noRefs) AreaExists(context.Context, string) (bool, error)       { return true, nil }

// setRefs knows exactly the listed ids.
type setRefs struct{ caps, devs, areas map[string]bool }

func (r setRefs) CapabilityExists(_ context.Context, id string) (bool, error) { return r.caps[id], nil }
func (r setRefs) DeviceExists(_ context.Context, id string) (bool, error)     { return r.devs[id], nil }
func (r setRefs) AreaExists(_ context.Context, id string) (bool, error)       { return r.areas[id], nil }
