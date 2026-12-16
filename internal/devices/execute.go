package devices

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"smarthome/internal/audit"
	"smarthome/internal/events"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
)

// Command is a command for a capability; Args are the parameters named in
// its CommandSpec.
type Command struct {
	Name string
	Args map[string]any
}

// ExecOptions carry the user's confirmation and PIN for a command.
type ExecOptions struct {
	Confirm bool
	PIN     string
	// ExcludeMembers are member capabilities of a group the command must
	// not be sent to (an automation keeps off members a person commanded).
	// Ignored for a capability that is not a group.
	ExcludeMembers []string
}

// ExecResult is the outcome of Execute. Pending is true while a desired
// state awaits the device's report. Skipped lists the member capabilities of
// a group the command was not sent to (no control right, unavailable, or
// the plugin refused it) – only those the actor may see. Members the actor
// cannot see are only counted in SkippedHidden, so a group never reveals
// their IDs. Excluded lists the members left out by
// ExecOptions.ExcludeMembers (visible ones also appear in Skipped).
type ExecResult struct {
	Pending       bool
	Skipped       []string
	SkippedHidden int
	Excluded      []string
}

// Dispatcher sends a command to the plugin that provides a capability.
type Dispatcher interface {
	Dispatch(ctx context.Context, pluginID, extCapID string, cmd Command) error
}

// PINChecker verifies a user's PIN (satisfied by *identity.Service).
type PINChecker interface {
	CheckPIN(ctx context.Context, userID, pin string) (bool, error)
}

// SettingCommandConfirmTimeout is the settings key of the confirmation
// deadline (a duration).
const SettingCommandConfirmTimeout = "command_confirm_timeout"

const defaultConfirmTimeout = 10 * time.Second

// RegisterSettings declares the settings of the devices package.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingCommandConfirmTimeout, defaultConfirmTimeout, settings.MinDuration(time.Second))
}

// Audit results of command entries.
const (
	ResultOK             = "ok"
	ResultForbidden      = "forbidden"
	ResultInvalidCommand = "invalid_command"
	ResultPINInvalid     = "pin_invalid"
	ResultUnavailable    = "unavailable"
	ResultDisabled       = "device_disabled"
	ResultDispatchFailed = "dispatch_failed"
	ResultError          = "error"
)

// CommandConfig wires the command path. Dispatcher, Audit and PINs are
// required; the other fields have defaults.
type CommandConfig struct {
	Dispatcher Dispatcher
	Audit      *audit.Log
	PINs       PINChecker
	// Settings provides command_confirm_timeout; nil uses the default (10 s).
	Settings *settings.Service
	// ActorName resolves the display name stored in the audit log; nil
	// stores the user ID.
	ActorName func(ctx context.Context, a policy.Actor) string
	// PINFailureHook is called on every wrong PIN (lockout, Task 13).
	PINFailureHook func(ctx context.Context, userID string)
	// Now and AfterFunc are the clock (defaults: time.Now, time.AfterFunc).
	Now       func() time.Time
	AfterFunc func(d time.Duration, f func())
	// OnResult, if set, is called with the result of every audited
	// command attempt (Result*; metrics).
	OnResult func(result string)
}

