package automations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/helpers"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
)

// Notification levels.
const (
	LevelInfo     = "info"
	LevelWarning  = "warning"
	LevelCritical = "critical"
)

// Notification is a message of the notify action. The notification service
// resolves the recipients and delivers only to those with at least view
// right on all CapabilityIDs.
type Notification struct {
	Level, Title, Body, Key string
	CapabilityIDs           []string
	Recipients              Recipients
	// Channels restricts the channels outside the app (empty: all).
	Channels []string
}

// Recipients of a notification.
type Recipients struct {
	UserIDs, RoleIDs, GroupIDs []string
	AllUsers                   bool
	// Admins selects the enabled administrators (resolved on delivery, so
	// administrators added later are included).
	Admins bool
}

// Notifier delivers notifications; origin names the sender
// ("automation:<id>").
type Notifier interface {
	Send(ctx context.Context, n Notification, origin string) error
}

type noopNotifier struct{}

func (noopNotifier) Send(context.Context, Notification, string) error { return nil }

// Devices is what the engine uses of *devices.Registry. Every read and
// command made for a rule passes the rule owner as actor.
type Devices interface {
	Execute(ctx context.Context, a policy.Actor, capID string, cmd devices.Command, opt devices.ExecOptions) (devices.ExecResult, error)
	State(ctx context.Context, capID string) (devices.CapState, error)
	GetCapability(ctx context.Context, id string) (devices.Capability, error)
	GetDevice(ctx context.Context, id string) (devices.DeviceDetail, error)
	CapabilityLevel(ctx context.Context, a policy.Actor, capID string) (policy.Level, error)
	CapabilityDisabled(ctx context.Context, capID string) (bool, error)
	CapabilityBySource(ctx context.Context, pluginID, extCapID string) (string, error)
	LeafCapabilities(ctx context.Context, capID string) ([]string, error)
}

// Helpers is what the engine uses of *helpers.Service.
type Helpers interface {
	Mode(ctx context.Context, id string) (helpers.Mode, error)
	Timer(ctx context.Context, id string) (helpers.Timer, error)
	StartTimer(ctx context.Context, id string, seconds int) (helpers.Timer, error)
	PauseTimer(ctx context.Context, id string) (helpers.Timer, error)
	CancelTimer(ctx context.Context, id string) (helpers.Timer, error)
	FinishTimer(ctx context.Context, id string) (helpers.Timer, error)
}

// TriggerSource is an extension point for triggers not driven by the event
// bus (time, sun, interval). Arm starts watching trigger idx of rule a and
// calls fire for every occurrence; ok is false if the source does not
// handle n. stop ends the watch.
type TriggerSource interface {
	Arm(a Automation, idx int, n Node, fire func(TriggerInfo)) (stop func(), ok bool)
}

// NewTask is the task a task_create action adds; DueInDays nil is undated.
type NewTask struct {
	ListID, Title, Notes, AssigneeID string
	DueInDays                        *int
}

// Errors of TaskActions.CreateTask.
var (
	ErrTaskListMissing = errors.New("automations: the task list does not exist")
	ErrTaskNoRight     = errors.New("automations: the rule's owner lacks edit on the task list")
)

// TaskActions carries out the task_create action (internal/tasks).
type TaskActions interface {
	// CreateTask adds t as owner and returns the new task's ID; dry only
	// checks. The owner needs edit on the list (else ErrTaskNoRight); a
	// missing list is ErrTaskListMissing.
	CreateTask(ctx context.Context, owner policy.Actor, t NewTask, dry bool) (string, error)
}

// Errors of CalendarConditions.CalendarActive.
var (
	ErrCalendarMissing = errors.New("automations: the calendar does not exist")
	ErrCalendarNoRight = errors.New("automations: the rule's owner lacks view on the calendar")
)

