package devices

import (
	"context"
	"errors"
	"testing"

	"smarthome/internal/policy"
)

func TestListDevicesAllSortedWithCapabilities(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a, err := f.reg.CreateArea(ctx, "Küche")
	if err != nil {
		t.Fatal(err)
	}
	d2 := f.device(t, "Zeta", a.ID, "")
	c2 := f.capability(t, d2, "power", CapSwitch, "z")
	d1 := f.device(t, "Alpha", "", "")
	f.capability(t, d1, "lock", CapLock, "l")
	g, err := f.reg.CreateGroup(ctx, "Gruppe", a.ID, "", []string{c2})
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.reg.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Area order first (Küche: Gruppe, Zeta), devices without area last.
	var names []string
	for _, d := range list {
		names = append(names, d.Name)
	}
	if len(list) != 3 || names[0] != "Gruppe" || names[1] != "Zeta" || names[2] != "Alpha" {
		t.Fatalf("order %v", names)
	}
	if list[0].ID != g.ID || !list[0].IsGroup || len(list[0].Capabilities) != 1 {
		t.Fatalf("group %+v", list[0])
	}
	if len(list[2].Capabilities) != 1 || list[2].Capabilities[0].Type != CapLock {
		t.Fatalf("caps %+v", list[2].Capabilities)
	}
}

func TestSnapshotSourceChecksLevelAndType(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u", false)
	cam := f.device(t, "Cam", "", "")
	camCap := f.capability(t, cam, "camera", CapCamera, "cam-1")
	sw := f.device(t, "Switch", "", "")
	swCap := f.capability(t, sw, "power", CapSwitch, "sw-1")

	if _, _, err := f.reg.SnapshotSource(ctx, u, camCap); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no grant: %v", err)
	}
	f.grant(t, u, policy.TargetDevice, cam, policy.LevelView)
	f.grant(t, u, policy.TargetDevice, sw, policy.LevelView)
	plugin, ext, err := f.reg.SnapshotSource(ctx, u, camCap)
	if err != nil || plugin != "p" || ext != "cam-1" {
		t.Fatalf("view: %q %q %v", plugin, ext, err)
	}
	if _, _, err := f.reg.SnapshotSource(ctx, u, swCap); !errors.Is(err, ErrInvalid) {
		t.Fatalf("not a camera: %v", err)
	}
	if _, _, err := f.reg.SnapshotSource(ctx, u, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

func TestPluginLevelIsHighestOverItsCapabilities(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u", false)
	d := f.device(t, "D", "", "")
	c1 := f.capability(t, d, "a", CapSwitch, "a")
	f.capability(t, d, "b", CapSwitch, "b")
	if lv, err := f.reg.PluginLevel(ctx, u, "p"); err != nil || lv != policy.LevelNone {
		t.Fatalf("none: %d %v", lv, err)
	}
	f.grant(t, u, policy.TargetCapability, c1, policy.LevelControl)
	if lv, err := f.reg.PluginLevel(ctx, u, "p"); err != nil || lv != policy.LevelControl {
		t.Fatalf("control: %d %v", lv, err)
	}
	if lv, err := f.reg.PluginLevel(ctx, u, "other"); err != nil || lv != policy.LevelNone {
		t.Fatalf("other plugin: %d %v", lv, err)
	}
}
