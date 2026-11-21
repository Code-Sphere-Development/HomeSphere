package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"smarthome/internal/audit"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

type plugDisp struct{ calls int }

func (p *plugDisp) Dispatch(context.Context, string, string, devices.Command) error {
	p.calls++
	return nil
}

type fixture struct {
	db    *store.DB
	bus   *events.Bus
	ident *identity.Service
	pst   *policy.Store
	reg   *devices.Registry
	svc   *Service
	plug  *plugDisp
	clock *fakeClock
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "h.db"))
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
	reg := devices.NewRegistry(db, bus, eng, pst)
	st := settings.New(db)
	devices.RegisterSettings(st)
	f := &fixture{db: db, bus: bus, ident: ident, pst: pst, reg: reg, plug: &plugDisp{}, clock: newFakeClock()}
	f.svc = f.newService()
	reg.ConfigureCommands(devices.CommandConfig{
		Dispatcher: NewDispatcher(f.svc, f.plug),
		Audit:      audit.New(db),
		PINs:       ident,
		Settings:   st,
	})
	if err := f.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.svc.Close() })
	return f
}

// newService creates a service on the fake clock.
func (f *fixture) newService() *Service {
	s := New(f.db, f.reg, f.bus)
	s.now, s.afterFunc = f.clock.Now, f.clock.AfterFunc
	return s
}

// restart simulates a core restart: a new service on the same database and
// registry, started again.
func (f *fixture) restart(t *testing.T) {
	t.Helper()
	f.svc.Close()
	f.svc = f.newService()
	f.reg.ConfigureCommands(devices.CommandConfig{
		Dispatcher: NewDispatcher(f.svc, f.plug),
		Audit:      audit.New(f.db),
		PINs:       f.ident,
		Settings:   settings.New(f.db),
	})
	if err := f.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.svc.Close() })
}

func (f *fixture) user(t *testing.T, name string) policy.Actor {
	t.Helper()
	u, err := f.ident.CreateUser(context.Background(), identity.NewUser{Username: name, DisplayName: name, Kind: identity.KindPerson})
	if err != nil {
		t.Fatal(err)
	}
	return policy.Actor{Kind: policy.ActorUser, UserID: u.ID}
}

