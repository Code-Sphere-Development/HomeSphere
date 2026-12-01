package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"smarthome/internal/events"
	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// UndoWindow is how long a completion can be undone.
const UndoWindow = 10 * time.Minute

// History limits.
const (
	defaultHistoryLimit = 50
	maxHistoryLimit     = 500
)

// Completion is one entry of a task's history: the completion of the due
// date DueDate ("" for an undated one-off task) by the user DoneBy (""
// for an automation) while PersonID was on duty, or (Skipped) a planned
// date a fixed rule jumped over; skipped entries carry the DoneAt of the
// completion that jumped.
type Completion struct {
	ID, TaskID, DueDate string
	DoneAt              time.Time
	DoneBy, PersonID    string
	Skipped             bool
}

// requireLevel returns the task with the subject's level on its list: a
// missing task or one on a list the subject cannot view is ErrNotFound, a
// level below need ErrForbidden.
func (s *Store) requireLevel(ctx context.Context, sub policy.Subject, taskID string, need Level) (Task, Level, error) {
	t, err := s.GetTask(ctx, taskID)
	if err != nil {
		return Task{}, LevelNone, err
	}
	lvl, err := s.LevelFor(ctx, sub, t.ListID)
	if err != nil {
		return Task{}, LevelNone, err
	}
	if !lvl.AtLeast(LevelView) {
		return Task{}, LevelNone, ErrNotFound
	}
	if !lvl.AtLeast(need) {
		return Task{}, lvl, ErrForbidden
	}
	return t, lvl, nil
}