// CalendarConditions decides the calendar_active condition
// (internal/calendar).
type CalendarConditions interface {
	// CalendarActive reports whether an occurrence of the calendars calIDs
	// (empty: all the owner can view) whose title contains match
	// (case-insensitive; "" matches all) runs at now. A private event
	// matches only an empty match unless the owner has edit on its
	// calendar. The owner needs view on every listed calendar (else
	// ErrCalendarNoRight); a missing one is ErrCalendarMissing.
	CalendarActive(ctx context.Context, owner policy.Actor, calIDs []string, match string, now time.Time) (bool, error)
}

// EngineDeps wires the engine. Store, Devices, Bus, Helpers and Users are
// required; Notifier defaults to a no-op, Clock to the wall clock and
// Location (time windows, weekdays) to time.Local.
type EngineDeps struct {
	Store    *Service
	Devices  Devices
	Bus      *events.Bus
	Helpers  Helpers
	Users    policy.UserLookup
	Notifier Notifier
	Clock    Clock
	Location *time.Location
	// Geo, if set, gives the home's coordinates and time zone (see
	// SettingsGeo); it is read whenever needed, so changes apply after
	// Engine.Reschedule. Without it Location is the zone and sun triggers
	// and conditions cannot be decided.
	Geo            func() Geo
	TriggerSources []TriggerSource
	// Tasks, if set, carries out task_create actions (without it they
	// fail as unsupported).
	Tasks TaskActions
	// Calendar, if set, decides calendar_active conditions (without it
	// they are undetermined as unsupported).
	Calendar CalendarConditions
	// WaterSensors, if set, lists the water sensor capabilities; it feeds
	// the automation_sensor_uncovered health problem.
	WaterSensors func(ctx context.Context) []string
	// Audit, if set, records the rules an automation action switched.
	Audit Auditor
	// MQTT, if set, carries out mqtt_publish actions (without it they fail
	// as unsupported).
	MQTT MQTTPublisher
	// TopicGuard, if set, refuses topics rules may not publish to.
	TopicGuard TopicGuard
	// Locale, if set, gives the instance's language ("de" or "en") for the
	// values that message placeholders insert; default de.
	Locale func(ctx context.Context) string
}

// Engine runs the enabled rules that are not paused: for event rules it
// follows the event bus, matches triggers, queues runs per rule according
// to its run mode and executes them as the rule's owner, writing a trace
// per run; state rules keep their target in line with their condition (see
// stateRT). Commands of people lock rule commands (manual override), and
// rules commanding a capability back and forth are paused (flapping).
type Engine struct {
	deps EngineDeps

	// reloadMu serializes reloads from reading the stored rule to
	// installing or removing it, so a stale read cannot overwrite a newer
	// change (a disable racing with an update).
	reloadMu sync.Mutex

	sched *scheduler // time, sun and interval triggers

	mu     sync.Mutex
	rules  map[string]*ruleRT
	byCap  map[string][]*ruleRT // capability ID -> rules with a trigger on it
	health []*ruleRT            // rules with a health trigger
	// states are the loaded state rules; stateByCap indexes them by the
	// capabilities their condition reads.
	states     map[string]*stateRT
	stateByCap map[string][]*stateRT
	last       map[string]devices.CapState
	// since tracks, for the capabilities and keys read by "for at least"
	// state conditions, the value and when it last changed (see
	// valueSince); watchSince lists them.
	since      map[string]map[string]*sinceEntry
	watchSince map[string]map[string]bool
	started    bool
	closed     bool
	baseCtx    context.Context
	cancel     context.CancelFunc
	sub        *events.Subscription
	done       chan struct{}
	runs       sync.WaitGroup

	flap *flapDetector
	// storeFail is the last failure to record a manual command (nil: the
	// last one was recorded); untilModes caches the mode IDs named by
	// until_mode settings (nil: reload on next use; reset on every reload).
	storeFail  atomic.Pointer[storeFailure]
	untilModes atomic.Pointer[[]string]

	// onEvent, if set before Start, is called after each bus event was
	// handled (tests).
	onEvent func(events.Event)
	// afterDeliver, if set before Start, is called after an event was
	// handed to waiting runs, before triggers are matched (tests).
	afterDeliver func(events.Event)

	processed   atomic.Uint64
	busDropped  atomic.Uint64
	runsStarted atomic.Uint64
	runsDropped atomic.Uint64

	// drop tracks bus drops for the health problem (see droppedProblem).
	dropMu    sync.Mutex
	dropTotal uint64
	dropSince time.Time // first drop of the current run of drops
	dropLast  time.Time // last increase seen

	// owners and views cache owner accounts and view decisions for the
	// event loop (see owners.go); bg tracks the background work they and
	// the loop start (refills, refusal traces).
	owners  ownerCache
	viewMu  sync.Mutex
	views   map[string]viewEntry
	viewGen uint64
	bg      sync.WaitGroup

	// refusedAt throttles the traces of refused platform health
	// occurrences per rule and trigger (see refuseHealth).
	refusedMu sync.Mutex
	refusedAt map[string]time.Time

	// switches are the recent switches of rules by automation actions, per
	// switched rule (see allowSwitch).
	switchMu    sync.Mutex
	switches    map[string][]time.Time
	switchLocks map[string]*sync.Mutex
}

