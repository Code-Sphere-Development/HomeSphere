package devices

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func fp(v float64) *float64 { return &v }
func ip(v int) *int         { return &v }

func TestZoneValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	bad := map[string]ZoneInput{
		"empty name":         {Name: "  "},
		"lat without lon":    {Name: "A", Latitude: fp(1)},
		"lon without lat":    {Name: "A", Longitude: fp(1)},
		"lat too big":        {Name: "A", Latitude: fp(90.1), Longitude: fp(0)},
		"lat too small":      {Name: "A", Latitude: fp(-91), Longitude: fp(0)},
		"lon too big":        {Name: "A", Latitude: fp(0), Longitude: fp(180.5)},
		"radius too small":   {Name: "A", Latitude: fp(0), Longitude: fp(0), RadiusM: ip(9)},
		"radius too big":     {Name: "A", Latitude: fp(0), Longitude: fp(0), RadiusM: ip(50001)},
		"radius no location": {Name: "A", RadiusM: ip(100)},
	}
	for name, in := range bad {
		if _, err := f.reg.CreateZone(ctx, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	z, err := f.reg.CreateZone(ctx, ZoneInput{Name: " Parkplatz ", Latitude: fp(52.5), Longitude: fp(13.4), Address: " Weg 1 "})
	if err != nil || z.Name != "Parkplatz" || z.Address != "Weg 1" || z.RadiusM == nil || *z.RadiusM != DefaultZoneRadius {
		t.Fatalf("default radius: %+v %v", z, err)
	}
	for _, r := range []int{MinZoneRadius, MaxZoneRadius} {
		if _, err := f.reg.CreateZone(ctx, ZoneInput{Name: "G", Latitude: fp(-90), Longitude: fp(180), RadiusM: ip(r)}); err != nil {
			t.Errorf("radius %d: %v", r, err)
		}
	}
	if w, err := f.reg.CreateZone(ctx, ZoneInput{Name: "Ohne Ort"}); err != nil || w.Latitude != nil || w.RadiusM != nil {
		t.Fatalf("without location: %+v %v", w, err)
	}
}

func TestZoneUpdateAndOrder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	b, _ := f.reg.CreateZone(ctx, ZoneInput{Name: "Zone 10"})
	a, _ := f.reg.CreateZone(ctx, ZoneInput{Name: "zone 2"})
	c, _ := f.reg.CreateZone(ctx, ZoneInput{Name: "Arbeit"})
	list, err := f.reg.ListZones(ctx)
	if err != nil || len(list) != 3 || list[0].ID != c.ID || list[1].ID != a.ID || list[2].ID != b.ID {
		t.Fatalf("order: %+v %v", list, err)
	}
	// A radius alone needs a location; setting one fills the default radius.
	if err := f.reg.UpdateZone(ctx, a.ID, ZonePatch{RadiusM: ip(250)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("radius without location: %v", err)
	}
	if err := f.reg.UpdateZone(ctx, a.ID, ZonePatch{SetLocation: true, Latitude: fp(1), Longitude: fp(2)}); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.UpdateZone(ctx, a.ID, ZonePatch{RadiusM: ip(250)}); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.UpdateZone(ctx, a.ID, ZonePatch{SetLocation: true, Latitude: fp(1)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("half location: %v", err)
	}
	list, _ = f.reg.ListZones(ctx)
	if z := list[1]; z.ID != a.ID || *z.RadiusM != 250 || *z.Latitude != 1 || *z.Longitude != 2 {
		t.Fatalf("after update: %+v", z)
	}
	// Removing the location removes the radius, too.
	if err := f.reg.UpdateZone(ctx, a.ID, ZonePatch{SetLocation: true}); err != nil {
		t.Fatal(err)
	}
	list, _ = f.reg.ListZones(ctx)
	if z := list[1]; z.Latitude != nil || z.RadiusM != nil {
		t.Fatalf("location kept: %+v", z)
	}
	empty := " "
	if err := f.reg.UpdateZone(ctx, a.ID, ZonePatch{Name: &empty}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	if err := f.reg.UpdateZone(ctx, "nope", ZonePatch{Name: &empty}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestRoomsInZones(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	z, _ := f.reg.CreateZone(ctx, ZoneInput{Name: "Wohnung"})
	eg, _ := f.reg.CreateFloor(ctx, "EG", 0, "")
	if _, err := f.reg.CreateAreaIn(ctx, "X", "", "nope"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown zone: %v", err)
	}
	// A room has a floor and a zone at the same time.
	k, err := f.reg.CreateAreaIn(ctx, "Küche", eg.ID, z.ID)
	if err != nil || k.ZoneID != z.ID || k.FloorID != eg.ID {
		t.Fatalf("create: %+v %v", k, err)
	}
	g, _ := f.reg.CreateArea(ctx, "Garage")
	if err := f.reg.UpdateArea(ctx, g.ID, AreaPatch{ZoneID: &z.ID}); err != nil {
		t.Fatal(err)
	}
	bad := "nope"
	if err := f.reg.UpdateArea(ctx, g.ID, AreaPatch{ZoneID: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("patch unknown zone: %v", err)
	}
	// Devices stay with the room; the zone counts rooms and their devices.
	f.device(t, "lamp", k.ID, "")
	zs, _ := f.reg.ListZones(ctx)
	if len(zs) != 1 || zs[0].RoomCount != 2 || zs[0].DeviceCount != 1 {
		t.Fatalf("counts: %+v", zs)
	}
	areas, _ := f.reg.ListAreas(ctx)
	for _, a := range areas {
		if a.ZoneID != z.ID {
			t.Fatalf("zone of %s: %q", a.Name, a.ZoneID)
		}
	}
	// Taking a room out of its zone leaves the floor alone.
	none := ""
	if err := f.reg.UpdateArea(ctx, k.ID, AreaPatch{ZoneID: &none}); err != nil {
		t.Fatal(err)
	}
	// Deleting the zone clears zone_id of its rooms; the rooms and the device stay.
	if err := f.reg.DeleteZone(ctx, z.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.DeleteZone(ctx, z.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	areas, _ = f.reg.ListAreas(ctx)
	if len(areas) != 2 {
		t.Fatalf("rooms lost: %+v", areas)
	}
	for _, a := range areas {
		if a.ZoneID != "" {
			t.Fatalf("zone kept by %s", a.Name)
		}
	}
	if n := f.count(t, `SELECT COUNT(*) FROM devices WHERE area_id = ?`, k.ID); n != 1 {
		t.Fatalf("device lost its room: %d", n)
	}
}

// TestZonePrimaryRules: at most one primary zone (also under concurrent
// changes), a location is required, the primary zone always counts as home,
// is not deletable and sorts first.
func TestZonePrimaryRules(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	yes, no := true, false
	if _, err := f.reg.CreateZone(ctx, ZoneInput{Name: "A", IsPrimary: true}); !errors.Is(err, ErrPrimaryNeedsPlace) || !errors.Is(err, ErrInvalid) {
		t.Fatalf("primary without a place: %v", err)
	}
	a, err := f.reg.CreateZone(ctx, ZoneInput{Name: "Wohnung", Latitude: fp(52.5), Longitude: fp(13.4), IsPrimary: true})
	if err != nil || !a.IsPrimary || !a.IsHome {
		t.Fatalf("create primary: %+v %v", a, err)
	}
	b, _ := f.reg.CreateZone(ctx, ZoneInput{Name: "Arbeit", Latitude: fp(52.6), Longitude: fp(13.4)})
	c, _ := f.reg.CreateZone(ctx, ZoneInput{Name: "Ohne Ort"})
	primaries := func() []string {
		t.Helper()
		var out []string
		list, err := f.reg.ListZones(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, z := range list {
			if z.IsPrimary {
				out = append(out, z.Name)
				if !z.IsHome {
					t.Fatalf("%s is primary but not home", z.Name)
				}
			}
		}
		return out
	}
	if p := primaries(); len(p) != 1 || p[0] != "Wohnung" {
		t.Fatalf("primaries %v", p)
	}
	// Without a location: no.
	if err := f.reg.UpdateZone(ctx, c.ID, ZonePatch{IsPrimary: &yes}); !errors.Is(err, ErrPrimaryNeedsPlace) {
		t.Fatalf("primary without place: %v", err)
	}
	if p := primaries(); len(p) != 1 || p[0] != "Wohnung" {
		t.Fatalf("a refused change must not move the mark: %v", p)
	}
	// The location of the primary zone stays.
	if err := f.reg.UpdateZone(ctx, a.ID, ZonePatch{SetLocation: true}); !errors.Is(err, ErrPrimaryNeedsPlace) {
		t.Fatalf("remove the location of the primary: %v", err)
	}
	// is_home cannot be cleared while primary.
	if err := f.reg.UpdateZone(ctx, a.ID, ZonePatch{IsHome: &no}); err != nil {
		t.Fatal(err)
	}
	if z := f.zone(t, a.ID); !z.IsHome || !z.IsPrimary {
		t.Fatalf("%+v", z)
	}
	// Moving the mark.
	if err := f.reg.UpdateZone(ctx, b.ID, ZonePatch{IsPrimary: &yes}); err != nil {
		t.Fatal(err)
	}
	if p := primaries(); len(p) != 1 || p[0] != "Arbeit" {
		t.Fatalf("primaries %v", p)
	}
	if z := f.zone(t, a.ID); z.IsPrimary || !z.IsHome {
		t.Fatalf("the former primary stays a home zone: %+v", z)
	}
	// Creating a primary zone takes the mark from the other one.
	d, err := f.reg.CreateZone(ctx, ZoneInput{Name: "Neu", Latitude: fp(1), Longitude: fp(2), IsPrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	if p := primaries(); len(p) != 1 || p[0] != "Neu" {
		t.Fatalf("primaries %v", p)
	}
	// Sorted: the primary one first, then by name.
	list, _ := f.reg.ListZones(ctx)
	var names []string
	for _, z := range list {
		names = append(names, z.Name)
	}
	if want := []string{"Neu", "Arbeit", "Ohne Ort", "Wohnung"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("order %v, want %v", names, want)
	}
	// The primary one cannot be deleted, the others can.
	if err := f.reg.DeleteZone(ctx, d.ID); !errors.Is(err, ErrPrimaryInUse) {
		t.Fatalf("delete primary: %v", err)
	}
	if err := f.reg.DeleteZone(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	// Taking the mark away is allowed; then it can be deleted.
	if err := f.reg.UpdateZone(ctx, d.ID, ZonePatch{IsPrimary: &no}); err != nil {
		t.Fatal(err)
	}
	if p := primaries(); len(p) != 0 {
		t.Fatalf("primaries %v", p)
	}
	if err := f.reg.DeleteZone(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	// The database refuses a second primary zone whatever the code does.
	if _, err := f.db.ExecContext(ctx, `UPDATE zones SET is_primary = 1`); err == nil {
		t.Fatal("two primary zones in the database")
	}
}

func (f *fixture) zone(t *testing.T, id string) Zone {
	t.Helper()
	list, err := f.reg.ListZones(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, z := range list {
		if z.ID == id {
			return z
		}
	}
	t.Fatalf("zone %s missing", id)
	return Zone{}
}
