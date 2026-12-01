package automations

import (
	"context"
	"strings"
	"testing"

	"smarthome/internal/devices"
)

// A disabled device triggers no automation (its reports are stored but not
// published) and takes no command; re-enabling restores both.
func TestDisabledDeviceTriggersNothing(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	a := f.rule(t, RunQueued, false, `{"type":"state","capability_id":"$lamp","to":"on"}`, ``, fanOn)
	var dev string
	if err := f.db.QueryRow(`SELECT device_id FROM capabilities WHERE id = ?`, f.caps["lamp"]).Scan(&dev); err != nil {
		t.Fatal(err)
	}
	off, on := true, false
	if err := f.reg.UpdateDevice(ctx, dev, devices.DevicePatch{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	f.settle(t)

	f.report(t, "lamp", `{"on":true}`)
	f.settle(t)
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("rule triggered by a disabled device: %d traces", n)
	}
	wantCalls(t, f.sim.taken())

	if err := f.reg.UpdateDevice(ctx, dev, devices.DevicePatch{Disabled: &on}); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	// Re-enabling re-announces the stored state (lamp on): no change, no trigger.
	if n := len(f.traces(t, a.ID)); n != 0 {
		t.Fatalf("re-enable fired the rule: %d traces", n)
	}
	f.report(t, "lamp", `{"on":false}`)
	f.report(t, "lamp", `{"on":true}`)
	f.waitTraces(t, a.ID, 1)
	f.settle(t)
	wantCalls(t, f.sim.taken(), "fan:turn_on")
}

// A condition on a disabled device is undetermined with the reason
// device_disabled (not no_right); the owner's view cache follows the
// device change at once.
func TestConditionOnDisabledDeviceReason(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	if err := f.reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "dev2", Name: "Aussen",
		Capabilities: []devices.PluginCapability{{ExternalID: "away", Key: "away", Name: "Fenster", Type: devices.CapBinarySensor}}}); err != nil {
		t.Fatal(err)
	}
	away, err := f.reg.CapabilityBySource(ctx, "sim", "away")
	if err != nil {
		t.Fatal(err)
	}
	f.report(t, "away", `{"on":true}`)
	a := f.rule(t, RunQueued, false, pressTrigger, `{"type":"state","capability_id":"`+away+`","to":"on"}`, fanOn)
	var dev string
	if err := f.db.QueryRow(`SELECT device_id FROM capabilities WHERE id = ?`, away).Scan(&dev); err != nil {
		t.Fatal(err)
	}
	if !f.eng.canView(ctx, f.owner.UserID, away) {
		t.Fatal("owner sees the capability")
	}
	off := true
	if err := f.reg.UpdateDevice(ctx, dev, devices.DevicePatch{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	if f.eng.canView(ctx, f.owner.UserID, away) {
		t.Fatal("view cache must follow the device change")
	}
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)
	if tr[0].Result != ResultUndetermined || !strings.Contains(tr[0].Error, ReasonDeviceDisabled) {
		t.Fatalf("trace %s %q", tr[0].Result, tr[0].Error)
	}
	if s := stepAt(t, tr[0], "conditions[0]"); s.Reason != ReasonDeviceDisabled {
		t.Fatalf("step %+v", s)
	}
	wantCalls(t, f.sim.taken())
}
