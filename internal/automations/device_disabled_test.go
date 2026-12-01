package automations

import (
	"context"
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
	f.report(t, "lamp", `{"on":false}`)
	f.report(t, "lamp", `{"on":true}`)
	f.waitTraces(t, a.ID, 1)
	wantCalls(t, f.sim.taken(), "fan:turn_on")
}
