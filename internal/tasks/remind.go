package tasks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/events"
	"smarthome/internal/notify"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// Notifier delivers the reminders; *notify.Notifier satisfies it.
type Notifier interface {
	Send(ctx context.Context, msg notify.Notification, origin string) (notify.SendResult, error)
}

const (
	// reminderOrigin names the reminders for the notifier's logs and flap
	// guard.
	reminderOrigin = "tasks"
	// maxReminderSleep bounds one wait: the plan is recomputed at least
	// hourly, so a jump of the wall clock or a changed setting (time zone,
	// default reminder time) takes effect within the hour.
	maxReminderSleep = time.Hour
	// reminderRetry is the wait after a failed check.
	reminderRetry = time.Minute
	// reminderKeepDays is how long sent reminders are remembered; older
	// rows can no longer matter (only today's are consulted).
	reminderKeepDays = 30
)

// Kinds of task_reminders rows.
const (
	reminderDue     = "due"
	reminderOverdue = "overdue"
)

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) automations.Timer {
	return time.AfterFunc(d, f)
}

// Reminder is the reminder planner (spec §8): it notifies when a task
// becomes due and sends a daily digest of the overdue tasks. Every sent
// reminder is recorded in task_reminders (per task, date and kind), so a
// restart or a clock set back never sends it again.
type Reminder struct {
	st           *Store
	n            Notifier
	clock        automations.Clock
	reminderTime func(context.Context) string
	bus          *events.Bus
}

// NewReminder creates the planner. Dates are local dates of the store's
// location (Store.SetLocation). clock nil is the wall clock; reminderTime
// (tasks.default_reminder_time, see ReminderTimeSetting) nil or invalid is
// DefaultReminderTime; with a bus, Run recomputes on tasks_changed.
func NewReminder(st *Store, n Notifier, clock automations.Clock, reminderTime func(context.Context) string, bus *events.Bus) *Reminder {
	if clock == nil {
		clock = realClock{}
	}
	if reminderTime == nil {
		reminderTime = func(context.Context) string { return DefaultReminderTime }
	}
	return &Reminder{st: st, n: n, clock: clock, reminderTime: reminderTime, bus: bus}
}

