// Package devices is the device registry: areas, devices, capabilities, their
// state and the user-facing views. All device access goes through Registry,
// which asks policy.Engine for every decision.
package devices

import (
	"encoding/json"
	"errors"
	"time"

	"smarthome/internal/policy"
)

// Errors returned by Registry.
var (
	ErrNotFound             = errors.New("devices: not found")
	ErrInvalid              = errors.New("devices: invalid")
	ErrForbidden            = errors.New("devices: forbidden")
	ErrInvalidCommand       = errors.New("devices: invalid command")
	ErrConfirmationRequired = errors.New("devices: confirmation required")
	ErrPINInvalid           = errors.New("devices: PIN invalid")
	ErrUnavailable          = errors.New("devices: unavailable")
	ErrDeviceDisabled       = errors.New("devices: device disabled")
	ErrGroupCycle           = errors.New("devices: group cycle")
	// ErrGroupEmpty and ErrGroupMember come wrapped together with
	// ErrInvalid: a group without members, a member that is unknown,
	// duplicate or no light, switch or group capability.
	ErrGroupEmpty  = errors.New("devices: group without members")
	ErrGroupMember = errors.New("devices: invalid group member")
)

// Availability says whether a capability can currently be reached. It is
// never part of the reported value: an unavailable capability keeps its last
// reported value and is not "off".
type Availability string

// Availability values.
const (
	AvailAvailable   Availability = "available"
	AvailUnavailable Availability = "unavailable"
	AvailUnknown     Availability = "unknown"
)

// CapState is the state of one capability. Pending is true while a desired
// state is set that the device has not yet reported back. Unconfirmed is
// true once the confirmation deadline passed without a matching report; the
// desired state then stays for display until the next report.
type CapState struct {
	Availability Availability
	// AvailabilityReason says why the capability is unavailable (empty if
	// available or unknown to the plugin).
	AvailabilityReason string
	Reported           json.RawMessage
	ReportedAt         *time.Time
	Desired            json.RawMessage
	DesiredAt          *time.Time
	Pending            bool
	Unconfirmed        bool
}

// StateEvent is the payload of events.KindState.
type StateEvent struct {
	CapabilityID string
	DeviceID     string
	State        CapState
	// Resync marks a re-announcement of the stored state (a device was
	// re-enabled): listeners refresh what they show or store, but it is no
	// change, so edge triggers must not fire on it.
	Resync bool
}

// DeviceEvent is the payload of events.KindDeviceEvent: one occurrence of an
// event capability (e.g. a button press). Seq distinguishes repeats of the
// same Event name.
type DeviceEvent struct {
	CapabilityID string
	DeviceID     string
	Event        string
	Seq          int64
	At           time.Time
}

// CommandEvent is the payload of events.KindCommand, published after a
// command was sent: CapabilityID is the commanded capability (a group or
// not), Members the member capabilities of a group it reached. ActorKind
// and UserID name who sent it; Automation is set for commands of an
// automation (sent as the system), so a person's command can be told apart.
type CommandEvent struct {
	CapabilityID string
	Members      []string
	Command      string
	ActorKind    policy.ActorKind
	UserID       string
	Automation   *AutomationRef
	At           time.Time
}

// HealthCommandUnconfirmed is the HealthEvent problem raised when a device
// did not confirm a command within the confirmation deadline.
const HealthCommandUnconfirmed = "command_unconfirmed"

// HealthEvent is the payload of events.KindHealth published by the registry.
type HealthEvent struct {
	Problem      string
	CapabilityID string
	DeviceID     string
	Command      string
}

// Area groups devices (a room). Areas are ordered by floor, then name
// (CompareAreas); Position is kept but no longer orders anything. FloorID
// is empty without a floor; Floor is filled where areas are listed.
type Area struct {
	ID       string
	Name     string
	Position int
	FloorID  string
	Floor    *Floor
	// ZoneID is the Bereich the room belongs to ("" = none); orders nothing.
	ZoneID string
	// DeviceCount is the number of devices in the room (filled by ListAreas
	// only; admins see it, users get their own visible devices instead).
	DeviceCount int
}

// AreaPatch changes an area; nil fields stay as they are. FloorID "" takes
// the area off its floor; setting it (either way) is an administrator's
// decision that a floor suggestion of an integration never overrides.
// ZoneID "" takes the room out of its zone.
type AreaPatch struct {
	Name     *string
	Position *int
	FloorID  *string
	ZoneID   *string
}

// Floor is a storey that areas belong to. Level orders the floors
// (basement -1, ground floor 0, first floor 1 ...), then the name.
type Floor struct {
	ID    string
	Name  string
	Level int
	Icon  string
}

// FloorPatch changes a floor; nil fields stay as they are.
type FloorPatch struct {
	Name  *string
	Level *int
	Icon  *string
}

// Device is a physical or virtual device. AreaID is empty without an area.
type Device struct {
	ID, Name, AreaID        string
	Manufacturer, Model     string
	Category                string
	IsGroup, AreaFromImport bool
	CreatedAt               time.Time
	// Disabled devices (and all their capabilities) appear only in the
	// administration (device list and detail, "Deaktiviert"). Health,
	// dashboards, device lists, commands, automations and history ignore
	// them; the plugin's reports are still stored, so re-enabling shows
	// the current state at once. A disabled member is ignored by its groups.
	Disabled bool
}

// DevicePatch changes a device; nil fields stay as they are. AreaID points to
// "" to remove the area. Setting the area manually clears AreaFromImport.
type DevicePatch struct {
	Name     *string
	AreaID   *string
	Category *string
	Disabled *bool
}

// Capability is one controllable or observable aspect of a device.
type Capability struct {
	ID, DeviceID, Key, Name string
	Type                    CapType
	DisplayOverride         string
	SecurityRelevant        bool
	ConfirmsState           bool
	RequirePIN              bool
	ExpectedOffline         bool
	OfflineWindows          json.RawMessage // JSON array
	StaleAfter              *time.Duration
	Attributes              json.RawMessage // JSON object
	Position                int
	// Disabled capabilities appear only in the administration (device
	// detail, "Deaktiviert"); every other view leaves them out.
	Disabled bool
}

// CapabilityPatch changes a capability; nil fields stay as they are.
// StaleAfter of 0 removes the threshold. OfflineWindows must be valid (see
// ParseOfflineWindows).
type CapabilityPatch struct {
	Name             *string
	DisplayOverride  *string
	RequirePIN       *bool
	ExpectedOffline  *bool
	OfflineWindows   json.RawMessage
	StaleAfter       *time.Duration
	SecurityRelevant *bool
	Disabled         *bool
}

// DeviceDetail is the administrator's view of a device with all capabilities.
type DeviceDetail struct {
	Device
	Capabilities []Capability
}

// CapabilityView is a capability as one actor sees it.
type CapabilityView struct {
	Capability
	Level       policy.Level
	State       CapState
	DisplayType DisplayType
	// Members are the leaf capabilities (nested groups resolved) of a group
	// capability that the actor can see, in group order; nil for others.
	Members []string
}

// DeviceView is a device as one actor sees it: only capabilities with at
// least policy.LevelView. Area is nil for devices without an area.
type DeviceView struct {
	Device
	Area         *Area
	Capabilities []CapabilityView
}