// Stats are the engine's counters. BusDropped counts bus events the engine
// lost because its buffer was full: event triggers cannot be replayed, so
// these occurrences are gone (reported as a health problem).
type Stats struct {
	EventsProcessed uint64 `json:"events_processed"`
	BusDropped      uint64 `json:"bus_dropped"`
	RunsStarted     uint64 `json:"runs_started"`
	RunsDropped     uint64 `json:"runs_dropped"`
}

// busBuffer is the engine's own buffer on the event bus.
const busBuffer = 1024

// NewEngine creates an engine; nothing runs until Start.
func NewEngine(deps EngineDeps) *Engine {
	if deps.Notifier == nil {
		deps.Notifier = noopNotifier{}
	}
	if deps.Clock == nil {
		deps.Clock = realClock{}
	}
	if deps.Location == nil {
		deps.Location = time.Local
	}
	e := &Engine{deps: deps, rules: map[string]*ruleRT{}, byCap: map[string][]*ruleRT{},
		states: map[string]*stateRT{}, stateByCap: map[string][]*stateRT{},
		last: map[string]devices.CapState{}, since: map[string]map[string]*sinceEntry{},
		watchSince: map[string]map[string]bool{}, flap: newFlapDetector()}
	e.sched = newScheduler(deps.Clock, e.geo, e.recordSkippedTrigger)
	// The built-in scheduler comes last: a source given in deps wins.
	e.deps.TriggerSources = append(slices.Clone(deps.TriggerSources), e.sched)
	return e
}

// recordSkippedTrigger writes the trace of a sun trigger occurrence that
// cannot happen (no location, polar day or night).
func (e *Engine) recordSkippedTrigger(a Automation, idx int, n Node, reason string, at time.Time) {
	info := TriggerInfo{Type: n.Type, Index: idx, ID: n.ID, Event: n.Event, At: at}
	steps := []Step{{Path: fmt.Sprintf("triggers[%d]", idx), Type: n.Type, Result: ResultSkipped, Reason: reason, At: at}}
	e.record(Trace{AutomationID: a.ID, StartedAt: at, FinishedAt: &at, Trigger: mustJSON(info),
		Steps: mustJSON(steps), Result: ResultSkipped, Error: reason})
}

// Start subscribes to the bus, loads the enabled rules that are not paused
// and starts following events. ctx bounds the engine's lifetime (as does
// Close). Manual commands are recorded by RecordManualCommand, registered
// with the registry, independently of Start.
func (e *Engine) Start(ctx context.Context) error {
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return errors.New("automations: engine already started")
	}
	e.started = true
	e.baseCtx, e.cancel = context.WithCancel(context.WithoutCancel(ctx))
	// Subscribe before loading, so no change between the snapshot of the
	// states and the first event is lost.
	e.sub = e.deps.Bus.SubscribeWithStats(busBuffer, events.KindState, events.KindDeviceEvent, events.KindHealth, events.KindPolicyChanged, events.KindDeviceChanged)
	e.done = make(chan struct{})
	e.mu.Unlock()
	go e.loop()
	list, err := e.deps.Store.List(ctx)
	if err != nil {
		e.Close()
		return err
	}
	n := 0
	for _, a := range list {
		if !a.Enabled || a.PausedReason != "" {
			continue
		}
		if err := e.installAny(ctx, a); err != nil {
			slog.Error("automations: rule not loaded", "automation", a.ID, "err", err)
			continue
		}
		n++
	}
	slog.Info("automation engine started", "rules", n)
	return nil
}

