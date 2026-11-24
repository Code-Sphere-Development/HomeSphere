package calendar

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// Automation node types of the calendars (spec §10).
const (
	triggerCalendarEvent = "calendar_event"
	edgeStart            = "start"
	edgeEnd              = "end"
)

const (
	// CatchUp is how far back a fire time still fires when it was missed
	// (restart, re-arm, a late timer); older ones never fire.
	CatchUp = 5 * time.Minute
	// triggerHorizon is how far ahead fire times are planned; the plan is
	// redone at least every maxTriggerSleep, so the horizon moves along.
	triggerHorizon = 25 * time.Hour
	// maxTriggerSleep bounds one wait: the plan is recomputed at least
	// hourly (and on calendars_changed and every arm).
	maxTriggerSleep = time.Hour
	// triggerRetry is the wait after a failed check.
	triggerRetry = time.Minute
	// automationBuffer is the bus buffer of Automations.Run; a lost
	// calendars_changed only delays the recheck (it is caught up).
	automationBuffer = 64
)

// Automations connects the calendars to the automation engine (spec §10):
// it is the TriggerSource of calendar_event, decides calendar_active
// (automations.CalendarConditions) and answers the calendar checks of rule
// validation (automations.CalendarChecker). Rules run as their owner: the
// owner needs view on an occurrence's calendar for it to count; a private
// occurrence counts for a filter with match only if the owner has edit,
// and its title and location are left out of the trigger variables
// otherwise.
//
// The plan is read from calendar_occurrences unmasked and the owner's
// rights are applied here, at the time of the check that fires: the masked
// API view (Store.Occurrences) cannot tell a public event from a private
// one the owner may read.
type Automations struct {
	st    *Store
	users policy.UserLookup
	bus   *events.Bus
	clock automations.Clock
	loc   func() *time.Location

	// wake makes Run recheck now (a trigger was armed).
	wake chan struct{}

	mu      sync.Mutex
	watches map[*calendarWatch]struct{}
}

// calendarWatch is one armed calendar trigger of a rule.
type calendarWatch struct {
	ruleID, owner string
	idx           int
	n             automations.Node
	fire          func(automations.TriggerInfo)
}

// NewAutomations creates the bridge. loc returns the platform time zone
// (nil or a nil result: UTC) for the trigger variables; clock nil is the
// wall clock; with a bus, Run replans on calendars_changed.
func NewAutomations(st *Store, users policy.UserLookup, bus *events.Bus, clock automations.Clock, loc func() *time.Location) *Automations {
	if clock == nil {
		clock = wallClock{}
	}
	if loc == nil {
		loc = func() *time.Location { return time.UTC }
	}
	return &Automations{st: st, users: users, bus: bus, clock: clock, loc: loc,
		wake: make(chan struct{}, 1), watches: map[*calendarWatch]struct{}{}}
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }
func (wallClock) AfterFunc(d time.Duration, f func()) automations.Timer {
	return time.AfterFunc(d, f)
}

func (a *Automations) location() *time.Location {
	if l := a.loc(); l != nil {
		return l
	}
	return time.UTC
}

// Arm implements automations.TriggerSource for calendar_event. A new watch
// makes Run recheck at once, so a fire time of the last CatchUp minutes
// that has not fired yet still fires (rule saved or engine restarted).
func (a *Automations) Arm(r automations.Automation, idx int, n automations.Node, fire func(automations.TriggerInfo)) (func(), bool) {
	if n.Type != triggerCalendarEvent {
		return nil, false
	}
	w := &calendarWatch{ruleID: r.ID, owner: r.OwnerUserID, idx: idx, n: n, fire: fire}
	a.mu.Lock()
	a.watches[w] = struct{}{}
	a.mu.Unlock()
	select {
	case a.wake <- struct{}{}:
	default:
	}
	return func() {
		a.mu.Lock()
		delete(a.watches, w)
		a.mu.Unlock()
	}, true
}

