package automations

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"smarthome/internal/devices"
	"smarthome/internal/health"
	"smarthome/internal/mqtt"
)

const (
	maxNameLen   = 100
	maxDescLen   = 2000
	maxSourceLen = 20000
	maxSeconds   = 7 * 24 * 3600

	// Limits of task_create, copies of tasks.MaxTitleLen and
	// tasks.MaxNotesLen: internal/tasks imports this package, so it
	// cannot be imported here (import cycle).
	maxTaskTitleLen = 200
	maxTaskNotesLen = 4000
	maxDueInDays    = 365

	// Limits of the calendar nodes: the offset is at most a day either
	// way, the calendar list at most calendar.MaxCalendars long (a copy,
	// internal/calendar imports this package).
	maxCalendarOffset = 1440
	maxCalendarIDs    = 50
	maxCalendarMatch  = 200
)

// CapInfo is what validation needs to know about a capability.
type CapInfo struct {
	SecurityRelevant bool
	RequirePIN       bool
	// Type is the capability type ("light"); "" if the RefChecker does not
	// tell (the type is then not checked).
	Type string
	// Group is true for a group capability.
	Group bool
}

// AreaChecker is implemented by a RefChecker that knows the rooms (areas).
// A RefChecker without it treats every area as unknown (fail closed).
type AreaChecker interface {
	AreaExists(ctx context.Context, id string) (bool, error)
}

// RefChecker tells whether referenced objects exist (deleted or merged ones
// do not). The context is the one of ValidateContext.
type RefChecker interface {
	// Capability reports whether the capability exists and how it is protected.
	Capability(ctx context.Context, id string) (CapInfo, bool, error)
	DeviceExists(ctx context.Context, id string) (bool, error)
	ModeExists(ctx context.Context, id string) (bool, error)
	PersonExists(ctx context.Context, id string) (bool, error)
}

// TimerChecker is implemented by a RefChecker that knows the timer helpers.
// A RefChecker without it treats every timer as unknown (fail closed).
type TimerChecker interface {
	TimerExists(ctx context.Context, id string) (bool, error)
}

// AutomationChecker tells whether a rule exists. Service implements it; a
// RefChecker with it is asked as well. Without either, every rule is
// unknown (fail closed).
type AutomationChecker interface {
	AutomationExists(ctx context.Context, id string) (bool, error)
}

// OwnerChecker is implemented by a RefChecker that knows the owners. A
// RefChecker without it treats every owner as a non-administrator (fail
// closed).
type OwnerChecker interface {
	OwnerIsAdmin(ctx context.Context, userID string) (bool, error)
}

// deviceHealthKinds are the health trigger kinds about devices; everything
// else (plugins, platform, security, mass outages, automation problems)
// is administrator information and only for rules owned by an
// administrator, as non-administrators see device problems only.
var deviceHealthKinds = map[string]bool{
	health.KindUnavailable: true, health.KindUnresponsive: true, health.KindStale: true,
	health.KindBatteryLow: true, health.KindSignalWeak: true, devices.HealthCommandUnconfirmed: true,
}

// platformHealth reports whether a health trigger reads administrator
// information: a platform kind or a plugin filter.
func platformHealth(n Node) bool {
	return n.Kind != "" && !deviceHealthKinds[n.Kind] || n.PluginID != ""
}

// maxTimes is the most times of day one time trigger may list.
const maxTimes = 48

var timeRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

