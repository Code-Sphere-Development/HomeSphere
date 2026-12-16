package tasks

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"sync"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/events"
)

// Automation node types of the task lists (spec §9).
const (
	triggerTaskDue       = "task_due"
	triggerTaskCompleted = "task_completed"
)

// automationBuffer is the bus buffer of Automations.Run: a completion
// lost to a full buffer cannot be replayed (logged).
const automationBuffer = 256

// Automations connects the task lists to the automation engine (spec §9):
// it is the TriggerSource of task_due and task_completed, carries out
// task_create (automations.TaskActions) and answers the task checks of
// rule validation (automations.TaskChecker). Rules run as the system: they
// see and edit every list; a task a rule creates has no creator.
type Automations struct {
	st           *Store
	bus          *events.Bus
	clock        automations.Clock
	reminderTime func(context.Context) string

	mu      sync.Mutex
	watches map[*taskWatch]struct{}
	// since is when Run started: a due instant before it passed while the
	// core was down and never fires. fired holds the due occurrences
	// already handled ("<task id>\x00<due date>") while they are open.
	// A task that was created or changed after its due instant does not
	// fire for it either (unlike the reminders): a rule that creates a
	// task due today on task_due would otherwise feed itself.
	since time.Time
	fired map[string]bool
}

// taskWatch is one armed task trigger of a rule.
type taskWatch struct {
	ruleID string
	idx    int
	n      automations.Node
	fire   func(automations.TriggerInfo)
}

// NewAutomations creates the bridge. Due instants are those of the
// reminders (tasks.default_reminder_time for tasks without a time, see
// ReminderTimeSetting; nil or invalid: DefaultReminderTime); clock nil is
// the wall clock; with a bus, Run follows completions and task changes and
// task_create announces the new task (tasks_changed).
func NewAutomations(st *Store, bus *events.Bus, clock automations.Clock, reminderTime func(context.Context) string) *Automations {
	if clock == nil {
		clock = realClock{}
	}
	if reminderTime == nil {
		reminderTime = func(context.Context) string { return DefaultReminderTime }
	}
	return &Automations{st: st, bus: bus, clock: clock, reminderTime: reminderTime,
		watches: map[*taskWatch]struct{}{}, fired: map[string]bool{}}
}

// Arm implements automations.TriggerSource for task_due and task_completed.
func (a *Automations) Arm(r automations.Automation, idx int, n automations.Node, fire func(automations.TriggerInfo)) (func(), bool) {
	if n.Type != triggerTaskDue && n.Type != triggerTaskCompleted {
		return nil, false
	}
	w := &taskWatch{ruleID: r.ID, idx: idx, n: n, fire: fire}
	a.mu.Lock()
	a.watches[w] = struct{}{}
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		delete(a.watches, w)
		a.mu.Unlock()
	}, true
}

