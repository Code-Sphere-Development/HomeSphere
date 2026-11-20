package policy

import "testing"

func TestScopeClamp(t *testing.T) {
	c := CapRef{CapabilityID: "C1", DeviceID: "D", AreaID: "A"}
	tests := []struct {
		name  string
		scope TokenScope
		in    Level
		want  Level
	}{
		{"readonly clamps control", TokenScope{ReadOnly: true}, LevelControl, LevelView},
		{"readonly keeps view", TokenScope{ReadOnly: true}, LevelView, LevelView},
		{"readonly keeps none", TokenScope{ReadOnly: true}, LevelNone, LevelNone},
		{"no targets: unrestricted", TokenScope{}, LevelControl, LevelControl},
		{"capability outside", TokenScope{Targets: []ScopeTarget{{TargetCapability, "C9"}}}, LevelControl, LevelNone},
		{"capability inside", TokenScope{Targets: []ScopeTarget{{TargetCapability, "C1"}}}, LevelControl, LevelControl},
		{"device inside", TokenScope{Targets: []ScopeTarget{{TargetDevice, "D"}}}, LevelView, LevelView},
		{"area inside", TokenScope{Targets: []ScopeTarget{{TargetArea, "A"}}}, LevelControl, LevelControl},
		{"area outside", TokenScope{Targets: []ScopeTarget{{TargetArea, "B"}}}, LevelControl, LevelNone},
		{"any target matches", TokenScope{Targets: []ScopeTarget{{TargetArea, "B"}, {TargetDevice, "D"}}}, LevelControl, LevelControl},
		{"targets and readonly", TokenScope{ReadOnly: true, Targets: []ScopeTarget{{TargetDevice, "D"}}}, LevelControl, LevelView},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.scope.Clamp(tt.in, c); got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
	// Area target must not match a device without area.
	s := TokenScope{Targets: []ScopeTarget{{TargetArea, ""}}}
	if got := s.Clamp(LevelControl, CapRef{CapabilityID: "C", DeviceID: "D"}); got != LevelNone {
		t.Fatalf("empty area matched: %d", got)
	}
}

func TestClampEmptyTargetIDMatchesNothing(t *testing.T) {
	c := CapRef{CapabilityID: "", DeviceID: "", AreaID: ""}
	for _, k := range []TargetKind{TargetDevice, TargetCapability, TargetArea} {
		s := TokenScope{Targets: []ScopeTarget{{k, ""}}}
		if got := s.Clamp(LevelControl, c); got != LevelNone {
			t.Fatalf("kind %s: empty id matched: %d", k, got)
		}
		if got := s.Clamp(LevelControl, CapRef{CapabilityID: "C", DeviceID: "D", AreaID: "A"}); got != LevelNone {
			t.Fatalf("kind %s: got %d", k, got)
		}
	}
}