func getTaskTx(ctx context.Context, q queryer, id string) (Task, error) {
	t, err := scanTask(q.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	return t, err
}

// existingPersons returns which of the person ids still exist.
func existingPersons(ctx context.Context, q queryer, personIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(personIDs) == 0 {
		return out, nil
	}
	args := make([]any, len(personIDs))
	for i, p := range personIDs {
		args[i] = p
	}
	rows, err := q.QueryContext(ctx, `SELECT id FROM helper_persons WHERE id IN (?`+
		strings.Repeat(",?", len(personIDs)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// nextAssignee returns who is on duty after current in the rotation
// (spec §5): the next existing person after current, cyclically; if
// current is not in the rotation (taken out, deleted, or none), the first
// existing one. Persons deleted since the rotation was saved are passed
// over. Without rotation, or when no person of it exists any more, the
// assignee stays.
func nextAssignee(rotation []string, current string, exists map[string]bool) string {
	n := len(rotation)
	start := -1
	for i, p := range rotation {
		if p == current && current != "" {
			start = i
			break
		}
	}
	for i := 1; i <= n; i++ {
		// From -1 the first step is index 0, so "not in the rotation"
		// starts at the first person.
		if p := rotation[((start+i)%n+n)%n]; exists[p] {
			return p
		}
	}
	return current
}

func insertCompletion(ctx context.Context, tx *sql.Tx, c Completion, doneAt string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO task_completions(id, task_id, due_date, done_at, done_by,
		person_id, skipped) VALUES (?,?,?,?,?,?,?)`,
		ids.New(), c.TaskID, nullStr(c.DueDate), doneAt, nullStr(c.DoneBy), nullStr(c.PersonID), b2i(c.Skipped))
	return err
}

// Complete completes the task due on expectedDue ("" for an undated
// one-off task); it needs complete. A one-off task becomes done; a
// recurring one records the completion (and the dates a fixed rule jumps
// over as skipped), advances to the next due date and hands over to the
// next person of the rotation. Everything happens in one transaction that
// only proceeds while the task is still due on expectedDue, so concurrent
// completions advance once and the others get ErrAlreadyDone.
func (s *Store) Complete(ctx context.Context, sub policy.Subject, taskID, expectedDue string) (Task, error) {
	if _, _, err := s.requireLevel(ctx, sub, taskID, LevelComplete); err != nil {
		return Task{}, err
	}
	if l, ok, err := s.pluginListOfTask(ctx, taskID); err != nil {
		return Task{}, err
	} else if ok {
		if err := s.completePluginTask(ctx, sub, l, taskID, expectedDue); err != nil {
			return Task{}, err
		}
		return s.GetTask(ctx, taskID)
	}
	now := store.FormatTime(s.now())
	today := s.Today()
	var done Task // the task as it was due
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		t, err := getTaskTx(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if t.DueDate != expectedDue || t.DoneAt != nil {
			return ErrAlreadyDone
		}
		done = t
		c := Completion{TaskID: t.ID, DueDate: t.DueDate, DoneBy: sub.UserID, PersonID: t.AssigneeID}
		if t.Rule == nil {
			res, err := tx.ExecContext(ctx, `UPDATE tasks SET done_at = ?, done_by = ?, updated_at = ?
				WHERE id = ? AND done_at IS NULL AND COALESCE(due_date,'') = ?`,
				now, nullStr(sub.UserID), now, t.ID, expectedDue)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return ErrAlreadyDone
			}
			return insertCompletion(ctx, tx, c, now)
		}
		due, err := ParseDate(t.DueDate)
		if err != nil {
			return err
		}
		next, skipped := Next(*t.Rule, due, today, today)
		if next.IsZero() {
			return fmt.Errorf("tasks: no next due date for task %s", t.ID)
		}
		assignee := t.AssigneeID
		if len(t.Rotation) > 0 {
			alive, err := existingPersons(ctx, tx, t.Rotation)
			if err != nil {
				return err
			}
			assignee = nextAssignee(t.Rotation, t.AssigneeID, alive)
		}
		res, err := tx.ExecContext(ctx, `UPDATE tasks SET due_date = ?, assignee_id = ?, updated_at = ?
			WHERE id = ? AND due_date = ?`, next.String(), nullStr(assignee), now, t.ID, expectedDue)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrAlreadyDone
		}
		for _, d := range skipped {
			// The rotation does not move over skipped dates: the person on
			// duty for them is the one who was due.
			sk := Completion{TaskID: t.ID, DueDate: d.String(), PersonID: t.AssigneeID, Skipped: true}
			if err := insertCompletion(ctx, tx, sk, now); err != nil {
				return err
			}
		}
		return insertCompletion(ctx, tx, c, now)
	})
	if err != nil {
		return Task{}, err
	}
	if s.bus != nil {
		s.bus.Publish(events.Event{Kind: events.KindTaskCompleted, Payload: CompletedEvent{ListID: done.ListID,
			TaskID: done.ID, Title: done.Title, DueDate: done.DueDate, PersonID: done.AssigneeID, DoneBy: sub.UserID}})
	}
	return s.GetTask(ctx, taskID)
}

// lastCompletion returns the newest non-skipped completion of a task, or
// sql.ErrNoRows.
func lastCompletion(ctx context.Context, q queryer, taskID string) (Completion, string, error) {
	var c Completion
	var doneAt string
	err := q.QueryRowContext(ctx, `SELECT id, task_id, COALESCE(due_date,''), done_at, COALESCE(done_by,''),
		COALESCE(person_id,'') FROM task_completions WHERE task_id = ? AND skipped = 0
		ORDER BY done_at DESC, id DESC LIMIT 1`, taskID).
		Scan(&c.ID, &c.TaskID, &c.DueDate, &doneAt, &c.DoneBy, &c.PersonID)
	if err != nil {
		return Completion{}, "", err
	}
	c.DoneAt, _ = store.ParseTime(doneAt)
	return c, doneAt, nil
}

// Undo reverts the last completion of a task within UndoWindow: the due
// date, the person on duty and the done state return to what they were
// before (all of it is in the completion row: its due date and person
// were the task's), and the completion with the dates it skipped is
// deleted. It needs complete; the completion of another user (or of an
// automation) needs edit. Without a completion in the window, or when the
// task was edited after it, it is ErrUndoExpired.
func (s *Store) Undo(ctx context.Context, sub policy.Subject, taskID string) (Task, error) {
	_, lvl, err := s.requireLevel(ctx, sub, taskID, LevelComplete)
	if err != nil {
		return Task{}, err
	}
	if l, ok, err := s.pluginListOfTask(ctx, taskID); err != nil {
		return Task{}, err
	} else if ok {
		if err := s.undoPluginTask(ctx, sub, lvl, l, taskID); err != nil {
			return Task{}, err
		}
		return s.GetTask(ctx, taskID)
	}
	now := s.now()
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		t, err := getTaskTx(ctx, tx, taskID)
		if err != nil {
			return err
		}
		c, doneAt, err := lastCompletion(ctx, tx, taskID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUndoExpired
		}
		if err != nil {
			return err
		}
		// An edit after the completion (updated_at later than its done_at)
		// would be overwritten by restoring: undo is no longer possible.
		if now.Sub(c.DoneAt) > UndoWindow || t.UpdatedAt.After(c.DoneAt) || (t.Rule == nil && t.DoneAt == nil) {
			return ErrUndoExpired
		}
		if (sub.UserID == "" || c.DoneBy != sub.UserID) && !lvl.AtLeast(LevelEdit) {
			return ErrForbidden
		}
		stamp := store.FormatTime(now)
		if t.Rule == nil {
			_, err = tx.ExecContext(ctx, `UPDATE tasks SET done_at = NULL, done_by = NULL, updated_at = ?
				WHERE id = ?`, stamp, t.ID)
		} else {
			// The person may have been deleted since (assignee_id is a
			// foreign key).
			alive, perr := existingPersons(ctx, tx, []string{c.PersonID})
			if perr != nil {
				return perr
			}
			person := ""
			if alive[c.PersonID] {
				person = c.PersonID
			}
			_, err = tx.ExecContext(ctx, `UPDATE tasks SET due_date = ?, assignee_id = ?, updated_at = ?
				WHERE id = ?`, nullStr(c.DueDate), nullStr(person), stamp, t.ID)
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM task_completions
			WHERE id = ? OR (task_id = ? AND done_at = ? AND skipped = 1)`, c.ID, t.ID, doneAt)
		return err
	})
	if err != nil {
		return Task{}, err
	}
	return s.GetTask(ctx, taskID)
}

// Reopen opens a done one-off task again and removes its completion from
// the history; it needs complete. An open task stays as it is; a
// recurring task is ErrInvalid (it is never done, it advances).
func (s *Store) Reopen(ctx context.Context, sub policy.Subject, taskID string) (Task, error) {
	if _, _, err := s.requireLevel(ctx, sub, taskID, LevelComplete); err != nil {
		return Task{}, err
	}
	if l, ok, err := s.pluginListOfTask(ctx, taskID); err != nil {
		return Task{}, err
	} else if ok {
		if err := s.reopenPluginTask(ctx, l, taskID); err != nil {
			return Task{}, err
		}
		return s.GetTask(ctx, taskID)
	}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		t, err := getTaskTx(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if t.Rule != nil {
			return invalid("recurrence")
		}
		if t.DoneAt == nil {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM task_completions WHERE task_id = ? AND done_at = ?
			AND skipped = 0`, t.ID, store.FormatTime(*t.DoneAt)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE tasks SET done_at = NULL, done_by = NULL, updated_at = ?
			WHERE id = ?`, store.FormatTime(s.now()), t.ID)
		return err
	})
	if err != nil {
		return Task{}, err
	}
	return s.GetTask(ctx, taskID)
}