// ConfigureCommands sets up the command path; Execute fails until it is
// called. It may be called again to replace the configuration.
func (r *Registry) ConfigureCommands(c CommandConfig) {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.AfterFunc == nil {
		c.AfterFunc = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	if c.ActorName == nil {
		c.ActorName = func(_ context.Context, a policy.Actor) string { return a.UserID }
	}
	if c.PINFailureHook == nil {
		c.PINFailureHook = func(context.Context, string) {}
	}
	r.cmds.Store(&c)
}

func (c *CommandConfig) confirmTimeout(ctx context.Context) time.Duration {
	if c.Settings == nil {
		return defaultConfirmTimeout
	}
	d, err := c.Settings.GetDuration(ctx, SettingCommandConfirmTimeout)
	if err != nil || d <= 0 {
		if err != nil {
			slog.Warn("devices: confirm timeout setting unreadable, using default", "err", err)
		}
		return defaultConfirmTimeout
	}
	return d
}

var errNotConfigured = errors.New("devices: command path not configured")

// AutomationRef marks a command as sent by an automation: the audit entry
// names the actor "Automation <Name>" (with " (für <user>)" if the actor is a
// user) and carries the rule ID, and later logic (manual override) can tell
// automation commands from commands of people. The actor itself is whoever
// the caller passes (the automation engine passes the system), so every
// policy check is that actor's.
type AutomationRef struct {
	ID, Name string
}

type automationKey struct{}

// WithAutomation returns ctx marked as carrying commands of rule ref.
func WithAutomation(ctx context.Context, ref AutomationRef) context.Context {
	return context.WithValue(ctx, automationKey{}, ref)
}

// AutomationFrom returns the automation marker of ctx, if any.
func AutomationFrom(ctx context.Context) (AutomationRef, bool) {
	ref, ok := ctx.Value(automationKey{}).(AutomationRef)
	return ref, ok
}

// Execute runs a command on a capability for actor a. It is the only path
// through which device commands flow:
//
//  1. Level below Control → ErrForbidden; Level None → ErrNotFound, so
//     nobody learns that a capability exists they cannot see.
//  2. Unknown command or bad arguments → ErrInvalidCommand.
//  3. Security relevant without opt.Confirm → ErrConfirmationRequired; PIN
//     required and missing or wrong → ErrPINInvalid (a wrong PIN calls
//     PINFailureHook; a missing one does not).
//  4. Availability unavailable (or no plugin source) → ErrUnavailable.
//     A disabled device (Device.Disabled) refuses every command with
//     ErrDeviceDisabled (audited as device_disabled) once the actor may
//     see it; a disabled group member is ignored by its group.
//  5. desired is set, the plugin is called; if the plugin fails, the
//     previous desired state is restored and the error returned.
//  6. For capabilities that confirm their state, a missing confirmation
//     within command_confirm_timeout raises HealthCommandUnconfirmed; the
//     desired state stays for display until the next report.
//  7. A sent command is announced as events.KindCommand (CommandEvent with
//     the actor and the automation marker); a person's command (user or
//     token actor, no automation marker) is also handed to the
//     OnManualCommand hooks, synchronously and before Execute returns.
//
// Every attempt on an existing capability is recorded in the audit log
// (also rejections and failures), except ErrConfirmationRequired, which is
// the normal first step of a confirmed command.
//
// On a group the command is checked and sent per member capability (see
// executeGroup).
func (r *Registry) Execute(ctx context.Context, a policy.Actor, capabilityID string, cmd Command, opt ExecOptions) (ExecResult, error) {
	cfg := r.cmds.Load()
	if cfg == nil || cfg.Dispatcher == nil || cfg.Audit == nil || cfg.PINs == nil {
		return ExecResult{}, errNotConfigured
	}
	t, err := r.loadTarget(ctx, capabilityID)
	if err != nil {
		return ExecResult{}, err
	}
	eval, err := r.engine.Evaluator(ctx, a)
	if err != nil {
		return ExecResult{}, err
	}
	ec := &execCtx{r: r, cfg: cfg, actor: a, opt: opt, eval: eval, auditActor: audit.ActorOf(a, cfg.ActorName(ctx, a))}
	if ref, ok := AutomationFrom(ctx); ok {
		if ec.auditActor.Name != "" {
			ec.auditActor.Name = fmt.Sprintf("Automation %s (für %s)", ref.Name, ec.auditActor.Name)
		} else {
			ec.auditActor.Name = "Automation " + ref.Name
		}
		ec.auditExtra = map[string]any{"automation_id": ref.ID}
	}
	if t.dev.Disabled {
		// A disabled device takes no commands. Whoever may not see it
		// learns nothing (ErrNotFound), as for any invisible capability.
		lv, _, err := r.levelOf(ctx, a, capabilityID)
		if err != nil {
			return ExecResult{}, err
		}
		if lv == policy.LevelNone {
			return ExecResult{}, ErrNotFound
		}
		ec.record(ctx, t, cmd, ResultDisabled, nil)
		return ExecResult{}, ErrDeviceDisabled
	}
	if t.dev.IsGroup {
		res, members, err := ec.executeGroup(ctx, t, cmd)
		if err == nil {
			ec.publishCommand(ctx, t.cap.ID, members, cmd.Name)
		}
		return res, err
	}
	p, result, err := ec.prepare(ctx, t, cmd)
	if err != nil {
		// result is "" for ErrConfirmationRequired: a UI prompt step, no action attempted, not audited.
		if result != "" {
			ec.record(ctx, t, cmd, result, nil)
		}
		return ExecResult{}, err
	}
	pending, err := ec.perform(ctx, p)
	if err == nil {
		ec.publishCommand(ctx, t.cap.ID, nil, cmd.Name)
	}
	return ExecResult{Pending: pending}, err
}

// publishCommand announces a sent command (events.KindCommand) with its
// actor and automation marker, and runs the manual-command hooks for a
// person's command.
func (ec *execCtx) publishCommand(ctx context.Context, capID string, members []string, command string) {
	ev := CommandEvent{CapabilityID: capID, Members: members, Command: command, ActorKind: ec.actor.Kind,
		UserID: ec.actor.UserID, At: ec.cfg.Now()}
	if ref, ok := AutomationFrom(ctx); ok {
		ev.Automation = &ref
	}
	if ev.Automation == nil && (ev.ActorKind == policy.ActorUser || ev.ActorKind == policy.ActorToken) {
		ec.r.runManualHooks(context.WithoutCancel(ctx), ManualCommand{CapabilityID: capID, Members: members,
			Command: command, ActorKind: ev.ActorKind, UserID: ev.UserID, At: ev.At})
	}
	if ec.r.bus != nil {
		ec.r.bus.Publish(events.Event{Kind: events.KindCommand, Payload: ev, At: ev.At})
	}
}

// ManualCommand is a command a person (user or token actor, not an
// automation) sent successfully: CapabilityID with, for a group, the
// member capabilities it reached.
type ManualCommand struct {
	CapabilityID string
	Members      []string
	Command      string
	ActorKind    policy.ActorKind
	UserID       string
	At           time.Time
}

// ManualCommandHook is told about every manual command.
type ManualCommandHook func(ctx context.Context, c ManualCommand)

// OnManualCommand registers fn to run after every successful command of a
// person, synchronously within Execute (it must be quick). The automation
// engine records manual overrides with it, so none can be lost.
func (r *Registry) OnManualCommand(fn ManualCommandHook) {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	r.manualHooks = append(r.manualHooks, fn)
}

func (r *Registry) runManualHooks(ctx context.Context, c ManualCommand) {
	r.hookMu.Lock()
	hooks := append([]ManualCommandHook(nil), r.manualHooks...)
	r.hookMu.Unlock()
	for _, h := range hooks {
		h(ctx, c)
	}
}

// LeafCapabilities returns the capabilities a command on capID reaches:
// capID itself for a capability, the member capabilities of a group
// (nested groups resolved, sorted). ErrNotFound for an unknown capability.
func (r *Registry) LeafCapabilities(ctx context.Context, capID string) ([]string, error) {
	g, err := loadGroupGraph(ctx, r.db)
	if err != nil {
		return nil, err
	}
	if !g.isGroup[capID] {
		if _, err := r.GetCapability(ctx, capID); err != nil {
			return nil, err
		}
		return []string{capID}, nil
	}
	seen := map[string]bool{}
	var out []string
	var walk func(id string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		if !g.isGroup[id] {
			out = append(out, id)
			return
		}
		for _, m := range g.members[id] {
			walk(m)
		}
	}
	walk(capID)
	sort.Strings(out)
	return out, nil
}

// CapabilityLevel returns the actor's effective level on a capability. For
// a group it is the highest level on any member capability (groups resolved
// recursively; LevelNone without a visible member): grants on the group
// itself or its area do not count. Every per-capability access check
// outside ListVisible and Execute must use this, not policy.Engine directly.
// Unknown capabilities return ErrNotFound.
//
// A capability of a disabled device has LevelNone for everybody (see
// Device.Disabled); the command path uses levelOf to tell that case apart.
func (r *Registry) CapabilityLevel(ctx context.Context, a policy.Actor, capID string) (policy.Level, error) {
	lv, disabled, err := r.levelOf(ctx, a, capID)
	if disabled {
		return policy.LevelNone, err
	}
	return lv, err
}

// levelOf is CapabilityLevel without the disabled-device rule: it returns the
// level the actor would have and whether the device is disabled.
func (r *Registry) levelOf(ctx context.Context, a policy.Actor, capID string) (lv policy.Level, disabled bool, err error) {
	var ref policy.CapRef
	var isGroup bool
	var off int
	err = r.db.QueryRowContext(ctx, `SELECT c.id, c.device_id, COALESCE(d.area_id, ''), d.is_group, d.disabled
		FROM capabilities c JOIN devices d ON d.id = c.device_id WHERE c.id = ?`, capID).
		Scan(&ref.CapabilityID, &ref.DeviceID, &ref.AreaID, &isGroup, &off)
	if errors.Is(err, sql.ErrNoRows) {
		return policy.LevelNone, false, ErrNotFound
	}
	if err != nil {
		return policy.LevelNone, false, err
	}
	disabled = off != 0
	lv, err = r.levelFor(ctx, a, ref, isGroup, capID)
	return lv, disabled, err
}

func (r *Registry) levelFor(ctx context.Context, a policy.Actor, ref policy.CapRef, isGroup bool, capID string) (policy.Level, error) {
	eval, err := r.engine.Evaluator(ctx, a)
	if err != nil {
		return policy.LevelNone, err
	}
	if !isGroup {
		return eval(ref), nil
	}
	g, err := loadGroupGraph(ctx, r.db)
	if err != nil {
		return policy.LevelNone, err
	}
	refs, err := capRefs(ctx, r.db, g.leaves(capID))
	if err != nil {
		return policy.LevelNone, err
	}
	best := policy.LevelNone
	for _, ref := range refs {
		best = max(best, eval(ref))
	}
	return best, nil
}

// capRefs returns the CapRefs of the given capabilities (missing ones and
// those of disabled devices are left out).
func capRefs(ctx context.Context, q querier, capIDs []string) ([]policy.CapRef, error) {
	if len(capIDs) == 0 {
		return nil, nil
	}
	args := make([]any, len(capIDs))
	for i, id := range capIDs {
		args[i] = id
	}
	rows, err := q.QueryContext(ctx, `SELECT c.id, c.device_id, COALESCE(d.area_id, '') FROM capabilities c
		JOIN devices d ON d.id = c.device_id WHERE d.disabled = 0 AND c.id IN (?`+strings.Repeat(",?", len(capIDs)-1)+`) ORDER BY c.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []policy.CapRef
	for rows.Next() {
		var ref policy.CapRef
		if err := rows.Scan(&ref.CapabilityID, &ref.DeviceID, &ref.AreaID); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// OfferedCommands returns the commands the capability accepts, as Execute
// checks them: for a capability its type's commands; for a group turn_on,
// turn_off and toggle plus brightness, color temperature and color if at
// least one member the actor can see supports them (independent of the
// group's display type). Capabilities the actor cannot see return
// ErrNotFound. Whether the actor may also control them is a separate
// question (CapabilityLevel).
func (r *Registry) OfferedCommands(ctx context.Context, a policy.Actor, capID string) ([]CommandSpec, error) {
	eval, err := r.engine.Evaluator(ctx, a)
	if err != nil {
		return nil, err
	}
	t, err := r.loadTarget(ctx, capID)
	if err != nil {
		return nil, err
	}
	if !t.dev.IsGroup {
		if eval(t.ref()) == policy.LevelNone {
			return nil, ErrNotFound
		}
		return CommandsFor(t.cap.Type, t.cap.Attributes), nil
	}
	leaves, best, err := r.groupLeaves(ctx, eval, capID)
	if err != nil {
		return nil, err
	}
	if best == policy.LevelNone {
		return nil, ErrNotFound
	}
	return groupCommands(t.cap.Type, leaves), nil
}

// groupLeaf is a member capability of a group with the actor's level on it.
type groupLeaf struct {
	t  execTarget
	lv policy.Level
}

// groupLeaves loads the member capabilities of a group (recursively) with
// the actor's level on each, and the highest of these levels.
func (r *Registry) groupLeaves(ctx context.Context, eval func(policy.CapRef) policy.Level, groupCapID string) ([]groupLeaf, policy.Level, error) {
	g, err := loadGroupGraph(ctx, r.db)
	if err != nil {
		return nil, policy.LevelNone, err
	}
	var out []groupLeaf
	best := policy.LevelNone
	for _, id := range g.leaves(groupCapID) {
		t, err := r.loadTarget(ctx, id)
		if errors.Is(err, ErrNotFound) {
			continue // deleted meanwhile
		}
		if err != nil {
			return nil, policy.LevelNone, err
		}
		if t.dev.Disabled {
			continue // a disabled member is ignored by its group
		}
		lv := eval(t.ref())
		out = append(out, groupLeaf{t, lv})
		best = max(best, lv)
	}
	return out, best, nil
}

// groupCommands is what a group of type t offers: none for a contact group,
// else the switch commands plus the extra commands supported by at least one
// visible member. Invisible members do
// not count, so the answer reveals nothing about them.
func groupCommands(t CapType, leaves []groupLeaf) []CommandSpec {
	if t == CapBinarySensor {
		return nil // a contact group only reports
	}
	extras := map[string]bool{}
	for _, l := range leaves {
		if l.lv < policy.LevelView {
			continue
		}
		for _, c := range Commands(l.t.cap.Type) {
			if groupExtraCommands[c.Name] {
				extras[c.Name] = true
			}
		}
	}
	var specs []CommandSpec
	for _, c := range Commands(CapLight) {
		if !groupExtraCommands[c.Name] || extras[c.Name] {
			specs = append(specs, c)
		}
	}
	return specs
}

// execTarget is a capability with everything Execute needs.
type execTarget struct {
	cap      Capability
	dev      Device
	state    CapState
	pluginID string // first plugin source; empty without source
	extCapID string
}

func (t execTarget) ref() policy.CapRef {
	return policy.CapRef{CapabilityID: t.cap.ID, DeviceID: t.dev.ID, AreaID: t.dev.AreaID}
}

func (t execTarget) name() string {
	if t.dev.IsGroup || t.cap.Name == "" {
		return t.dev.Name
	}
	return t.dev.Name + " / " + t.cap.Name
}

func (r *Registry) loadTarget(ctx context.Context, capID string) (execTarget, error) {
	var t execTarget
	var raw stateRaw
	c, err := scanCapability(r.db.QueryRowContext(ctx, `SELECT `+capCols+`, `+stateCols+`
		FROM capabilities c LEFT JOIN capability_state s ON s.capability_id = c.id WHERE c.id = ?`, capID), raw.dest()...)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	t.cap = c
	if t.state, err = raw.state(); err != nil {
		return t, err
	}
	if t.dev, err = scanDevice(r.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices d WHERE d.id = ?`, c.DeviceID)); err != nil {
		return t, err
	}
	err = r.db.QueryRowContext(ctx, `SELECT plugin_id, external_capability_id FROM capability_sources
		WHERE capability_id = ? ORDER BY plugin_id, external_capability_id LIMIT 1`, capID).Scan(&t.pluginID, &t.extCapID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return t, err
	}
	return t, nil
}

