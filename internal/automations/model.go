// Package automations holds the rule model (event rules and state rules),
// its validation, the storage with optimistic revisions and the run traces.
// The engine that executes rules builds on it.
package automations

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Errors returned by Service.
var (
	ErrNotFound = errors.New("automations: not found")
	// ErrInvalid is matched (errors.Is) by every validation *Error.
	ErrInvalid = errors.New("automations: invalid")
	// ErrRevisionConflict: the rule was changed since the caller read it.
	ErrRevisionConflict = errors.New("automations: revision is stale")
	ErrInvalidCursor    = errors.New("automations: invalid cursor")
)

// Kinds, run modes, origins.
const (
	KindEvent = "event"
	KindState = "state"

	RunSingle   = "single"
	RunRestart  = "restart"
	RunQueued   = "queued"
	RunParallel = "parallel"

	OriginManual   = "manual"
	OriginHAImport = "ha_import"

	DefaultQueueLimit = 10
	MaxQueueLimit     = 100
	DefinitionVersion = 1
)

// Override kinds: how long a manual command locks the rule's commands.
const (
	OverrideMinutes   = "minutes"
	OverrideUntilTime = "until_time"
	OverrideUntilMode = "until_mode"
	OverrideNever     = "never"
)

// Override is the per-rule manual-override setting. Value is minutes (a
// number), "HH:MM" or a mode ID; absent for "never".
type Override struct {
	Kind  string `json:"kind"`
	Value any    `json:"value,omitempty"`
}

// DefaultOverride locks a capability for 60 minutes after a manual command.
func DefaultOverride() Override { return Override{Kind: OverrideMinutes, Value: 60} }

