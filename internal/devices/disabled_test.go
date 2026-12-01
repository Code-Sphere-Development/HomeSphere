package devices

import (
	"context"
	"errors"
	"testing"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/policy"
)

func (f *fixture) setDisabled(t *testing.T, deviceID string, off bool) {
	t.Helper()
	if err := f.reg.UpdateDevice(context.Background(), deviceID, DevicePatch{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) deviceIDOfCap(t *testing.T, capID string) string {
	t.Helper()
	var dev string
	if err := f.db.QueryRow(`SELECT device_id FROM capabilities WHERE id=?`, capID).Scan(&dev); err != nil {
		t.Fatal(err)
	}
	return dev
}

func TestDisabledDeviceLeavesHealthAndLists(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	dev := f.device(t, "Lampe", "", "")
	c := f.capability(t, dev, "light", CapLight, "l1")
	f.report(t, "l1", AvailUnavailable, "")
	f.grant(t, anna, policy.TargetCapability, c, policy.LevelControl)

	inHealth := func() bool {
		snap, err := f.reg.HealthSnapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range snap {
			if h.CapabilityID == c {
				return true
			}
		}
		return false
	}
	visible := func() bool {
		list, err := f.reg.ListVisible(ctx, anna)
		if err != nil {
			t.Fatal(err)
		}
		return len(list) > 0
	}
	if !inHealth() || !visible() {
		t.Fatal("an enabled device is in health and in the user's list")
	}
	f.setDisabled(t, dev, true)
	if inHealth() || visible() {
		t.Fatal("a disabled device must leave health and the user's list")
	}
	lv, err := f.reg.CapabilityLevel(ctx, anna, c)
	if err != nil || lv != policy.LevelNone {
		t.Fatalf("level %v %v", lv, err)
	}
	all, err := f.reg.ListDevices(ctx)
	if err != nil || len(all) != 1 || !all[0].Disabled {
		t.Fatalf("admin list keeps the device, flagged: %v %+v", err, all)
	}
	// The plugin keeps reporting: the state is stored while disabled.
	f.report(t, "l1", AvailAvailable, `{"on":true}`)
	f.setDisabled(t, dev, false)
	if !inHealth() || !visible() {
		t.Fatal("re-enabling restores health and list")
	}
	if st := f.state(t, c); st.Availability != AvailAvailable {
		t.Fatalf("state stored while disabled: %+v", st)
	}
}

func TestDisabledDeviceRefusesCommands(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	bob := f.user(t, "bob", false)
	c := f.controllable(t, anna, CapSwitch, "s1")
	dev := f.deviceIDOfCap(t, c)
	f.setDisabled(t, dev, true)

	if _, err := f.reg.Execute(ctx, anna, c, Command{Name: "turn_on"}, ExecOptions{}); !errors.Is(err, ErrDeviceDisabled) {
		t.Fatalf("want ErrDeviceDisabled, got %v", err)
	}
	if _, err := f.reg.Execute(ctx, bob, c, Command{Name: "turn_on"}, ExecOptions{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no right: want ErrNotFound, got %v", err)
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatalf("%d commands sent to the plugin", n)
	}
	f.setDisabled(t, dev, false)
	if _, err := f.reg.Execute(ctx, anna, c, Command{Name: "turn_on"}, ExecOptions{}); err != nil {
		t.Fatalf("re-enabled: %v", err)
	}
	if n := len(env.disp.taken()); n != 1 {
		t.Fatalf("%d commands sent", n)
	}
}

func TestDisabledMemberIsIgnoredByGroup(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	c1 := f.controllable(t, anna, CapSwitch, "m1")
	c2 := f.controllable(t, anna, CapSwitch, "m2")
	_, grp := f.group(t, "G", "switch", c1, c2)
	f.report(t, "m1", AvailAvailable, `{"on":true}`)
	f.report(t, "m2", AvailAvailable, `{"on":true}`)
	dev2 := f.deviceIDOfCap(t, c2)
	f.setDisabled(t, dev2, true)

	if g, _ := f.groupState(t, grp); g.MemberCount != 1 || g.OnCount != 1 {
		t.Fatalf("group counts only the enabled member: %+v", g)
	}
	if _, err := f.reg.Execute(ctx, anna, grp, Command{Name: "turn_off"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	got := exts(env.disp.taken())
	if len(got) != 1 || got["m1"] != "turn_off" {
		t.Fatalf("only the enabled member gets the command: %v", got)
	}
	f.setDisabled(t, dev2, false)
	if g, _ := f.groupState(t, grp); g.MemberCount != 2 {
		t.Fatalf("re-enabled member counts again: %+v", g)
	}
}

func TestDisabledDeviceStaysSilentOnBus(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	dev := f.device(t, "Lampe", "", "")
	c := f.capability(t, dev, "light", CapLight, "l1")
	sub := f.bus.SubscribeWithStats(16, events.KindState)
	defer sub.Cancel()
	f.setDisabled(t, dev, true)
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "l1", AvailAvailable, "", raw(`{"on":true}`), t0); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-sub.C:
		t.Fatalf("event of a disabled device: %+v", ev)
	case <-time.After(100 * time.Millisecond):
	}
	f.setDisabled(t, dev, false)
	if err := f.reg.ApplyStateFromPlugin(ctx, "p", "l1", AvailUnavailable, "", nil, t0); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-sub.C:
		if ev.Payload.(StateEvent).CapabilityID != c {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("re-enabled device publishes again")
	}
}

func TestReenablePublishesCurrentState(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	dev := f.device(t, "Lampe", "", "")
	c := f.capability(t, dev, "light", CapLight, "l1")
	f.setDisabled(t, dev, true)
	f.report(t, "l1", AvailAvailable, `{"on":true}`) // stored, not announced
	sub := f.bus.SubscribeWithStats(16, events.KindState)
	defer sub.Cancel()
	f.setDisabled(t, dev, false)
	select {
	case ev := <-sub.C:
		se := ev.Payload.(StateEvent)
		if se.CapabilityID != c || se.State.Availability != AvailAvailable || string(se.State.Reported) != `{"on":true}` {
			t.Fatalf("event %+v", se)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no state event after re-enabling")
	}
	_ = ctx
}

func TestCommandRacingDisableIsRefused(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	anna := f.user(t, "anna", false)
	c := f.controllable(t, anna, CapSwitch, "r1")
	dev := f.deviceIDOfCap(t, c)
	ctx := context.Background()
	// Disable between loading the target and sending: perform re-checks.
	t0, err := f.reg.loadTarget(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	f.setDisabled(t, dev, true)
	ec := &execCtx{r: f.reg, cfg: f.reg.cmds.Load(), actor: anna}
	if _, err := ec.perform(ctx, &plan{t: t0, cmd: Command{Name: "turn_on"}}); !errors.Is(err, ErrDeviceDisabled) {
		t.Fatalf("want ErrDeviceDisabled, got %v", err)
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatalf("%d commands sent", n)
	}
}