// Close stops following events, cancels running runs (they record their
// trace as cancelled) and waits for them.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed || !e.started {
		e.closed = true
		e.mu.Unlock()
		return
	}
	e.closed = true
	rules, states := e.rules, e.states
	e.rules, e.byCap, e.health = map[string]*ruleRT{}, map[string][]*ruleRT{}, nil
	e.states, e.stateByCap = map[string]*stateRT{}, map[string][]*stateRT{}
	sub, done, cancel := e.sub, e.done, e.cancel
	e.mu.Unlock()
	for _, rt := range rules {
		rt.close()
	}
	for _, s := range states {
		s.close()
	}
	sub.Cancel()
	cancel()
	<-done
	e.runs.Wait()
	e.bg.Wait()
}

// Stats returns the counters.
func (e *Engine) Stats() Stats {
	e.mu.Lock()
	sub := e.sub
	e.mu.Unlock()
	var dropped uint64
	if sub != nil {
		dropped = sub.Dropped()
	}
	return Stats{EventsProcessed: e.processed.Load(), BusDropped: dropped,
		RunsStarted: e.runsStarted.Load(), RunsDropped: e.runsDropped.Load()}
}

// DroppedRuns returns how many trigger occurrences of the rule were dropped
// (run mode single, full queue) since it was loaded.
func (e *Engine) DroppedRuns(id string) uint64 {
	e.mu.Lock()
	rt := e.rules[id]
	e.mu.Unlock()
	if rt == nil {
		return 0
	}
	return rt.dropped.Load()
}

// LockedRules returns the IDs of the loaded state rules a manual override
// currently holds off (they wait for its end or its mode to change).
func (e *Engine) LockedRules() map[string]bool {
	e.mu.Lock()
	states := make([]*stateRT, 0, len(e.states))
	for _, s := range e.states {
		states = append(states, s)
	}
	e.mu.Unlock()
	out := map[string]bool{}
	for _, s := range states {
		s.mu.Lock()
		if s.lockCap != "" || s.lockTimer != nil {
			out[s.a.ID] = true
		}
		s.mu.Unlock()
	}
	return out
}

// Reload applies the stored state of rule id: a deleted, disabled or paused
// rule stops (its runs are cancelled), a changed one is reloaded. Call it after
// every change of a rule. A rule whose revision did not change keeps
// running untouched: every Update and every merge rewrite bumps the
// revision; SetEnabled does not, but switches between removed and
// installed. Reloads are serialized.
func (e *Engine) Reload(ctx context.Context, id string) error {
	e.untilModes.Store(nil)
	e.reloadMu.Lock()
	defer e.reloadMu.Unlock()
	return e.reloadLocked(ctx, id)
}

func (e *Engine) reloadLocked(ctx context.Context, id string) error {
	a, err := e.deps.Store.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		e.remove(id)
		return nil
	}
	if err != nil {
		return err
	}
	if !a.Enabled || a.PausedReason != "" {
		e.remove(id)
		return nil
	}
	e.mu.Lock()
	if !e.started || e.closed {
		e.mu.Unlock()
		return nil
	}
	var old *Automation
	if rt := e.rules[id]; rt != nil {
		old = &rt.a
	} else if s := e.states[id]; s != nil {
		old = &s.a
	}
	e.mu.Unlock()
	if old != nil && old.Kind == a.Kind && old.Revision == a.Revision && old.OwnerUserID == a.OwnerUserID {
		return nil
	}
	return e.installAny(ctx, a)
}