// Automation is a stored rule. Definition is the JSON document (version 1);
// it is stored as given (unknown fields survive), Validate parses it.
type Automation struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Kind          string          `json:"kind"`
	Enabled       bool            `json:"enabled"`
	OwnerUserID   string          `json:"owner_user_id"`
	RunMode       string          `json:"run_mode"`
	QueueLimit    int             `json:"queue_limit"`
	AllowSecurity bool            `json:"allow_security"`
	Override      Override        `json:"override"`
	Definition    json.RawMessage `json:"definition"`
	Origin        string          `json:"origin"`
	OriginRef     string          `json:"origin_ref"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
	Revision      int             `json:"revision"`
	// PausedReason is set while the engine paused the rule (PausedFlapping);
	// it runs again once an administrator resumes it.
	PausedReason string `json:"paused_reason"`
	// PausedCapabilityID is the capability a rule paused for flapping
	// fought over.
	PausedCapabilityID string `json:"paused_capability_id"`
}

// PausedFlapping: the rule took part in commanding a capability back and
// forth (see the flapping detector).
const PausedFlapping = "flapping"

// Node is a trigger, condition or action of a definition. One struct carries
// the fields of all types; which are used depends on Type (see Validate).
type Node struct {
	Type string `json:"type"`

	// ID (trigger): an optional free name, unique within the rule; the
	// trigger condition and ctx.trigger.id tell which trigger fired. IDs
	// (trigger condition): the trigger IDs it accepts.
	ID  string   `json:"id,omitempty"`
	IDs []string `json:"ids,omitempty"`

	CapabilityID string `json:"capability_id,omitempty"`
	DeviceID     string `json:"device_id,omitempty"`

	// state (trigger/condition): from/to are values; key+op+value compare
	// one attribute. Also: mode/presence/availability "to", time_window
	// from/to as "HH:MM".
	From       any    `json:"from,omitempty"`
	To         any    `json:"to,omitempty"`
	Key        string `json:"key,omitempty"`
	Op         string `json:"op,omitempty"`
	Value      any    `json:"value,omitempty"`
	ForSeconds int    `json:"for_seconds,omitempty"`

	Events []string `json:"events,omitempty"`
	At     string   `json:"at,omitempty"`
	// Times (time trigger): several times of day "HH:MM" in one trigger,
	// instead of At (never both). Weekdays apply to all of them.
	Times         []string `json:"times,omitempty"`
	Weekdays      []string `json:"weekdays,omitempty"`
	Event         string   `json:"event,omitempty"` // sun: sunrise|sunset
	When          string   `json:"when,omitempty"`  // sun condition: before|after
	OffsetMinutes int      `json:"offset_minutes,omitempty"`
	Minutes       int      `json:"minutes,omitempty"`
	ModeID        string   `json:"mode_id,omitempty"`
	PersonID      string   `json:"person_id,omitempty"`
	Kind          string   `json:"kind,omitempty"` // health kind
	PluginID      string   `json:"plugin_id,omitempty"`

	Items          []Node `json:"items,omitempty"` // and/or/not
	Source         string `json:"source,omitempty"`
	OnUndetermined *bool  `json:"on_undetermined,omitempty"`

	// Actions.
	Name           string          `json:"name,omitempty"`
	Args           json.RawMessage `json:"args,omitempty"`
	Seconds        int             `json:"seconds,omitempty"`
	Until          *Node           `json:"until,omitempty"`
	TimeoutSeconds int             `json:"timeout_seconds,omitempty"`
	Condition      *Node           `json:"condition,omitempty"`
	Then           []Node          `json:"then,omitempty"`
	Else           []Node          `json:"else,omitempty"`
	Options        []Option        `json:"options,omitempty"`
	Default        []Node          `json:"default,omitempty"`
	// ContinueOnError (command, set_mode): a refused, failed or
	// unavailable command does not end the run (default: it does).
	ContinueOnError bool `json:"continue_on_error,omitempty"`
	// ContinueOnTimeout (wait): false ends the run when the wait times
	// out (default true).
	ContinueOnTimeout *bool `json:"continue_on_timeout,omitempty"`

	// notify (the shape is owned by the notification service; Key above
	// is the deduplication key).
	Level         string   `json:"level,omitempty"`
	Title         string   `json:"title,omitempty"`
	Body          string   `json:"body,omitempty"`
	CapabilityIDs []string `json:"capability_ids,omitempty"`
	// TriggerCapability (notify): the capability that triggered the run is
	// the one the message refers to (added to CapabilityIDs).
	TriggerCapability bool              `json:"trigger_capability,omitempty"`
	Recipients        *NotifyRecipients `json:"recipients,omitempty"`
	// Channels (notify) restricts the delivery outside the app to these
	// channels (empty: all); the center always gets the message.
	Channels []string `json:"channels,omitempty"`

	// Tasks: task_due and task_completed filter on ListID, TaskID and
	// PersonID (the person on duty), all optional; task_create adds a task
	// to ListID with Title, Notes, PersonID as assignee and a due date
	// DueInDays days from the day of the run (nil: undated).
	ListID    string `json:"list_id,omitempty"`
	TaskID    string `json:"task_id,omitempty"`
	Notes     string `json:"notes,omitempty"`
	DueInDays *int   `json:"due_in_days,omitempty"`

	// Calendars: calendar_event fires at the start or end (Edge) of an
	// occurrence, shifted by OffsetMin minutes (negative: before);
	// calendar_event and calendar_active filter on CalendarIDs (empty: all
	// calendars the owner can view) and Match (case-insensitive substring
	// of the title).
	// Timers: the timer action (Action start, pause, cancel or finish; start
	// may take Seconds as the duration of this run) and the timer_finished
	// trigger and timer condition (To: idle, active or paused) name a timer
	// helper by TimerID.
	TimerID string `json:"timer_id,omitempty"`
	Action  string `json:"action,omitempty"`

	// Lights: the brightness_step action adds Step percentage points (-100
	// to 100, not 0) to the brightness of the light or light group
	// CapabilityID, or with AreaID of every light in a room; a command
	// action may name AreaID instead of CapabilityID to command all lights
	// of a room.
	AreaID string `json:"area_id,omitempty"`
	Step   int    `json:"step,omitempty"`

	// mqtt_publish: Payload is published to Topic (a concrete topic) as the
	// core, retained if Retain, with QoS 0 to 2; Format json makes the
	// placeholders' values safe inside JSON strings (default: text).
	Topic   string `json:"topic,omitempty"`
	Payload string `json:"payload,omitempty"`
	Retain  bool   `json:"retain,omitempty"`
	QoS     int    `json:"qos,omitempty"`
	Format  string `json:"format,omitempty"`

	// Switching rules: the automation action sets (Enabled) or flips
	// (Toggle) the enabled state of the rules AutomationIDs; the
	// automation_active condition holds while all of them have the state
	// Enabled (absent: on).
	AutomationIDs []string `json:"automation_ids,omitempty"`
	Enabled       *bool    `json:"enabled,omitempty"`
	Toggle        bool     `json:"toggle,omitempty"`

	Edge        string   `json:"edge,omitempty"`
	OffsetMin   int      `json:"offset_min,omitempty"`
	CalendarIDs []string `json:"calendar_ids,omitempty"`
	Match       string   `json:"match,omitempty"`
}

// NotifyRecipients are the recipients of a notify action.
type NotifyRecipients struct {
	UserIDs []string `json:"user_ids,omitempty"`
	RoleIDs []string `json:"role_ids,omitempty"`
	// GroupIDs are recipient groups (users and devices).
	GroupIDs []string `json:"group_ids,omitempty"`
	AllUsers bool     `json:"all_users,omitempty"`
	Admins   bool     `json:"admins,omitempty"`
}

// Option is one branch of a choose action.
type Option struct {
	Condition *Node  `json:"condition"`
	Actions   []Node `json:"actions"`
}

// EventDefinition is the definition of an event rule.
type EventDefinition struct {
	Version    int    `json:"version"`
	Triggers   []Node `json:"triggers"`
	Conditions []Node `json:"conditions"`
	Actions    []Node `json:"actions"`
}

// StateDefinition is the definition of a state rule: while Condition holds,
// Target is commanded (after DelaySeconds); otherwise ElseTarget, if any.
type StateDefinition struct {
	Version      int   `json:"version"`
	Condition    *Node `json:"condition"`
	Target       *Node `json:"target"`
	ElseTarget   *Node `json:"else_target"`
	DelaySeconds int   `json:"delay_seconds"`
}

// Trace is the record of one run. TriggerJSON and StepsJSON are JSON
// documents written by the engine.
type Trace struct {
	ID           string          `json:"id"`
	AutomationID string          `json:"automation_id"`
	StartedAt    time.Time       `json:"started_at"`
	FinishedAt   *time.Time      `json:"finished_at"`
	Trigger      json.RawMessage `json:"trigger"`
	Steps        json.RawMessage `json:"steps"`
	Result       string          `json:"result"`
	Error        string          `json:"error"`
}

// Error is a validation failure: a code, the path of the offending node
// ("actions[2].then[0]") and a message. It matches ErrInvalid.
type Error struct {
	Code, Path, Message string
}

func (e *Error) Error() string {
	if e.Path == "" {
		return "automations: " + e.Code + ": " + e.Message
	}
	return fmt.Sprintf("automations: %s at %s: %s", e.Code, e.Path, e.Message)
}
func (e *Error) Is(target error) bool { return target == ErrInvalid }

// Validation codes.
const (
	CodeUnknownType      = "unknown_type"
	CodeMissingField     = "missing_field"
	CodeUnknownRef       = "unknown_ref"
	CodeInvalidValue     = "invalid_value"
	CodeTooDeep          = "too_deep"
	CodeTooMany          = "too_many"
	CodeSecurityNotAllow = "security_not_allowed"
	CodePinProtected     = "pin_protected"
	// CodeOwnerNotAdmin: the rule reads administrator information (platform
	// health) but its owner is no administrator.
	CodeOwnerNotAdmin = "owner_not_admin"
	// CodeOwnerNoRight: the rule's owner lacks the level a task trigger
	// (view) or task action (edit) needs on the task list.
	CodeOwnerNoRight = "owner_no_right"
)

// Limits of a definition.
const (
	MaxDepth = 10
	MaxNodes = 100
	// MaxTriggerIDLen is the longest trigger ID, in characters.
	MaxTriggerIDLen = 64
	// MaxTriggerIDs bounds the IDs of a trigger condition.
	MaxTriggerIDs = 50
	// MaxAutomationIDs bounds the rules one automation node names.
	MaxAutomationIDs = 50
	// MaxBrightnessStep bounds the Step of a brightness_step action.
	MaxBrightnessStep = 100
)