// execCtx is one Execute call: the actor's evaluator and the PIN result
// are shared by all members of a group.
type execCtx struct {
	r          *Registry
	cfg        *CommandConfig
	actor      policy.Actor
	opt        ExecOptions
	eval       func(policy.CapRef) policy.Level
	auditActor audit.Actor
	auditExtra map[string]any // added to every entry (automation marker)

	pinChecked bool
	pinErr     error
}

// plan is a checked command, ready to be sent.
type plan struct {
	t   execTarget
	cmd Command // arguments normalized
}

// prepare runs checks 1–4 for a non-group capability. On error, result is
// the audit result to record ("" for none).
func (ec *execCtx) prepare(ctx context.Context, t execTarget, cmd Command) (*plan, string, error) {
	switch lv := ec.eval(t.ref()); {
	case lv == policy.LevelNone:
		return nil, ResultForbidden, ErrNotFound
	case lv < policy.LevelControl:
		return nil, ResultForbidden, ErrForbidden
	}
	if AdminOnly(t.cap.Attributes) {
		admin, err := ec.r.engine.IsAdmin(ctx, ec.actor)
		if err != nil {
			return nil, ResultError, err
		}
		if !admin {
			return nil, ResultForbidden, ErrForbidden
		}
	}
	norm, err := validateCommand(CommandsFor(t.cap.Type, t.cap.Attributes), cmd)
	if err != nil {
		return nil, ResultInvalidCommand, err
	}
	if t.cap.SecurityRelevant && !ec.opt.Confirm {
		return nil, "", ErrConfirmationRequired
	}
	if t.cap.RequirePIN {
		if err := ec.checkPIN(ctx); err != nil {
			if errors.Is(err, ErrPINInvalid) {
				return nil, ResultPINInvalid, err
			}
			return nil, ResultError, err
		}
	}
	if t.state.Availability == AvailUnavailable || t.pluginID == "" {
		return nil, ResultUnavailable, ErrUnavailable
	}
	return &plan{t: t, cmd: norm}, "", nil
}

