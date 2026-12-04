package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"smarthome/internal/events"
	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/provider"
	"smarthome/internal/store"
)

// Plugin lists. A plugin that declares provides: [tasks] supplies task
// lists; an administrator adopts some of them (AdoptPluginLists). The
// tasks of an adopted list are a mirror in the tasks table, so widgets, the
// week view, reminders and the automation triggers work as for local lists;
// the plugin stays the truth:
//
//   - the mirror is reconciled with the plugin's items every
//     tasks.plugin_sync_minutes, at once when the plugin reports
//     ProviderChanged and after every write (SyncList);
//   - writes (create, edit, delete, complete, undo) go to the plugin first
//     and the mirror takes the item the plugin answers with; when the plugin
//     fails the mirror stays as it was and the caller gets ErrSource or
//     ErrSourceUnavailable;
//   - a completion made in the source is noticed by the reconciliation and
//     announced once (task_completed), a completion made here is announced
//     by the write and not again by the next reconciliation;
//   - without the plugin the list stays, read-only.
//
// Reconciliation and writes of one list never overlap (lockList). Neither
// calls the plugin inside a transaction: store.Tx may run its callback
// again, so the callbacks only touch the database.

// Limits of what a plugin may report (the rest is cut, see cleanItem).
const (
	maxPluginLists    = 500
	maxPluginItems    = 5000
	maxItemCompletion = 50 // completions of one item looked at per report
	maxExternalIDLen  = 500
	// missingHold: an item missing from a report is deleted from the mirror
	// only when it was missing in the report before as well; when that would
	// delete more than half of a list, the deletion waits until the items
	// have been missing for this long.
	missingHold = time.Hour
	// maxQuickDeletes: up to this many items a sync may delete without the
	// more-than-half brake.
	maxQuickDeletes = 3
	// doneSkew is how far a completion time of a plugin may lie in the future.
	doneSkew = 5 * time.Minute
)

// SettingPluginSyncMinutes is how often plugin lists are reconciled.
const SettingPluginSyncMinutes = "tasks.plugin_sync_minutes"

// DefaultPluginSyncMinutes is the default of SettingPluginSyncMinutes.
const DefaultPluginSyncMinutes = 5

// Sync error classes (List.SyncError).
const (
	SyncUnavailable = "unavailable" // the plugin is not reachable
	SyncFailed      = "failed"      // the plugin answered with an error or nonsense
)

// UseProvider sets the client the plugin lists ask. Without one, plugin
// lists are unreachable.
func (s *Store) UseProvider(p provider.Client) { s.prov = p }

// SetPluginSyncInterval sets the source of tasks.plugin_sync_minutes.
func (s *Store) SetPluginSyncInterval(d func(context.Context) time.Duration) { s.pluginInterval = d }

// lockList serializes the reconciliation and the writes of one list; the
// returned func releases it. Waiting ends with ctx.
func (s *Store) lockList(ctx context.Context, id string) (func(), error) {
	s.locksMu.Lock()
	ch := s.locks[id]
	if ch == nil {
		ch = make(chan struct{}, 1)
		s.locks[id] = ch
	}
	s.locksMu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// dropLock forgets the lock of a deleted list.
func (s *Store) dropLock(id string) {
	s.locksMu.Lock()
	delete(s.locks, id)
	s.locksMu.Unlock()
}

// kickList asks Run to reconcile a list soon (never blocks).
func (s *Store) kickList(id string) {
	select {
	case s.kick <- id:
	default:
	}
}

// checkSource is nil when the plugin of l can be asked now.
func (s *Store) checkSource(l List) error {
	if s.prov == nil || !s.prov.Available(l.PluginID) {
		return fmt.Errorf("%w: plugin %s", ErrSourceUnavailable, l.PluginID)
	}
	return nil
}

// call asks the plugin of l. A request that fails because ctx ended is
// returned as it is.
func (s *Store) call(ctx context.Context, l List, op string, in, out any) error {
	if err := s.checkSource(l); err != nil {
		return err
	}
	err := s.prov.Request(ctx, l.PluginID, provider.KindTasks, op, in, out)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, provider.ErrUnavailable):
		return fmt.Errorf("%w: %w", ErrSourceUnavailable, err)
	}
	return fmt.Errorf("%w: %w", ErrSource, err)
}

// ---- Adopting ----

// AdoptableList is a list of a plugin with the tasks list it was adopted
// as ("" if not adopted yet).
type AdoptableList struct {
	provider.TaskList
	ListID string
}

