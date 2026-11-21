package devices

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"smarthome/internal/audit"
	"smarthome/internal/policy"
)

func TestOfflineWindowsValidated(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.capability(t, f.device(t, "TV", "", ""), "player", CapMediaPlayer, "tv")
	for _, bad := range []string{
		`[{"days":[0],"from":"22:00","to":"07:00"}]`,
		`[{"days":[8],"from":"22:00","to":"07:00"}]`,
		`[{"days":[],"from":"22:00","to":"07:00"}]`,
		`[{"days":[1],"from":"24:00","to":"07:00"}]`,
		`[{"days":[1],"from":"22:60","to":"07:00"}]`,
		`[{"days":[1],"from":"7:00","to":"08:00"}]`,
		`[{"days":[1],"from":"22:00"}]`,
		`[{"days":[1],"from":"22:00","to":"07:00","x":1}]`,
		`[1]`,
		`null`,
		`[] []`,
		`[]x`,
	} {
		if err := f.reg.UpdateCapability(ctx, c, CapabilityPatch{OfflineWindows: raw(bad)}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	good := `[{"days":[1,7],"from":"22:00","to":"07:00"},{"days":[3],"from":"00:00","to":"23:59"}]`
	if err := f.reg.UpdateCapability(ctx, c, CapabilityPatch{OfflineWindows: raw(good)}); err != nil {
		t.Fatal(err)
	}
	got, _ := f.reg.GetCapability(ctx, c)
	ws, err := ParseOfflineWindows(got.OfflineWindows)
	if err != nil || len(ws) != 2 || ws[0].Days[1] != 7 || ws[0].From != "22:00" || ws[1].To != "23:59" {
		t.Fatalf("%v %+v", err, ws)
	}
}

func TestAvailabilitySinceTracksChanges(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.capability(t, f.device(t, "Lampe", "", ""), "light", CapLight, "l1")
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	since := func() time.Time {
		t.Helper()
		snap, err := f.reg.HealthSnapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range snap {
			if h.CapabilityID == c {
				if h.AvailabilitySince == nil {
					return time.Time{}
				}
				return *h.AvailabilitySince
			}
		}
		t.Fatal("capability missing from snapshot")
		return time.Time{}
	}
	apply := func(a Availability, at time.Time) {
		t.Helper()
		if err := f.reg.ApplyStateFromPlugin(ctx, "p", "l1", a, "", raw(`{"on":true}`), at); err != nil {
			t.Fatal(err)
		}
	}
	apply(AvailAvailable, t0)
	if !since().Equal(t0) {
		t.Fatalf("since %v", since())
	}
	apply(AvailAvailable, t0.Add(time.Minute)) // no change
	if !since().Equal(t0) {
		t.Fatalf("since moved without change: %v", since())
	}
	apply(AvailUnavailable, t0.Add(2*time.Minute))
	if !since().Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("since %v", since())
	}
	if err := f.reg.SetPluginAvailability(ctx, "p", AvailUnavailable, t0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !since().Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("unchanged availability moved since: %v", since())
	}
	if err := f.reg.SetPluginAvailability(ctx, "p", AvailAvailable, t0.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !since().Equal(t0.Add(4 * time.Minute)) {
		t.Fatalf("since %v", since())
	}
}

func TestHealthSnapshot(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	area, err := f.reg.CreateArea(ctx, "Küche")
	if err != nil {
		t.Fatal(err)
	}
	dev := f.device(t, "Sensor", area.ID, "")
	c := f.capability(t, dev, "battery", CapSensor, "b1")
	l := f.capability(t, dev, "light", CapLight, "l1")
	if _, err := f.reg.CreateGroup(ctx, "Gruppe", "", "", []string{l}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "b1", AvailAvailable, "", raw(`{"value":9}`), at); err != nil {
		t.Fatal(err)
	}
	snap, err := f.reg.HealthSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap) != 2 {
		t.Fatalf("groups must be left out: %+v", snap)
	}
	var got CapHealth
	for _, h := range snap {
		if h.CapabilityID == c {
			got = h
		}
	}
	if got.DeviceID != dev || got.AreaID != area.ID || got.PluginID != "p" || got.Type != CapSensor ||
		got.Availability != AvailAvailable || got.LastSeenAt == nil || !got.LastSeenAt.Equal(at) ||
		string(got.Reported) != `{"value":9}` || got.DisplayType != "sensor" {
		t.Fatalf("%+v", got)
	}
}

// TestGroupStatesForMatchesSingle: the batched group state is the same as
// the one-by-one state, for visible and invisible groups.
func TestGroupStatesForMatchesSingle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.user(t, "anna", false)
	dev := f.device(t, "Lampen", "", "")
	l1 := f.capability(t, dev, "l1", CapLight, "l1")
	l2 := f.capability(t, dev, "l2", CapLight, "l2")
	f.grant(t, a, policy.TargetCapability, l1, policy.LevelView)
	var groups []string
	for i, members := range [][]string{{l1, l2}, {l2}, {l1}} {
		g, err := f.reg.CreateGroup(ctx, "G"+string(rune('A'+i)), "", "", members)
		if err != nil {
			t.Fatal(err)
		}
		d, _ := f.reg.GetDevice(ctx, g.ID)
		groups = append(groups, d.Capabilities[0].ID)
	}
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "l2", AvailAvailable, "", raw(`{"on":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	batch, err := f.reg.GroupStatesFor(ctx, a, append(groups, "nope"))
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		st, vis, err := f.reg.GroupStateFor(ctx, a, g)
		if err != nil {
			t.Fatal(err)
		}
		bst, bvis := batch[g]
		if vis != bvis {
			t.Fatalf("group %s: visible %v vs %v", g, vis, bvis)
		}
		if vis {
			x, _ := json.Marshal(st)
			y, _ := json.Marshal(bst)
			if string(x) != string(y) {
				t.Fatalf("group %s: %s vs %s", g, x, y)
			}
		}
	}
	if _, ok := batch["nope"]; ok {
		t.Fatal("unknown group in result")
	}
}

func TestCommandResultObserved(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	admin := f.user(t, "admin", true)
	c := f.capability(t, f.device(t, "Lampe", "", ""), "light", CapLight, "l1")
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "l1", AvailAvailable, "", raw(`{"on":false}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	var results []string
	f.reg.ConfigureCommands(CommandConfig{Dispatcher: &fakeDispatcher{}, Audit: audit.New(f.db), PINs: f.ident,
		AfterFunc: func(time.Duration, func()) {}, OnResult: func(r string) { results = append(results, r) }})
	if _, err := f.reg.Execute(ctx, admin, c, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0] != ResultOK {
		t.Fatalf("%v", results)
	}
}