var weekdays = map[string]bool{"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true}

var (
	triggerTypes = map[string]bool{"state": true, "event": true, "time": true, "sun": true, "interval": true,
		"mode": true, "presence": true, "health": true, "availability": true,
		"task_due": true, "task_completed": true, "calendar_event": true, "timer_finished": true}
	conditionTypes = map[string]bool{"state": true, "mode": true, "presence": true, "time_window": true,
		"weekday": true, "sun": true, "and": true, "or": true, "not": true, "script": true, "calendar_active": true,
		"trigger": true, "automation_active": true, "timer": true}
	actionTypes = map[string]bool{"command": true, "set_mode": true, "notify": true, "delay": true, "wait": true,
		"if": true, "choose": true, "script": true, "stop": true, "task_create": true, "automation": true, "timer": true, "brightness_step": true, "mqtt_publish": true}
	compareOps = map[string]bool{"eq": true, "ne": true, "gt": true, "lt": true, "ge": true, "le": true}
)

// Validate checks a rule: fields, definition structure, references, and the
// security rules for commands. The result is nil or a *Error (matching
// ErrInvalid); a failing RefChecker is returned as is.
func Validate(a Automation, refs RefChecker) error {
	return ValidateContext(context.Background(), a, refs)
}

// ValidateContext is Validate with the context for the reference lookups.
func ValidateContext(ctx context.Context, a Automation, refs RefChecker) error {
	return validateRule(ctx, a, refs, nil)
}

// validateRule is ValidateContext with the lookup of rules (nil: refs, if
// it implements AutomationChecker).
func validateRule(ctx context.Context, a Automation, refs RefChecker, autos AutomationChecker) error {
	if autos == nil {
		autos, _ = refs.(AutomationChecker)
	}
	v := &validator{ctx: ctx, refs: refs, a: a, autos: autos, caps: map[string]capLookup{}, exists: map[string]bool{}}
	if err := v.rule(); err != nil {
		return err
	}
	return v.err
}

type capLookup struct {
	info CapInfo
	ok   bool
}

// validator collects the first failure; a lookup error aborts with it.
type validator struct {
	ctx    context.Context
	refs   RefChecker
	autos  AutomationChecker
	a      Automation
	err    error
	nodes  int
	caps   map[string]capLookup
	exists map[string]bool // "kind:id" -> exists
	// triggerIDs are the IDs of the event rule's triggers (nil in a state
	// rule, which has no triggers).
	triggerIDs map[string]bool
}

func fail(code, path, format string, args ...any) *Error {
	return &Error{Code: code, Path: path, Message: fmt.Sprintf(format, args...)}
}

// bad records the first validation failure.
func (v *validator) bad(code, path, format string, args ...any) {
	if v.err == nil {
		v.err = fail(code, path, format, args...)
	}
}

func (v *validator) rule() error {
	a := v.a
	name := strings.TrimSpace(a.Name)
	switch {
	case name == "":
		return fail(CodeMissingField, "name", "name is required")
	case utf8.RuneCountInString(name) > maxNameLen:
		return fail(CodeInvalidValue, "name", "name is longer than %d characters", maxNameLen)
	case utf8.RuneCountInString(a.Description) > maxDescLen:
		return fail(CodeInvalidValue, "description", "description is longer than %d characters", maxDescLen)
	case a.OwnerUserID == "":
		return fail(CodeMissingField, "owner_user_id", "an owner is required")
	}
	switch a.Kind {
	case KindEvent, KindState:
	case "":
		return fail(CodeMissingField, "kind", "kind is required")
	default:
		return fail(CodeInvalidValue, "kind", "kind must be event or state")
	}
	switch a.RunMode {
	case RunSingle, RunRestart, RunQueued, RunParallel:
	default:
		return fail(CodeInvalidValue, "run_mode", "run_mode must be single, restart, queued or parallel")
	}
	if a.QueueLimit < 1 || a.QueueLimit > MaxQueueLimit {
		return fail(CodeInvalidValue, "queue_limit", "queue_limit must be between 1 and %d", MaxQueueLimit)
	}
	switch a.Origin {
	case OriginManual:
	case OriginHAImport:
		if a.OriginRef == "" {
			return fail(CodeMissingField, "origin_ref", "an imported rule needs the Home Assistant ID")
		}
	default:
		return fail(CodeInvalidValue, "origin", "origin must be manual or ha_import")
	}
	if err := v.override(a.Override); err != nil {
		return err
	}
	if len(bytes.TrimSpace(a.Definition)) == 0 {
		return fail(CodeMissingField, "definition", "definition is required")
	}
	if a.Kind == KindEvent {
		return v.eventDefinition()
	}
	return v.stateDefinition()
}

func (v *validator) override(o Override) error {
	switch o.Kind {
	case OverrideNever:
		if o.Value != nil {
			return fail(CodeInvalidValue, "override.value", "never takes no value")
		}
	case OverrideMinutes:
		n, ok := o.Value.(float64)
		if i, isInt := o.Value.(int); isInt {
			n, ok = float64(i), true
		}
		if !ok || n < 1 || n != float64(int(n)) || n > maxSeconds/60 {
			return fail(CodeInvalidValue, "override.value", "minutes must be a whole number of at least 1")
		}
	case OverrideUntilTime:
		if s, ok := o.Value.(string); !ok || !timeRe.MatchString(s) {
			return fail(CodeInvalidValue, "override.value", "until_time needs a time as HH:MM")
		}
	case OverrideUntilMode:
		s, ok := o.Value.(string)
		if !ok || s == "" {
			return fail(CodeMissingField, "override.value", "until_mode needs a mode ID")
		}
		if !v.exist("mode", s, v.refs.ModeExists) {
			return v.refFail("override.value", "mode", s)
		}
	case "":
		return fail(CodeMissingField, "override.kind", "override kind is required")
	default:
		return fail(CodeInvalidValue, "override.kind", "override kind must be minutes, until_time, until_mode or never")
	}
	return v.err
}

// decodeStrict parses the definition; unknown fields are tolerated (they
// survive storage), a wrong shape is invalid_value.
func (v *validator) decode(dst any) error {
	if err := json.Unmarshal(v.a.Definition, dst); err != nil {
		return fail(CodeInvalidValue, "definition", "definition is not valid for kind %s", v.a.Kind)
	}
	return nil
}

func (v *validator) eventDefinition() error {
	var d EventDefinition
	if err := v.decode(&d); err != nil {
		return err
	}
	if d.Version != DefinitionVersion {
		return fail(CodeInvalidValue, "version", "definition version must be %d", DefinitionVersion)
	}
	if len(d.Triggers) == 0 {
		return fail(CodeMissingField, "triggers", "at least one trigger is required")
	}
	if len(d.Actions) == 0 {
		return fail(CodeMissingField, "actions", "at least one action is required")
	}
	v.triggerIDs = map[string]bool{}
	for i := range d.Triggers {
		v.trigger(&d.Triggers[i], fmt.Sprintf("triggers[%d]", i), 1)
		v.triggerID(&d.Triggers[i], fmt.Sprintf("triggers[%d].id", i))
	}
	for i := range d.Conditions {
		v.condition(&d.Conditions[i], fmt.Sprintf("conditions[%d]", i), 1)
	}
	v.actions(d.Actions, "actions", 1)
	return v.finish()
}

func (v *validator) stateDefinition() error {
	var d StateDefinition
	if err := v.decode(&d); err != nil {
		return err
	}
	if d.Version != DefinitionVersion {
		return fail(CodeInvalidValue, "version", "definition version must be %d", DefinitionVersion)
	}
	if d.Condition == nil {
		return fail(CodeMissingField, "condition", "a condition is required")
	}
	if d.Target == nil {
		return fail(CodeMissingField, "target", "a target is required")
	}
	if d.DelaySeconds < 0 || d.DelaySeconds > maxSeconds {
		return fail(CodeInvalidValue, "delay_seconds", "delay_seconds must be between 0 and %d", maxSeconds)
	}
	v.condition(d.Condition, "condition", 1)
	v.target(d.Target, "target")
	if d.ElseTarget != nil {
		v.target(d.ElseTarget, "else_target")
	}
	return v.finish()
}

func (v *validator) finish() error { return v.err }

// target is a command node whose type may be left out.
func (v *validator) target(n *Node, path string) {
	if n.Type == "" {
		n.Type = "command"
	}
	if n.Type != "command" {
		v.bad(CodeUnknownType, path, "a target must be a command")
		return
	}
	if n.AreaID != "" {
		v.bad(CodeInvalidValue, path+".area_id", "the target of a state rule is a single capability")
		return
	}
	v.count(path, 1)
	v.command(n, path)
}

// count adds one node and checks the depth and size limits.
func (v *validator) count(path string, depth int) bool {
	if v.err != nil {
		return false
	}
	if depth > MaxDepth {
		v.bad(CodeTooDeep, path, "nesting deeper than %d levels", MaxDepth)
		return false
	}
	v.nodes++
	if v.nodes > MaxNodes {
		v.bad(CodeTooMany, path, "more than %d nodes", MaxNodes)
		return false
	}
	return true
}

func (v *validator) trigger(n *Node, path string, depth int) {
	if !v.count(path, depth) {
		return
	}
	if !triggerTypes[n.Type] {
		v.bad(CodeUnknownType, path, "unknown trigger type %q", n.Type)
		return
	}
	v.leaf(n, path, true)
}

func (v *validator) condition(n *Node, path string, depth int) {
	if !v.count(path, depth) {
		return
	}
	if !conditionTypes[n.Type] {
		v.bad(CodeUnknownType, path, "unknown condition type %q", n.Type)
		return
	}
	switch n.Type {
	case "and", "or", "not":
		if len(n.Items) == 0 {
			v.bad(CodeMissingField, path+".items", "%s needs items", n.Type)
		}
		if n.Type == "not" && len(n.Items) != 1 {
			v.bad(CodeInvalidValue, path+".items", "not takes exactly one item")
		}
		for i := range n.Items {
			v.condition(&n.Items[i], fmt.Sprintf("%s.items[%d]", path, i), depth+1)
		}
	default:
		v.leaf(n, path, false)
	}
}

// leaf validates the fields of a trigger or a non-compound condition.
func (v *validator) leaf(n *Node, path string, trigger bool) {
	switch n.Type {
	case "state":
		v.capRef(n.CapabilityID, path+".capability_id")
		if n.Op != "" {
			if !compareOps[n.Op] {
				v.bad(CodeInvalidValue, path+".op", "op must be eq, ne, gt, lt, ge or le")
			}
			if n.Value == nil {
				v.bad(CodeMissingField, path+".value", "op needs a value")
			}
		}
		if n.Op == "" && n.Key != "" && n.Value == nil && n.To == nil {
			v.bad(CodeMissingField, path+".value", "key needs op and value")
		}
		if n.ForSeconds < 0 || n.ForSeconds > maxSeconds {
			v.bad(CodeInvalidValue, path+".for_seconds", "for_seconds must be between 0 and %d", maxSeconds)
		}
	case "event":
		v.capRef(n.CapabilityID, path+".capability_id")
		if len(n.Events) == 0 {
			v.bad(CodeMissingField, path+".events", "at least one event name is required")
		}
		for i, e := range n.Events {
			if e == "" {
				v.bad(CodeInvalidValue, fmt.Sprintf("%s.events[%d]", path, i), "event name is empty")
			}
		}
	case "time":
		switch {
		case n.At != "" && len(n.Times) > 0:
			v.bad(CodeInvalidValue, path+".times", "use at or times, not both")
		case n.At == "" && len(n.Times) == 0:
			v.bad(CodeMissingField, path+".at", "at or times is required")
		case n.At != "" && !timeRe.MatchString(n.At):
			v.bad(CodeInvalidValue, path+".at", "at must be a time as HH:MM")
		case len(n.Times) > maxTimes:
			v.bad(CodeInvalidValue, path+".times", "at most %d times", maxTimes)
		}
		seenTimes := map[string]bool{}
		for i, s := range n.Times {
			p := fmt.Sprintf("%s.times[%d]", path, i)
			if !timeRe.MatchString(s) {
				v.bad(CodeInvalidValue, p, "a time must be HH:MM")
			} else if seenTimes[s] {
				v.bad(CodeInvalidValue, p, "time %s is listed twice", s)
			}
			seenTimes[s] = true
		}
		v.weekdayList(n.Weekdays, path)
	case "sun":
		v.sun(n, path, !trigger)
	case "interval":
		if n.Minutes < 1 || n.Minutes > maxSeconds/60 {
			v.bad(CodeInvalidValue, path+".minutes", "minutes must be between 1 and %d", maxSeconds/60)
		}
	case "mode":
		v.modeRef(n.ModeID, path+".mode_id")
	case "presence":
		if n.PersonID == "" {
			v.bad(CodeMissingField, path+".person_id", "person_id is required (a person or \"anyone\")")
		} else if n.PersonID != "anyone" && !v.exist("person", n.PersonID, v.refs.PersonExists) {
			v.refFail(path+".person_id", "person", n.PersonID)
		}
		if to, _ := n.To.(string); to != "present" && to != "absent" {
			v.bad(CodeInvalidValue, path+".to", "to must be present or absent")
		}
	case "health":
		if n.Kind == "" {
			v.bad(CodeMissingField, path+".kind", "kind is required")
		} else if !deviceHealthKinds[n.Kind] {
			v.adminOwner(path+".kind", "health kind %q reports platform problems", n.Kind)
		}
		if n.PluginID != "" {
			v.adminOwner(path+".plugin_id", "a plugin filter reveals platform details")
		}
		if n.CapabilityID != "" {
			v.capRef(n.CapabilityID, path+".capability_id")
		}
		if n.DeviceID != "" && !v.exist("device", n.DeviceID, v.refs.DeviceExists) {
			v.refFail(path+".device_id", "device", n.DeviceID)
		}
		v.forSeconds(n, path)
		// Only a problem that is resolved again can be waited on.
		if n.ForSeconds > 0 && (n.Kind == health.KindMassOutage || n.Kind == devices.HealthCommandUnconfirmed) {
			v.bad(CodeInvalidValue, path+".for_seconds", "health kind %q is never resolved; for_seconds cannot wait on it", n.Kind)
		}
	case "timer_finished":
		v.timerRef(n.TimerID, path+".timer_id")
	case "timer":
		v.timerRef(n.TimerID, path+".timer_id")
		switch to, _ := n.To.(string); to {
		case "idle", "active", "paused":
		case "":
			v.bad(CodeMissingField, path+".to", "to is required (idle, active or paused)")
		default:
			v.bad(CodeInvalidValue, path+".to", "to must be idle, active or paused")
		}
	case "availability":
		v.capRef(n.CapabilityID, path+".capability_id")
		if to, _ := n.To.(string); to != "available" && to != "unavailable" {
			v.bad(CodeInvalidValue, path+".to", "to must be available or unavailable")
		}
		v.forSeconds(n, path)
	case "task_due", "task_completed":
		v.taskFilter(n, path)
	case "calendar_event":
		if n.Edge != "start" && n.Edge != "end" {
			v.bad(CodeInvalidValue, path+".edge", "edge must be start or end")
		}
		if n.OffsetMin < -maxCalendarOffset || n.OffsetMin > maxCalendarOffset {
			v.bad(CodeInvalidValue, path+".offset_min", "offset_min must be between %d and %d", -maxCalendarOffset, maxCalendarOffset)
		}
		v.calendarFilter(n, path)
	case "calendar_active":
		v.calendarFilter(n, path)
	case "time_window":
		from, _ := n.From.(string)
		to, _ := n.To.(string)
		if from == "" || to == "" {
			v.bad(CodeMissingField, path, "time_window needs from and to")
		} else if !timeRe.MatchString(from) || !timeRe.MatchString(to) {
			v.bad(CodeInvalidValue, path, "from and to must be times as HH:MM")
		}
	case "weekday":
		if len(n.Weekdays) == 0 {
			v.bad(CodeMissingField, path+".weekdays", "at least one weekday is required")
		}
		v.weekdayList(n.Weekdays, path)
	case "script":
		v.script(n, path)
	case "trigger":
		v.triggerCondition(n, path)
	case "automation_active":
		if n.Toggle {
			v.bad(CodeInvalidValue, path+".toggle", "toggle applies to the automation action only")
		}
		v.automationTargets(n, path, false)
	}
}

// automationTargets checks the rules a node names (automation action:
// self is refused, the rule's owner must be an administrator, as for
// editing rules; the automation_active condition reads them as an
// administrator as well, but may ask about itself).
func (v *validator) automationTargets(n *Node, path string, action bool) {
	if v.err != nil {
		return
	}
	switch {
	case len(n.AutomationIDs) == 0:
		v.bad(CodeMissingField, path+".automation_ids", "at least one rule is required")
		return
	case len(n.AutomationIDs) > MaxAutomationIDs:
		v.bad(CodeInvalidValue, path+".automation_ids", "at most %d rules", MaxAutomationIDs)
		return
	}
	seen := map[string]bool{}
	for i, id := range n.AutomationIDs {
		p := fmt.Sprintf("%s.automation_ids[%d]", path, i)
		switch {
		case id == "":
			v.bad(CodeInvalidValue, p, "rule id is empty")
		case seen[id]:
			v.bad(CodeInvalidValue, p, "rule %q is named twice", id)
		case action && id == v.a.ID:
			v.bad(CodeInvalidValue, p, "a rule cannot switch itself")
		case !v.automationExists(id):
			v.refFail(p, "automation", id)
		}
		seen[id] = true
	}
	v.adminOwner(path, "switching rules and reading their state is limited to administrators")
}

func (v *validator) automationExists(id string) bool {
	if v.autos == nil {
		return false
	}
	return v.exist("automation", id, v.autos.AutomationExists)
}

// triggerID checks the optional ID of a trigger of the rule: a short
// readable text, unique within the rule.
func (v *validator) triggerID(n *Node, path string) {
	if n.ID == "" {
		return
	}
	switch {
	case n.ID != strings.TrimSpace(n.ID) || strings.ContainsFunc(n.ID, unicode.IsControl):
		v.bad(CodeInvalidValue, path, "a trigger id has no leading or trailing blanks and no control characters")
	case utf8.RuneCountInString(n.ID) > MaxTriggerIDLen:
		v.bad(CodeInvalidValue, path, "a trigger id is at most %d characters long", MaxTriggerIDLen)
	case v.triggerIDs[n.ID]:
		v.bad(CodeInvalidValue, path, "trigger id %q is used twice; ids are unique within a rule", n.ID)
	default:
		v.triggerIDs[n.ID] = true
	}
}

// triggerCondition checks a trigger condition: only event rules have
// triggers, and every ID must belong to one of them.
func (v *validator) triggerCondition(n *Node, path string) {
	switch {
	case v.triggerIDs == nil:
		v.bad(CodeInvalidValue, path, "the trigger condition needs an event rule; a state rule has no triggers")
	case len(n.IDs) == 0:
		v.bad(CodeMissingField, path+".ids", "at least one trigger id is required")
	case len(n.IDs) > MaxTriggerIDs:
		v.bad(CodeInvalidValue, path+".ids", "at most %d trigger ids", MaxTriggerIDs)
	default:
		for i, id := range n.IDs {
			if !v.triggerIDs[id] {
				v.bad(CodeUnknownRef, fmt.Sprintf("%s.ids[%d]", path, i), "no trigger of the rule has the id %q", id)
			}
		}
	}
}

// forSeconds checks the duration an availability or health trigger waits.
func (v *validator) forSeconds(n *Node, path string) {
	if n.ForSeconds < 0 || n.ForSeconds > maxSeconds {
		v.bad(CodeInvalidValue, path+".for_seconds", "for_seconds must be between 0 and %d", maxSeconds)
	}
}

func (v *validator) timerRef(id, path string) {
	if id == "" {
		v.bad(CodeMissingField, path, "timer_id is required")
		return
	}
	if tc, ok := v.refs.(TimerChecker); !ok || !v.exist("timer", id, tc.TimerExists) {
		v.refFail(path, "timer", id)
	}
}

// adminOwner fails with CodeOwnerNotAdmin unless the rule's owner is an
// administrator (also if that cannot be told).
func (v *validator) adminOwner(path, format string, args ...any) {
	if v.err != nil {
		return
	}
	if oc, ok := v.refs.(OwnerChecker); ok {
		admin, err := oc.OwnerIsAdmin(v.ctx, v.a.OwnerUserID)
		if err != nil {
			v.err = err
			return
		}
		if admin {
			return
		}
	}
	v.bad(CodeOwnerNotAdmin, path, format+"; the rule's owner must be an administrator", args...)
}

func (v *validator) sun(n *Node, path string, condition bool) {
	if n.Event != "sunrise" && n.Event != "sunset" {
		v.bad(CodeInvalidValue, path+".event", "event must be sunrise or sunset")
	}
	if n.OffsetMinutes < -720 || n.OffsetMinutes > 720 {
		v.bad(CodeInvalidValue, path+".offset_minutes", "offset_minutes must be between -720 and 720")
	}
	if condition && n.When != "before" && n.When != "after" {
		v.bad(CodeInvalidValue, path+".when", "when must be before or after")
	}
}

func (v *validator) script(n *Node, path string) {
	switch {
	case strings.TrimSpace(n.Source) == "":
		v.bad(CodeMissingField, path+".source", "source is required")
	case len(n.Source) > maxSourceLen:
		v.bad(CodeInvalidValue, path+".source", "source is longer than %d bytes", maxSourceLen)
	default:
		if _, err := compileScript(n.Source); err != nil {
			v.bad(CodeInvalidValue, path+".source", "%s", err.Error())
		}
	}
}

func (v *validator) weekdayList(list []string, path string) {
	for i, d := range list {
		if !weekdays[d] {
			v.bad(CodeInvalidValue, fmt.Sprintf("%s.weekdays[%d]", path, i), "weekday must be mon, tue, wed, thu, fri, sat or sun")
		}
	}
}

func (v *validator) actions(list []Node, path string, depth int) {
	for i := range list {
		v.action(&list[i], fmt.Sprintf("%s[%d]", path, i), depth)
	}
}

func (v *validator) action(n *Node, path string, depth int) {
	if !v.count(path, depth) {
		return
	}
	if !actionTypes[n.Type] {
		v.bad(CodeUnknownType, path, "unknown action type %q", n.Type)
		return
	}
	if n.ContinueOnError && n.Type != "command" && n.Type != "set_mode" && n.Type != "automation" && n.Type != "timer" && n.Type != "brightness_step" && n.Type != "mqtt_publish" {
		v.bad(CodeInvalidValue, path+".continue_on_error", "continue_on_error applies to command, set_mode, automation, timer, brightness_step and mqtt_publish only")
	}
	if n.ContinueOnTimeout != nil && n.Type != "wait" {
		v.bad(CodeInvalidValue, path+".continue_on_timeout", "continue_on_timeout applies to wait only")
	}
	switch n.Type {
	case "command":
		v.command(n, path)
	case "set_mode":
		v.modeRef(n.ModeID, path+".mode_id")
		if n.Value == nil {
			v.bad(CodeMissingField, path+".value", "value is required")
		}
	case "notify":
		// The notification shape belongs to the notification service;
		// {state:<id>} in the text must name an existing capability.
		v.statePlaceholders(n.Title, path+".title")
		v.statePlaceholders(n.Body, path+".body")
	case "delay":
		if n.Seconds < 1 || n.Seconds > maxSeconds {
			v.bad(CodeInvalidValue, path+".seconds", "seconds must be between 1 and %d", maxSeconds)
		}
	case "wait":
		if n.TimeoutSeconds < 0 || n.TimeoutSeconds > maxSeconds {
			v.bad(CodeInvalidValue, path+".timeout_seconds", "timeout_seconds must be between 0 and %d", maxSeconds)
		}
		if n.Until == nil {
			v.bad(CodeMissingField, path+".until", "until is required")
			return
		}
		if n.TimeoutSeconds == 0 && conditionTypes[n.Until.Type] && !readsCapability(n.Until) {
			// Nothing would ever re-check it (time windows are not
			// re-evaluated as time passes): it could wait forever.
			v.bad(CodeInvalidValue, path+".timeout_seconds", "waiting for a condition that reads no device needs timeout_seconds")
		}
		v.until(n.Until, path+".until", depth+1)
	case "if":
		if n.Condition == nil {
			v.bad(CodeMissingField, path+".condition", "condition is required")
		} else {
			v.condition(n.Condition, path+".condition", depth+1)
		}
		if len(n.Then) == 0 {
			v.bad(CodeMissingField, path+".then", "then needs at least one action")
		}
		v.actions(n.Then, path+".then", depth+1)
		v.actions(n.Else, path+".else", depth+1)
	case "choose":
		if len(n.Options) == 0 {
			v.bad(CodeMissingField, path+".options", "at least one option is required")
		}
		for i := range n.Options {
			o := &n.Options[i]
			op := fmt.Sprintf("%s.options[%d]", path, i)
			if o.Condition == nil {
				v.bad(CodeMissingField, op+".condition", "condition is required")
			} else {
				v.condition(o.Condition, op+".condition", depth+1)
			}
			if len(o.Actions) == 0 {
				v.bad(CodeMissingField, op+".actions", "an option needs at least one action")
			}
			v.actions(o.Actions, op+".actions", depth+1)
		}
		v.actions(n.Default, path+".default", depth+1)
	case "script":
		v.script(n, path)
	case "task_create":
		v.taskCreate(n, path)
	case "automation":
		v.automationAction(n, path)
	case "brightness_step":
		v.brightnessStep(n, path)
	case "mqtt_publish":
		v.mqttPublish(n, path)
	case "timer":
		v.timerRef(n.TimerID, path+".timer_id")
		switch n.Action {
		case "start":
			if n.Seconds < 0 || n.Seconds > maxSeconds {
				v.bad(CodeInvalidValue, path+".seconds", "seconds must be between 0 and %d (0: the timer's own duration)", maxSeconds)
			}
		case "pause", "cancel", "finish":
			if n.Seconds != 0 {
				v.bad(CodeInvalidValue, path+".seconds", "seconds applies to start only")
			}
		case "":
			v.bad(CodeMissingField, path+".action", "action is required (start, pause, cancel or finish)")
		default:
			v.bad(CodeInvalidValue, path+".action", "action must be start, pause, cancel or finish")
		}
	case "stop":
	}
}

// statePlaceholders checks the capabilities {state:<id>} placeholders in a
// message text name.
func (v *validator) statePlaceholders(text, path string) {
	for _, m := range statePlaceholderRe.FindAllStringSubmatch(text, -1) {
		if _, ok := v.capability(m[1]); !ok {
			v.refFail(path, "capability", m[1])
			return
		}
	}
}

// automationAction checks an automation action: the rules and exactly one of
// enabled (on or off) and toggle.
func (v *validator) automationAction(n *Node, path string) {
	switch {
	case n.Toggle && n.Enabled != nil:
		v.bad(CodeInvalidValue, path+".toggle", "toggle and enabled exclude each other")
	case !n.Toggle && n.Enabled == nil:
		v.bad(CodeMissingField, path+".enabled", "enabled (true or false) or toggle is required")
	}
	v.automationTargets(n, path, true)
}

// taskFilter checks the optional filters of a task trigger: the rule's
// owner needs view on the list (of the task).
func (v *validator) taskFilter(n *Node, path string) {
	if n.ListID != "" {
		v.taskList(n.ListID, path+".list_id", TaskLevelView)
	}
	if n.TaskID != "" {
		v.taskRef(n, path+".task_id")
	}
	v.optionalTaskUser(n.PersonID, path+".person_id")
}

// taskRef checks a task filter: the task exists, lies on the list filter
// (if any) and its list is visible to the owner. A task on a list the
// owner cannot view is an unknown task, so the error names no list the
// owner does not know.
func (v *validator) taskRef(n *Node, path string) {
	if v.err != nil {
		return
	}
	tc, ok := v.refs.(TaskChecker)
	if !ok {
		v.refFail(path, "task", n.TaskID)
		return
	}
	listID, ok, err := tc.TaskListOf(v.ctx, n.TaskID)
	switch {
	case err != nil:
		v.err = err
	case !ok:
		v.refFail(path, "task", n.TaskID)
	default:
		exists, allowed, err := tc.TaskListAllows(v.ctx, v.a.OwnerUserID, listID, TaskLevelView)
		switch {
		case err != nil:
			v.err = err
		case !exists || !allowed:
			v.refFail(path, "task", n.TaskID)
		case n.ListID != "" && listID != n.ListID:
			v.bad(CodeInvalidValue, path, "task %q is not on list %q", n.TaskID, n.ListID)
		}
	}
}

// taskCreate checks a task_create action: the owner needs edit on the list.
func (v *validator) taskCreate(n *Node, path string) {
	if n.ListID == "" {
		v.bad(CodeMissingField, path+".list_id", "list_id is required")
	} else {
		v.taskList(n.ListID, path+".list_id", TaskLevelEdit)
	}
	if title := strings.TrimSpace(n.Title); title == "" {
		v.bad(CodeMissingField, path+".title", "title is required")
	} else if utf8.RuneCountInString(title) > maxTaskTitleLen {
		v.bad(CodeInvalidValue, path+".title", "title is longer than %d characters", maxTaskTitleLen)
	}
	if utf8.RuneCountInString(n.Notes) > maxTaskNotesLen {
		v.bad(CodeInvalidValue, path+".notes", "notes are longer than %d characters", maxTaskNotesLen)
	}
	if n.DueInDays != nil && (*n.DueInDays < 0 || *n.DueInDays > maxDueInDays) {
		v.bad(CodeInvalidValue, path+".due_in_days", "due_in_days must be between 0 and %d", maxDueInDays)
	}
	v.optionalTaskUser(n.PersonID, path+".person_id")
}

// taskList checks that the task list exists and the rule's owner has at
// least level on it.
func (v *validator) taskList(listID, path, level string) {
	if v.err != nil {
		return
	}
	tc, ok := v.refs.(TaskChecker)
	if !ok {
		v.refFail(path, "task list", listID)
		return
	}
	exists, allowed, err := tc.TaskListAllows(v.ctx, v.a.OwnerUserID, listID, level)
	switch {
	case err != nil:
		v.err = err
	case !exists:
		v.refFail(path, "task list", listID)
	case !allowed:
		v.bad(CodeOwnerNoRight, path, "the rule's owner needs %s on task list %q", level, listID)
	}
}

// calendarFilter checks the filters of a calendar trigger or condition:
// the rule's owner needs view on every listed calendar.
func (v *validator) calendarFilter(n *Node, path string) {
	if utf8.RuneCountInString(n.Match) > maxCalendarMatch {
		v.bad(CodeInvalidValue, path+".match", "match is longer than %d characters", maxCalendarMatch)
	}
	if len(n.CalendarIDs) > maxCalendarIDs {
		v.bad(CodeInvalidValue, path+".calendar_ids", "at most %d calendars", maxCalendarIDs)
		return
	}
	for i, id := range n.CalendarIDs {
		v.calendarRef(id, fmt.Sprintf("%s.calendar_ids[%d]", path, i))
	}
}

// calendarRef checks that the calendar exists and the rule's owner can
// view it.
func (v *validator) calendarRef(id, path string) {
	if v.err != nil {
		return
	}
	if id == "" {
		v.bad(CodeInvalidValue, path, "calendar id is empty")
		return
	}
	cc, ok := v.refs.(CalendarChecker)
	if !ok {
		v.refFail(path, "calendar", id)
		return
	}
	exists, allowed, err := cc.CalendarAllows(v.ctx, v.a.OwnerUserID, id)
	switch {
	case err != nil:
		v.err = err
	case !exists:
		v.refFail(path, "calendar", id)
	case !allowed:
		v.bad(CodeOwnerNoRight, path, "the rule's owner needs view on calendar %q", id)
	}
}

// optionalTaskUser checks the person_id of a task node: a user (tasks are
// assigned to users). An id of a helper person is still accepted, as
// automations saved before the change carry it (tasks map it to the
// person's user at run time). Without a UserChecker only persons exist.
func (v *validator) optionalTaskUser(id, path string) {
	if id == "" {
		return
	}
	if uc, ok := v.refs.(UserChecker); ok && v.exist("user", id, uc.UserExists) {
		return
	}
	if !v.exist("person", id, v.refs.PersonExists) {
		v.refFail(path, "user", id)
	}
}

// until validates the awaited thing of a wait: a condition or a trigger
// (an event or state change to wait for).
func (v *validator) until(n *Node, path string, depth int) {
	if conditionTypes[n.Type] {
		v.condition(n, path, depth)
		return
	}
	if n.Type == "task_due" || n.Type == "task_completed" || n.Type == "calendar_event" || n.Type == "timer_finished" {
		// Waits follow the device events only.
		v.bad(CodeInvalidValue, path, "a wait cannot await %s", n.Type)
		return
	}
	if n.ForSeconds != 0 {
		// A wait awaits the occurrence itself, not for a duration.
		v.bad(CodeInvalidValue, path+".for_seconds", "a wait cannot await for a duration")
		return
	}
	v.trigger(n, path, depth)
}

// lightCommands are the commands of a light: what a command on all lights of
// a room may be.
var lightCommands = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range devices.Commands(devices.CapLight) {
		m[c.Name] = true
	}
	return m
}()

