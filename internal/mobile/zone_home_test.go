package mobile

import (
	"context"
	"testing"
	"time"

	"smarthome/internal/devices"
)

func TestResolveZoneHomeFlaggedInsideHome(t *testing.T) {
	home := Zone{ID: "primary", Latitude: 52.5, Longitude: 13.4, RadiusM: 500, Home: true, Primary: true}
	flat := Zone{ID: "flat", Latitude: 52.5, Longitude: 13.4, RadiusM: 50, Home: true}
	// The smaller zone wins as before; its own ID stays the zone value.
	if got := ResolveZone("", 52.5, 13.4, 10, []Zone{home, flat}); got != "flat" {
		t.Fatalf("zone %q", got)
	}
	if !inHome("flat", []Zone{home, flat}) || !inHome(HomeZoneID, []Zone{home}) || inHome(HomeZoneID, nil) || inHome(AwayZoneID, []Zone{home, flat}) {
		t.Fatal("inHome")
	}
	if inHome("flat", []Zone{{ID: "flat"}}) {
		t.Fatal("unflagged zone is not home")
	}
}

func (f *fixture) flat(t *testing.T, home bool) devices.Zone {
	t.Helper()
	r := 50
	z, err := f.reg.CreateZone(context.Background(), devices.ZoneInput{Name: "Wohnung", Latitude: fp(52.5), Longitude: fp(13.4), RadiusM: &r, IsHome: home})
	if err != nil {
		t.Fatal(err)
	}
	return z
}

func TestPresenceInHomeFlaggedZone(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	prim := f.setHome(t, 52.5, 13.4) // radius 100 circle around the flat
	z := f.flat(t, true)
	id := f.register(t, f.user(t, "collin")).Device.ID

	zones, _ := f.svc.Zones(ctx)
	if len(zones) != 2 || zones[0].ID != prim.ID || !zones[0].Primary || !zones[1].Home || zones[1].Primary {
		t.Fatalf("zones %+v", zones)
	}
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(52.5, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyZone); m["value"] != z.ID {
		t.Fatalf("zone %v", m)
	}
	if m, _ := f.state(t, id, KeyPresence); m["on"] != true {
		t.Fatalf("presence in a home zone: %v", m)
	}
	// Inside the home circle but outside the flat: still home.
	f.now = f.now.Add(time.Minute)
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(52.5006, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyZone); m["value"] != HomeZoneID {
		t.Fatalf("zone %v", m)
	}
	// Outside everything.
	f.now = f.now.Add(time.Minute)
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(53.5, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyPresence); m["on"] != false {
		t.Fatalf("presence away: %v", m)
	}
}

func TestPresenceFlaggedZoneWithoutSettingsHome(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.flat(t, true)
	id := f.register(t, f.user(t, "collin")).Device.ID
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(52.5, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, st := f.state(t, id, KeyPresence); m["on"] != true || st.Availability != devices.AvailAvailable {
		t.Fatalf("presence %v %+v", m, st)
	}
}

func TestResyncPresenceAfterFlagToggle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.setHome(t, 53.0, 13.4) // the settings home is elsewhere
	z := f.flat(t, false)
	id := f.register(t, f.user(t, "collin")).Device.ID
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(52.5, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyPresence); m["on"] != false {
		t.Fatalf("unflagged zone: %v", m)
	}
	yes := true
	if err := f.reg.UpdateZone(ctx, z.ID, devices.ZonePatch{IsHome: &yes}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ResyncPresence(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyPresence); m["on"] != true {
		t.Fatalf("after flagging: %v", m)
	}
	if m, _ := f.state(t, id, KeyZone); m["value"] != z.ID {
		t.Fatalf("zone value stays: %v", m)
	}
	no := false
	_ = f.reg.UpdateZone(ctx, z.ID, devices.ZonePatch{IsHome: &no})
	if err := f.svc.ResyncPresence(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyPresence); m["on"] != false {
		t.Fatalf("after unflagging: %v", m)
	}
}
