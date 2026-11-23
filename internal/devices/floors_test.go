package devices

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestNaturalCompare(t *testing.T) {
	in := []string{"Zimmer 10", "zimmer 2", "Bad", "bad 1", "Zimmer 02a", "Ärmel", "Zimmer 1", "Arbeit"}
	slices.SortFunc(in, NaturalCompare)
	want := []string{"Arbeit", "Ärmel", "Bad", "bad 1", "Zimmer 1", "zimmer 2", "Zimmer 02a", "Zimmer 10"}
	if !slices.Equal(in, want) {
		t.Fatalf("got %q want %q", in, want)
	}
	if NaturalCompare("Küche", "küche") != 0 {
		t.Fatal("case matters")
	}
}

func TestFloorCRUDAndDeleteKeepsAreas(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.reg.CreateFloor(ctx, "  ", 0, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	og, err := f.reg.CreateFloor(ctx, " OG ", 1, "")
	if err != nil || og.Name != "OG" {
		t.Fatalf("create: %+v %v", og, err)
	}
	eg, _ := f.reg.CreateFloor(ctx, "EG", 0, "")
	name, lvl := "Dachgeschoss", 2
	if err := f.reg.UpdateFloor(ctx, og.ID, FloorPatch{Name: &name, Level: &lvl}); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.UpdateFloor(ctx, "nope", FloorPatch{Name: &name}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update unknown: %v", err)
	}
	list, _ := f.reg.ListFloors(ctx)
	if len(list) != 2 || list[0].ID != eg.ID || list[1].Name != "Dachgeschoss" || list[1].Level != 2 {
		t.Fatalf("list %+v", list)
	}
	bad, err := f.reg.CreateAreaOnFloor(ctx, "Bad", og.ID)
	if err != nil || bad.FloorID != og.ID {
		t.Fatalf("area on floor: %+v %v", bad, err)
	}
	if _, err := f.reg.CreateAreaOnFloor(ctx, "X", "nope"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown floor: %v", err)
	}
	if err := f.reg.DeleteFloor(ctx, og.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.DeleteFloor(ctx, og.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	areas, _ := f.reg.ListAreas(ctx)
	if len(areas) != 1 || areas[0].FloorID != "" || areas[0].Floor != nil { // ON DELETE SET NULL
		t.Fatalf("areas after delete %+v", areas)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM areas WHERE floor_manual = 1`); n != 1 {
		t.Fatalf("floor of the area not marked as decided: %d", n)
	}
	// Taking an area off its floor.
	if err := f.reg.UpdateArea(ctx, bad.ID, AreaPatch{FloorID: &eg.ID}); err != nil {
		t.Fatal(err)
	}
	none := ""
	if err := f.reg.UpdateArea(ctx, bad.ID, AreaPatch{FloorID: &none}); err != nil {
		t.Fatal(err)
	}
	if areas, _ := f.reg.ListAreas(ctx); areas[0].FloorID != "" {
		t.Fatalf("floor kept: %+v", areas[0])
	}
}

// TestSuggestedFloor: a plugin's floor suggestion fills in the floor of the
// suggested area while nobody has decided it; never against the
// administrator.
func TestSuggestedFloor(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	report := func(ext, area, floor string, level int) {
		f.upsert(t, "hass", PluginDevice{ExternalID: ext, Name: ext, SuggestedArea: area, SuggestedFloor: floor,
			SuggestedFloorLevel: level, Capabilities: []PluginCapability{sw(ext + ".1")}})
	}
	floorOf := func(area string) string {
		t.Helper()
		areas, _ := f.reg.ListAreas(ctx)
		for _, a := range areas {
			if a.Name == area {
				if a.Floor == nil {
					return ""
				}
				return a.Floor.Name
			}
		}
		t.Fatalf("no area %s", area)
		return ""
	}
	report("a", "Küche", "Erdgeschoss", 0)
	report("b", "Bad", "erdgeschoss", 0) // same floor, by name
	report("c", "Keller", "Untergeschoss", -1)
	if floorOf("Küche") != "Erdgeschoss" || floorOf("Bad") != "Erdgeschoss" || floorOf("Keller") != "Untergeschoss" {
		t.Fatalf("floors not applied: %q %q %q", floorOf("Küche"), floorOf("Bad"), floorOf("Keller"))
	}
	floors, _ := f.reg.ListFloors(ctx)
	if len(floors) != 2 || floors[0].Name != "Untergeschoss" || floors[0].Level != -1 {
		t.Fatalf("floors %+v", floors)
	}
	// An area imported before floors existed gets its floor on a later report.
	report("d", "Flur", "", 0)
	report("d", "Flur", "Erdgeschoss", 0)
	if floorOf("Flur") != "Erdgeschoss" {
		t.Fatal("later suggestion not applied")
	}
	// The administrator's choice wins: neither another suggestion nor a
	// deleted floor comes back.
	none := ""
	kueche := f.reg.mustArea(t, ctx, "Küche")
	if err := f.reg.UpdateArea(ctx, kueche, AreaPatch{FloorID: &none}); err != nil {
		t.Fatal(err)
	}
	report("a", "Küche", "Erdgeschoss", 0)
	if floorOf("Küche") != "" {
		t.Fatal("suggestion overrode the administrator")
	}
	if err := f.reg.DeleteFloor(ctx, floors[0].ID); err != nil {
		t.Fatal(err)
	}
	report("c", "Keller", "Untergeschoss", -1)
	if floorOf("Keller") != "" || f.count(t, `SELECT COUNT(*) FROM floors WHERE name = 'Untergeschoss'`) != 0 {
		t.Fatal("deleted floor came back")
	}
	// Nor through another, still undecided area suggested on that floor.
	report("w", "Waschküche", "untergeschoss", -1)
	if floorOf("Waschküche") != "" || f.count(t, `SELECT COUNT(*) FROM floors WHERE name = 'Untergeschoss' COLLATE NOCASE`) != 0 {
		t.Fatal("deleted floor came back for another area")
	}
	// Once the administrator creates a floor of that name again, it matches.
	if _, err := f.reg.CreateFloor(ctx, "Untergeschoss", -1, ""); err != nil {
		t.Fatal(err)
	}
	report("w", "Waschküche", "Untergeschoss", -1)
	if floorOf("Waschküche") != "Untergeschoss" {
		t.Fatal("suggestion did not match the floor created again")
	}
	// A device moved to another area: the suggestion is not about its area.
	bad := f.reg.mustArea(t, ctx, "Bad")
	if err := f.reg.UpdateArea(ctx, bad, AreaPatch{FloorID: &none}); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE areas SET floor_manual = 0 WHERE id = ?`, bad)
	garten, _ := f.reg.CreateArea(ctx, "Garten")
	if err := f.reg.UpdateDevice(ctx, f.deviceOf(t, "hass", "b"), DevicePatch{AreaID: &garten.ID}); err != nil {
		t.Fatal(err)
	}
	report("b", "Bad", "Erdgeschoss", 0)
	if floorOf("Garten") != "" || floorOf("Bad") != "" {
		t.Fatal("suggestion applied to another area")
	}
}

// TestSuggestedFloorLevelBounds: a suggested level outside the bounds of
// the floor levels is clamped to them.
func TestSuggestedFloorLevelBounds(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, d := range []PluginDevice{
		{ExternalID: "a", Name: "a", SuggestedArea: "Turm", SuggestedFloor: "Turmspitze", SuggestedFloorLevel: 999},
		{ExternalID: "b", Name: "b", SuggestedArea: "Bunker", SuggestedFloor: "Bunker", SuggestedFloorLevel: -1000},
	} {
		d.Capabilities = []PluginCapability{sw(d.ExternalID + ".1")}
		f.upsert(t, "hass", d)
	}
	floors, err := f.reg.ListFloors(ctx)
	if err != nil || len(floors) != 2 || floors[0].Level != MinFloorLevel || floors[1].Level != MaxFloorLevel {
		t.Fatalf("floors %+v %v", floors, err)
	}
}

// TestDeletedFloorNameForgottenOnRename: renaming a floor to a deleted
// name lets suggestions match it again.
func TestDeletedFloorNameForgottenOnRename(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	og, _ := f.reg.CreateFloor(ctx, "OG", 1, "")
	if err := f.reg.DeleteFloor(ctx, og.ID); err != nil {
		t.Fatal(err)
	}
	if f.count(t, `SELECT COUNT(*) FROM deleted_floor_names WHERE name = 'og'`) != 1 {
		t.Fatal("deleted name not remembered")
	}
	other, _ := f.reg.CreateFloor(ctx, "Etage 1", 1, "")
	name := "og"
	if err := f.reg.UpdateFloor(ctx, other.ID, FloorPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if f.count(t, `SELECT COUNT(*) FROM deleted_floor_names`) != 0 {
		t.Fatal("name used again but still remembered as deleted")
	}
}

func (r *Registry) mustArea(t *testing.T, ctx context.Context, name string) string {
	t.Helper()
	areas, _ := r.ListAreas(ctx)
	for _, a := range areas {
		if a.Name == name {
			return a.ID
		}
	}
	t.Fatalf("no area %s", name)
	return ""
}