func (v *validator) areaRef(id, path string) {
	if id == "" {
		v.bad(CodeMissingField, path, "area_id is required")
		return
	}
	if ac, ok := v.refs.(AreaChecker); !ok || !v.exist("area", id, ac.AreaExists) {
		v.refFail(path, "area", id)
	}
}

// mqttPublish checks an mqtt_publish action: for rules of administrators, a
// concrete topic, a payload in the chosen format (a JSON payload must be
// valid JSON with every placeholder inside a string) and a QoS.
func (v *validator) mqttPublish(n *Node, path string) {
	v.adminOwner(path, "publishing MQTT messages is limited to administrators")
	if n.Topic == "" {
		v.bad(CodeMissingField, path+".topic", "topic is required")
	} else if err := mqtt.ValidPublishTopic(n.Topic); err != nil {
		v.bad(CodeInvalidValue, path+".topic", "%s", err.Error())
	} else if g, ok := v.autos.(TopicGuard); ok {
		if err := g.CheckPublishTopic(v.ctx, n.Topic); err != nil {
			v.bad(CodeInvalidValue, path+".topic", "%s", err.Error())
		}
	} else if err := CheckReservedTopic(n.Topic, nil); err != nil {
		v.bad(CodeInvalidValue, path+".topic", "%s", err.Error())
	}
	if !v.a.AllowSecurity {
		v.bad(CodeSecurityNotAllow, path, "publishing MQTT messages can steer devices behind a plugin; the rule needs allow_security")
	}
	if len(n.Payload) > mqtt.MaxPublishPayload {
		v.bad(CodeInvalidValue, path+".payload", "payload is longer than %d bytes", mqtt.MaxPublishPayload)
	}
	if n.QoS < 0 || n.QoS > mqtt.MaxPublishQoS {
		v.bad(CodeInvalidValue, path+".qos", "qos must be 0, 1 or 2")
	}
	v.statePlaceholders(n.Payload, path+".payload")
	switch n.Format {
	case "", PayloadText:
	case PayloadJSON:
		if !json.Valid([]byte(placeholderRe.ReplaceAllString(n.Payload, "x"))) {
			v.bad(CodeInvalidValue, path+".payload", "a JSON payload must be valid JSON, with every placeholder inside a string")
		}
	default:
		v.bad(CodeInvalidValue, path+".format", "format must be text or json")
	}
}