// checkPIN verifies opt.PIN once per Execute call.
func (ec *execCtx) checkPIN(ctx context.Context) error {
	if ec.pinChecked {
		return ec.pinErr
	}
	ec.pinChecked = true
	switch {
	case ec.opt.PIN == "" || ec.actor.UserID == "":
		ec.pinErr = ErrPINInvalid
	default:
		ok, err := ec.cfg.PINs.CheckPIN(ctx, ec.actor.UserID, ec.opt.PIN)
		switch {
		case err != nil:
			ec.pinErr = fmt.Errorf("devices: check PIN: %w", err)
		case !ok:
			ec.cfg.PINFailureHook(ctx, ec.actor.UserID)
			ec.pinErr = ErrPINInvalid
		}
	}
	return ec.pinErr
}

// perform runs step 5 and 6 for a checked command and records the outcome.
func (ec *execCtx) perform(ctx context.Context, p *plan) (bool, error) {
	r, t := ec.r, p.t
	// The device may have been disabled since the target was loaded.
	if off, err := r.CapabilityDisabled(ctx, t.cap.ID); err == nil && off {
		ec.record(ctx, t, p.cmd, ResultDisabled, nil)
		return false, ErrDeviceDisabled
	}
	desired := desiredFor(t, p.cmd)
	var desiredAt string
	if desired != nil {
		var err error
		if desiredAt, err = r.setDesired(ctx, t.cap.ID, desired, ec.cfg.Now()); err != nil {
			ec.record(ctx, t, p.cmd, ResultError, nil)
			return false, err
		}
		r.publishCapState(ctx, t)
	}
	if err := ec.cfg.Dispatcher.Dispatch(ctx, t.pluginID, t.extCapID, p.cmd); err != nil {
		if desired != nil {
			r.restoreDesired(ctx, t, desiredAt)
		}
		ec.record(ctx, t, p.cmd, ResultDispatchFailed, nil)
		return false, fmt.Errorf("devices: dispatch to %s: %w", t.pluginID, err)
	}
	ec.record(ctx, t, p.cmd, ResultOK, nil)
	if desired != nil && t.cap.ConfirmsState {
		capID, devID, name := t.cap.ID, t.dev.ID, p.cmd.Name
		ec.cfg.AfterFunc(ec.cfg.confirmTimeout(ctx), func() { r.confirmDeadline(capID, devID, desiredAt, name) })
	}
	return desired != nil, nil
}