// capID is the capability ID of mode m.
func (f *fixture) capID(t *testing.T, m Mode) string {
	t.Helper()
	var id string
	if err := f.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id = ? AND external_capability_id = ?`,
		devices.HelpersPluginID, ExternalID(m.ID)).Scan(&id); err != nil {
		t.Fatalf("capability of mode %s: %v", m.Name, err)
	}
	return id
}

func (f *fixture) state(t *testing.T, capID string) devices.CapState {
	t.Helper()
	st, err := f.reg.State(context.Background(), capID)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestModeIsADevice(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	night, err := f.svc.CreateMode(ctx, "Nacht", KindSwitch, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	scene, err := f.svc.CreateMode(ctx, "Szene", KindSelect, []string{"Hell", "Kino"}, "Kino")
	if err != nil {
		t.Fatal(err)
	}

	c, err := f.reg.GetCapability(ctx, f.capID(t, night))
	if err != nil || c.Type != devices.CapSwitch {
		t.Fatalf("switch capability: %+v %v", c, err)
	}
	st := f.state(t, c.ID)
	if st.Availability != devices.AvailAvailable || string(st.Reported) != `{"on":true}` {
		t.Fatalf("switch state %+v", st)
	}
	dev, err := f.reg.GetDevice(ctx, c.DeviceID)
	if err != nil || dev.Name != "Modus: Nacht" {
		t.Fatalf("device %+v %v", dev, err)
	}

	sc, err := f.reg.GetCapability(ctx, f.capID(t, scene))
	if err != nil || sc.Type != devices.CapSelect {
		t.Fatalf("select capability: %+v %v", sc, err)
	}
	var attrs struct{ Options []string }
	if err := json.Unmarshal(sc.Attributes, &attrs); err != nil || len(attrs.Options) != 2 || attrs.Options[1] != "Kino" {
		t.Fatalf("attributes %s %v", sc.Attributes, err)
	}
	if st := f.state(t, sc.ID); string(st.Reported) != `{"option":"Kino"}` || st.Availability != devices.AvailAvailable {
		t.Fatalf("select state %+v", st)
	}

	// Deleting the mode removes the device.
	if err := f.svc.DeleteMode(ctx, night.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.GetDevice(ctx, c.DeviceID); !errors.Is(err, devices.ErrNotFound) {
		t.Fatalf("device after delete: %v", err)
	}
	if err := f.svc.DeleteMode(ctx, night.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestModeCommandPersists(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	anna := f.user(t, "anna")
	night, err := f.svc.CreateMode(ctx, "Nacht", KindSwitch, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	scene, err := f.svc.CreateMode(ctx, "Szene", KindSelect, []string{"Hell", "Kino"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	nc, sc := f.capID(t, night), f.capID(t, scene)
	for _, id := range []string{nc, sc} {
		if _, err := f.pst.Create(ctx, policy.Grant{UserID: anna.UserID, Target: policy.TargetCapability, TargetID: id, Level: policy.LevelControl}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.reg.Execute(ctx, anna, nc, devices.Command{Name: "turn_on"}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.Execute(ctx, anna, sc, devices.Command{Name: "select_option", Args: map[string]any{"option": "Kino"}}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if st := f.state(t, nc); string(st.Reported) != `{"on":true}` || st.Desired != nil {
		t.Fatalf("switch state after command %+v", st)
	}
	if f.plug.calls != 0 {
		t.Fatalf("helper command reached the plugin host")
	}
	if _, err := f.reg.Execute(ctx, anna, nc, devices.Command{Name: "toggle"}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.svc.ModeValue(ctx, night.ID); v != false {
		t.Fatalf("toggle: %v", v)
	}
	if _, err := f.reg.Execute(ctx, anna, nc, devices.Command{Name: "turn_on"}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}

	// Survives a restart: the persisted values are reported again.
	f.restart(t)
	if v, _ := f.svc.ModeValue(ctx, night.ID); v != true {
		t.Fatalf("switch after restart: %v", v)
	}
	if v, _ := f.svc.ModeValue(ctx, scene.ID); v != "Kino" {
		t.Fatalf("select after restart: %v", v)
	}
	if st := f.state(t, nc); string(st.Reported) != `{"on":true}` || st.Availability != devices.AvailAvailable {
		t.Fatalf("reported after restart %+v", st)
	}
	if st := f.state(t, sc); string(st.Reported) != `{"option":"Kino"}` {
		t.Fatalf("reported after restart %+v", st)
	}

	// An option that is not offered is refused and changes nothing.
	if _, err := f.reg.Execute(ctx, anna, sc, devices.Command{Name: "select_option", Args: map[string]any{"option": "Party"}}, devices.ExecOptions{}); err == nil {
		t.Fatal("unknown option accepted")
	}
	if v, _ := f.svc.ModeValue(ctx, scene.ID); v != "Kino" {
		t.Fatalf("value changed by refused command: %v", v)
	}
}

func TestModeRightsApply(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	anna, bob := f.user(t, "anna"), f.user(t, "bob")
	m, err := f.svc.CreateMode(ctx, "Kino", KindSwitch, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := f.capID(t, m)
	if _, err := f.pst.Create(ctx, policy.Grant{UserID: anna.UserID, Target: policy.TargetCapability, TargetID: id, Level: policy.LevelControl}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pst.Create(ctx, policy.Grant{UserID: bob.UserID, Target: policy.TargetCapability, TargetID: id, Level: policy.LevelView}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.Execute(ctx, bob, id, devices.Command{Name: "turn_on"}, devices.ExecOptions{}); !errors.Is(err, devices.ErrForbidden) {
		t.Fatalf("view-only user: %v", err)
	}
	carl := f.user(t, "carl")
	if _, err := f.reg.Execute(ctx, carl, id, devices.Command{Name: "turn_on"}, devices.ExecOptions{}); !errors.Is(err, devices.ErrNotFound) {
		t.Fatalf("user without grant: %v", err)
	}
	if v, _ := f.svc.ModeValue(ctx, m.ID); v != false {
		t.Fatalf("refused commands changed the mode: %v", v)
	}
	if _, err := f.reg.Execute(ctx, anna, id, devices.Command{Name: "turn_on"}, devices.ExecOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestModeValidationAndUpdate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"empty name":      func() error { _, err := f.svc.CreateMode(ctx, " ", KindSwitch, nil, nil); return err },
		"bad kind":        func() error { _, err := f.svc.CreateMode(ctx, "x", "number", nil, nil); return err },
		"one option":      func() error { _, err := f.svc.CreateMode(ctx, "x", KindSelect, []string{"a"}, nil); return err },
		"duplicate opt":   func() error { _, err := f.svc.CreateMode(ctx, "x", KindSelect, []string{"a", "A"}, nil); return err },
		"initial unknown": func() error { _, err := f.svc.CreateMode(ctx, "x", KindSelect, []string{"a", "b"}, "c"); return err },
		"switch options":  func() error { _, err := f.svc.CreateMode(ctx, "x", KindSwitch, []string{"a", "b"}, nil); return err },
		"switch initial":  func() error { _, err := f.svc.CreateMode(ctx, "x", KindSwitch, nil, "on"); return err },
	} {
		if err := call(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	a, err := f.svc.CreateMode(ctx, "Zeta", KindSelect, []string{"a", "b"}, "b")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreateMode(ctx, "zeta", KindSwitch, nil, nil); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := f.svc.CreateMode(ctx, "alpha", KindSwitch, nil, nil); err != nil {
		t.Fatal(err)
	}
	list, _ := f.svc.Modes(ctx)
	if len(list) != 2 || list[0].Name != "alpha" || list[1].Name != "Zeta" {
		t.Fatalf("sorted by name: %+v", list)
	}
	// The current option is dropped: falls back to the first.
	opts := []string{"c", "d"}
	name := "Eta"
	got, err := f.svc.UpdateMode(ctx, a.ID, ModePatch{Name: &name, Options: &opts})
	if err != nil || got.Option != "c" || got.Name != "Eta" {
		t.Fatalf("update: %+v %v", got, err)
	}
	st := f.state(t, f.capID(t, got))
	if string(st.Reported) != `{"option":"c"}` {
		t.Fatalf("state after update %s", st.Reported)
	}
	if _, err := f.svc.UpdateMode(ctx, "nope", ModePatch{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: %v", err)
	}
}
