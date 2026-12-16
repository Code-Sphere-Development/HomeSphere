package mobile

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/devices"
	"smarthome/internal/events"
)

// legacyHome sets the home of the settings as it was before the primary
// Bereich: location.latitude/longitude/radius_m (and the address).
func (f *fixture) legacyHome(t *testing.T, lat, lon float64, radius int) {
	t.Helper()
	ctx := context.Background()
	for k, v := range map[string]any{automations.SettingLatitude: lat, automations.SettingLongitude: lon,
		automations.SettingRadius: radius, automations.SettingAddress: "Weg 1, Berlin"} {
		if err := f.st.Set(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *fixture) zonesOf(t *testing.T) []devices.Zone {
	t.Helper()
	list, err := f.reg.ListZones(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (f *fixture) zoneNamed(t *testing.T, name string) devices.Zone {
	t.Helper()
	for _, z := range f.zonesOf(t) {
		if z.Name == name {
			return z
		}
	}
	t.Fatalf("no zone %q in %+v", name, f.zonesOf(t))
	return devices.Zone{}
}

func (f *fixture) migrated(t *testing.T) bool {
	t.Helper()
	b, err := f.st.GetBool(context.Background(), SettingHomeMigrated)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *fixture) newZone(t *testing.T, name string, lat, lon float64, radius int, home bool) devices.Zone {
	t.Helper()
	z, err := f.reg.CreateZone(context.Background(), devices.ZoneInput{Name: name, Latitude: &lat, Longitude: &lon, RadiusM: &radius, IsHome: home})
	if err != nil {
		t.Fatal(err)
	}
	return z
}

func TestMigrateHomeNothingToCarryOver(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// No location, no zone: no home, as before.
	if err := f.svc.MigrateHome(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.zonesOf(t)) != 0 || !f.migrated(t) {
		t.Fatalf("zones %+v migrated %v", f.zonesOf(t), f.migrated(t))
	}
	// Zones without a primary and without a location in the settings: unchanged.
	f2 := newFixture(t)
	z := f2.newZone(t, "Wohnung", 52.5, 13.4, 50, false)
	if err := f2.svc.MigrateHome(ctx); err != nil {
		t.Fatal(err)
	}
	got := f2.zonesOf(t)
	if len(got) != 1 || got[0].ID != z.ID || got[0].IsPrimary || got[0].IsHome {
		t.Fatalf("zones %+v", got)
	}
	// The marker is set: a location entered later is no reason to create a
	// Bereich at the next start.
	f2.legacyHome(t, 52.5, 13.4, 100)
	if err := f2.svc.MigrateHome(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f2.zonesOf(t); len(got) != 1 || got[0].IsPrimary {
		t.Fatalf("second run: %+v", got)
	}
}

func TestMigrateHomeCreatesBereich(t *testing.T) {
	for _, c := range []struct{ locale, name string }{{"de", "Zuhause"}, {"en", "Home"}, {"", "Zuhause"}} {
		f := newFixture(t)
		ctx := context.Background()
		f.svc.Locale = func(context.Context) string { return c.locale }
		f.legacyHome(t, 52.5, 13.4, 250)
		// A Bereich elsewhere does not contain the home.
		f.newZone(t, "Arbeit", 52.6, 13.4, 200, false)
		if err := f.svc.MigrateHome(ctx); err != nil {
			t.Fatal(err)
		}
		z := f.zoneNamed(t, c.name)
		if !z.IsPrimary || !z.IsHome || *z.RadiusM != 250 || *z.Latitude != 52.5 || *z.Longitude != 13.4 || z.Address != "Weg 1, Berlin" {
			t.Fatalf("%s: created %+v", c.locale, z)
		}
		if f.zonesOf(t)[0].ID != z.ID || len(f.zonesOf(t)) != 2 {
			t.Fatalf("primary first: %+v", f.zonesOf(t))
		}
		if !f.migrated(t) {
			t.Fatal("not marked")
		}
		// Twice: nothing more.
		if err := f.svc.MigrateHome(ctx); err != nil {
			t.Fatal(err)
		}
		if len(f.zonesOf(t)) != 2 {
			t.Fatalf("second run: %+v", f.zonesOf(t))
		}
	}
}

func TestMigrateHomePicksAZone(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		setup func(f *fixture)
		want  string // name of the zone that becomes primary
	}{
		{"one containing", func(f *fixture) {
			f.newZone(t, "Arbeit", 52.6, 13.4, 200, false)
			f.newZone(t, "Wohnung", 52.5001, 13.4, 50, false)
		}, "Wohnung"},
		{"nearest of several", func(f *fixture) {
			f.newZone(t, "Garten", 52.5004, 13.4, 300, false)
			f.newZone(t, "Haus", 52.5001, 13.4, 300, false)
		}, "Haus"},
		{"home zones first", func(f *fixture) {
			f.newZone(t, "Nah", 52.5, 13.4, 50, false)
			f.newZone(t, "Zuhause-Zone", 52.5008, 13.4, 300, true)
		}, "Zuhause-Zone"},
		{"same distance: by ID, deterministic", func(f *fixture) {
			f.newZone(t, "A", 52.5, 13.4, 50, false)
			f.newZone(t, "B", 52.5, 13.4, 50, false)
		}, ""}, // checked below: the smaller ID
		{"a centre inside the old home circle is enough", func(f *fixture) {
			f.newZone(t, "Nebenan", 52.5006, 13.4, 50, false) // about 67 m away: outside its own 50 m, inside the home's 100 m
		}, "Nebenan"},
		{"overlapping circles alone are not enough", func(f *fixture) {
			f.newZone(t, "Angrenzend", 52.5012, 13.4, 50, false) // about 133 m away: the circles overlap, neither centre is inside the other
		}, "Zuhause"},
		{"a zone apart from the home circle is not the home", func(f *fixture) {
			f.newZone(t, "Weit weg", 52.503, 13.4, 50, false) // about 330 m away
		}, "Zuhause"},
	} {
		f := newFixture(t)
		f.legacyHome(t, 52.5, 13.4, 100)
		c.setup(f)
		before := len(f.zonesOf(t))
		if err := f.svc.MigrateHome(ctx); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var primaries []devices.Zone
		for _, z := range f.zonesOf(t) {
			if z.IsPrimary {
				primaries = append(primaries, z)
			}
		}
		if len(primaries) != 1 || !primaries[0].IsHome {
			t.Fatalf("%s: primaries %+v", c.name, primaries)
		}
		want := c.want
		if want == "" {
			a, b := f.zoneNamed(t, "A"), f.zoneNamed(t, "B")
			want = a.Name
			if b.ID < a.ID {
				want = b.Name
			}
		}
		if primaries[0].Name != want {
			t.Fatalf("%s: primary %q, want %q", c.name, primaries[0].Name, want)
		}
		wantCount := before
		if want == "Zuhause" {
			wantCount++
		}
		if len(f.zonesOf(t)) != wantCount {
			t.Fatalf("%s: %d zones, want %d", c.name, len(f.zonesOf(t)), wantCount)
		}
	}
}

func TestMigrateHomeKeepsAnExistingPrimary(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	prim := f.setHome(t, 52.5, 13.4)
	f.legacyHome(t, 40.0, 10.0, 500) // the settings point somewhere else entirely
	other := f.newZone(t, "Büro", 40.0, 10.0, 100, false)
	if err := f.svc.MigrateHome(ctx); err != nil {
		t.Fatal(err)
	}
	for _, z := range f.zonesOf(t) {
		if (z.ID == prim.ID) != z.IsPrimary || (z.ID == other.ID && z.IsHome) {
			t.Fatalf("changed: %+v", z)
		}
	}
	if len(f.zonesOf(t)) != 2 || !f.migrated(t) {
		t.Fatalf("zones %+v", f.zonesOf(t))
	}
}

// legacyPhone is a phone as the version before left it: stored zone "home",
// zone value "home", presence on.
func (f *fixture) legacyPhone(t *testing.T, zone string, present bool) string {
	t.Helper()
	ctx := context.Background()
	id := f.register(t, f.user(t, "collin")).Device.ID
	if _, err := f.db.ExecContext(ctx, `UPDATE mobile_devices SET zone_id = ?, location_at = ? WHERE id = ?`, zone, f.now.Add(-time.Hour).UTC().Format(time.RFC3339), id); err != nil {
		t.Fatal(err)
	}
	for key, state := range map[string]json.RawMessage{KeyZone: valueState(zone), KeyPresence: onState(present)} {
		if err := f.reg.ApplyStateFromPlugin(ctx, devices.MobileAppPluginID, extID(id, key), devices.AvailAvailable, "", state, f.now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// The update on the owner's instance: a phone at home stays at home, the
// stored zone follows to the Bereich, nothing is written to the states
// (no event, so no rule fires), and the next reports behave as before.
func TestMigrateHomeKeepsPresenceOfPhones(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.legacyHome(t, 52.5, 13.4, 100)
	wohnung := f.newZone(t, "Wohnung", 52.5, 13.4, 100, false)
	home := f.legacyPhone(t, HomeZoneID, true)
	away := f.legacyPhone2(t)

	type snap struct {
		reported string
		at       time.Time
		avail    devices.Availability
	}
	take := func(id, key string) snap {
		m, st := f.state(t, id, key)
		b, _ := json.Marshal(m)
		if st.ReportedAt == nil {
			t.Fatal("no reported_at")
		}
		return snap{string(b), *st.ReportedAt, st.Availability}
	}
	keys := []string{KeyZone, KeyPresence}
	before := map[string]snap{}
	for _, id := range []string{home, away} {
		for _, k := range keys {
			before[id+k] = take(id, k)
		}
	}
	// State events published from here on.
	changes, stop := f.bus.Subscribe(100, events.KindState)
	defer stop()

	svc := New(f.db, f.reg, f.pst, f.st)
	svc.now = func() time.Time { return f.now }
	if err := svc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)

	if !f.zoneNamed(t, "Wohnung").IsPrimary || f.zoneNamed(t, "Wohnung").ID != wohnung.ID {
		t.Fatalf("zones %+v", f.zonesOf(t))
	}
	if d, _ := svc.Get(ctx, home); d.ZoneID != wohnung.ID {
		t.Fatalf("stored zone of the phone at home: %q", d.ZoneID)
	}
	if d, _ := svc.Get(ctx, away); d.ZoneID != AwayZoneID {
		t.Fatalf("stored zone of the phone away: %q", d.ZoneID)
	}
	for _, id := range []string{home, away} {
		for _, k := range keys {
			if got := take(id, k); got != before[id+k] {
				t.Errorf("%s %s changed: %+v -> %+v", id, k, before[id+k], got)
			}
		}
	}
	if m, _ := f.state(t, home, KeyZone); m["value"] != HomeZoneID {
		t.Fatalf("zone value %v", m)
	}
	if n := len(changes); n != 0 {
		t.Fatalf("%d state events published by the migration", n)
	}
	// The label of "home" is now the Bereich's name.
	if labels := f.zoneLabels(t, home); labels[HomeZoneID] != "Wohnung" || labels[AwayZoneID] != "Unterwegs" {
		t.Fatalf("labels %v", labels)
	}
	// A recomputation (as after any edit of a Bereich) changes nothing either.
	if err := svc.ResyncPresence(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(changes); n != 0 {
		t.Fatalf("%d state events published by the resync", n)
	}
	for _, id := range []string{home, away} {
		for _, k := range keys {
			if got := take(id, k); got != before[id+k] {
				t.Errorf("after resync %s %s changed: %+v -> %+v", id, k, before[id+k], got)
			}
		}
	}
	// The next report from just outside the circle keeps the phone at home
	// (hysteresis with the Bereich as the current zone), farther away leaves.
	f.now = f.now.Add(time.Minute)
	if _, err := svc.Report(ctx, home, ReportInput{Location: loc(52.5+110/111_195.0, 13.4, 50, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, home, KeyPresence); m["on"] != true {
		t.Fatalf("hysteresis: %v", m)
	}
	if m, _ := f.state(t, home, KeyZone); m["value"] != HomeZoneID {
		t.Fatalf("zone %v", m)
	}
	f.now = f.now.Add(time.Minute)
	if _, err := svc.Report(ctx, home, ReportInput{Location: loc(53.5, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, home, KeyPresence); m["on"] != false {
		t.Fatalf("left: %v", m)
	}
	if m, _ := f.state(t, home, KeyZone); m["value"] != AwayZoneID {
		t.Fatalf("zone %v", m)
	}
}

// Without any Bereich the migration creates one, and the phones at home
// stay at home as well.
func TestMigrateHomeCreatedBereichKeepsPresence(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.legacyHome(t, 52.5, 13.4, 100)
	id := f.legacyPhone(t, HomeZoneID, true)
	svc := New(f.db, f.reg, f.pst, f.st)
	svc.now = func() time.Time { return f.now }
	if err := svc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	z := f.zoneNamed(t, "Zuhause")
	if d, _ := svc.Get(ctx, id); d.ZoneID != z.ID {
		t.Fatalf("stored zone %q, want %q", d.ZoneID, z.ID)
	}
	if m, st := f.state(t, id, KeyPresence); m["on"] != true || st.Availability != devices.AvailAvailable {
		t.Fatalf("presence %v %+v", m, st)
	}
	// A second start changes nothing.
	svc2 := New(f.db, f.reg, f.pst, f.st)
	svc2.now = func() time.Time { return f.now }
	if err := svc2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	if len(f.zonesOf(t)) != 1 {
		t.Fatalf("zones %+v", f.zonesOf(t))
	}
}

// Presence with a stored "home" that was not rewritten (a row written
// between the update and the migration) still counts as at home.
func TestInHomeOldAliasFollowsThePrimary(t *testing.T) {
	prim := Zone{ID: "p", Home: true, Primary: true}
	other := Zone{ID: "o", Home: true}
	if !inHome(HomeZoneID, []Zone{other, prim}) || inHome(HomeZoneID, []Zone{other}) {
		t.Fatal("alias")
	}
	if got := ZoneValue("p", []Zone{prim, other}); got != HomeZoneID {
		t.Fatalf("primary value %q", got)
	}
	if got := ZoneValue("o", []Zone{prim, other}); got != "o" {
		t.Fatalf("other home zone keeps its ID: %q", got)
	}
	if got := ZoneValue(AwayZoneID, []Zone{prim}); got != AwayZoneID {
		t.Fatalf("away %q", got)
	}
}

// Changing the primary Bereich moves "home": the phones in the new one
// report "home", those in the former one report its own ID.
func TestResyncFollowsAChangedPrimary(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.setHome(t, 52.5, 13.4)
	b := f.newZone(t, "Haus 2", 52.7, 13.4, 100, false)
	id := f.register(t, f.user(t, "collin")).Device.ID
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(52.5, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyZone); m["value"] != HomeZoneID {
		t.Fatalf("zone %v", m)
	}
	yes := true
	if err := f.reg.UpdateZone(ctx, b.ID, devices.ZonePatch{IsPrimary: &yes}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ResyncPresence(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyZone); m["value"] != a.ID {
		t.Fatalf("the former primary keeps its own ID: %v", m)
	}
	// The former primary is not flagged as home any more than before: it
	// still counts as home (the flag stays), only "primary" moved.
	if m, _ := f.state(t, id, KeyPresence); m["on"] != true {
		t.Fatalf("presence %v", m)
	}
	if labels := f.zoneLabels(t, id); labels[HomeZoneID] != "Haus 2" || labels[a.ID] != "Wohnung" {
		t.Fatalf("labels %v", labels)
	}
}

// legacyPhone2 is a second phone (another user), away from home.
func (f *fixture) legacyPhone2(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	r, err := f.svc.Register(ctx, f.user(t, "anna"), reg1("Annas iPhone", "1c4b7e0a-2d3c-4b5a-9c7d-8e9f0a1b2c3d"))
	if err != nil {
		t.Fatal(err)
	}
	id := r.Device.ID
	if _, err := f.db.ExecContext(ctx, `UPDATE mobile_devices SET zone_id = ?, location_at = ? WHERE id = ?`, AwayZoneID, f.now.Add(-time.Hour).UTC().Format(time.RFC3339), id); err != nil {
		t.Fatal(err)
	}
	for key, state := range map[string]json.RawMessage{KeyZone: valueState(AwayZoneID), KeyPresence: onState(false)} {
		if err := f.reg.ApplyStateFromPlugin(ctx, devices.MobileAppPluginID, extID(id, key), devices.AvailAvailable, "", state, f.now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// zoneLabels are the value labels of the zone capability of a device.
func (f *fixture) zoneLabels(t *testing.T, deviceID string) map[string]any {
	t.Helper()
	ctx := context.Background()
	capID, err := f.reg.CapabilityBySource(ctx, devices.MobileAppPluginID, extID(deviceID, KeyZone))
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.reg.GetCapability(ctx, capID)
	if err != nil {
		t.Fatal(err)
	}
	var a map[string]any
	if err := json.Unmarshal(c.Attributes, &a); err != nil {
		t.Fatal(err)
	}
	return a["value_labels"].(map[string]any)
}

// The matching Bereich grows until it covers the old home circle, so a phone
// that was at home by the (larger) circle of the settings stays at home at
// its next report; a Bereich that is big enough stays as it is.
func TestMigrateHomeCoversTheOldHomeCircle(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.legacyHome(t, 52.5, 13.4, 150)
	small := f.newZone(t, "Wohnung", 52.5001, 13.4, 60, false) // about 11 m from the point
	big := f.newZone(t, "Gelände", 52.5, 13.4, 500, true)      // already covers the circle
	// The phone is 125 m from the point: inside the old home, outside "Wohnung".
	spot := 52.5 + 125/111_195.0
	if Haversine(52.5001, 13.4, spot, 13.4) <= 70 {
		t.Fatal("test setup")
	}
	svc := New(f.db, f.reg, f.pst, f.st)
	svc.now = func() time.Time { return f.now }
	if err := svc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	// Home zones first: the big one is picked, unchanged.
	if z := f.zone(t, big.ID); !z.IsPrimary || *z.RadiusM != 500 {
		t.Fatalf("big %+v", z)
	}
	if z := f.zone(t, small.ID); z.IsPrimary || *z.RadiusM != 60 {
		t.Fatalf("small %+v", z)
	}

	// Without the big one the small one is picked and grows to 11 + 150.
	f2 := newFixture(t)
	f2.legacyHome(t, 52.5, 13.4, 150)
	small2 := f2.newZone(t, "Wohnung", 52.5001, 13.4, 60, false)
	id2 := f2.legacyPhone(t, HomeZoneID, true)
	svc2 := New(f2.db, f2.reg, f2.pst, f2.st)
	svc2.now = func() time.Time { return f2.now }
	if err := svc2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	z := f2.zone(t, small2.ID)
	want := int(math.Ceil(Haversine(52.5, 13.4, 52.5001, 13.4))) + 150
	if !z.IsPrimary || !z.IsHome || *z.RadiusM != want {
		t.Fatalf("small2 %+v radius %d, want %d", z, *z.RadiusM, want)
	}
	f2.now = f2.now.Add(time.Minute)
	if _, err := svc2.Report(ctx, id2, ReportInput{Location: loc(spot, 13.4, 10, f2.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f2.state(t, id2, KeyPresence); m["on"] != true {
		t.Fatalf("the phone at home before is at home after: %v", m)
	}
	if m, _ := f2.state(t, id2, KeyZone); m["value"] != HomeZoneID {
		t.Fatalf("zone %v", m)
	}
}

func (f *fixture) zone(t *testing.T, id string) devices.Zone {
	t.Helper()
	for _, z := range f.zonesOf(t) {
		if z.ID == id {
			return z
		}
	}
	t.Fatalf("zone %s missing", id)
	return devices.Zone{}
}