// record writes the audit entry; a failing audit write is logged, it does
// not change the outcome of a command already sent.
func (ec *execCtx) record(ctx context.Context, t execTarget, cmd Command, result string, extra map[string]any) {
	e := audit.CommandEntry(ec.auditActor, t.cap.ID, t.name(), cmd.Name, cmd.Args, result, t.cap.SecurityRelevant)
	e.TS = ec.cfg.Now()
	if d, ok := e.Details.(map[string]any); ok {
		for k, v := range ec.auditExtra {
			d[k] = v
		}
		for k, v := range extra {
			d[k] = v
		}
	}
	if err := ec.cfg.Audit.Record(ctx, e); err != nil {
		slog.Error("devices: audit record failed", "capability", t.cap.ID, "command", cmd.Name, "err", err)
	}
	if ec.cfg.OnResult != nil {
		ec.cfg.OnResult(result)
	}
}

func (r *Registry) publishCapState(ctx context.Context, t execTarget) {
	if r.bus == nil {
		return
	}
	st, err := r.State(ctx, t.cap.ID)
	if err != nil {
		return
	}
	ev := StateEvent{CapabilityID: t.cap.ID, DeviceID: t.dev.ID, State: st}
	r.publishStates([]StateEvent{ev}) // silent for a device disabled meanwhile
}

