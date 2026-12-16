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
// administrators only, however much control a user has been granted; the
// same actor shape an automation of an administrator runs with passes.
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
	// An automation runs as its owner: the actor carries the owner's subject.
	auto := policy.Actor{Kind: policy.ActorUser, UserID: root.UserID, Subject: policy.Subject{UserID: root.UserID, IsAdmin: true}}
	if _, err := f.reg.Execute(ctx, auto, c, press, ExecOptions{}); err != nil {
		t.Fatalf("automation of an admin: %v", err)
	}
	if n := len(env.disp.taken()); n != 2 {
		t.Fatalf("%d dispatches, want 2", n)
	}
	// An automation of a normal user is refused like the user.
	own := policy.Actor{Kind: policy.ActorUser, UserID: anna.UserID, Subject: policy.Subject{UserID: anna.UserID}}
	if _, err := f.reg.Execute(ctx, own, c, press, ExecOptions{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("automation of a user: want ErrForbidden, got %v", err)
	}
}