// History returns up to limit entries (default 50, at most 500) of a
// task's history, newest first; it needs view.
func (s *Store) History(ctx context.Context, sub policy.Subject, taskID string, limit int) ([]Completion, error) {
	if _, _, err := s.requireLevel(ctx, sub, taskID, LevelView); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultHistoryLimit
	}
	limit = min(limit, maxHistoryLimit)
	rows, err := s.db.QueryContext(ctx, `SELECT id, task_id, COALESCE(due_date,''), done_at,
		COALESCE(done_by,''), COALESCE(person_id,''), skipped FROM task_completions WHERE task_id = ?
		ORDER BY done_at DESC, due_date DESC, id DESC LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Completion{}
	for rows.Next() {
		c, err := scanCompletion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanCompletion(r rowScanner) (Completion, error) {
	var c Completion
	var doneAt string
	var skipped int
	if err := r.Scan(&c.ID, &c.TaskID, &c.DueDate, &doneAt, &c.DoneBy, &c.PersonID, &skipped); err != nil {
		return Completion{}, err
	}
	c.DoneAt, _ = store.ParseTime(doneAt)
	c.Skipped = skipped != 0
	return c, nil
}

// PruneHistory deletes the history entries older than tasks.history_days
// (at least one day) and returns how many it deleted.
func (s *Store) PruneHistory(ctx context.Context) (int64, error) {
	days := s.historyDays(ctx)
	if days < 1 {
		days = 1
	}
	cutoff := s.now().Add(-time.Duration(days) * 24 * time.Hour)
	res, err := s.db.ExecContext(ctx, `DELETE FROM task_completions WHERE done_at < ?`, store.FormatTime(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// LastCompletions returns the newest non-skipped completion of each task
// of a list that has one, by task id.
func (s *Store) LastCompletions(ctx context.Context, listID string) (map[string]Completion, error) {
	// Only the newest row per task leaves the database.
	rows, err := s.db.QueryContext(ctx, `SELECT id, task_id, due_date, done_at, done_by, person_id, skipped FROM (
		SELECT c.id, c.task_id, COALESCE(c.due_date,'') AS due_date, c.done_at, COALESCE(c.done_by,'') AS done_by,
			COALESCE(c.person_id,'') AS person_id, c.skipped,
			ROW_NUMBER() OVER (PARTITION BY c.task_id ORDER BY c.done_at DESC, c.id DESC) AS n
		FROM task_completions c JOIN tasks t ON t.id = c.task_id WHERE t.list_id = ? AND c.skipped = 0)
		WHERE n = 1`, listID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Completion{}
	for rows.Next() {
		c, err := scanCompletion(rows)
		if err != nil {
			return nil, err
		}
		out[c.TaskID] = c
	}
	return out, rows.Err()
}

// LastCompletion returns the newest non-skipped completion of a task;
// ok is false without one.
func (s *Store) LastCompletion(ctx context.Context, taskID string) (c Completion, ok bool, err error) {
	c, _, err = lastCompletion(ctx, s.db, taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return Completion{}, false, nil
	}
	return c, err == nil, err
}
