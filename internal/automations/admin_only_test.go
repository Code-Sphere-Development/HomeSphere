package automations

import (
	"context"
	"errors"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// A device setting marked admin_only (the Zigbee plugin's "Kalibrieren")
// takes commands from administrators only. Rules run as the system and may
// press it, whoever created them; a normal user's own command is still
// refused.
func TestRulePressesAnAdminOnlySetting(t *testing.T) {
	f := newEngineFixture(t)
	ctx := context.Background()
	err := f.reg.UpsertFromPlugin(ctx, "sim", devices.PluginDevice{ExternalID: "zig", Name: "Heizkörper",
		Capabilities: []devices.PluginCapability{{ExternalID: "cal", Key: "calibrate", Name: "Kalibrieren",
			Type: devices.CapButton, Attributes: map[string]any{"admin_only": true}}}})
	if err != nil {
		t.Fatal(err)
	}
	cal, err := f.reg.CapabilityBySource(ctx, "sim", "cal")
	if err != nil {
		t.Fatal(err)
	}
	f.caps["cal"] = cal
	f.report(t, "cal", `{}`)

	a := f.rule(t, RunQueued, false, pressTrigger, ``, `{"type":"command","capability_id":"`+cal+`","name":"press"}`)
	f.press(t, "press")
	tr := f.waitTraces(t, a.ID, 1)[0]
	if tr.Result != ResultOK {
		t.Fatalf("the rule did not press the setting: %s %q %s", tr.Result, tr.Error, tr.Steps)
	}
	wantCalls(t, f.sim.taken(), "cal:press")

	// A normal user with control on it is still refused when commanding
	// directly (the rule's rights are not a user's).
	anna := f.user(t, "anna")
	f.grant(t, anna, policy.TargetCapability, cal, policy.LevelControl)
	if _, err := f.reg.Execute(ctx, anna, cal, devices.Command{Name: "press"}, devices.ExecOptions{}); !errors.Is(err, devices.ErrForbidden) {
		t.Fatalf("user: want ErrForbidden, got %v", err)
	}
	wantCalls(t, f.sim.taken())
}