// PluginLists asks a plugin for its lists. A plugin that does not provide
// tasks is ErrInvalid.
func (s *Store) PluginLists(ctx context.Context, pluginID string) ([]AdoptableList, error) {
	if s.prov == nil || !slices.ContainsFunc(s.prov.Providers(ctx, provider.KindTasks), func(i provider.Info) bool { return i.ID == pluginID }) {
		return nil, invalid("plugin_id")
	}
	var remote []provider.TaskList
	l := List{PluginID: pluginID}
	if err := s.call(ctx, l, provider.OpTaskLists, nil, &remote); err != nil {
		return nil, err
	}
	if remote == nil { // null is not an answer; an empty list is
		return nil, fmt.Errorf("%w: %w: lists", ErrSource, provider.ErrInvalidReply)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT external_id, id FROM task_lists WHERE source_kind = 'plugin' AND plugin_id = ?`, pluginID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[string]string{}
	for rows.Next() {
		var ext, id string
		if err := rows.Scan(&ext, &id); err != nil {
			return nil, err
		}
		have[ext] = id
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]AdoptableList, 0, len(remote))
	seen := map[string]bool{}
	for _, r := range remote {
		if r.ID == "" || len(r.ID) > maxExternalIDLen || seen[r.ID] || len(out) >= maxPluginLists {
			continue
		}
		seen[r.ID] = true
		r.Name = cutRunes(r.Name, MaxNameLen)
		out = append(out, AdoptableList{TaskList: r, ListID: have[r.ID]})
	}
	slices.SortStableFunc(out, func(a, b AdoptableList) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// AdoptPluginLists adopts the lists of the plugin with the given external
// ids as task lists (already adopted ones are skipped; an id the plugin does
// not list is ErrInvalid and nothing is adopted). A new list has no access
// entries, so only administrators see it until access is granted. The
// first reconciliation runs before it returns; its failure is recorded on
// the list (SyncError), not returned.
func (s *Store) AdoptPluginLists(ctx context.Context, pluginID string, externalIDs []string) ([]List, error) {
	remote, err := s.PluginLists(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	byID := map[string]AdoptableList{}
	for _, r := range remote {
		byID[r.ID] = r
	}
	var want []AdoptableList
	seen := map[string]bool{}
	for _, id := range externalIDs {
		r, ok := byID[id]
		if !ok {
			return nil, invalid("lists")
		}
		if r.ListID != "" || seen[id] {
			continue
		}
		seen[id] = true
		want = append(want, r)
	}
	now := store.FormatTime(s.now())
	created := make([]string, 0, len(want))
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		created = created[:0]
		for _, r := range want {
			name := strings.TrimSpace(r.Name)
			if name == "" {
				name = r.ID
			}
			if utf8.RuneCountInString(name) > MaxNameLen {
				name = string([]rune(name)[:MaxNameLen])
			}
			id := ids.New()
			if _, err := tx.ExecContext(ctx, `INSERT INTO task_lists(id, name, icon, notify_due, notify_overdue_time,
				created_at, updated_at, source_kind, plugin_id, external_id, has_due_dates)
				VALUES (?,?,?,?,?,?,?,'plugin',?,?,?)`, id, name, DefaultIcon, 1, DefaultNotifyOverdueTime, now, now,
				pluginID, r.ID, b2i(r.HasDueDates)); err != nil {
				return err
			}
			created = append(created, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]List, 0, len(created))
	for _, id := range created {
		if err := s.SyncList(ctx, id); err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		l, err := s.GetList(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	sortLists(out)
	s.publishChanged(created)
	return out, nil
}

// ---- Mirror ----

// cleanItem makes an item of a plugin fit the mirror: texts are cut to
// their limits, a date or time that is not valid is dropped. An item
// without id is not usable.
func cleanItem(it provider.TaskItem) (provider.TaskItem, bool) {
	if it.ID == "" {
		return it, false
	}
	it.Title = strings.TrimSpace(it.Title)
	if it.Title == "" {
		it.Title = "–"
	}
	if utf8.RuneCountInString(it.Title) > MaxTitleLen {
		it.Title = string([]rune(it.Title)[:MaxTitleLen])
	}
	if utf8.RuneCountInString(it.Notes) > MaxNotesLen {
		it.Notes = string([]rune(it.Notes)[:MaxNotesLen])
	}
	if len(it.ID) > maxExternalIDLen {
		return it, false
	}
	if _, err := ParseDate(it.DueDate); err != nil {
		it.DueDate = ""
	}
	if it.DueDate == "" || !validHHMM(it.DueTime) {
		it.DueTime = ""
	}
	return it, true
}

// plannedOf is the planned value of a complete request: the due date, with
// the due time as "YYYY-MM-DDTHH:MM".
func plannedOf(t Task) string {
	if t.DueDate != "" && t.DueTime != "" {
		return t.DueDate + "T" + t.DueTime
	}
	return t.DueDate
}

// mirrorOpts are the local values of a task row written from an item.
type mirrorOpts struct {
	assignee, createdBy string
	// doneBy is the user of a completion noticed (a write of this user).
	doneBy string
	// detect makes syncItem notice completions made in the source: of the
	// item's Completions, or without them (nil) by guessing. Only the
	// reconciliation and the completion of this user set it; the answer to
	// an edit or a reopen never counts as a completion.
	detect bool
	// dir caches the users for automatic assignment (nil: loaded when needed).
	dir *dirCache
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n])
	}
	return s
}

// clampDone limits a completion time of a plugin to [created, now+5min]:
// a wrong clock of the source cannot put it before the task existed or far
// into the future.
func clampDone(t, created, now time.Time) time.Time {
	if t.Before(created) {
		return created
	}
	if hi := now.Add(doneSkew); t.After(hi) {
		return hi
	}
	return t
}

// validPlanned reports whether v is a planned value: empty, a date or a
// date with a time (YYYY-MM-DDTHH:MM).
func validPlanned(v string) bool {
	if v == "" {
		return true
	}
	if len(v) == 10 {
		_, err := ParseDate(v)
		return err == nil
	}
	if len(v) == 16 && v[10] == 'T' {
		_, err := ParseDate(v[:10])
		return err == nil && validHHMM(v[11:])
	}
	return false
}

// recordCompletions takes the completions the source reports for a task into
// the history. Each (planned, source time) is recorded once; a completion
// of this core (made through Complete, recorded without the source's time)
// adopts the source's time instead of counting again. With announce the
// new ones are returned for task_completed.
func (s *Store) recordCompletions(ctx context.Context, tx *sql.Tx, l List, t Task, list []provider.TaskCompletion, now time.Time, announce bool) ([]CompletedEvent, error) {
	var out []CompletedEvent
	for i, c := range list {
		if i >= maxItemCompletion {
			break
		}
		if !validPlanned(c.Planned) || c.DoneAt.IsZero() {
			continue
		}
		raw := store.FormatTime(c.DoneAt.UTC())
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_completions WHERE task_id = ? AND planned = ? AND source_done_at = ?`,
			t.ID, c.Planned, raw).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			continue
		}
		res, err := tx.ExecContext(ctx, `UPDATE task_completions SET source_done_at = ? WHERE id = (SELECT id FROM task_completions
			WHERE task_id = ? AND planned = ? AND source_done_at IS NULL ORDER BY done_at LIMIT 1)`, raw, t.ID, c.Planned)
		if err != nil {
			return nil, err
		}
		if adopted, _ := res.RowsAffected(); adopted > 0 {
			continue
		}
		due := c.Planned
		if len(due) > 10 {
			due = due[:10]
		}
		at := store.FormatTime(clampDone(c.DoneAt, t.CreatedAt, now))
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_completions(id, task_id, due_date, done_at, done_by, person_id, skipped,
			planned, source_done_at) VALUES (?,?,?,?,NULL,?,0,?,?)`, ids.New(), t.ID, nullStr(due), at, nullStr(t.AssigneeID), c.Planned, raw); err != nil {
			return nil, err
		}
		if announce {
			out = append(out, CompletedEvent{ListID: l.ID, TaskID: t.ID, Title: t.Title, DueDate: due, PersonID: t.AssigneeID})
		}
	}
	return out, nil
}

// syncItem writes item it into the mirror: it inserts the row (ex nil) or
// updates the changed fields of ex, and records a completion made in the
// source (done flag turned on, or the due date of an open recurring item
// moved forward) in the history. comp is that completion for the
// announcement after commit. Local fields (assignee) stay. It only
// touches the database.
func (s *Store) syncItem(ctx context.Context, tx *sql.Tx, l List, ex *Task, it provider.TaskItem, now time.Time, o mirrorOpts) (id string, changed bool, comps []CompletedEvent, err error) {
	stamp := store.FormatTime(now)
	if ex == nil {
		id = ids.New()
		var doneAt any
		if it.Done {
			t := now
			if it.DoneAt != nil {
				t = clampDone(*it.DoneAt, now, now)
			}
			doneAt = store.FormatTime(t)
		}
		asg, err := newAssignment(ctx, tx, it, o)
		if err != nil {
			return id, false, nil, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO tasks(id, list_id, title, notes, due_date, due_time, assignee_id,
			recurrence, rotation, done_at, created_by, created_at, updated_at, external_id, external_recurring,
			assign_name, assign_email, assign_source, needs_assignment)
			VALUES (?,?,?,?,?,?,?,'','',?,?,?,?,?,?,?,?,?,?)`, id, l.ID, it.Title, it.Notes, nullStr(it.DueDate), nullStr(it.DueTime),
			nullStr(asg.assignee), doneAt, nullStr(o.createdBy), stamp, stamp, it.ID, b2i(it.Recurring),
			asg.name, asg.email, asg.source, b2i(asg.needs)); err != nil {
			return id, false, nil, err
		}
		// What was completed before the task was mirrored is history, not news.
		if it.Completions != nil {
			_, err = s.recordCompletions(ctx, tx, l, Task{ID: id, CreatedAt: now, AssigneeID: asg.assignee}, it.Completions, now, false)
		}
		return id, true, nil, err
	}
	id = ex.ID
	wasDone := ex.DoneAt != nil
	guess := o.detect && it.Completions == nil // the plugin reports no completions
	completed := false
	var doneAt *time.Time
	switch {
	case it.Done && !wasDone:
		completed = guess
		t := now
		if it.DoneAt != nil {
			t = clampDone(*it.DoneAt, ex.CreatedAt, now)
		}
		doneAt = &t
	case it.Done && wasDone:
		doneAt = ex.DoneAt
		if it.DoneAt != nil {
			if t := clampDone(*it.DoneAt, ex.CreatedAt, now); !t.Equal(*ex.DoneAt) {
				doneAt = &t
			}
		}
	case !it.Done && !wasDone && it.Recurring && ex.DueDate != "" && it.DueDate > ex.DueDate:
		completed = guess // moving the due date is no completion when the plugin reports them
	}
	same := ex.Title == it.Title && ex.Notes == it.Notes && ex.DueDate == it.DueDate && ex.DueTime == it.DueTime &&
		ex.ExternalRecurring == it.Recurring && ((doneAt == nil) == (ex.DoneAt == nil)) &&
		(doneAt == nil || doneAt.Equal(*ex.DoneAt))
	if !same || completed {
		var doneAtV, doneByV any
		if doneAt != nil {
			doneAtV = store.FormatTime(*doneAt)
			doneByV = nullStr(ex.DoneBy)
			if !wasDone {
				doneByV = nullStr(o.doneBy)
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET title = ?, notes = ?, due_date = ?, due_time = ?,
			external_recurring = ?, done_at = ?, done_by = ?, updated_at = ? WHERE id = ?`,
			it.Title, it.Notes, nullStr(it.DueDate), nullStr(it.DueTime), b2i(it.Recurring), doneAtV, doneByV, stamp, ex.ID); err != nil {
			return id, false, nil, err
		}
		changed = true
	}
	if ch, err := updateAssignment(ctx, tx, ex, it, now, o); err != nil {
		return id, false, nil, err
	} else if ch {
		changed = true
	}
	if completed {
		at := stamp
		if doneAt != nil {
			at = store.FormatTime(*doneAt)
		}
		c := Completion{TaskID: ex.ID, DueDate: ex.DueDate, DoneBy: o.doneBy, PersonID: ex.AssigneeID}
		if err := insertCompletion(ctx, tx, c, at); err != nil {
			return id, false, nil, err
		}
		comps = append(comps, CompletedEvent{ListID: l.ID, TaskID: ex.ID, Title: ex.Title, DueDate: ex.DueDate,
			PersonID: ex.AssigneeID, DoneBy: o.doneBy})
	}
	if o.detect && it.Completions != nil {
		more, err := s.recordCompletions(ctx, tx, l, *ex, it.Completions, now, true)
		if err != nil {
			return id, false, nil, err
		}
		comps = append(comps, more...)
	}
	return id, changed, comps, nil
}

// mirrorTasks returns the mirror rows of a list by external id.
func mirrorTasks(ctx context.Context, q queryer, listID string) (map[string]Task, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE list_id = ? AND external_id <> ''`, listID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out[t.ExternalID] = t
	}
	return out, rows.Err()
}

// reconcile makes the mirror of l match items: rows are inserted, updated
// and deleted. doneBy is the user credited with the completion of the
// item with external id doneByExt (a write of that user).
func (s *Store) reconcile(ctx context.Context, tx *sql.Tx, l List, items []provider.TaskItem, truncated bool, now time.Time, doneByExt, doneBy string) (changed bool, comps []CompletedEvent, err error) {
	have, err := mirrorTasks(ctx, tx, l.ID)
	if err != nil {
		return false, nil, err
	}
	missing := map[string]string{} // task id -> missing_since
	rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(missing_since,'') FROM tasks WHERE list_id = ? AND external_id <> ''`, l.ID)
	if err != nil {
		return false, nil, err
	}
	for rows.Next() {
		var id, since string
		if err := rows.Scan(&id, &since); err != nil {
			rows.Close()
			return false, nil, err
		}
		missing[id] = since
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, nil, err
	}
	seen := map[string]bool{}
	dir := &dirCache{}
	for _, raw := range items {
		it, ok := cleanItem(raw)
		if !ok || seen[it.ID] {
			continue
		}
		seen[it.ID] = true
		var ex *Task
		if t, ok := have[it.ID]; ok {
			ex = &t
			if missing[t.ID] != "" {
				if _, err := tx.ExecContext(ctx, `UPDATE tasks SET missing_since = NULL WHERE id = ?`, t.ID); err != nil {
					return false, nil, err
				}
			}
		}
		o := mirrorOpts{detect: true, dir: dir}
		if it.ID == doneByExt {
			o.doneBy = doneBy
		}
		_, ch, cs, err := s.syncItem(ctx, tx, l, ex, it, now, o)
		if err != nil {
			return false, nil, err
		}
		changed = changed || ch
		comps = append(comps, cs...)
	}
	// Items the report lacks: marked first, deleted when they are missing
	// again in the next report. A cut report says nothing about the rest.
	if truncated {
		return changed, comps, nil
	}
	var gone []Task
	for ext, t := range have {
		if !seen[ext] {
			gone = append(gone, t)
		}
	}
	slices.SortFunc(gone, func(a, b Task) int { return strings.Compare(a.ID, b.ID) })
	var due []Task // missing twice in a row
	for _, t := range gone {
		if missing[t.ID] != "" {
			due = append(due, t)
		}
	}
	// More than three items and more than half of the list: only when they
	// have been missing for long. Up to three, the two reports are enough.
	if len(due) > maxQuickDeletes && len(due)*2 > len(have) {
		kept := due[:0:0]
		for _, t := range due {
			if at, err := store.ParseTime(missing[t.ID]); err == nil && now.Sub(at) >= missingHold {
				kept = append(kept, t)
			}
		}
		if len(kept) < len(due) {
			slog.Warn("tasks: plugin list lost most of its items, deletion held back", "list", l.ID, "missing", len(due), "of", len(have))
		}
		due = kept
	}
	for _, t := range gone {
		if missing[t.ID] == "" {
			if _, err := tx.ExecContext(ctx, `UPDATE tasks SET missing_since = ? WHERE id = ?`, store.FormatTime(now), t.ID); err != nil {
				return false, nil, err
			}
		}
	}
	for _, t := range due {
		if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, t.ID); err != nil {
			return false, nil, err
		}
		changed = true
	}
	return changed, comps, nil
}

// publishChanged announces tasks_changed for lists.
func (s *Store) publishChanged(listIDs []string) {
	if s.bus != nil && len(listIDs) > 0 {
		s.bus.Publish(events.Event{Kind: events.KindTasksChanged, Payload: ChangedEvent{ListIDs: listIDs}})
	}
}

// publishCompleted announces completions (the automation triggers).
func (s *Store) publishCompleted(comps []CompletedEvent) {
	if s.bus == nil {
		return
	}
	for _, c := range comps {
		s.bus.Publish(events.Event{Kind: events.KindTaskCompleted, Payload: c})
	}
}

// markSync records the outcome class of a reconciliation ("" = fine) and
// reports whether it changed.
func (s *Store) markSync(ctx context.Context, listID, class string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE task_lists SET sync_error = ? WHERE id = ? AND sync_error <> ?`, class, listID, class)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SyncList reconciles one plugin list with its plugin; a local list is a
// no-op. Failures of the plugin are recorded on the list (SyncError) and
// returned (ErrSourceUnavailable, ErrSource); the mirror stays as it was.
// Changes are announced (tasks_changed, task_completed) after the commit.
func (s *Store) SyncList(ctx context.Context, listID string) error {
	l, err := s.GetList(ctx, listID)
	if err != nil {
		return err
	}
	if !l.IsPlugin() {
		return nil
	}
	unlock, err := s.lockList(ctx, l.ID)
	if err != nil {
		return err
	}
	defer unlock()
	return s.syncLocked(ctx, l, "", "")
}

// syncLocked is SyncList with the list's lock held; doneByExt and doneBy as
// for reconcile.
func (s *Store) syncLocked(ctx context.Context, l List, doneByExt, doneBy string) error {
	var items []provider.TaskItem
	err := s.call(ctx, l, provider.OpTaskItems, provider.ItemsRequest{ListID: l.ExternalID}, &items)
	if err == nil && items == nil {
		// null is no answer (an empty list is "[]"): it must never wipe the mirror.
		err = fmt.Errorf("%w: %w: items", ErrSource, provider.ErrInvalidReply)
	}
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		class := SyncFailed
		if errors.Is(err, ErrSourceUnavailable) {
			class = SyncUnavailable
		}
		if ch, merr := s.markSync(ctx, l.ID, class); merr != nil {
			slog.Error("tasks: record sync error", "list", l.ID, "err", merr)
		} else if ch {
			s.publishChanged([]string{l.ID})
		}
		slog.Warn("tasks: plugin list not reconciled", "list", l.ID, "plugin", l.PluginID, "class", class)
		return err
	}
	truncated := false
	if len(items) > maxPluginItems {
		items, truncated = items[:maxPluginItems], true
		slog.Warn("tasks: plugin list is longer than the core mirrors", "list", l.ID, "limit", maxPluginItems)
	}
	now := s.now()
	var changed bool
	var comps []CompletedEvent
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		changed, comps = false, nil // the callback may run again
		var err error
		if changed, comps, err = s.reconcile(ctx, tx, l, items, truncated, now, doneByExt, doneBy); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE task_lists SET sync_error = '' WHERE id = ? AND sync_error <> ''`, l.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			changed = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publishCompleted(comps)
	if changed {
		s.publishChanged([]string{l.ID})
	}
	return nil
}

// pluginListsOf returns the ids of the plugin lists of a plugin; with
// externalIDs only those with these external ids.
func (s *Store) pluginListsOf(ctx context.Context, pluginID string, externalIDs []string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, external_id FROM task_lists WHERE source_kind = 'plugin' AND plugin_id = ?
		ORDER BY name, id`, pluginID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, ext string
		if err := rows.Scan(&id, &ext); err != nil {
			return nil, err
		}
		if len(externalIDs) == 0 || slices.Contains(externalIDs, ext) {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// SyncPlugin reconciles the lists of a plugin (with externalIDs only
// those); the first failure is returned after all were tried.
func (s *Store) SyncPlugin(ctx context.Context, pluginID string, externalIDs []string) error {
	ids, err := s.pluginListsOf(ctx, pluginID, externalIDs)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := s.SyncList(ctx, id); err != nil {
			if ctx.Err() != nil {
				return err
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// SyncAll reconciles every plugin list.
func (s *Store) SyncAll(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM task_lists WHERE source_kind = 'plugin' ORDER BY plugin_id, name, id`)
	if err != nil {
		return err
	}
	var all []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		all = append(all, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var errs []error
	for _, id := range all {
		if err := s.SyncList(ctx, id); err != nil {
			if ctx.Err() != nil {
				return err
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// DefaultSyncDelay is how long RunPluginSync collects lists before it
// reconciles them.
const DefaultSyncDelay = time.Second

// SetSyncDelay sets that delay (tests).
func (s *Store) SetSyncDelay(d time.Duration) { s.syncDelay = d }

// statusSettle is how long after a status change of a plugin its lists
// are reconciled (the plugin needs a moment to report Ready).
const statusSettle = 2 * time.Second

// RunPluginSync keeps the plugin lists in step until ctx ends: every
// tasks.plugin_sync_minutes, on a plugin's ProviderChanged, after writes
// and shortly after a plugin changed its status (the lists are announced
// at once so clients show "source unreachable" in time).
func (s *Store) RunPluginSync(ctx context.Context) {
	var evs <-chan events.Event
	if s.bus != nil {
		sub := s.bus.SubscribeWithStats(64, events.KindProviderChanged, events.KindPluginStatus)
		defer sub.Cancel()
		evs = sub.C
	}
	interval := func() time.Duration {
		d := time.Duration(DefaultPluginSyncMinutes) * time.Minute
		if s.pluginInterval != nil {
			if v := s.pluginInterval(ctx); v > 0 {
				d = v
			}
		}
		return d
	}
	delay := s.syncDelay
	if delay <= 0 {
		delay = DefaultSyncDelay
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	// Lists to reconcile are collected and handled together after delay: a
	// flood of reports or writes costs one reconciliation per list, not one
	// per message.
	dirty := map[string]bool{}
	flushTimer := time.NewTimer(time.Hour)
	flushTimer.Stop()
	defer flushTimer.Stop()
	armed := false
	mark := func(ids ...string) {
		for _, id := range ids {
			dirty[id] = true
		}
		if len(ids) > 0 && !armed {
			armed = true
			flushTimer.Reset(delay)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := s.SyncAll(ctx); err != nil && ctx.Err() == nil {
				slog.Debug("tasks: periodic plugin reconciliation", "err", err)
			}
			timer.Reset(interval())
		case id := <-s.kick:
			mark(id)
		case <-flushTimer.C:
			armed = false
			ids := make([]string, 0, len(dirty))
			for id := range dirty {
				ids = append(ids, id)
			}
			clear(dirty)
			slices.Sort(ids)
			for _, id := range ids {
				if err := s.SyncList(ctx, id); err != nil && ctx.Err() != nil {
					return
				}
			}
		case ev := <-evs:
			switch p := ev.Payload.(type) {
			case provider.ChangedEvent:
				if p.Kind == provider.KindTasks {
					if ids, err := s.pluginListsOf(ctx, p.PluginID, p.IDs); err == nil {
						mark(ids...)
					}
				}
			case provider.StatusEvent:
				ids, err := s.pluginListsOf(ctx, p.ProviderPluginID(), nil)
				if err != nil || len(ids) == 0 {
					continue
				}
				s.publishChanged(ids)
				time.AfterFunc(statusSettle, func() {
					for _, id := range ids {
						s.kickList(id)
					}
				})
			}
		}
	}
}

// ---- Writes ----

// planned values: see plannedOf.

// createPluginTask creates a task on a plugin list: in the plugin first.
// Rules, rotations and (on checklists) dates are not possible.
func (s *Store) createPluginTask(ctx context.Context, l List, t Task) (Task, error) {
	if t.Rule != nil {
		return Task{}, invalid("recurrence")
	}
	if len(t.Rotation) > 0 {
		return Task{}, invalid("rotation")
	}
	if err := s.normalizeTask(ctx, &t); err != nil {
		return Task{}, err
	}
	if !l.HasDueDates && t.DueDate != "" {
		return Task{}, invalid("due_date")
	}
	unlock, err := s.lockList(ctx, l.ID)
	if err != nil {
		return Task{}, err
	}
	defer unlock()
	var item provider.TaskItem
	if err := s.call(ctx, l, provider.OpTaskCreate, provider.CreateTaskRequest{ListID: l.ExternalID, Title: t.Title,
		Notes: t.Notes, DueDate: t.DueDate, DueTime: t.DueTime}, &item); err != nil {
		return Task{}, err
	}
	it, ok := cleanItem(item)
	if !ok {
		return Task{}, fmt.Errorf("%w: %w: item without id", ErrSource, provider.ErrInvalidReply)
	}
	var id string
	now := s.now()
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		have, err := mirrorTasks(ctx, tx, l.ID)
		if err != nil {
			return err
		}
		var ex *Task
		if e, ok := have[it.ID]; ok {
			ex = &e
		}
		id, _, _, err = s.syncItem(ctx, tx, l, ex, it, now, mirrorOpts{assignee: t.AssigneeID, createdBy: t.CreatedBy})
		return err
	})
	if err != nil {
		return Task{}, err
	}
	s.kickList(l.ID)
	return s.GetTask(ctx, id)
}

// updatePluginTask edits a task of a plugin list: title, notes and due date
// and time go to the plugin, the assignee stays local. cur is the task as
// stored; expected as for UpdateTaskIfUnchanged.
func (s *Store) updatePluginTask(ctx context.Context, l List, t Task, expected time.Time) (Task, error) {
	if t.Rule != nil {
		return Task{}, invalid("recurrence")
	}
	if len(t.Rotation) > 0 {
		return Task{}, invalid("rotation")
	}
	if err := s.normalizeTask(ctx, &t); err != nil {
		return Task{}, err
	}
	if !l.HasDueDates && t.DueDate != "" {
		return Task{}, invalid("due_date")
	}
	unlock, err := s.lockList(ctx, l.ID)
	if err != nil {
		return Task{}, err
	}
	defer unlock()
	cur, err := s.GetTask(ctx, t.ID)
	if err != nil {
		return Task{}, err
	}
	if !expected.IsZero() && !cur.UpdatedAt.Equal(expected) {
		return Task{}, ErrConflict
	}
	req := provider.UpdateTaskRequest{ListID: l.ExternalID, ID: cur.ExternalID}
	remote := false
	if t.Title != cur.Title {
		req.Title, remote = &t.Title, true
	}
	if t.Notes != cur.Notes {
		req.Notes, remote = &t.Notes, true
	}
	if t.DueDate != cur.DueDate {
		req.DueDate, remote = &t.DueDate, true
	}
	if t.DueTime != cur.DueTime {
		req.DueTime, remote = &t.DueTime, true
	}
	var item provider.TaskItem
	if remote {
		if err := s.call(ctx, l, provider.OpTaskUpdate, req, &item); err != nil {
			return Task{}, err
		}
	}
	it, ok := cleanItem(item)
	if remote && !ok {
		return Task{}, fmt.Errorf("%w: %w: item without id", ErrSource, provider.ErrInvalidReply)
	}
	now := s.now()
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		ex, err := getTaskTx(ctx, tx, cur.ID)
		if err != nil {
			return err
		}
		if remote {
			if _, _, _, err := s.syncItem(ctx, tx, l, &ex, it, now, mirrorOpts{}); err != nil {
				return err
			}
		}
		if t.AssigneeID != ex.AssigneeID {
			// A manual assignment settles "assignment needed".
			_, err = tx.ExecContext(ctx, `UPDATE tasks SET assignee_id = ?, updated_at = ?,
				needs_assignment = CASE WHEN ? <> '' THEN 0 ELSE needs_assignment END WHERE id = ?`,
				nullStr(t.AssigneeID), store.FormatTime(now), t.AssigneeID, ex.ID)
		}
		return err
	})
	if err != nil {
		return Task{}, err
	}
	s.kickList(l.ID)
	return s.GetTask(ctx, cur.ID)
}

// deletePluginTask deletes a task of a plugin list in the plugin first (an
// item the plugin does not know any more counts as deleted).
func (s *Store) deletePluginTask(ctx context.Context, l List, t Task) error {
	unlock, err := s.lockList(ctx, l.ID)
	if err != nil {
		return err
	}
	defer unlock()
	err = s.call(ctx, l, provider.OpTaskDelete, provider.DeleteTaskRequest{ListID: l.ExternalID, ID: t.ExternalID}, nil)
	var pe *provider.Error
	if err != nil && !(errors.As(err, &pe) && pe.Code == "not_found") {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, t.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.kickList(l.ID)
	return nil
}

// completePluginTask completes the task due on expectedDue in the plugin
// and takes over the item it answers with. When the plugin's answer does
// not show the completion yet (a recurring task whose next date arrives
// later), the list is reconciled at once, so the completion is noticed here
// with the user credited, and only once.
func (s *Store) completePluginTask(ctx context.Context, sub policy.Subject, l List, taskID, expectedDue string) error {
	unlock, err := s.lockList(ctx, l.ID)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := s.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if cur.DueDate != expectedDue || cur.DoneAt != nil {
		return ErrAlreadyDone
	}
	planned := plannedOf(cur)
	var item provider.TaskItem
	if err := s.call(ctx, l, provider.OpTaskComplete, provider.CompleteTaskRequest{ListID: l.ExternalID, ID: cur.ExternalID,
		Planned: planned}, &item); err != nil {
		return err
	}
	it, ok := cleanItem(item)
	if !ok {
		return fmt.Errorf("%w: %w: item without id", ErrSource, provider.ErrInvalidReply)
	}
	now := s.now()
	// The completion is stamped with this core's clock (the undo window and
	// updated_at are measured by it), not the source's.
	if it.DoneAt != nil {
		it.DoneAt = &now
	}
	reports := it.Completions != nil
	var comps []CompletedEvent
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		comps = nil
		ex, err := getTaskTx(ctx, tx, cur.ID)
		if err != nil {
			return err
		}
		o := mirrorOpts{doneBy: sub.UserID, detect: !reports}
		_, _, cs, err := s.syncItem(ctx, tx, l, &ex, it, now, o)
		if err != nil {
			return err
		}
		comps = append(comps, cs...)
		if !reports {
			return nil
		}
		// The plugin reports its completions: record this one at once, with
		// the source's time if it is already listed (then it is not
		// counted again), otherwise the report adopts it later.
		var src any
		for _, c := range it.Completions {
			if c.Planned == planned && !c.DoneAt.IsZero() {
				src = store.FormatTime(c.DoneAt.UTC())
			}
		}
		c := Completion{TaskID: ex.ID, DueDate: ex.DueDate, DoneBy: sub.UserID, PersonID: ex.AssigneeID}
		if _, err := tx.ExecContext(ctx, `INSERT INTO task_completions(id, task_id, due_date, done_at, done_by, person_id, skipped,
			planned, source_done_at) VALUES (?,?,?,?,?,?,0,?,?)`, ids.New(), c.TaskID, nullStr(c.DueDate), store.FormatTime(now),
			nullStr(c.DoneBy), nullStr(c.PersonID), planned, src); err != nil {
			return err
		}
		comps = append(comps, CompletedEvent{ListID: l.ID, TaskID: ex.ID, Title: ex.Title, DueDate: ex.DueDate,
			PersonID: ex.AssigneeID, DoneBy: sub.UserID})
		return nil
	})
	if err != nil {
		return err
	}
	s.publishCompleted(comps)
	if !reports && len(comps) == 0 {
		// A plugin that reports no completions and whose answer does not show
		// this one yet: reconcile at once, so it is noticed here (credited to
		// the user), once.
		if err := s.syncLocked(ctx, l, cur.ExternalID, sub.UserID); err != nil && ctx.Err() != nil {
			return err
		}
	}
	return nil
}

// undoPluginTask reverts the last completion within UndoWindow (checks as
// for local tasks) by reopening the occurrence in the plugin.
func (s *Store) undoPluginTask(ctx context.Context, sub policy.Subject, lvl Level, l List, taskID string) error {
	unlock, err := s.lockList(ctx, l.ID)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := s.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	c, doneAt, err := lastCompletion(ctx, s.db, taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUndoExpired
	}
	if err != nil {
		return err
	}
	now := s.now()
	if now.Sub(c.DoneAt) > UndoWindow || cur.UpdatedAt.After(c.DoneAt) || (!cur.ExternalRecurring && cur.DoneAt == nil) {
		return ErrUndoExpired
	}
	if (sub.UserID == "" || c.DoneBy != sub.UserID) && !lvl.AtLeast(LevelEdit) {
		return ErrForbidden
	}
	planned := c.DueDate
	if planned != "" && cur.DueTime != "" {
		planned += "T" + cur.DueTime
	}
	return s.reopenRemote(ctx, l, cur, planned, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM task_completions
			WHERE id = ? OR (task_id = ? AND done_at = ? AND skipped = 1)`, c.ID, cur.ID, doneAt)
		return err
	})
}

// reopenPluginTask opens a done one-off task of a plugin list again.
func (s *Store) reopenPluginTask(ctx context.Context, l List, taskID string) error {
	unlock, err := s.lockList(ctx, l.ID)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := s.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	if cur.ExternalRecurring {
		return invalid("recurrence")
	}
	if cur.DoneAt == nil {
		return nil
	}
	doneAt := store.FormatTime(*cur.DoneAt)
	return s.reopenRemote(ctx, l, cur, plannedOf(cur), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM task_completions WHERE task_id = ? AND done_at = ? AND skipped = 0`, cur.ID, doneAt)
		return err
	})
}

// reopenRemote sends uncomplete and takes over the answer; cleanup runs in
// the same transaction (history). The list's lock is held.
func (s *Store) reopenRemote(ctx context.Context, l List, cur Task, planned string, cleanup func(tx *sql.Tx) error) error {
	var item provider.TaskItem
	if err := s.call(ctx, l, provider.OpTaskUncomplete, provider.CompleteTaskRequest{ListID: l.ExternalID, ID: cur.ExternalID,
		Planned: planned}, &item); err != nil {
		return err
	}
	it, ok := cleanItem(item)
	if !ok {
		return fmt.Errorf("%w: %w: item without id", ErrSource, provider.ErrInvalidReply)
	}
	now := s.now()
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		ex, err := getTaskTx(ctx, tx, cur.ID)
		if err != nil {
			return err
		}
		if _, _, _, err := s.syncItem(ctx, tx, l, &ex, it, now, mirrorOpts{}); err != nil {
			return err
		}
		return cleanup(tx)
	})
}

// SourceAvailable reports whether the plugin of a plugin list can be asked
// now (true for a local list).
func (s *Store) SourceAvailable(l List) bool {
	return !l.IsPlugin() || (s.prov != nil && s.prov.Available(l.PluginID))
}

// TaskPlugins returns the enabled plugins that provide tasks.
func (s *Store) TaskPlugins(ctx context.Context) []provider.Info {
	if s.prov == nil {
		return nil
	}
	return s.prov.Providers(ctx, provider.KindTasks)
}

// SyncPluginListsSoon asks RunPluginSync to reconcile every plugin list
// (after a configuration import, which does not carry the mirror).
func (s *Store) SyncPluginListsSoon(ctx context.Context) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM task_lists WHERE source_kind = 'plugin'`)
	if err != nil {
		slog.Error("tasks: plugin lists to reconcile", "err", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			s.kickList(id)
		}
	}
}
