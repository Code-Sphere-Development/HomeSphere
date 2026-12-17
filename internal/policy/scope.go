package policy

// ScopeTarget restricts a token to one area, device or capability.
type ScopeTarget struct {
	Kind TargetKind `json:"kind"`
	ID   string     `json:"id,omitempty"`
}

// TokenScope narrows what an API token may do, on top of its user's rights.
// Metrics and Admin are evaluated by the API layer, not by Clamp.
//
// Admin is an explicit opt-in right (default false, so stored scopes
// without the field stay as they were): the token may use the
// administration endpoints while its user is an administrator. It cannot
// be combined with Targets (administration cannot be narrowed to targets);
// with ReadOnly it admits only safe methods there.
type TokenScope struct {
	ReadOnly bool          `json:"read_only"`
	Targets  []ScopeTarget `json:"targets"`
	Metrics  bool          `json:"metrics"`
	Admin    bool          `json:"admin"`
}

// Clamp reduces l according to the scope. Empty Targets means no target
// restriction.
func (s TokenScope) Clamp(l Level, c CapRef) Level {
	if len(s.Targets) > 0 && !s.matches(c) {
		return LevelNone
	}
	if s.ReadOnly && l > LevelView {
		return LevelView
	}
	return l
}

func (s TokenScope) matches(c CapRef) bool {
	for _, t := range s.Targets {
		switch t.Kind {
		case TargetAll:
			return true
		case TargetArea:
			if c.AreaID != "" && t.ID == c.AreaID {
				return true
			}
		case TargetDevice:
			if t.ID != "" && t.ID == c.DeviceID {
				return true
			}
		case TargetCapability:
			if t.ID != "" && t.ID == c.CapabilityID {
				return true
			}
		}
	}
	return false
}