// brightnessStep checks a brightness_step action: a step, and a light (or
// light group) or a room.
func (v *validator) brightnessStep(n *Node, path string) {
	if n.Step == 0 || n.Step < -MaxBrightnessStep || n.Step > MaxBrightnessStep {
		v.bad(CodeInvalidValue, path+".step", "step must be between -%d and %d, not 0", MaxBrightnessStep, MaxBrightnessStep)
	}
	switch {
	case n.AreaID != "" && n.CapabilityID != "":
		v.bad(CodeInvalidValue, path+".area_id", "capability_id and area_id exclude each other")
	case n.AreaID != "":
		v.areaRef(n.AreaID, path+".area_id")
	default:
		// A light, or a group (a group of lights and switches has the type
		// switch; its lights are the ones that step at run time). A plain
		// socket is no light.
		if info, ok := v.capabilityGuard(n.CapabilityID, path+".capability_id"); ok && info.Type != "" &&
			info.Type != string(devices.CapLight) && !(info.Group && info.Type == string(devices.CapSwitch)) {
			v.bad(CodeInvalidValue, path+".capability_id", "brightness_step needs a light or a group of lights, not %s", info.Type)
		}
	}
}

func (v *validator) command(n *Node, path string) {
	if n.AreaID != "" {
		// All lights of a room: only what a light accepts.
		switch {
		case n.CapabilityID != "":
			v.bad(CodeInvalidValue, path+".area_id", "capability_id and area_id exclude each other")
		case n.Name == "":
			v.bad(CodeMissingField, path+".name", "command name is required")
		case !lightCommands[n.Name]:
			v.bad(CodeInvalidValue, path+".name", "a command on the lights of a room must be a light command, not %q", n.Name)
		}
		if a := bytes.TrimSpace(n.Args); len(a) > 0 && !bytes.Equal(a, []byte("null")) && a[0] != '{' {
			v.bad(CodeInvalidValue, path+".args", "args must be an object")
		}
		v.areaRef(n.AreaID, path+".area_id")
		return
	}
	if n.CapabilityID == "" {
		v.bad(CodeMissingField, path+".capability_id", "capability_id is required")
		return
	}
	if n.Name == "" {
		v.bad(CodeMissingField, path+".name", "command name is required")
	}
	if a := bytes.TrimSpace(n.Args); len(a) > 0 && !bytes.Equal(a, []byte("null")) && a[0] != '{' {
		v.bad(CodeInvalidValue, path+".args", "args must be an object")
	}
	v.capabilityGuard(n.CapabilityID, path+".capability_id")
}

