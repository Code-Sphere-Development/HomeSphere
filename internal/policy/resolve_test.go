package policy

import (
	"testing"
	"time"
)

var now = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

func role(r string, k TargetKind, id string, l Level) Grant {
	return Grant{RoleID: r, Target: k, TargetID: id, Level: l}
}
func user(u string, k TargetKind, id string, l Level) Grant {
	return Grant{UserID: u, Target: k, TargetID: id, Level: l}
}
func (g Grant) until(t time.Time) Grant { g.ValidUntil = &t; return g }
func (g Grant) from(t time.Time) Grant  { g.ValidFrom = &t; return g }

func TestResolve(t *testing.T) {
	const (
		R1, R2, R3 = "R1", "R2", "R3"
		U, D, A    = "U", "D", "A"
	)
	sub := Subject{UserID: U, RoleIDs: []string{R1, R2}}
	admin := Subject{UserID: "adm", IsAdmin: true}
	C1 := CapRef{CapabilityID: "C1", DeviceID: D, AreaID: A}
	C2 := CapRef{CapabilityID: "C2", DeviceID: D, AreaID: A}
	carveOut := []Grant{role(R1, TargetDevice, D, LevelControl), role(R1, TargetCapability, "C2", LevelNone)}

	tests := []struct {
		name   string
		s      Subject
		grants []Grant
		c      CapRef
		want   Level
	}{
		{"kein grant", sub, nil, C1, LevelNone},
		{"admin", admin, nil, C1, LevelControl},
		{"disabled admin → none", Subject{UserID: "adm", IsAdmin: true, Disabled: true}, nil, C1, LevelNone},
		{"all view", sub, []Grant{role(R1, TargetAll, "", LevelView)}, C1, LevelView},
		{"raum control schlägt all view", sub, []Grant{role(R1, TargetAll, "", LevelView), role(R1, TargetArea, A, LevelControl)}, C1, LevelControl},
		{"gerät none schlägt raum control", sub, []Grant{role(R1, TargetArea, A, LevelControl), role(R1, TargetDevice, D, LevelNone)}, C1, LevelNone},
		{"fähigkeit schlägt gerät", sub, carveOut, C2, LevelNone},
		{"fähigkeitsausnahme betrifft andere nicht", sub, carveOut, C1, LevelControl},
		{"benutzer vor rolle, auch niedriger", sub, []Grant{role(R1, TargetDevice, D, LevelControl), user(U, TargetDevice, D, LevelView)}, C1, LevelView},
		{"mehrere rollen: höchste", sub, []Grant{role(R1, TargetDevice, D, LevelView), role(R2, TargetDevice, D, LevelControl)}, C1, LevelControl},
		{"spezifischere rolle schlägt allgemeinere benutzerfreigabe", sub, []Grant{user(U, TargetAll, "", LevelControl), role(R1, TargetDevice, D, LevelNone)}, C1, LevelNone},
		{"abgelaufen", sub, []Grant{role(R1, TargetDevice, D, LevelControl).until(now.Add(-time.Second))}, C1, LevelNone},
		{"noch nicht gültig", sub, []Grant{role(R1, TargetDevice, D, LevelControl).from(now.Add(time.Second))}, C1, LevelNone},
		{"ValidUntil exklusiv", sub, []Grant{role(R1, TargetDevice, D, LevelControl).until(now)}, C1, LevelNone},
		{"ValidFrom inklusiv", sub, []Grant{role(R1, TargetDevice, D, LevelControl).from(now)}, C1, LevelControl},
		{"gerät ohne raum: raumfreigaben greifen nicht", sub, []Grant{role(R1, TargetArea, A, LevelControl)}, CapRef{CapabilityID: "C1", DeviceID: D}, LevelNone},
		{"fremde rolle", sub, []Grant{role(R3, TargetAll, "", LevelControl)}, C1, LevelNone},
		{"fremder benutzer", sub, []Grant{user("other", TargetAll, "", LevelControl)}, C1, LevelNone},
		{"abgelaufene benutzerfreigabe verdeckt rolle nicht", sub, []Grant{role(R1, TargetDevice, D, LevelControl), user(U, TargetDevice, D, LevelNone).until(now.Add(-time.Hour))}, C1, LevelControl},
		{"mehrere benutzergrants: höchste", sub, []Grant{user(U, TargetDevice, D, LevelView), user(U, TargetDevice, D, LevelControl)}, C1, LevelControl},
		{"freigabe für anderes gerät", sub, []Grant{role(R1, TargetDevice, "other", LevelControl)}, C1, LevelNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Resolve(tt.s, tt.c, tt.grants, now); got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}