// Run sends the reminders until ctx ends: now, at the next reminder or
// digest time, at local midnight, at least hourly and whenever tasks or
// lists change.
func (r *Reminder) Run(ctx context.Context) {
	var changed <-chan events.Event
	if r.bus != nil {
		ch, cancel := r.bus.Subscribe(16, events.KindTasksChanged)
		defer cancel()
		changed = ch
	}
	wake := make(chan struct{}, 1)
	var timer automations.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		d := reminderRetry
		if next, err := r.check(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error("tasks: reminders", "err", err)
		} else {
			d = min(max(next.Sub(r.clock.Now()), 0), maxReminderSleep)
		}
		if timer != nil {
			timer.Stop()
		}
		timer = r.clock.AfterFunc(d, func() {
			select {
			case wake <- struct{}{}:
			default:
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-changed:
			// One recheck for a burst of changes.
			for drained := false; !drained; {
				select {
				case <-changed:
				default:
					drained = true
				}
			}
		}
	}
}

// recipient is an enabled person who may receive reminders.
type recipient struct {
	sub    policy.Subject
	locale string
}

// english reports whether the recipient reads English texts (otherwise
// German, the platform default).
func (u recipient) english() bool { return strings.HasPrefix(u.locale, "en") }

// reminderPlan is what one check works on.
type reminderPlan struct {
	lists  map[string]List
	access map[string][]AccessEntry
	users  []recipient       // by id
	userOf map[string]string // helper person id → linked user id
}

// recipients of a reminder of task t (spec §8): the user linked to the
// task's person, else everyone with at least complete on the list; only
// users with at least view on the list in either case. A linked user who
// cannot receive it (no view, disabled) falls back to the complete
// holders, so the reminder is not lost.
func (p *reminderPlan) recipients(t Task) []recipient {
	entries := p.access[t.ListID]
	if uid := p.userOf[t.AssigneeID]; uid != "" {
		for _, u := range p.users {
			if u.sub.UserID == uid && Decide(entries, u.sub).AtLeast(LevelView) {
				return []recipient{u}
			}
		}
	}
	var out []recipient
	for _, u := range p.users {
		if Decide(entries, u.sub).AtLeast(LevelComplete) {
			out = append(out, u)
		}
	}
	return out
}

// check sends the reminders that are due now and not yet sent, and
// returns when the next one is due (local midnight at the latest).
func (r *Reminder) check(ctx context.Context) (time.Time, error) {
	now := r.clock.Now()
	loc := r.st.loc()
	today := DateOf(now, loc)
	next := today.AddDays(1).In(loc)
	if _, err := r.st.db.ExecContext(ctx, `DELETE FROM task_reminders WHERE due_date < ?`,
		today.AddDays(-reminderKeepDays).String()); err != nil {
		return time.Time{}, err
	}
	plan, err := r.loadPlan(ctx)
	if err != nil {
		return time.Time{}, err
	}
	tasks, err := r.st.dueTasks(ctx, today)
	if err != nil {
		return time.Time{}, err
	}
	sent, err := r.st.sentReminders(ctx, today)
	if err != nil {
		return time.Time{}, err
	}
	defaultTime := defaultDueTime(ctx, r.reminderTime)

	// Due reminders: tasks due today, at their time or the default time.
	// A day missed entirely (platform down) is left to the digest.
	for _, t := range tasks {
		l := plan.lists[t.ListID]
		if t.DueDate != today.String() || !l.NotifyDue || sent[t.ID+"\x00"+reminderDue] {
			continue
		}
		if at, _ := dueInstant(t, defaultTime, loc); at.After(now) {
			next = minTime(next, at)
			continue
		}
		retry, err := r.sendDue(ctx, plan, l, t)
		if err != nil {
			return time.Time{}, err
		}
		if retry {
			next = minTime(next, now.Add(reminderRetry))
		}
	}

	// Overdue digest: a recipient gets one when an overdue task of a list
	// whose digest time has come today is in no digest of today yet. The
	// digest is cumulative (all of the day's overdue tasks of the
	// recipient, on all lists whose time has come), so a later one merged
	// into an earlier entry by the notifier (same key) stays complete.
	all := map[string][]Task{}
	fresh := map[string]bool{}
	var include []string
	for _, t := range tasks {
		l := plan.lists[t.ListID]
		if t.DueDate >= today.String() || l.NotifyOverdueTime == "" {
			continue
		}
		if at := localTime(today, l.NotifyOverdueTime, loc); at.After(now) {
			next = minTime(next, at)
			continue
		}
		rs := plan.recipients(t)
		if len(rs) == 0 {
			continue
		}
		isNew := !sent[t.ID+"\x00"+reminderOverdue]
		if isNew {
			include = append(include, t.ID)
		}
		for _, u := range rs {
			all[u.sub.UserID] = append(all[u.sub.UserID], t)
			fresh[u.sub.UserID] = fresh[u.sub.UserID] || isNew
		}
	}
	if len(include) > 0 {
		if err := r.st.recordReminders(ctx, include, today.String(), reminderOverdue, now); err != nil {
			return time.Time{}, err
		}
		for _, u := range plan.users {
			if fresh[u.sub.UserID] {
				r.sendDigest(ctx, plan, u, all[u.sub.UserID], today)
			}
		}
	}
	return next, nil
}

// sendDue records and sends the due reminder of t, one notification per
// language. If every send fails (other than for lack of recipients) and
// nobody got it, the record is withdrawn and retry asks the caller to
// check again after reminderRetry.
func (r *Reminder) sendDue(ctx context.Context, plan *reminderPlan, l List, t Task) (retry bool, err error) {
	rs := plan.recipients(t)
	if len(rs) == 0 {
		return false, nil
	}
	if err := r.st.recordReminders(ctx, []string{t.ID}, t.DueDate, reminderDue, r.clock.Now()); err != nil {
		return false, err
	}
	var de, en []string
	for _, u := range rs {
		if u.english() {
			en = append(en, u.sub.UserID)
		} else {
			de = append(de, u.sub.UserID)
		}
	}
	key := "task:" + t.ID + ":" + t.DueDate
	// done: some send counts as final (delivered, even partly; nobody
	// left to receive it; silenced by the notifier's flap guard).
	done := false
	for _, g := range []struct {
		ids   []string
		title string
	}{{de, "Fällig: " + t.Title + " (" + l.Name + ")"}, {en, "Due: " + t.Title + " (" + l.Name + ")"}} {
		if len(g.ids) == 0 {
			continue
		}
		res, err := r.n.Send(ctx, notify.Notification{Level: notify.LevelInfo, Title: g.title, Key: key,
			Recipients: notify.Recipients{UserIDs: g.ids}}, reminderOrigin)
		switch {
		case err == nil, len(res.Delivered) > 0, errors.Is(err, notify.ErrNoRecipients):
			done = true
		}
		if err != nil && !errors.Is(err, notify.ErrNoRecipients) {
			slog.Error("tasks: due reminder", "task", t.ID, "err", err)
		}
	}
	if !done {
		_, err := r.st.db.ExecContext(ctx, `DELETE FROM task_reminders WHERE task_id = ? AND due_date = ? AND kind = ?`,
			t.ID, t.DueDate, reminderDue)
		return err == nil, err
	}
	return false, nil
}

// sendDigest sends one recipient the digest of the overdue tasks ts: the
// count as title, the lists (by name) with their counts as body.
func (r *Reminder) sendDigest(ctx context.Context, plan *reminderPlan, u recipient, ts []Task, today Date) {
	perList := map[string]int{}
	for _, t := range ts {
		perList[t.ListID]++
	}
	lists := make([]List, 0, len(perList))
	for id := range perList {
		lists = append(lists, plan.lists[id])
	}
	sortLists(lists)
	parts := make([]string, len(lists))
	for i, l := range lists {
		parts[i] = fmt.Sprintf("%s (%d)", l.Name, perList[l.ID])
	}
	title := fmt.Sprintf("%d Aufgaben überfällig", len(ts))
	switch {
	case u.english() && len(ts) == 1:
		title = "1 task overdue"
	case u.english():
		title = fmt.Sprintf("%d tasks overdue", len(ts))
	case len(ts) == 1:
		title = "1 Aufgabe überfällig"
	}
	_, err := r.n.Send(ctx, notify.Notification{Level: notify.LevelInfo, Title: title, Body: strings.Join(parts, ", "),
		Key:        "tasks-overdue:" + u.sub.UserID + ":" + today.String(),
		Recipients: notify.Recipients{UserIDs: []string{u.sub.UserID}}}, reminderOrigin)
	if err != nil && !errors.Is(err, notify.ErrNoRecipients) {
		slog.Error("tasks: overdue digest", "user", u.sub.UserID, "err", err)
	}
}

// loadPlan reads the lists, their access entries, the enabled people and
// the users linked to helper persons.
func (r *Reminder) loadPlan(ctx context.Context) (*reminderPlan, error) {
	lists, err := r.st.ListLists(ctx)
	if err != nil {
		return nil, err
	}
	p := &reminderPlan{lists: make(map[string]List, len(lists)), userOf: map[string]string{}}
	for _, l := range lists {
		p.lists[l.ID] = l
	}
	if p.access, err = loadAccess(ctx, r.st.db, ""); err != nil {
		return nil, err
	}
	if p.users, err = r.st.reminderUsers(ctx); err != nil {
		return nil, err
	}
	rows, err := r.st.db.QueryContext(ctx, `SELECT id, user_id FROM helper_persons WHERE user_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var pid, uid string
		if err := rows.Scan(&pid, &uid); err != nil {
			return nil, err
		}
		p.userOf[pid] = uid
	}
	return p, rows.Err()
}

// reminderUsers returns the enabled people with their roles and locale,
// by id.
func (s *Store) reminderUsers(ctx context.Context) ([]recipient, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.is_admin, u.locale, COALESCE(ur.role_id, '')
		FROM users u LEFT JOIN user_roles ur ON ur.user_id = u.id
		WHERE u.disabled = 0 AND u.kind = 'person' ORDER BY u.id, ur.role_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []recipient
	for rows.Next() {
		var uid, locale, rid string
		var admin bool
		if err := rows.Scan(&uid, &admin, &locale, &rid); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].sub.UserID != uid {
			out = append(out, recipient{sub: policy.Subject{UserID: uid, IsAdmin: admin}, locale: locale})
		}
		if rid != "" {
			last := &out[len(out)-1].sub
			last.RoleIDs = append(last.RoleIDs, rid)
		}
	}
	return out, rows.Err()
}

// dueTasks returns the open tasks due today or earlier, in the standard
// order.
func (s *Store) dueTasks(ctx context.Context, today Date) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskCols+` FROM tasks
		WHERE done_at IS NULL AND due_date IS NOT NULL AND due_date <= ?`, today.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, compareTasks)
	return out, nil
}

// sentReminders returns the reminders recorded for date as
// "<task id>\x00<kind>".
func (s *Store) sentReminders(ctx context.Context, date Date) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, kind FROM task_reminders WHERE due_date = ?`, date.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, err
		}
		out[id+"\x00"+kind] = true
	}
	return out, rows.Err()
}