// capabilityGuard checks a capability a rule commands: it exists, is not PIN
// protected, and is security relevant only for a rule that is allowed to.
func (v *validator) capabilityGuard(id, path string) (CapInfo, bool) {
	if id == "" {
		v.bad(CodeMissingField, path, "capability_id is required")
		return CapInfo{}, false
	}
	info, ok := v.capability(id)
	if !ok {
		v.refFail(path, "capability", id)
		return CapInfo{}, false
	}
	if info.RequirePIN {
		v.bad(CodePinProtected, path, "capability %s is protected by a PIN; rules never command it", id)
	} else if info.SecurityRelevant && !v.a.AllowSecurity {
		v.bad(CodeSecurityNotAllow, path, "capability %s is security relevant; the rule needs allow_security", id)
	}
	return info, true
}

// Reference lookups, memoised per Validate call. A lookup error ends
// validation with that error (v.fatal).

func (v *validator) capability(id string) (CapInfo, bool) {
	if c, ok := v.caps[id]; ok {
		return c.info, c.ok
	}
	if v.err != nil {
		return CapInfo{}, true
	}
	info, ok, err := v.refs.Capability(v.ctx, id)
	if err != nil {
		v.err = err
		return CapInfo{}, true
	}
	v.caps[id] = capLookup{info, ok}
	return info, ok
}

