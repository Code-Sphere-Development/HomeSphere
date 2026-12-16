package devices

import (
	"context"
	"errors"
	"testing"

	"smarthome/internal/policy"
)

func TestAdminOnly(t *testing.T) {
	for attrs, want := range map[string]bool{
		``: false, `{}`: false, `{"admin_only":true}`: true, `{"admin_only":false}`: false,
		`{"admin_only":"yes"}`: false, `not json "admin_only"`: false,
	} {
		if got := AdminOnly(raw(attrs)); got != want {
			t.Errorf("AdminOnly(%q) = %v, want %v", attrs, got, want)
		}
	}
}

// A capability marked admin_only (a device setting) takes commands from
// administrators only, however much control a user has been granted. An
// automation runs as the system (it has no owner) and may always press it,
// also with a user-less actor and under the automation marker.
func TestExecuteAdminOnlyCapability(t *testing.T) {
	f := newFixture(t)
	env := f.commands(t)
	ctx := context.Background()
	anna := f.user(t, "anna", false)
	root := f.user(t, "root", true)

	devID := f.device(t, "Heizung", "", "")
	pd := f.plugDevs[devID]
	pd.Capabilities = append(pd.Capabilities, PluginCapability{ExternalID: "cal", Key: "calibrate", Name: "Kalibrieren",
		Type: CapButton, Attributes: map[string]any{"admin_only": true}})
	if err := f.reg.UpsertFromPlugin(ctx, "p", *pd); err != nil {
		t.Fatal(err)
	}
	var c string
	if err := f.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id='p' AND external_capability_id='cal'`).Scan(&c); err != nil {
		t.Fatal(err)
	}
	f.report(t, "cal", AvailAvailable, `{}`)
	f.grant(t, anna, policy.TargetCapability, c, policy.LevelControl)

	press := Command{Name: "press"}
	if _, err := f.reg.Execute(ctx, anna, c, press, ExecOptions{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("user with control: want ErrForbidden, got %v", err)
	}
	if n := len(env.disp.taken()); n != 0 {
		t.Fatalf("%d dispatches for a user", n)
	}
	if _, err := f.reg.Execute(ctx, root, c, press, ExecOptions{}); err != nil {
		t.Fatalf("admin: %v", err)
	}
	// An automation runs as the system, not as a user.
	system := policy.Actor{Kind: policy.ActorSystem}
	autoCtx := WithAutomation(ctx, AutomationRef{ID: "r1", Name: "Kalibrieren"})
	if _, err := f.reg.Execute(autoCtx, system, c, press, ExecOptions{}); err != nil {
		t.Fatalf("automation (system): %v", err)
	}
	if n := len(env.disp.taken()); n != 2 {
		t.Fatalf("%d dispatches, want 2", n)
	}
	// ... which the audit log shows as the rule, not as a person.
	found := false
	for _, e := range f.auditEntries(t, env) {
		if e.ActorKind == "system" && e.ActorID == "" && e.ActorName == "Automation Kalibrieren" && e.Result == ResultOK {
			found = true
		}
	}
	if !found {
		t.Fatal("no audit entry of the automation")
	}
	// A normal user is still refused, also under the automation marker (the
	// marker alone gives no rights).
	if _, err := f.reg.Execute(autoCtx, anna, c, press, ExecOptions{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("user under the automation marker: want ErrForbidden, got %v", err)
	}
}