// recordReminders remembers the reminders of kind for date of the tasks.
func (s *Store) recordReminders(ctx context.Context, taskIDs []string, date, kind string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range taskIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO task_reminders(task_id, due_date, kind, sent_at)
			VALUES (?,?,?,?)`, id, date, kind, store.FormatTime(at)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// dueInstant is when task t becomes due (spec §8): on its due date at its
// due time, without one at defaultTime; ok is false for an undated task.
// Reminders and the task_due trigger both go by it.
func dueInstant(t Task, defaultTime string, loc *time.Location) (at time.Time, ok bool) {
	d, err := ParseDate(t.DueDate)
	if err != nil {
		return time.Time{}, false
	}
	return localTime(d, cmp.Or(t.DueTime, defaultTime), loc), true
}

// defaultDueTime returns tasks.default_reminder_time (from setting),
// DefaultReminderTime if it is invalid.
func defaultDueTime(ctx context.Context, setting func(context.Context) string) string {
	if v := setting(ctx); validHHMM(v) {
		return v
	}
	return DefaultReminderTime
}

// localTime is the instant of hhmm (HH:MM) on day d in loc; a time the
// clock skips (spring forward) is normalized the way time.Date does.
func localTime(d Date, hhmm string, loc *time.Location) time.Time {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return d.In(loc)
	}
	return time.Date(d.Y, d.M, d.D, t.Hour(), t.Minute(), 0, 0, loc)
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