func (v *validator) capRef(id, path string) {
	if id == "" {
		v.bad(CodeMissingField, path, "capability_id is required")
		return
	}
	if _, ok := v.capability(id); !ok {
		v.refFail(path, "capability", id)
	}
}

func (v *validator) modeRef(id, path string) {
	if id == "" {
		v.bad(CodeMissingField, path, "mode_id is required")
		return
	}
	if !v.exist("mode", id, v.refs.ModeExists) {
		v.refFail(path, "mode", id)
	}
}

func (v *validator) refFail(path, kind, id string) error {
	v.bad(CodeUnknownRef, path, "unknown %s %q", kind, id)
	return v.err
}

func (v *validator) exist(kind, id string, f func(context.Context, string) (bool, error)) bool {
	if v.err != nil {
		return true // already failing; avoid follow-up errors
	}
	key := kind + ":" + id
	if ok, seen := v.exists[key]; seen {
		return ok
	}
	ok, err := f(v.ctx, id)
	if err != nil {
		v.err = err
		return true
	}
	v.exists[key] = ok
	return ok
}

// readsCapability reports whether a condition reads a capability state
// (state, mode, presence), so a wait on it is re-checked on changes.
func readsCapability(n *Node) bool {
	switch n.Type {
	case "state", "mode", "presence", "timer":
		return true
	case "and", "or", "not":
		for i := range n.Items {
			if readsCapability(&n.Items[i]) {
				return true
			}
		}
	}
	return false
}
