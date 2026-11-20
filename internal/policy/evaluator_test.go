package policy

import (
	"context"
	"testing"
	"time"
)

func TestEvaluatorAgreesWithLevel(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	admin := f.user(t, "adm", true)
	u := f.user(t, "u", false)
	off := f.user(t, "off", false)
	until := now.Add(-time.Minute)
	f.create(t, Grant{UserID: u.ID, Target: TargetDevice, TargetID: "D1", Level: LevelControl})
	f.create(t, Grant{UserID: u.ID, Target: TargetCapability, TargetID: "C2", Level: LevelView})
	f.create(t, Grant{UserID: u.ID, Target: TargetArea, TargetID: "A1", Level: LevelView, ValidUntil: &until})
	f.create(t, Grant{UserID: off.ID, Target: TargetAll, Level: LevelControl})
	off.Disabled = true
	if err := f.ident.UpdateUser(ctx, off); err != nil {
		t.Fatal(err)
	}
	scope := &TokenScope{ReadOnly: true, Targets: []ScopeTarget{{TargetDevice, "D1"}}}
	actors := map[string]Actor{
		"system":   {Kind: ActorSystem},
		"admin":    {Kind: ActorUser, UserID: admin.ID},
		"user":     {Kind: ActorUser, UserID: u.ID},
		"disabled": {Kind: ActorUser, UserID: off.ID},
		"token":    {Kind: ActorToken, UserID: u.ID, Scope: scope},
		"noscope":  {Kind: ActorToken, UserID: u.ID},
		"unknown":  {Kind: 0},
	}
	caps := []CapRef{
		{"C1", "D1", "A1"}, {"C2", "D1", "A1"}, {"C3", "D2", "A1"}, {"C4", "D3", ""}, {"", "", ""},
	}
	for name, a := range actors {
		ev, err := f.eng.Evaluator(ctx, a)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, c := range caps {
			if got, want := ev(c), f.level(t, a, c); got != want {
				t.Errorf("%s %+v: evaluator %d, level %d", name, c, got, want)
			}
		}
	}
	if _, err := f.eng.Evaluator(ctx, Actor{Kind: ActorUser, UserID: "missing"}); err == nil {
		t.Fatal("want error for unknown user")
	}
}