// installAny installs an event or a state rule.
func (e *Engine) installAny(ctx context.Context, a Automation) error {
	if a.Kind == KindState {
		return e.installState(ctx, a)
	}
	return e.install(ctx, a)
}

// ReloadAll reloads every rule (after a device merge rewrote references).
func (e *Engine) ReloadAll(ctx context.Context) {
	e.untilModes.Store(nil)
	e.reloadMu.Lock()
	defer e.reloadMu.Unlock()
	list, err := e.deps.Store.List(ctx)
	if err != nil {
		slog.Error("automations: reload rules", "err", err)
		return
	}
	seen := map[string]bool{}
	for _, a := range list {
		seen[a.ID] = true
		if err := e.reloadLocked(ctx, a.ID); err != nil {
			slog.Error("automations: reload rule", "automation", a.ID, "err", err)
		}
	}
	e.mu.Lock()
	var gone []string
	for id := range e.rules {
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	for id := range e.states {
		if !seen[id] {
			gone = append(gone, id)
		}
	}
	e.mu.Unlock()
	for _, id := range gone {
		e.remove(id)
	}
}

// install compiles a and replaces the running copy of the rule.
func (e *Engine) install(ctx context.Context, a Automation) error {
	rt, err := e.compile(ctx, a)
	if err != nil {
		e.remove(a.ID)
		return err
	}
	e.mu.Lock()
	if !e.started || e.closed {
		e.mu.Unlock()
		return nil
	}
	old, oldState := e.rules[a.ID], e.states[a.ID]
	e.rules[a.ID] = rt
	delete(e.states, a.ID)
	e.reindexLocked()
	e.mu.Unlock()
	if old != nil {
		old.close()
	}
	if oldState != nil {
		oldState.close()
	}
	// Snapshot the states the triggers compare against. The rule is
	// indexed first, so an event arriving meanwhile records its state
	// itself; the snapshot only fills in what no event did (a snapshot
	// read before the event cannot become a stale previous state).
	caps := map[string]bool{}
	for _, t := range rt.triggers {
		if t.capID != "" && t.needsPrev() {
			caps[t.capID] = true
		}
	}
	for id := range rt.sinceKeys {
		caps[id] = true
	}
	for id := range caps {
		st, err := e.deps.Devices.State(ctx, id)
		if err != nil {
			continue
		}
		e.mu.Lock()
		if _, ok := e.last[id]; !ok && len(e.byCap[id]) > 0 {
			e.last[id] = st
		}
		e.snapshotSinceLocked(id, st, e.deps.Clock.Now())
		e.mu.Unlock()
	}
	// Platform health is decided on the event loop from the owner cache:
	// fill it now, so the first occurrence is not refused as a miss.
	if rt.platform {
		_, _ = e.ownerLookup(ctx, a.OwnerUserID)
	}
	rt.armSources()
	return nil
}

func (e *Engine) remove(id string) {
	e.mu.Lock()
	old, oldState := e.rules[id], e.states[id]
	delete(e.rules, id)
	delete(e.states, id)
	e.reindexLocked()
	e.mu.Unlock()
	if old != nil {
		old.close()
	}
	if oldState != nil {
		oldState.close()
	}
}

// reindexLocked rebuilds byCap, health and the state rule indexes and
// forgets states no trigger compares against any more.
func (e *Engine) reindexLocked() {
	e.byCap, e.health = map[string][]*ruleRT{}, nil
	e.stateByCap = map[string][]*stateRT{}
	for _, s := range e.states {
		for id := range s.condCaps {
			e.stateByCap[id] = append(e.stateByCap[id], s)
		}
	}
	for _, rt := range e.rules {
		seen := map[string]bool{}
		hasHealth := false
		for _, t := range rt.triggers {
			if t.node.Type == "health" {
				hasHealth = true
			}
			if t.capID != "" && !seen[t.capID] {
				seen[t.capID] = true
				e.byCap[t.capID] = append(e.byCap[t.capID], rt)
			}
		}
		if hasHealth {
			e.health = append(e.health, rt)
		}
	}
	for id := range e.last {
		if _, ok := e.byCap[id]; !ok {
			delete(e.last, id)
		}
	}
	e.watchSince = map[string]map[string]bool{}
	watch := func(sinceKeys map[string]map[string]bool) {
		for id, keys := range sinceKeys {
			if e.watchSince[id] == nil {
				e.watchSince[id] = map[string]bool{}
			}
			for k := range keys {
				e.watchSince[id][k] = true
			}
		}
	}
	for _, rt := range e.rules {
		watch(rt.sinceKeys)
	}
	for _, s := range e.states {
		watch(s.sinceKeys)
	}
	for id, entries := range e.since {
		for k := range entries {
			if !e.watchSince[id][k] {
				delete(entries, k)
			}
		}
		if len(entries) == 0 {
			delete(e.since, id)
		}
	}
}

// compile parses the definition and resolves mode and presence triggers to
// their capabilities.
func (e *Engine) compile(ctx context.Context, a Automation) (*ruleRT, error) {
	var def EventDefinition
	if err := json.Unmarshal(a.Definition, &def); err != nil {
		return nil, fmt.Errorf("automations: rule %s: definition unreadable: %w", a.ID, err)
	}
	rt := &ruleRT{e: e, a: a, def: def, forTimers: map[int]*forTimer{}, waitCaps: map[string]bool{},
		sinceKeys: map[string]map[string]bool{}}
	e.collectWaits(ctx, rt, def.Actions)
	for i := range def.Conditions {
		rt.collectSince(&def.Conditions[i])
	}
	rt.collectSinceActions(def.Actions)
	for i, n := range def.Triggers {
		t := compiledTrigger{idx: i, node: n}
		switch n.Type {
		case "state", "event", "availability":
			t.capID = n.CapabilityID
		case "mode":
			id, err := e.modeCapability(ctx, n.ModeID)
			if err != nil {
				slog.Warn("automations: mode trigger without capability", "automation", a.ID, "mode", n.ModeID, "err", err)
				continue
			}
			t.capID = id
		case "timer_finished":
			id, err := e.timerEventCapability(ctx, n.TimerID)
			if err != nil {
				slog.Warn("automations: timer trigger without capability", "automation", a.ID, "timer", n.TimerID, "err", err)
				continue
			}
			t.capID = id
		case "presence":
			id, err := e.presenceCapability(ctx, n.PersonID)
			if err != nil {
				slog.Warn("automations: presence trigger without capability", "automation", a.ID, "person", n.PersonID, "err", err)
				continue
			}
			t.capID = id
		case "health":
			rt.platform = rt.platform || platformHealth(n)
		default:
			// time, sun, interval: armed by a TriggerSource, if any.
			rt.external = append(rt.external, t)
			continue
		}
		rt.triggers = append(rt.triggers, t)
	}
	return rt, nil
}

func (e *Engine) modeCapability(ctx context.Context, modeID string) (string, error) {
	return e.deps.Devices.CapabilityBySource(ctx, devices.HelpersPluginID, helpers.ExternalID(modeID))
}

// timerCapability is the state capability of timer id, timerEventCapability
// its event capability (the one that emits "finished").
func (e *Engine) timerCapability(ctx context.Context, id string) (string, error) {
	return e.deps.Devices.CapabilityBySource(ctx, devices.HelpersPluginID, helpers.TimerExternalID(id))
}

func (e *Engine) timerEventCapability(ctx context.Context, id string) (string, error) {
	return e.deps.Devices.CapabilityBySource(ctx, devices.HelpersPluginID, helpers.TimerEventExternalID(id))
}

func (e *Engine) presenceCapability(ctx context.Context, personID string) (string, error) {
	return e.deps.Devices.CapabilityBySource(ctx, devices.HelpersPluginID, helpers.PresenceExternalID(personID))
}

// collectWaits records what the rule's wait actions wait for, so only
// those events are buffered for its runs.
func (e *Engine) collectWaits(ctx context.Context, rt *ruleRT, list []Node) {
	for i := range list {
		n := &list[i]
		if n.Type == "wait" && n.Until != nil {
			rt.needsInbox = true
			u := n.Until
			switch {
			case conditionTypes[u.Type]:
				e.conditionCaps(ctx, u, rt.waitCaps)
			case u.Type == "health":
				rt.waitHealth = true
				rt.platform = rt.platform || platformHealth(*u)
			case u.CapabilityID != "":
				rt.waitCaps[u.CapabilityID] = true
			}
		}
		e.collectWaits(ctx, rt, n.Then)
		e.collectWaits(ctx, rt, n.Else)
		e.collectWaits(ctx, rt, n.Default)
		for _, o := range n.Options {
			e.collectWaits(ctx, rt, o.Actions)
		}
	}
}

// loop follows the bus until the engine is closed.
func (e *Engine) loop() {
	defer close(e.done)
	for {
		select {
		case <-e.baseCtx.Done():
			return
		case ev, ok := <-e.sub.C:
			if !ok {
				return
			}
			e.handle(e.baseCtx, ev)
			if d := e.sub.Dropped(); d != e.busDropped.Load() {
				slog.Warn("automations: bus events dropped; event triggers cannot be replayed", "total", d)
				e.busDropped.Store(d)
				// A lost policy change may have changed any account or right.
				e.clearOwners()
			}
			e.processed.Add(1)
			if e.onEvent != nil {
				e.onEvent(ev)
			}
		}
	}
}

func (e *Engine) handle(ctx context.Context, ev events.Event) {
	// The "value since" record follows the state first, so a waiting run
	// that re-checks on this event sees it (and arms its re-check timer).
	if p, ok := ev.Payload.(devices.StateEvent); ok {
		e.mu.Lock()
		e.observeSinceLocked(p.CapabilityID, p.State, e.deps.Clock.Now())
		e.mu.Unlock()
	}
	// Runs existing before this event get it next; a run the event
	// starts below must not see its own trigger in a wait.
	e.deliver(ev)
	if e.afterDeliver != nil {
		e.afterDeliver(ev)
	}
	at := ev.At
	if at.IsZero() {
		at = e.deps.Clock.Now()
	}
	switch p := ev.Payload.(type) {
	case devices.StateEvent:
		e.mu.Lock()
		rts := append([]*ruleRT(nil), e.byCap[p.CapabilityID]...)
		prev, known := e.last[p.CapabilityID]
		if p.Resync {
			known = false // a re-announcement (device re-enabled) is no change: re-baseline only
		}
		if len(rts) > 0 {
			e.last[p.CapabilityID] = p.State
		}
		states := append([]*stateRT(nil), e.stateByCap[p.CapabilityID]...)
		all := make([]*stateRT, 0, len(e.states))
		for _, s := range e.states {
			all = append(all, s)
		}
		e.mu.Unlock()
		for _, rt := range rts {
			rt.onState(ctx, p, prev, known, at)
		}
		for _, s := range states {
			s.poke()
		}
		// Rules waiting for a target to be reported or for the mode that
		// ends their manual override.
		for _, s := range all {
			s.pokeIfWaitingOn(p.CapabilityID)
		}
	case devices.DeviceEvent:
		e.mu.Lock()
		rts := append([]*ruleRT(nil), e.byCap[p.CapabilityID]...)
		e.mu.Unlock()
		for _, rt := range rts {
			rt.onDeviceEvent(p, at)
		}
	case string:
		// A policy change or a device change (e.g. disabled or enabled):
		// cached view decisions are stale; a role change
		// may concern any account.
		e.clearViews()
		if strings.HasPrefix(p, "role:") {
			e.clearOwners()
		}
		// An account changed ("user:<id>"): state rules it owns evaluate
		// again, so one whose owner is valid again converges.
		if id, ok := strings.CutPrefix(p, "user:"); ok {
			e.invalidateOwner(id)
			e.mu.Lock()
			var owned []*stateRT
			for _, s := range e.states {
				if s.a.OwnerUserID == id {
					owned = append(owned, s)
				}
			}
			e.mu.Unlock()
			for _, s := range owned {
				s.poke()
			}
		}
	default:
		if h, ok := healthOf(p); ok {
			e.mu.Lock()
			rts := append([]*ruleRT(nil), e.health...)
			e.mu.Unlock()
			for _, rt := range rts {
				rt.onHealth(h, at)
			}
		} else if h, ok := healthResolvedOf(p); ok {
			e.mu.Lock()
			rts := append([]*ruleRT(nil), e.health...)
			e.mu.Unlock()
			for _, rt := range rts {
				rt.onHealthResolved(h)
			}
		}
	}
}

// deliver hands the event to the runs waiting in a wait action (and to
// those that may wait later: events during a run are buffered).
func (e *Engine) deliver(ev events.Event) {
	e.mu.Lock()
	var rts []*ruleRT
	for _, rt := range e.rules {
		if rt.needsInbox {
			rts = append(rts, rt)
		}
	}
	e.mu.Unlock()
	for _, rt := range rts {
		rt.deliver(ev)
	}
}

// ownerActor resolves the owner afresh for a run: a missing or disabled
// owner refuses the run (reason owner_missing / owner_disabled); a failed
// lookup refuses it with reason error.
func (e *Engine) ownerActor(ctx context.Context, a Automation) (policy.Actor, string, error) {
	sub, err := e.deps.Users.GetSubject(ctx, a.OwnerUserID)
	if errors.Is(err, identity.ErrNotFound) {
		return policy.Actor{}, ReasonOwnerMissing, err
	}
	if err != nil {
		return policy.Actor{}, ReasonError, err
	}
	if sub.Disabled {
		return policy.Actor{}, ReasonOwnerDisabled, errors.New("the owner is disabled")
	}
	return policy.Actor{Kind: policy.ActorUser, UserID: a.OwnerUserID, Subject: sub}, "", nil
}

// DryRun evaluates rule id against the current states with the simulated
// trigger (nil: the rule's first trigger) and returns the trace of what
// would happen. It never sends a command or a notification and stores
// nothing.
func (e *Engine) DryRun(ctx context.Context, id string, trig *TriggerInfo) (Trace, error) {
	a, err := e.deps.Store.Get(ctx, id)
	if err != nil {
		return Trace{}, err
	}
	return e.DryRunRule(ctx, a, trig)
}

// DryRunRule is DryRun for a rule that need not be stored (an editor's
// unsaved copy).
func (e *Engine) DryRunRule(ctx context.Context, a Automation, trig *TriggerInfo) (Trace, error) {
	if a.Kind != KindEvent {
		return Trace{}, fail(CodeInvalidValue, "kind", "dry runs are available for event rules")
	}
	var def EventDefinition
	if err := json.Unmarshal(a.Definition, &def); err != nil {
		return Trace{}, fail(CodeInvalidValue, "definition", "definition is not valid for kind %s", a.Kind)
	}
	var info TriggerInfo
	if trig != nil {
		info = *trig
		// A simulated trigger may name the trigger by its ID (then the
		// index follows) or by its index (then the ID follows).
		if info.ID != "" {
			found := false
			for i, n := range def.Triggers {
				if n.ID == info.ID {
					info.Index, found = i, true
					break
				}
			}
			if !found {
				return Trace{}, fail(CodeUnknownRef, "trigger.id", "no trigger of the rule has the id %q", info.ID)
			}
		} else if info.Index >= 0 && info.Index < len(def.Triggers) {
			info.ID = def.Triggers[info.Index].ID
		}
	} else if len(def.Triggers) > 0 {
		n := def.Triggers[0]
		info = TriggerInfo{Type: n.Type, ID: n.ID, CapabilityID: n.CapabilityID, To: n.To, Kind: n.Kind}
		if len(n.Events) > 0 {
			info.Event = n.Events[0]
		}
	}
	info.Simulated = true
	if info.At.IsZero() {
		info.At = e.deps.Clock.Now()
	}
	return e.runRule(ctx, a, def, info, nil, true), nil
}
