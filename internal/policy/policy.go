// Package policy implements grants and the deterministic permission
// resolution through which every device access must pass. Default is deny.
package policy

import (
	"context"
	"time"
)

// Level is an access level. Higher includes lower.
type Level int

// Access levels.
const (
	LevelNone    Level = 0
	LevelView    Level = 1
	LevelControl Level = 2
)

// TargetKind says what a grant refers to.
type TargetKind string

// Target kinds, ordered from least to most specific (except all, which is
// the least specific).
const (
	TargetAll        TargetKind = "all"
	TargetArea       TargetKind = "area"
	TargetDevice     TargetKind = "device"
	TargetCapability TargetKind = "capability"
)

// Valid reports whether k is a known target kind.
func (k TargetKind) Valid() bool {
	switch k {
	case TargetAll, TargetArea, TargetDevice, TargetCapability:
		return true
	}
	return false
}

// Grant gives a user or a role a level on a target. Exactly one of UserID and
// RoleID is set; TargetID is empty for TargetAll. ValidFrom is inclusive,
// ValidUntil exclusive; nil means open.
type Grant struct {
	ID, UserID, RoleID    string
	Target                TargetKind
	TargetID              string
	Level                 Level
	ValidFrom, ValidUntil *time.Time
}

// Subject is who is asking, as far as permissions are concerned.
type Subject struct {
	UserID   string
	RoleIDs  []string
	IsAdmin  bool
	Disabled bool
}

// CapRef identifies a capability together with its device and area.
// AreaID is empty for devices without an area.
type CapRef struct {
	CapabilityID, DeviceID, AreaID string
}

// ActorKind distinguishes the origin of an access.
type ActorKind int

// Actor kinds. ActorSystem is for plugins-internal and maintenance work and
// must never be constructible from the API.
const (
	ActorUser ActorKind = iota + 1
	ActorToken
	ActorSystem
)

// Actor is the party performing an access.
type Actor struct {
	Kind            ActorKind
	UserID, TokenID string
	Subject         Subject
	Scope           *TokenScope
}

// UserLookup resolves a user ID to its current Subject.
type UserLookup interface {
	GetSubject(ctx context.Context, userID string) (Subject, error)
}
