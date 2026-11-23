package devices

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/policy"
)

func (f *fixture) area(t *testing.T, name string) Area {
	t.Helper()
	a, err := f.reg.CreateArea(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func capIDs(d DeviceView) []string {
	var out []string
	for _, c := range d.Capabilities {
		out = append(out, c.ID)
	}
	return out
}

func TestListVisibleFiltersCapabilities(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "anna", false)
	d1 := f.device(t, "Lampe", "", "")
	d2 := f.device(t, "Geheim", "", "")
	c1 := f.capability(t, d1, "power", CapSwitch, "e1")
	c2 := f.capability(t, d1, "other", CapSwitch, "e2")
	f.capability(t, d2, "power", CapSwitch, "e3")
	f.grant(t, u, policy.TargetDevice, d1, policy.LevelControl)
	f.grant(t, u, policy.TargetCapability, c2, policy.LevelNone)
	f.grant(t, u, policy.TargetCapability, c1, policy.LevelView)

	got, err := f.reg.ListVisible(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != d1 || len(got[0].Capabilities) != 1 || got[0].Capabilities[0].ID != c1 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Capabilities[0].Level != policy.LevelView {
		t.Fatalf("level %d", got[0].Capabilities[0].Level)
	}
	if got[0].Capabilities[0].State.Availability != AvailUnknown {
		t.Fatalf("state %+v", got[0].Capabilities[0].State)
	}

	admin := f.user(t, "adm", true)
	all, _ := f.reg.ListVisible(ctx, admin)
	if len(all) != 2 {
		t.Fatalf("admin sees %d devices", len(all))
	}
	none := f.user(t, "nobody", false)
	if v, err := f.reg.ListVisible(ctx, none); err != nil || len(v) != 0 {
		t.Fatalf("nobody: %v %v", v, err)
	}
}

func TestListVisibleSortOrder(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	adm := f.user(t, "adm", true)
	k := f.area(t, "Küche")
	w := f.area(t, "Wohnen")
	// Wohnen is on the ground floor, Küche on none: Wohnen first, although
	// its name and its (ignored) position come later.
	eg, err := f.reg.CreateFloor(ctx, "EG", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.reg.UpdateArea(ctx, w.ID, AreaPatch{FloorID: &eg.ID}); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE areas SET position=9 WHERE id=?`, w.ID)
	mk := func(name, area string) string {
		d := f.device(t, name, area, "")
		f.capability(t, d, "x", CapSwitch, "e-"+name)
		return d
	}
	mk("zeta", k.ID)
	mk("Beta", w.ID)
	mk("alpha", w.ID)
	mk("Ohne", "")
	mk("anfang", k.ID)
	got, _ := f.reg.ListVisible(ctx, adm)
	var names []string
	for _, d := range got {
		names = append(names, d.Name)
	}
	want := []string{"alpha", "Beta", "anfang", "zeta", "Ohne"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("got %v want %v", names, want)
		}
	}
	if got[0].Area == nil || got[0].Area.ID != w.ID || got[0].Area.Floor == nil || got[0].Area.Floor.Name != "EG" || got[4].Area != nil {
		t.Fatalf("areas: %+v / %+v", got[0].Area, got[4].Area)
	}
}

func TestListAreasSorted(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	og, _ := f.reg.CreateFloor(ctx, "Obergeschoss", 1, "")
	kg, _ := f.reg.CreateFloor(ctx, "Keller", -1, "")
	eg, _ := f.reg.CreateFloor(ctx, "Erdgeschoss", 0, "")
	on := func(name, floor string) {
		if _, err := f.reg.CreateAreaOnFloor(ctx, name, floor); err != nil {
			t.Fatal(err)
		}
	}
	on("zimmer 10", og.ID)
	on("Zimmer 2", og.ID)
	on("Bad", og.ID)
	on("Werkstatt", kg.ID)
	on("Küche", eg.ID)
	on("Garten", "")
	on("Abstellraum", "")
	got, err := f.reg.ListAreas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range got {
		names = append(names, a.Name)
	}
	want := []string{"Werkstatt", "Küche", "Bad", "Zimmer 2", "zimmer 10", "Abstellraum", "Garten"}
	if !slices.Equal(names, want) {
		t.Fatalf("got %v want %v", names, want)
	}
	if got[0].FloorID != kg.ID || got[0].Floor == nil || got[0].Floor.Level != -1 || got[5].Floor != nil {
		t.Fatalf("floors: %+v / %+v", got[0], got[5])
	}
}

func TestDeleteAreaKeepsDevicesAndDropsAreaGrants(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "anna", false)
	a := f.area(t, "Bad")
	d := f.device(t, "Lampe", a.ID, "")
	c := f.capability(t, d, "power", CapSwitch, "e1")
	f.grant(t, u, policy.TargetArea, a.ID, policy.LevelControl)
	if v, _ := f.reg.ListVisible(ctx, u); len(v) != 1 {
		t.Fatal("expected visible via area grant")
	}
	ch, cancel := f.bus.Subscribe(8, events.KindDeviceChanged)
	defer cancel()
	if err := f.reg.DeleteArea(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if len(ch) == 0 {
		t.Fatal("no device_changed event")
	}
	dev, err := f.reg.GetDevice(ctx, d)
	if err != nil || dev.AreaID != "" || len(dev.Capabilities) != 1 || dev.Capabilities[0].ID != c {
		t.Fatalf("device %+v %v", dev, err)
	}
	// The area grant is gone; the right it gave on the area's capabilities
	// is kept as a capability grant (as if the device had moved out).
	gs, _ := f.pst.ListAll(ctx)
	if len(gs) != 1 || gs[0].Target != policy.TargetCapability || gs[0].TargetID != c || gs[0].Level != policy.LevelControl || gs[0].UserID != u.UserID {
		t.Fatalf("grants after delete: %+v", gs)
	}
	if err := f.reg.DeleteArea(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

// TestDeleteAreaDoesNotWidenAccess: a role with all:control but none on
// the bedroom must not control the bedroom's devices once the bedroom is
// deleted; the same holds when the user's own all:control meets a role's
// area:none. Every effective level stays as it was.
func TestDeleteAreaDoesNotWidenAccess(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	bed, kitchen := f.area(t, "Schlafzimmer"), f.area(t, "Küche")
	c1 := f.capability(t, f.device(t, "Bettlampe", bed.ID, ""), "power", CapSwitch, "e1")
	c2 := f.capability(t, f.device(t, "Herd", kitchen.ID, ""), "power", CapSwitch, "e2")
	// Role case: guests control everything but the bedroom.
	guests := f.role(t, "gaeste")
	f.roleGrant(t, guests, policy.TargetAll, "", policy.LevelControl, nil)
	f.roleGrant(t, guests, policy.TargetArea, bed.ID, policy.LevelNone, nil)
	guest := f.user(t, "gast", false)
	f.setRoles(t, guest, guests)
	// User vs role: anna's own all:control, her role's bedroom:none.
	kids := f.role(t, "kinder")
	f.roleGrant(t, kids, policy.TargetArea, bed.ID, policy.LevelNone, nil)
	anna := f.user(t, "anna", false)
	f.grant(t, anna, policy.TargetAll, "", policy.LevelControl)
	f.setRoles(t, anna, kids)
	// Control: bob's own grants only.
	bob := f.user(t, "bob", false)
	f.grant(t, bob, policy.TargetAll, "", policy.LevelControl)
	actors := []policy.Actor{guest, anna, bob}
	before := f.levels(t, actors)
	if before[[2]string{guest.UserID, c1}] != policy.LevelNone || before[[2]string{guest.UserID, c2}] != policy.LevelControl ||
		before[[2]string{anna.UserID, c1}] != policy.LevelNone || before[[2]string{bob.UserID, c1}] != policy.LevelControl {
		t.Fatalf("setup: %v", before)
	}
	if err := f.reg.DeleteArea(ctx, bed.ID); err != nil {
		t.Fatal(err)
	}
	if after := f.levels(t, actors); !reflect.DeepEqual(after, before) {
		t.Fatalf("levels changed by area deletion:\nbefore %v\nafter  %v", before, after)
	}
	gs, _ := f.pst.ListAll(ctx)
	for _, g := range gs {
		if g.Target == policy.TargetArea && g.TargetID == bed.ID {
			t.Fatalf("area grant left: %+v", g)
		}
	}
}

func TestDeleteDeviceDropsGrants(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "anna", false)
	d := f.device(t, "Lampe", "", "")
	c := f.capability(t, d, "power", CapSwitch, "e1")
	keepDev := f.device(t, "Andere", "", "")
	keepCap := f.capability(t, keepDev, "power", CapSwitch, "e2")
	f.grant(t, u, policy.TargetDevice, d, policy.LevelControl)
	f.grant(t, u, policy.TargetCapability, c, policy.LevelView)
	f.grant(t, u, policy.TargetDevice, keepDev, policy.LevelView)
	pc, cancel := f.bus.Subscribe(8, events.KindPolicyChanged)
	defer cancel()
	if err := f.reg.DeleteDevice(ctx, d); err != nil {
		t.Fatal(err)
	}
	if len(pc) == 0 {
		t.Fatal("no policy_changed event")
	}
	gs, _ := f.pst.ListAll(ctx)
	if len(gs) != 1 || gs[0].TargetID != keepDev {
		t.Fatalf("grants: %+v", gs)
	}
	var n int
	f.db.QueryRow(`SELECT COUNT(*) FROM capabilities WHERE id=?`, c).Scan(&n)
	if n != 0 {
		t.Fatal("capability survived")
	}
	f.db.QueryRow(`SELECT COUNT(*) FROM capability_state WHERE capability_id=?`, c).Scan(&n)
	if n != 0 {
		t.Fatal("state survived")
	}
	_ = keepCap
	if _, err := f.reg.GetDevice(ctx, d); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}
}

func TestRenameDoesNotChangeIDs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "anna", false)
	a := f.area(t, "Bad")
	d := f.device(t, "Lampe", a.ID, "lamp")
	c := f.capability(t, d, "power", CapSwitch, "e1")
	f.grant(t, u, policy.TargetDevice, d, policy.LevelControl)
	before, _ := f.reg.GetDevice(ctx, d)

	nn := "Stehlampe"
	if err := f.reg.UpdateDevice(ctx, d, DevicePatch{Name: &nn}); err != nil {
		t.Fatal(err)
	}
	cn := "Hauptschalter"
	if err := f.reg.UpdateCapability(ctx, c, CapabilityPatch{Name: &cn}); err != nil {
		t.Fatal(err)
	}
	an := "Badezimmer"
	if err := f.reg.UpdateArea(ctx, a.ID, AreaPatch{Name: &an}); err != nil {
		t.Fatal(err)
	}
	after, _ := f.reg.GetDevice(ctx, d)
	if after.ID != d || after.Name != nn || after.Capabilities[0].ID != c || after.Capabilities[0].Name != cn {
		t.Fatalf("%+v", after)
	}
	if after.AreaID != before.AreaID || after.Category != before.Category || after.AreaFromImport != before.AreaFromImport {
		t.Fatalf("side effects: %+v vs %+v", before, after)
	}
	if v, _ := f.reg.ListVisible(ctx, u); len(v) != 1 || v[0].Name != nn || v[0].Area.Name != an {
		t.Fatalf("grants broke: %+v", v)
	}
}

func TestUpdateDeviceAreaAndValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.area(t, "Bad")
	d := f.device(t, "Lampe", "", "")
	f.exec(t, `UPDATE devices SET area_from_import=1 WHERE id=?`, d)
	if err := f.reg.UpdateDevice(ctx, d, DevicePatch{AreaID: &a.ID}); err != nil {
		t.Fatal(err)
	}
	got, _ := f.reg.GetDevice(ctx, d)
	if got.AreaID != a.ID || got.AreaFromImport {
		t.Fatalf("%+v", got)
	}
	empty := ""
	if err := f.reg.UpdateDevice(ctx, d, DevicePatch{AreaID: &empty}); err != nil {
		t.Fatal(err)
	}
	got, _ = f.reg.GetDevice(ctx, d)
	if got.AreaID != "" {
		t.Fatalf("area not cleared: %+v", got)
	}
	bad := "missing"
	if err := f.reg.UpdateDevice(ctx, d, DevicePatch{AreaID: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown area: %v", err)
	}
	blank := "  "
	if err := f.reg.UpdateDevice(ctx, d, DevicePatch{Name: &blank}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank name: %v", err)
	}
	if err := f.reg.UpdateDevice(ctx, "nope", DevicePatch{Name: &bad}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing device: %v", err)
	}
}

func TestUpdateCapability(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.capability(t, f.device(t, "Tür", "", ""), "lock", CapLock, "e1")
	yes, disp := true, "lock"
	stale := 90 * time.Second
	win := raw(`[{"days":[1],"from":"01:00","to":"02:00"}]`)
	err := f.reg.UpdateCapability(ctx, c, CapabilityPatch{RequirePIN: &yes, ExpectedOffline: &yes, SecurityRelevant: &yes,
		DisplayOverride: &disp, StaleAfter: &stale, OfflineWindows: win})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.reg.GetCapability(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if !got.RequirePIN || !got.ExpectedOffline || !got.SecurityRelevant || got.DisplayOverride != "lock" ||
		got.StaleAfter == nil || *got.StaleAfter != stale || string(got.OfflineWindows) != string(win) {
		t.Fatalf("%+v", got)
	}
	zero := time.Duration(0)
	if err := f.reg.UpdateCapability(ctx, c, CapabilityPatch{StaleAfter: &zero}); err != nil {
		t.Fatal(err)
	}
	got, _ = f.reg.GetCapability(ctx, c)
	if got.StaleAfter != nil {
		t.Fatal("stale not cleared")
	}
	if err := f.reg.UpdateCapability(ctx, c, CapabilityPatch{OfflineWindows: raw(`{"x":1}`)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("windows must be array: %v", err)
	}
	if err := f.reg.UpdateCapability(ctx, "nope", CapabilityPatch{RequirePIN: &yes}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestAreaCRUDValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.reg.CreateArea(ctx, " "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank: %v", err)
	}
	a := f.area(t, "A")
	b := f.area(t, "B")
	if b.Position <= a.Position {
		t.Fatalf("positions %d %d", a.Position, b.Position)
	}
	p := 7
	if err := f.reg.UpdateArea(ctx, a.ID, AreaPatch{Position: &p}); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.UpdateArea(ctx, "nope", AreaPatch{Position: &p}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
}