// restoreDesired puts back the desired state from before a failed dispatch,
// unless another command replaced it meanwhile.
func (r *Registry) restoreDesired(ctx context.Context, t execTarget, desiredAt string) {
	var prev, prevAt any
	if t.state.Desired != nil {
		prev = string(t.state.Desired)
	}
	if t.state.DesiredAt != nil {
		prevAt = ts(*t.state.DesiredAt)
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE capability_state SET desired = ?, desired_at = ?, desired_unconfirmed = ?
		WHERE capability_id = ? AND desired_at = ?`, prev, prevAt, b2i(t.state.Unconfirmed), t.cap.ID, desiredAt); err != nil {
		slog.Error("devices: restore desired state failed", "capability", t.cap.ID, "err", err)
		return
	}
	r.publishCapState(ctx, t)
}

// confirmDeadline runs when the confirmation deadline of the desired state
// set at desiredAt passed. If that desired state is still pending, it is
// marked unconfirmed and a health event is published.
func (r *Registry) confirmDeadline(capID, devID, desiredAt, command string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := r.db.ExecContext(ctx, `UPDATE capability_state SET desired_unconfirmed = 1
		WHERE capability_id = ? AND desired IS NOT NULL AND desired_at = ? AND desired_unconfirmed = 0`, capID, desiredAt)
	if err != nil {
		slog.Error("devices: mark command unconfirmed failed", "capability", capID, "err", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return // confirmed or replaced meanwhile
	}
	slog.Warn("devices: command not confirmed in time", "capability", capID, "command", command)
	if r.bus != nil {
		r.bus.Publish(events.Event{Kind: events.KindHealth, Payload: HealthEvent{
			Problem: HealthCommandUnconfirmed, CapabilityID: capID, DeviceID: devID, Command: command}})
		r.publishCapState(ctx, execTarget{cap: Capability{ID: capID}, dev: Device{ID: devID}})
	}
}

// executeGroup runs a command on a group: visible if at least one member
// is (else ErrNotFound); the command must be one the group offers
// (groupCommands); toggle becomes turn_off if the group is on, else turn_on,
// so all members end up alike. Every member capability (groups resolved
// recursively) is checked on its own, with the same actor, confirmation and
// PIN (asked once). Members without control right or unavailable are
// skipped; a member needing confirmation or a PIN that was not given stops
// the whole command before anything is sent, and the failure is audited on
// that member. Extra commands (brightness, color) go only to members
// supporting them. Without any member to send to: ErrForbidden, or
// ErrUnavailable if controllable members exist but are unavailable. Skipped
// members the actor cannot see are only counted (ExecResult.SkippedHidden).
func (ec *execCtx) executeGroup(ctx context.Context, gt execTarget, cmd Command) (ExecResult, []string, error) {
	leaves, best, err := ec.r.groupLeaves(ctx, ec.eval, gt.cap.ID)
	if err != nil {
		return ExecResult{}, nil, err
	}
	if best == policy.LevelNone {
		// Also the case when every member's device is disabled: groupLeaves
		// drops them, so such a group answers 404, not 409 device_disabled.
		ec.record(ctx, gt, cmd, ResultForbidden, nil)
		return ExecResult{}, nil, ErrNotFound
	}
	norm, err := validateCommand(groupCommands(gt.cap.Type, leaves), cmd)
	if err != nil {
		ec.record(ctx, gt, cmd, ResultInvalidCommand, nil)
		return ExecResult{}, nil, err
	}
	if norm.Name == "toggle" {
		norm.Name = "turn_on"
		if reportedOn(sql.NullString{String: string(gt.state.Reported), Valid: gt.state.Reported != nil}) {
			norm.Name = "turn_off"
		}
	}
	var (
		plans       []*plan
		res         ExecResult
		auditSkip   []string // all skipped members, for the audit log only
		unavailable bool
	)
	skip := func(l groupLeaf) {
		auditSkip = append(auditSkip, l.t.cap.ID)
		if l.lv >= policy.LevelView {
			res.Skipped = append(res.Skipped, l.t.cap.ID)
		} else {
			res.SkippedHidden++
		}
	}
	exclude := map[string]bool{}
	for _, id := range ec.opt.ExcludeMembers {
		exclude[id] = true
	}
	var auditExcluded []string
	summary := gt // the group entry is security relevant if any targeted member is
	for _, l := range leaves {
		if groupExtraCommands[norm.Name] && !supports(l.t.cap.Type, norm.Name) {
			continue
		}
		if exclude[l.t.cap.ID] {
			skip(l)
			auditExcluded = append(auditExcluded, l.t.cap.ID)
			if l.lv >= policy.LevelView {
				res.Excluded = append(res.Excluded, l.t.cap.ID)
			}
			continue
		}
		summary.cap.SecurityRelevant = summary.cap.SecurityRelevant || l.t.cap.SecurityRelevant
		p, result, err := ec.prepare(ctx, l.t, norm)
		switch {
		case err == nil:
			plans = append(plans, p)
		case errors.Is(err, ErrNotFound), errors.Is(err, ErrForbidden):
			skip(l)
		case errors.Is(err, ErrUnavailable):
			skip(l)
			unavailable = true
		default:
			// ErrConfirmationRequired (result ""): a UI prompt step, no action attempted, not audited.
			if result != "" {
				ec.record(ctx, l.t, norm, result, map[string]any{"group": gt.cap.ID})
				ec.record(ctx, summary, norm, result, map[string]any{"member": l.t.cap.ID})
			}
			return ExecResult{}, nil, err
		}
	}
	if len(plans) == 0 {
		err, result := ErrForbidden, ResultForbidden
		if unavailable {
			err, result = ErrUnavailable, ResultUnavailable
		}
		ec.record(ctx, summary, norm, result, groupAudit(auditSkip, auditExcluded))
		return res, nil, err
	}
	var (
		sent []string
		errs []error
	)
	for _, p := range plans {
		pend, err := ec.perform(ctx, p)
		if err != nil {
			auditSkip = append(auditSkip, p.t.cap.ID)
			res.Skipped = append(res.Skipped, p.t.cap.ID) // controllable, so visible
			errs = append(errs, err)
			continue
		}
		sent = append(sent, p.t.cap.ID)
		res.Pending = res.Pending || pend
	}
	result := ResultOK
	if len(sent) == 0 {
		result = ResultDispatchFailed
	}
	ec.record(ctx, summary, norm, result, groupAudit(auditSkip, auditExcluded))
	if len(sent) == 0 {
		res.Pending = false
		return res, nil, errors.Join(errs...)
	}
	return res, sent, nil
}

// groupAudit is the detail of a group command's summary entry.
func groupAudit(skipped, excluded []string) map[string]any {
	d := map[string]any{"skipped": skipped}
	if len(excluded) > 0 {
		d["excluded"] = excluded
	}
	return d
}

func supports(t CapType, command string) bool {
	for _, c := range Commands(t) {
		if c.Name == command {
			return true
		}
	}
	return false
}

var colorRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

const maxStringArg = 200

// validateCommand checks cmd against the offered specs and returns it with
// normalized arguments (numbers as float64, colors lower case). Every
// parameter is required; unknown arguments are rejected.
func validateCommand(specs []CommandSpec, cmd Command) (Command, error) {
	var spec *CommandSpec
	for i := range specs {
		if specs[i].Name == cmd.Name {
			spec = &specs[i]
			break
		}
	}
	if spec == nil {
		return Command{}, fmt.Errorf("%w: unknown command %q", ErrInvalidCommand, cmd.Name)
	}
	required := 0
	for _, p := range spec.Params {
		if !p.Optional {
			required++
		}
	}
	if len(cmd.Args) < required || len(cmd.Args) > len(spec.Params) {
		return Command{}, fmt.Errorf("%w: %s takes %d argument(s)", ErrInvalidCommand, cmd.Name, len(spec.Params))
	}
	for name := range cmd.Args {
		known := false
		for _, p := range spec.Params {
			known = known || p.Name == name
		}
		if !known {
			return Command{}, fmt.Errorf("%w: %s: unknown argument %q", ErrInvalidCommand, cmd.Name, name)
		}
	}
	out := Command{Name: cmd.Name}
	if len(spec.Params) > 0 {
		out.Args = make(map[string]any, len(spec.Params))
	}
	for _, p := range spec.Params {
		v, ok := cmd.Args[p.Name]
		if !ok && p.Optional {
			continue
		}
		if !ok {
			return Command{}, fmt.Errorf("%w: %s: missing %s", ErrInvalidCommand, cmd.Name, p.Name)
		}
		switch p.Kind {
		case ParamNumber:
			n, ok := toNumber(v)
			if !ok || (p.Min != nil && n < *p.Min) || (p.Max != nil && n > *p.Max) {
				return Command{}, fmt.Errorf("%w: %s: %s out of range", ErrInvalidCommand, cmd.Name, p.Name)
			}
			out.Args[p.Name] = n
		case ParamColor:
			s, ok := v.(string)
			if !ok || !colorRE.MatchString(s) {
				return Command{}, fmt.Errorf("%w: %s: %s must be #rrggbb", ErrInvalidCommand, cmd.Name, p.Name)
			}
			out.Args[p.Name] = strings.ToLower(s)
		case ParamString:
			s, ok := v.(string)
			if !ok || strings.TrimSpace(s) == "" || len(s) > maxStringArg {
				return Command{}, fmt.Errorf("%w: %s: %s must be a non-empty string", ErrInvalidCommand, cmd.Name, p.Name)
			}
			if len(p.Enum) > 0 && !slices.Contains(p.Enum, s) {
				return Command{}, fmt.Errorf("%w: %s: %s is not an accepted value", ErrInvalidCommand, cmd.Name, p.Name)
			}
			out.Args[p.Name] = s
		case ParamBool:
			b, ok := v.(bool)
			if !ok {
				return Command{}, fmt.Errorf("%w: %s: %s must be true or false", ErrInvalidCommand, cmd.Name, p.Name)
			}
			out.Args[p.Name] = b
		case ParamText:
			s, ok := v.(string)
			if !ok || !validText(s, p) {
				return Command{}, fmt.Errorf("%w: %s: %s is not an accepted text", ErrInvalidCommand, cmd.Name, p.Name)
			}
			out.Args[p.Name] = s
		default:
			return Command{}, fmt.Errorf("%w: %s: unsupported parameter kind", ErrInvalidCommand, cmd.Name)
		}
	}
	return out, nil
}

// validText checks a free text against the parameter's length bounds
// (counted in characters), a pattern that must match all of it, and that it
// holds no control characters (newline and tab excepted).
func validText(s string, p ParamSpec) bool {
	maxLen := p.MaxLen
	if maxLen <= 0 || maxLen > TextHardMax {
		maxLen = TextHardMax
	}
	n := utf8.RuneCountInString(s)
	if !utf8.ValidString(s) || n < p.MinLen || n > maxLen {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return false
		}
	}
	if p.Pattern != "" {
		re, err := regexp.Compile(`^(?:` + p.Pattern + `)$`)
		if err != nil || !re.MatchString(s) {
			return false
		}
	}
	return true
}

func toNumber(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case float32:
		f = float64(n)
	case int:
		f = float64(n)
	case int32:
		f = float64(n)
	case int64:
		f = float64(n)
	case uint:
		f = float64(n)
	case uint32:
		f = float64(n)
	case uint64:
		f = float64(n)
	case json.Number:
		var err error
		if f, err = n.Float64(); err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	return f, !math.IsNaN(f) && !math.IsInf(f, 0)
}

// desiredKeys maps a command to the reported key it sets, for commands
// whose argument is the new value. Plugins must report these keys for the
// desired state to be confirmed (contract with Task 8).
var desiredKeys = map[string]struct{ key, arg string }{
	"set_brightness":         {"brightness", "value"},
	"set_color_temp":         {"color_temp", "kelvin"},
	"set_color":              {"color", "rgb"},
	"set_position":           {"position", "value"},
	"set_mode":               {"mode", "mode"},
	"set_target_temperature": {"target_temperature", "value"},
	"set_percentage":         {"percentage", "value"},
	"set_value":              {"value", "value"},
	"select_option":          {"option", "option"},
	"set_volume":             {"volume", "value"},
	"mute":                   {"muted", "muted"},
	"select_source":          {"source", "source"},
	"shuffle":                {"shuffle", "shuffle"},
	"repeat":                 {"repeat", "mode"},
}

// ExpectedReported returns the reported keys a command leads to (as Execute
// sets them as desired state and the device confirms them), given the
// capability's current report (toggle depends on it); nil for commands
// without a predictable state (stop, press, next, open, …).
//
// Unlike the desired state, open and close of a cover count as reaching
// position 100 and 0 if the cover reports a position: a cover takes longer
// to move than the confirmation deadline, so they set no desired state, but
// their outcome is known. Without a reported position they are not
// predictable.
func ExpectedReported(cmd Command, reported json.RawMessage) map[string]any {
	switch cmd.Name {
	case "open", "close":
		var cur map[string]any
		if json.Unmarshal(reported, &cur) != nil {
			return nil
		}
		if _, ok := cur["position"]; !ok {
			return nil
		}
		if cmd.Name == "open" {
			return map[string]any{"position": float64(100)}
		}
		return map[string]any{"position": float64(0)}
	}
	raw := desiredFor(execTarget{state: CapState{Reported: reported}}, cmd)
	if raw == nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

// desiredFor returns the desired state a command leads to, or nil for
// commands without a predictable state (stop, press, next, open, …).
func desiredFor(t execTarget, cmd Command) json.RawMessage {
	if IsAnnounce(t.cap) {
		return nil // spoken or shown, nothing the device reports back
	}
	var d map[string]any
	switch cmd.Name {
	case "turn_on", "turn_off":
		d = map[string]any{"on": cmd.Name == "turn_on"}
	case "toggle":
		if t.state.Reported == nil {
			return nil
		}
		d = map[string]any{"on": !reportedOn(sql.NullString{String: string(t.state.Reported), Valid: true})}
	case "lock", "unlock":
		d = map[string]any{"locked": cmd.Name == "lock"}
	case "arm_home", "arm_away", "arm_night":
		d = map[string]any{"mode": "armed_" + strings.TrimPrefix(cmd.Name, "arm_")}
	case "disarm":
		d = map[string]any{"mode": "disarmed"}
	default:
		k, ok := desiredKeys[cmd.Name]
		if !ok {
			return nil
		}
		d = map[string]any{k.key: cmd.Args[k.arg]}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return nil
	}
	return b
}
