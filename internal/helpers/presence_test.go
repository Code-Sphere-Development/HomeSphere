package helpers

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
)

// fakeClock is a manual clock; AfterFunc timers fire during Advance.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	c       *fakeClock
	at      time.Time
	d       time.Duration
	f       func()
	stopped bool
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) stopper {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{c: c, at: c.now.Add(d), d: d, f: f}
	c.timers = append(c.timers, t)
	return t
}

func (t *fakeTimer) Stop() bool {
	t.c.mu.Lock()
	defer t.c.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

// pending is the number of armed debounce timers (the periodic resync is
// not counted).
func (c *fakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if !t.stopped && t.d != resyncInterval {
			n++
		}
	}
	return n
}

// Advance moves time forward, firing due timers in order.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	target := c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *fakeTimer
		for _, t := range c.timers {
			if !t.stopped && !t.at.After(target) && (next == nil || t.at.Before(next.at)) {
				next = t
			}
		}
		if next == nil {
			c.now = target
			c.mu.Unlock()
			return
		}
		next.stopped = true
		if next.at.After(c.now) {
			c.now = next.at
		}
		c.mu.Unlock()
		next.f()
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

var systemActor = policy.Actor{Kind: policy.ActorSystem}

// source creates a presence source (a binary_sensor of plugin "zigbee") and
// returns its capability ID; set reports its state.
func (f *fixture) source(t *testing.T, ext string, typ devices.CapType) string {
	t.Helper()
	err := f.reg.UpsertFromPlugin(context.Background(), "zigbee", devices.PluginDevice{
		ExternalID: "dev-" + ext, Name: "Sensor " + ext,
		Capabilities: []devices.PluginCapability{{ExternalID: ext, Key: "presence", Name: ext, Type: typ}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := f.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id = 'zigbee' AND external_capability_id = ?`, ext).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) set(t *testing.T, ext string, avail devices.Availability, reported string) {
	t.Helper()
	var rep []byte
	if reported != "" {
		rep = []byte(reported)
	}
	if err := f.reg.ApplyStateFromPlugin(context.Background(), "zigbee", ext, avail, "", rep, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) capExt(t *testing.T, ext string) string {
	t.Helper()
	var id string
	if err := f.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id = ? AND external_capability_id = ?`,
		devices.HelpersPluginID, ext).Scan(&id); err != nil {
		t.Fatalf("capability %s: %v", ext, err)
	}
	return id
}

func (f *fixture) personState(t *testing.T, p Person) string {
	t.Helper()
	return string(f.state(t, f.capExt(t, personExt(p.ID))).Reported)
}

func (f *fixture) waitPerson(t *testing.T, p Person, want string) {
	t.Helper()
	eventually(t, "person state "+want, func() bool { return f.personState(t, p) == want })
}

func (f *fixture) person(t *testing.T, name string, debounce *int, sources ...string) Person {
	t.Helper()
	p, err := f.svc.CreatePerson(context.Background(), systemActor, PersonInput{Name: name, DebounceSeconds: debounce, Sources: sources})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPresenceDebounce(t *testing.T) {
	f := newFixture(t)
	src := f.source(t, "s1", devices.CapBinarySensor)
	f.set(t, "s1", devices.AvailAvailable, `{"on":true}`)
	p := f.person(t, "Anna", nil, src) // default debounce: 3 minutes
	if p.DebounceSeconds != 180 || !p.Present || p.Uncertain {
		t.Fatalf("created %+v", p)
	}
	if got := f.personState(t, p); got != `{"on":true}` {
		t.Fatalf("initial %s", got)
	}

	// Off for 2 minutes, then on again: still present, timer gone.
	f.set(t, "s1", devices.AvailAvailable, `{"on":false}`)
	eventually(t, "debounce timer", func() bool { return f.clock.pending() == 1 })
	f.clock.Advance(2 * time.Minute)
	f.set(t, "s1", devices.AvailAvailable, `{"on":true}`)
	eventually(t, "timer cancelled", func() bool { return f.clock.pending() == 0 })
	f.clock.Advance(10 * time.Minute)
	if got := f.personState(t, p); got != `{"on":true}` {
		t.Fatalf("after flap: %s", got)
	}

	// Off for 3 minutes: away exactly when the debounce is over.
	f.set(t, "s1", devices.AvailAvailable, `{"on":false}`)
	eventually(t, "debounce timer", func() bool { return f.clock.pending() == 1 })
	f.clock.Advance(3*time.Minute - time.Second)
	if got := f.personState(t, p); got != `{"on":true}` {
		t.Fatalf("before debounce end: %s", got)
	}
	f.clock.Advance(time.Second)
	if got := f.personState(t, p); got != `{"on":false}` {
		t.Fatalf("after debounce: %s", got)
	}
	// The away state is persisted.
	if got, _ := f.svc.Person(context.Background(), p.ID); got.Present {
		t.Fatalf("person %+v", got)
	}
	var stored bool
	if err := f.db.QueryRow(`SELECT present FROM helper_persons WHERE id = ?`, p.ID).Scan(&stored); err != nil || stored {
		t.Fatalf("stored present %v %v", stored, err)
	}
	// Coming back is immediate.
	f.set(t, "s1", devices.AvailAvailable, `{"on":true}`)
	f.waitPerson(t, p, `{"on":true}`)
}

func TestPresenceZeroDebounceIsImmediate(t *testing.T) {
	f := newFixture(t)
	src := f.source(t, "s1", devices.CapBinarySensor)
	f.set(t, "s1", devices.AvailAvailable, `{"on":true}`)
	zero := 0
	p := f.person(t, "Anna", &zero, src)
	f.set(t, "s1", devices.AvailAvailable, `{"on":false}`)
	f.waitPerson(t, p, `{"on":false}`)
}

func TestPresenceUnavailableSourceNotAbsent(t *testing.T) {
	f := newFixture(t)
	a := f.source(t, "a", devices.CapBinarySensor)
	b := f.source(t, "b", devices.CapBinarySensor)
	f.set(t, "a", devices.AvailAvailable, `{"on":true}`)
	f.set(t, "b", devices.AvailAvailable, `{"on":true}`)
	p := f.person(t, "Anna", nil, a, b)

	// One source off, the other unavailable: no absence, however long.
	f.set(t, "a", devices.AvailAvailable, `{"on":false}`) // b still on
	f.set(t, "b", devices.AvailUnavailable, "")
	f.waitPerson(t, p, `{"on":true,"uncertain":true}`)
	if f.clock.pending() != 0 {
		t.Fatal("debounce timer kept running with an unavailable source")
	}
	f.clock.Advance(time.Hour)
	if got := f.personState(t, p); got != `{"on":true,"uncertain":true}` {
		t.Fatalf("after an hour: %s", got)
	}

	// The unavailable source returns off: the off time starts now.
	f.set(t, "b", devices.AvailAvailable, `{"on":false}`)
	f.waitPerson(t, p, `{"on":true}`)
	eventually(t, "timer", func() bool { return f.clock.pending() == 1 })
	f.clock.Advance(3 * time.Minute)
	f.waitPerson(t, p, `{"on":false}`)

	// An absent person with an unavailable source stays absent, uncertain.
	f.set(t, "b", devices.AvailUnavailable, "")
	f.waitPerson(t, p, `{"on":false,"uncertain":true}`)
}

func TestPresenceSourceShapes(t *testing.T) {
	f := newFixture(t)
	// A Home Assistant person/device_tracker is a generic capability
	// reporting {"state": "home" | "not_home" | ...}.
	g := f.source(t, "person.anna", devices.CapGeneric)
	zero := 0
	p := f.person(t, "Anna", &zero, g)
	f.set(t, "person.anna", devices.AvailAvailable, `{"state":"home"}`)
	f.waitPerson(t, p, `{"on":true}`)
	f.set(t, "person.anna", devices.AvailAvailable, `{"state":"not_home"}`)
	f.waitPerson(t, p, `{"on":false}`)
	f.set(t, "person.anna", devices.AvailAvailable, `{"state":"unknown"}`)
	f.waitPerson(t, p, `{"on":false,"uncertain":true}`)
}

func TestAnyoneHome(t *testing.T) {
	f := newFixture(t)
	a := f.source(t, "a", devices.CapBinarySensor)
	b := f.source(t, "b", devices.CapBinarySensor)
	f.set(t, "a", devices.AvailAvailable, `{"on":false}`)
	f.set(t, "b", devices.AvailAvailable, `{"on":false}`)
	zero := 0
	anna := f.person(t, "Anna", &zero, a)
	bob := f.person(t, "Bob", &zero, b)
	anyone := f.capExt(t, extAnyone)
	anyoneIs := func(want string) {
		t.Helper()
		eventually(t, "anyone "+want, func() bool { return string(f.state(t, anyone).Reported) == want })
	}
	anyoneIs(`{"on":false}`)
	c, err := f.reg.GetCapability(context.Background(), anyone)
	if err != nil || c.Name != "Jemand zu Hause" || c.Type != devices.CapBinarySensor {
		t.Fatalf("anyone capability %+v %v", c, err)
	}
	pc, _ := f.reg.GetCapability(context.Background(), f.capExt(t, personExt(anna.ID)))
	if string(pc.Attributes) == "" || pc.Type != devices.CapBinarySensor {
		t.Fatalf("person capability %+v", pc)
	}
	f.set(t, "b", devices.AvailAvailable, `{"on":true}`)
	anyoneIs(`{"on":true}`)
	f.set(t, "a", devices.AvailAvailable, `{"on":true}`)
	f.set(t, "b", devices.AvailAvailable, `{"on":false}`)
	f.waitPerson(t, bob, `{"on":false}`)
	anyoneIs(`{"on":true}`)
	f.set(t, "a", devices.AvailAvailable, `{"on":false}`)
	anyoneIs(`{"on":false}`)

	// Deleting a person removes its capability; the last one the device.
	if err := f.svc.DeletePerson(context.Background(), bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.GetCapability(context.Background(), f.capExt(t, extAnyone)); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow(`SELECT 1 FROM capability_sources WHERE plugin_id = 'helpers' AND external_capability_id = ?`, personExt(bob.ID)).Scan(new(int)); err == nil {
		t.Fatal("capability of deleted person remains")
	}
	if err := f.svc.DeletePerson(context.Background(), anna.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow(`SELECT 1 FROM plugin_devices WHERE plugin_id = 'helpers' AND external_device_id = ?`, presenceDeviceID).Scan(new(int)); err == nil {
		t.Fatal("presence device remains without persons")
	}
	if err := f.svc.DeletePerson(context.Background(), anna.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestPresenceSurvivesRestartUncertain(t *testing.T) {
	f := newFixture(t)
	src := f.source(t, "s1", devices.CapBinarySensor)
	f.set(t, "s1", devices.AvailAvailable, `{"on":true}`)
	p := f.person(t, "Anna", nil, src)
	// The plugin host marks sources unavailable at a core start.
	f.set(t, "s1", devices.AvailUnavailable, "")
	f.waitPerson(t, p, `{"on":true,"uncertain":true}`)

	f.restart(t)
	if got := f.personState(t, p); got != `{"on":true,"uncertain":true}` {
		t.Fatalf("after restart: %s", got)
	}
	if st := f.state(t, f.capExt(t, personExt(p.ID))); st.Availability != devices.AvailAvailable {
		t.Fatalf("availability %+v", st)
	}
	if got, err := f.svc.Person(context.Background(), p.ID); err != nil || !got.Present || !got.Uncertain {
		t.Fatalf("person %+v %v", got, err)
	}
	// The source reports again (still home): certain, the new service
	// follows the bus.
	f.set(t, "s1", devices.AvailAvailable, `{"on":true}`)
	f.waitPerson(t, p, `{"on":true}`)
	f.set(t, "s1", devices.AvailAvailable, `{"on":false}`)
	eventually(t, "timer", func() bool { return f.clock.pending() == 1 })
	f.clock.Advance(3 * time.Minute)
	f.waitPerson(t, p, `{"on":false}`)

	// A restart with an absent person and a source that is off stays absent.
	f.restart(t)
	f.waitPerson(t, p, `{"on":false}`)
}

func TestPersonSourceValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	bin := f.source(t, "bin", devices.CapBinarySensor)
	sw := f.source(t, "sw", devices.CapSwitch)
	mode, err := f.svc.CreateMode(ctx, "Nacht", KindSwitch, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	other := f.user(t, "anna") // no grants: sees nothing
	if _, err := f.svc.CreatePerson(ctx, other, PersonInput{Name: "X", Sources: []string{bin}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invisible capability: %v", err)
	}
	if _, err := f.pst.Create(ctx, policy.Grant{UserID: other.UserID, Target: policy.TargetCapability, TargetID: bin, Level: policy.LevelView}); err != nil {
		t.Fatal(err)
	}
	admin, err := f.ident.CreateUser(ctx, identity.NewUser{Username: "root", DisplayName: "root", Kind: identity.KindPerson, IsAdmin: true})
	if err != nil {
		t.Fatal(err)
	}
	adminActor := policy.Actor{Kind: policy.ActorUser, UserID: admin.ID}
	for name, in := range map[string]PersonInput{
		"unknown capability": {Name: "X", Sources: []string{"nope"}},
		"wrong type":         {Name: "X", Sources: []string{sw}},
		"helper capability":  {Name: "X", Sources: []string{f.capID(t, mode)}},
		"empty name":         {Name: " "},
		"bad debounce":       {Name: "X", DebounceSeconds: intp(-1)},
		"unknown user":       {Name: "X", UserID: "nobody"},
	} {
		if _, err := f.svc.CreatePerson(ctx, adminActor, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	p, err := f.svc.CreatePerson(ctx, other, PersonInput{Name: "Anna", Sources: []string{bin, bin}})
	if err != nil || len(p.Sources) != 1 {
		t.Fatalf("visible capability: %+v %v", p, err)
	}
	// The presence capabilities of other persons cannot be sources.
	if _, err := f.svc.CreatePerson(ctx, adminActor, PersonInput{Name: "Bob", Sources: []string{f.capExt(t, extAnyone)}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("presence as source: %v", err)
	}
	if _, err := f.svc.CreatePerson(ctx, adminActor, PersonInput{Name: "anna"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate: %v", err)
	}
	// A source already in place stays valid for an update; new ones are checked.
	sources := []string{bin, sw}
	if _, err := f.svc.UpdatePerson(ctx, other, p.ID, PersonPatch{Sources: &sources}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("update with wrong type: %v", err)
	}
	name := "Anna B"
	if got, err := f.svc.UpdatePerson(ctx, other, p.ID, PersonPatch{Name: &name, Sources: &[]string{bin}}); err != nil || got.Name != name {
		t.Fatalf("update: %+v %v", got, err)
	}
}

func intp(v int) *int { return &v }

func TestPersonsSortedAndUpdated(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.person(t, "zeta", nil)
	b := f.person(t, "Bob", nil)
	f.person(t, "alpha", nil)
	list, err := f.svc.Persons(ctx)
	if err != nil || len(list) != 3 || list[0].Name != "alpha" || list[1].Name != "Bob" || list[2].Name != "zeta" {
		t.Fatalf("sorted: %+v %v", list, err)
	}
	for _, p := range list {
		if p.Sources == nil {
			t.Fatalf("nil sources for %s", p.Name)
		}
	}
	name, d := "Robert", 60
	got, err := f.svc.UpdatePerson(ctx, systemActor, b.ID, PersonPatch{Name: &name, DebounceSeconds: &d})
	if err != nil || got.Name != "Robert" || got.DebounceSeconds != 60 {
		t.Fatalf("update %+v %v", got, err)
	}
	// (The registry keeps the capability's display name once created.)
	if again, err := f.svc.Person(ctx, b.ID); err != nil || again.Name != "Robert" {
		t.Fatalf("stored %+v %v", again, err)
	}
	if _, err := f.svc.UpdatePerson(ctx, systemActor, "nope", PersonPatch{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

// --- Carries from the modes review ---

type failingReg struct {
	*devices.Registry
	failUpsert, failRemove, failApply bool
}

func (r *failingReg) UpsertFromPlugin(ctx context.Context, pluginID string, d devices.PluginDevice) error {
	if r.failUpsert {
		return errors.New("boom")
	}
	return r.Registry.UpsertFromPlugin(ctx, pluginID, d)
}

func (r *failingReg) ApplyStateFromPlugin(ctx context.Context, pluginID, ext string, a devices.Availability, reason string, rep json.RawMessage, at time.Time) error {
	if r.failApply {
		return errors.New("boom")
	}
	return r.Registry.ApplyStateFromPlugin(ctx, pluginID, ext, a, reason, rep, at)
}

func (r *failingReg) RemoveFromPlugin(ctx context.Context, pluginID, ext string) error {
	if r.failRemove {
		return errors.New("boom")
	}
	return r.Registry.RemoveFromPlugin(ctx, pluginID, ext)
}

func (f *fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateModeRollsBackWhenPublishFails(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	fr := &failingReg{Registry: f.reg, failUpsert: true}
	f.svc.reg = fr
	if _, err := f.svc.CreateMode(ctx, "Nacht", KindSwitch, nil, nil); err == nil {
		t.Fatal("expected the publish error")
	}
	if n := f.count(t, `SELECT COUNT(*) FROM helper_modes`); n != 0 {
		t.Fatalf("%d mode rows after failed create", n)
	}
	fr.failUpsert = false
	if _, err := f.svc.CreateMode(ctx, "Nacht", KindSwitch, nil, nil); err != nil {
		t.Fatalf("same name after rollback: %v", err)
	}
}

func TestDeleteModeRemovesDeviceFirst(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	m, err := f.svc.CreateMode(ctx, "Nacht", KindSwitch, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fr := &failingReg{Registry: f.reg, failRemove: true}
	f.svc.reg = fr
	if err := f.svc.DeleteMode(ctx, m.ID); err == nil {
		t.Fatal("expected the remove error")
	}
	// Nothing was deleted: the mode is still managed, a retry works.
	if _, err := f.svc.Mode(ctx, m.ID); err != nil {
		t.Fatalf("mode after failed delete: %v", err)
	}
	f.capID(t, m)
	fr.failRemove = false
	if err := f.svc.DeleteMode(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM plugin_devices WHERE plugin_id = 'helpers'`); n != 0 {
		t.Fatalf("%d helper devices after delete", n)
	}
}

func TestStartRemovesOrphanDevices(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	kept, _ := f.svc.CreateMode(ctx, "Kept", KindSwitch, nil, nil)
	gone, _ := f.svc.CreateMode(ctx, "Gone", KindSwitch, nil, nil)
	p := f.person(t, "Anna", nil)
	// A row removed behind the service's back (a delete that failed half-way)
	// and a device nothing backs.
	if _, err := f.db.Exec(`DELETE FROM helper_modes WHERE id = ?`, gone.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.UpsertFromPlugin(ctx, devices.HelpersPluginID, devices.PluginDevice{
		ExternalID: "ghost:1", Name: "Ghost",
		Capabilities: []devices.PluginCapability{{ExternalID: "ghost:1", Key: "g", Name: "g", Type: devices.CapSwitch}},
	}); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	rows, err := f.db.Query(`SELECT external_device_id FROM plugin_devices WHERE plugin_id = 'helpers' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		got = append(got, s)
	}
	want := []string{presenceDeviceID, ExternalID(kept.ID)}
	sort.Strings(want)
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("devices after start %v, want %v", got, want)
	}
	f.capExt(t, personExt(p.ID))

	// Without persons the presence device is an orphan too.
	if err := f.svc.DeletePerson(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.UpsertFromPlugin(ctx, devices.HelpersPluginID, devices.PluginDevice{
		ExternalID: presenceDeviceID, Name: "Anwesenheit",
		Capabilities: []devices.PluginCapability{{ExternalID: extAnyone, Key: "a", Name: "a", Type: devices.CapBinarySensor}},
	}); err != nil {
		t.Fatal(err)
	}
	f.restart(t)
	if n := f.count(t, `SELECT COUNT(*) FROM plugin_devices WHERE plugin_id = 'helpers' AND external_device_id = ?`, presenceDeviceID); n != 0 {
		t.Fatal("presence device without persons survived start")
	}
}

// quiet changes a source's reported value without any bus event (as a lost
// or never published transition would).
func (f *fixture) quiet(t *testing.T, capID, reported string) {
	t.Helper()
	if _, err := f.db.Exec(`UPDATE capability_state SET reported = ? WHERE capability_id = ?`, reported, capID); err != nil {
		t.Fatal(err)
	}
}

func TestPresencePeriodicResync(t *testing.T) {
	f := newFixture(t)
	src := f.source(t, "s1", devices.CapBinarySensor)
	f.set(t, "s1", devices.AvailAvailable, `{"on":true}`)
	// A fresh service: the state event of set must not reach the listener
	// after quiet below (it would recompute before the tick).
	f.restart(t)
	p := f.person(t, "Anna", intp(0), src)
	anyone := f.capExt(t, extAnyone)
	f.quiet(t, src, `{"on":false}`)
	f.clock.Advance(59 * time.Second)
	if got := f.personState(t, p); got != `{"on":true}` {
		t.Fatalf("before the tick: %s", got)
	}
	f.clock.Advance(time.Second)
	if got := f.personState(t, p); got != `{"on":false}` {
		t.Fatalf("after the tick: %s", got)
	}
	if got := string(f.state(t, anyone).Reported); got != `{"on":false}` {
		t.Fatalf("anyone after the tick: %s", got)
	}
	// The resync keeps ticking.
	f.quiet(t, src, `{"on":true}`)
	f.clock.Advance(time.Minute)
	if got := f.personState(t, p); got != `{"on":true}` {
		t.Fatalf("second tick: %s", got)
	}
	// Close ends the ticks.
	f.svc.Close()
	f.quiet(t, src, `{"on":false}`)
	f.clock.Advance(time.Hour)
	if got := f.personState(t, p); got != `{"on":true}` {
		t.Fatalf("tick after Close: %s", got)
	}
}

func TestPresenceDroppedEventsTriggerResync(t *testing.T) {
	f := newFixture(t)
	src := f.source(t, "s1", devices.CapBinarySensor)
	f.set(t, "s1", devices.AvailAvailable, `{"on":true}`)
	p := f.person(t, "Anna", intp(0), src)
	f.quiet(t, src, `{"on":false}`)
	// Hold the service so the listener stops draining, overflow the buffer,
	// then let it go: no clock tick, the dropped counter alone resyncs.
	f.svc.mu.Lock()
	for range 400 {
		f.bus.Publish(events.Event{Kind: events.KindState, Payload: devices.StateEvent{CapabilityID: "unrelated"}})
	}
	f.svc.mu.Unlock()
	f.waitPerson(t, p, `{"on":false}`)
}

func TestPresenceDeletedSourceDropsOut(t *testing.T) {
	f := newFixture(t)
	a := f.source(t, "a", devices.CapBinarySensor)
	b := f.source(t, "b", devices.CapBinarySensor)
	f.set(t, "a", devices.AvailAvailable, `{"on":true}`)
	f.set(t, "b", devices.AvailAvailable, `{"on":false}`)
	p := f.person(t, "Anna", intp(0), a, b)
	f.waitPerson(t, p, `{"on":true}`)
	if err := f.reg.RemoveFromPlugin(context.Background(), "zigbee", "dev-a"); err != nil {
		t.Fatal(err)
	}
	// The cascade removed the source row; the resync forgets the source and
	// the remaining one decides, certain.
	f.clock.Advance(time.Minute)
	if got := f.personState(t, p); got != `{"on":false}` {
		t.Fatalf("after source deletion: %s", got)
	}
	got, err := f.svc.Person(context.Background(), p.ID)
	if err != nil || len(got.Sources) != 1 || got.Sources[0] != b || got.Uncertain {
		t.Fatalf("person %+v %v", got, err)
	}
}

func TestCreatePersonRollsBackWhenReportFails(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	fr := &failingReg{Registry: f.reg, failApply: true}
	f.svc.reg = fr
	if _, err := f.svc.CreatePerson(ctx, systemActor, PersonInput{Name: "Anna"}); err == nil {
		t.Fatal("expected the report error")
	}
	if n := f.count(t, `SELECT COUNT(*) FROM helper_persons`); n != 0 {
		t.Fatalf("%d person rows after failed create", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM plugin_devices WHERE plugin_id = 'helpers'`); n != 0 {
		t.Fatalf("%d helper devices after failed create", n)
	}
	f.svc.mu.Lock()
	left := len(f.svc.presence)
	f.svc.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d live person states left", left)
	}
	fr.failApply = false
	if _, err := f.svc.CreatePerson(ctx, systemActor, PersonInput{Name: "Anna"}); err != nil {
		t.Fatalf("same name after rollback: %v", err)
	}
}