// Run fires the task triggers until ctx ends: task_due when a task
// becomes due (rechecked at the next due instant, at local midnight, at
// least hourly and on tasks_changed), task_completed on every completion.
func (a *Automations) Run(ctx context.Context) {
	a.mu.Lock()
	a.since = a.clock.Now()
	a.mu.Unlock()
	var bus <-chan events.Event
	var sub *events.Subscription
	if a.bus != nil {
		sub = a.bus.SubscribeWithStats(automationBuffer, events.KindTasksChanged, events.KindTaskCompleted)
		defer sub.Cancel()
		bus = sub.C
	}
	var dropped uint64
	wake := make(chan struct{}, 1)
	var timer automations.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for recheck := true; ; {
		if recheck {
			recheck = false
			d := reminderRetry
			if next, err := a.checkDue(ctx); err != nil {
				if ctx.Err() != nil {
					return
				}
				slog.Error("tasks: automation triggers", "err", err)
			} else {
				d = min(max(next.Sub(a.clock.Now()), 0), maxReminderSleep)
			}
			if timer != nil {
				timer.Stop()
			}
			timer = a.clock.AfterFunc(d, func() {
				select {
				case wake <- struct{}{}:
				default:
				}
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
			recheck = true
		case ev := <-bus:
			if n := sub.Dropped(); n > dropped {
				// Lost completions do not fire task_completed; lost
				// changes are caught up by the recheck below.
				slog.Warn("tasks: automation trigger events dropped", "count", n-dropped)
				dropped = n
				recheck = true
			}
			switch ev.Kind {
			case events.KindTaskCompleted:
				if ce, ok := ev.Payload.(CompletedEvent); ok {
					a.dispatch(ctx, triggerTaskCompleted, ce)
				}
			case events.KindTasksChanged:
				recheck = true
			}
		}
	}
}

// checkDue fires task_due for the open tasks whose due instant has come
// and was not handled yet (but not for those that passed before Run
// started or before the task's last change), and returns when the next one is due (local midnight at the
// latest).
func (a *Automations) checkDue(ctx context.Context) (time.Time, error) {
	now := a.clock.Now()
	loc := a.st.loc()
	today := DateOf(now, loc)
	next := today.AddDays(1).In(loc)
	due, err := a.st.dueTasks(ctx, today)
	if err != nil {
		return time.Time{}, err
	}
	defaultTime := defaultDueTime(ctx, a.reminderTime)
	open := make(map[string]bool, len(due))
	var fire []Task
	a.mu.Lock()
	for _, t := range due {
		at, ok := dueInstant(t, defaultTime, loc)
		if !ok {
			continue
		}
		if at.After(now) {
			next = minTime(next, at)
			continue
		}
		key := t.ID + "\x00" + t.DueDate
		open[key] = true
		if a.fired[key] || at.Before(a.since) || at.Before(t.UpdatedAt) {
			continue
		}
		a.fired[key] = true
		fire = append(fire, t)
	}
	// An occurrence that is no longer open (completed, moved, deleted)
	// cannot come back as the same occurrence.
	for k := range a.fired {
		if !open[k] {
			delete(a.fired, k)
		}
	}
	a.mu.Unlock()
	for _, t := range fire {
		a.dispatch(ctx, triggerTaskDue, CompletedEvent{ListID: t.ListID, TaskID: t.ID, Title: t.Title,
			DueDate: t.DueDate, PersonID: t.AssigneeID})
	}
	return next, nil
}

// dispatch fires the watches of type typ whose filters match the
// occurrence oc.
func (a *Automations) dispatch(ctx context.Context, typ string, oc CompletedEvent) {
	a.mu.Lock()
	var ws []*taskWatch
	for w := range a.watches {
		n := w.n
		// person_id of a task trigger is a user id; automations saved when
		// tasks still named helper persons carry a person id, mapped here
		// to the person's user.
		if n.Type == typ && (n.ListID == "" || n.ListID == oc.ListID) && (n.TaskID == "" || n.TaskID == oc.TaskID) &&
			(n.PersonID == "" || a.st.ResolveUserRef(ctx, n.PersonID) == oc.PersonID) {
			ws = append(ws, w)
		}
	}
	a.mu.Unlock()
	detail := map[string]any{"list_id": oc.ListID, "task_id": oc.TaskID, "title": oc.Title, "due_date": oc.DueDate,
		"person_id": oc.PersonID, "done_by": oc.DoneBy}
	for _, w := range ws {
		w.fire(automations.TriggerInfo{Type: typ, Index: w.idx, Detail: maps.Clone(detail)})
	}
}

// TaskListExists implements automations.TaskChecker.
func (a *Automations) TaskListExists(ctx context.Context, listID string) (bool, error) {
	return exists(ctx, a.st.db, "task_lists", listID)
}

// TaskListOf implements automations.TaskChecker.
func (a *Automations) TaskListOf(ctx context.Context, taskID string) (string, bool, error) {
	t, err := a.st.GetTask(ctx, taskID)
	if errors.Is(err, ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return t.ListID, true, nil
}

// CreateTask implements automations.TaskActions: the task is due DueInDays
// days after today (or undated) and has no creator (a rule acts as the
// system); a missing list is ErrTaskListMissing.
func (a *Automations) CreateTask(ctx context.Context, nt automations.NewTask, dry bool) (string, error) {
	ok, err := exists(ctx, a.st.db, "task_lists", nt.ListID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", automations.ErrTaskListMissing
	}
	if dry {
		return "", nil
	}
	t := Task{ListID: nt.ListID, Title: nt.Title, Notes: nt.Notes, AssigneeID: nt.AssigneeID}
	if nt.DueInDays != nil {
		t.DueDate = a.st.Today().AddDays(*nt.DueInDays).String()
	}
	created, err := a.st.CreateTask(ctx, t)
	if errors.Is(err, ErrNotFound) {
		return "", automations.ErrTaskListMissing
	}
	if err != nil {
		return "", err
	}
	if a.bus != nil {
		a.bus.Publish(events.Event{Kind: events.KindTasksChanged, Payload: ChangedEvent{ListIDs: []string{created.ListID}}})
	}
	return created.ID, nil
}