// Run fires the calendar triggers until ctx ends. The plan is rechecked at
// the next fire time, at least hourly, on every arm and on
// calendars_changed (sync, edits, access changes).
func (a *Automations) Run(ctx context.Context) {
	var bus <-chan events.Event
	if a.bus != nil {
		ch, cancel := a.bus.Subscribe(automationBuffer, events.KindCalendarsChanged)
		defer cancel()
		bus = ch
	}
	timerWake := make(chan struct{}, 1)
	var timer automations.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for recheck := true; ; {
		if recheck {
			recheck = false
			d := triggerRetry
			if next, err := a.checkDue(ctx); err != nil {
				if ctx.Err() != nil {
					return
				}
				slog.Error("calendar: automation triggers", "err", err)
			} else {
				d = min(max(next.Sub(a.clock.Now()), 0), maxTriggerSleep)
			}
			if timer != nil {
				timer.Stop()
			}
			timer = a.clock.AfterFunc(d, func() {
				select {
				case timerWake <- struct{}{}:
				default:
				}
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-timerWake:
			recheck = true
		case <-a.wake:
			recheck = true
		case <-bus:
			recheck = true
		}
	}
}

// triggerOcc is an occurrence as the triggers see it: unmasked, with the
// private flag and its calendar's name.
type triggerOcc struct {
	CalendarID, CalendarName, Key string
	Start, End                    time.Time
	AllDay, Private               bool
	Title, Location               string
}

// edgeAt is the occurrence's start or end.
func (o triggerOcc) edgeAt(edge string) time.Time {
	if edge == edgeEnd {
		return o.End
	}
	return o.Start
}

// rights holds the inputs of the level decisions of one check: the access
// entries of every calendar and the subjects of the owners.
type rights struct {
	a        *Automations
	cals     map[string]bool
	access   map[string][]AccessEntry
	subjects map[string]policy.Subject
}

func (a *Automations) loadRights(ctx context.Context) (*rights, error) {
	cals, err := a.st.ListCalendars(ctx, "")
	if err != nil {
		return nil, err
	}
	access, err := loadAccess(ctx, a.st.db, "")
	if err != nil {
		return nil, err
	}
	r := &rights{a: a, cals: make(map[string]bool, len(cals)), access: access, subjects: map[string]policy.Subject{}}
	for _, c := range cals {
		r.cals[c.ID] = true
	}
	return r, nil
}

// level is the owner's level on a calendar (none for a missing calendar
// or owner).
func (r *rights) level(ctx context.Context, owner, calID string) (Level, error) {
	if !r.cals[calID] {
		return LevelNone, nil
	}
	sub, ok := r.subjects[owner]
	if !ok {
		var err error
		if sub, err = r.a.subject(ctx, owner); err != nil {
			return LevelNone, err
		}
		r.subjects[owner] = sub
	}
	return Decide(r.access[calID], sub), nil
}

// subject is the current subject of a rule owner; a missing owner is a
// disabled one.
func (a *Automations) subject(ctx context.Context, userID string) (policy.Subject, error) {
	sub, err := a.users.GetSubject(ctx, userID)
	if errors.Is(err, identity.ErrNotFound) {
		return policy.Subject{UserID: userID, Disabled: true}, nil
	}
	return sub, err
}

// matches reports whether occurrence o counts for a filter (calendar ids,
// match) of an owner with level lvl on its calendar; masked is whether the
// owner may not read its title (private, below edit).
func matches(o triggerOcc, lvl Level, calIDs []string, match string) (ok, masked bool) {
	if len(calIDs) > 0 && !slices.Contains(calIDs, o.CalendarID) {
		return false, false
	}
	if !lvl.AtLeast(LevelView) {
		return false, false
	}
	masked = o.Private && !lvl.AtLeast(LevelEdit)
	if match == "" {
		return true, masked
	}
	if masked {
		// Firing or not would tell the owner whether the hidden title
		// contains match.
		return false, masked
	}
	return strings.Contains(strings.ToLower(o.Title), strings.ToLower(match)), masked
}

// planned is one fire time of a watch.
type planned struct {
	w      *calendarWatch
	o      triggerOcc
	at     time.Time
	masked bool
}

// checkDue fires the calendar triggers whose fire time (edge + offset)
// lies in [now-CatchUp, now] and that have not fired yet (trigger log),
// after checking the owner's rights, and returns the next fire time within
// the horizon (now+maxTriggerSleep without one).
func (a *Automations) checkDue(ctx context.Context) (time.Time, error) {
	now := a.clock.Now()
	next := now.Add(maxTriggerSleep)
	a.mu.Lock()
	ws := make([]*calendarWatch, 0, len(a.watches))
	for w := range a.watches {
		ws = append(ws, w)
	}
	a.mu.Unlock()
	if len(ws) == 0 {
		return next, nil
	}
	minOff, maxOff := ws[0].n.OffsetMin, ws[0].n.OffsetMin
	for _, w := range ws[1:] {
		minOff, maxOff = min(minOff, w.n.OffsetMin), max(maxOff, w.n.OffsetMin)
	}
	// Edges whose fire time can fall into [now-CatchUp, now+horizon].
	from := now.Add(-CatchUp - time.Duration(maxOff)*time.Minute)
	to := now.Add(triggerHorizon - time.Duration(minOff)*time.Minute)
	occs, err := a.st.edgeOccurrences(ctx, from, to)
	if err != nil {
		return time.Time{}, err
	}
	rs, err := a.loadRights(ctx)
	if err != nil {
		return time.Time{}, err
	}
	var due []planned
	for _, w := range ws {
		off := time.Duration(w.n.OffsetMin) * time.Minute
		for _, o := range occs {
			at := o.edgeAt(w.n.Edge).Add(off)
			if at.Before(now.Add(-CatchUp)) || at.After(now.Add(triggerHorizon)) {
				continue
			}
			lvl, err := rs.level(ctx, w.owner, o.CalendarID)
			if err != nil {
				return time.Time{}, err
			}
			ok, masked := matches(o, lvl, w.n.CalendarIDs, w.n.Match)
			if !ok {
				if !at.After(now) && len(w.n.CalendarIDs) > 0 && slices.Contains(w.n.CalendarIDs, o.CalendarID) &&
					!lvl.AtLeast(LevelView) {
					slog.Info("calendar: automation trigger skipped, the owner cannot view the calendar",
						"automation", w.ruleID, "calendar", o.CalendarID)
				}
				continue
			}
			if at.After(now) {
				if at.Before(next) {
					next = at
				}
				continue
			}
			due = append(due, planned{w: w, o: o, at: at, masked: masked})
		}
	}
	slices.SortStableFunc(due, func(x, y planned) int { return x.at.Compare(y.at) })
	loc := a.location()
	for _, p := range due {
		// Still armed? (A rule changed while this check ran.)
		a.mu.Lock()
		_, armed := a.watches[p.w]
		a.mu.Unlock()
		if !armed {
			continue
		}
		edge := p.w.n.Edge
		if edge != edgeEnd {
			edge = edgeStart
		}
		first, err := a.st.logFire(ctx, p.w.ruleID, p.w.idx, p.o.Key, edge, p.at, now)
		if err != nil {
			return time.Time{}, err
		}
		if !first {
			continue
		}
		p.w.fire(automations.TriggerInfo{Type: triggerCalendarEvent, Index: p.w.idx, Detail: triggerDetail(p, edge, loc)})
	}
	return next, nil
}

// triggerDetail is the trigger's detail: the event variables (spec §10)
// under "event" (event.title, event.calendar, event.start, event.end,
// event.location, event.all_day) and the occurrence's identity.
func triggerDetail(p planned, edge string, loc *time.Location) map[string]any {
	o := p.o
	title, location := o.Title, o.Location
	if p.masked {
		title, location = "", ""
	}
	var start, end string
	if o.AllDay {
		// Dates of the first and the last day, as the API shows them.
		s, e := o.Start.In(loc), o.End.In(loc).AddDate(0, 0, -1)
		if e.Before(s) {
			e = s
		}
		start, end = s.Format(time.DateOnly), e.Format(time.DateOnly)
	} else {
		start, end = o.Start.In(loc).Format(time.RFC3339), o.End.In(loc).Format(time.RFC3339)
	}
	return map[string]any{
		"calendar_id": o.CalendarID,
		"occ_key":     o.Key,
		"edge":        edge,
		"fire_at":     p.at.In(loc).Format(time.RFC3339),
		"event": map[string]any{
			"title":    title,
			"calendar": o.CalendarName,
			"start":    start,
			"end":      end,
			"location": location,
			"all_day":  o.AllDay,
		},
	}
}

// CalendarActive implements automations.CalendarConditions.
func (a *Automations) CalendarActive(ctx context.Context, owner policy.Actor, calIDs []string, match string, now time.Time) (bool, error) {
	sub := owner.Subject
	levels := map[string]Level{}
	for _, id := range calIDs {
		lvl, err := a.st.LevelFor(ctx, sub, id)
		if errors.Is(err, ErrNotFound) {
			return false, automations.ErrCalendarMissing
		}
		if err != nil {
			return false, err
		}
		if !lvl.AtLeast(LevelView) {
			return false, automations.ErrCalendarNoRight
		}
		levels[id] = lvl
	}
	occs, err := a.st.runningOccurrences(ctx, now)
	if err != nil {
		return false, err
	}
	if len(occs) == 0 {
		return false, nil
	}
	var entries map[string][]AccessEntry
	for _, o := range occs {
		lvl, ok := levels[o.CalendarID]
		if !ok {
			if len(calIDs) > 0 {
				continue
			}
			if entries == nil {
				if entries, err = loadAccess(ctx, a.st.db, ""); err != nil {
					return false, err
				}
			}
			lvl = Decide(entries[o.CalendarID], sub)
			levels[o.CalendarID] = lvl
		}
		if ok, _ := matches(o, lvl, calIDs, match); ok {
			return true, nil
		}
	}
	return false, nil
}

// CalendarAllows implements automations.CalendarChecker.
func (a *Automations) CalendarAllows(ctx context.Context, userID, calendarID string) (bool, bool, error) {
	sub, err := a.subject(ctx, userID)
	if err != nil {
		return false, false, err
	}
	lvl, err := a.st.LevelFor(ctx, sub, calendarID)
	if errors.Is(err, ErrNotFound) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, lvl.AtLeast(LevelView), nil
}

// ---- Store queries of the triggers ----

const triggerOccCols = `o.calendar_id, c.name, o.occ_key, o.start_utc, o.end_utc, o.all_day, o.private, o.title, o.location`

func scanTriggerOccs(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]triggerOcc, error) {
	var out []triggerOcc
	for rows.Next() {
		var o triggerOcc
		var start, end string
		var allDay, private int
		if err := rows.Scan(&o.CalendarID, &o.CalendarName, &o.Key, &start, &end, &allDay, &private, &o.Title,
			&o.Location); err != nil {
			return nil, err
		}
		o.Start, _ = store.ParseTime(start)
		o.End, _ = store.ParseTime(end)
		o.AllDay, o.Private = allDay != 0, private != 0
		out = append(out, o)
	}
	return out, rows.Err()
}

// edgeOccurrences returns the occurrences (unmasked) whose start or end
// lies in [from, to].
func (s *Store) edgeOccurrences(ctx context.Context, from, to time.Time) ([]triggerOcc, error) {
	f, t := store.FormatTime(from), store.FormatTime(to)
	rows, err := s.db.QueryContext(ctx, `SELECT `+triggerOccCols+` FROM calendar_occurrences o
		JOIN calendars c ON c.id = o.calendar_id
		WHERE (o.start_utc >= ? AND o.start_utc <= ?) OR (o.end_utc >= ? AND o.end_utc <= ?)`, f, t, f, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTriggerOccs(rows)
}

// runningOccurrences returns the occurrences (unmasked) running at at:
// start <= at < end.
func (s *Store) runningOccurrences(ctx context.Context, at time.Time) ([]triggerOcc, error) {
	t := store.FormatTime(at)
	rows, err := s.db.QueryContext(ctx, `SELECT `+triggerOccCols+` FROM calendar_occurrences o
		JOIN calendars c ON c.id = o.calendar_id
		WHERE o.start_utc <= ? AND o.end_utc > ?`, t, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTriggerOccs(rows)
}

// logFire records that a trigger fires for the fire time at; first is
// false if that fire time is recorded already (it fired before).
func (s *Store) logFire(ctx context.Context, ruleID string, idx int, occKey, edge string, at, firedAt time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO calendar_trigger_log(automation_id, node_idx, occ_key, edge,
		fire_at, fired_at) VALUES (?,?,?,?,?,?)`, ruleID, idx, occKey, edge, store.FormatTime(at), store.FormatTime(firedAt))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
