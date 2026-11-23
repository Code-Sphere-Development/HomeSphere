package tasks

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// MaxWeekOffsetDays bounds how far the first day of a WeekView may lie
// from today, either way (two years).
const MaxWeekOffsetDays = 2 * 366

// WeekView is the cleaning plan of seven days (spec §7): the recurring
// tasks of the selected lists, one row each.
type WeekView struct {
	Days []Date
	Rows []WeekRow
}

// WeekRow is one recurring task in a WeekView; Cells hold its
// occurrences of the week by date. Overdue is set while the current due
// date (OverdueSince) lies before today, whichever week is shown.
type WeekRow struct {
	TaskID, Title, ListID string
	Cells                 []WeekCell
	Overdue               bool
	OverdueSince          Date
}

// WeekCell is one occurrence: who is (or was) on duty, and whether it was
// done and by whom (user id). An open cell before today is overdue or was
// skipped.
type WeekCell struct {
	Date     Date
	PersonID string
	Done     bool
	DoneBy   string
}

// Week returns the WeekView of the seven days from start over the lists
// listIDs the subject can view (no ids: all lists it can view; others are
// left out silently, so a foreign list shows nothing). Rows follow the
// list order (by name), then the task title.
//
// Dates before a task's current due date come from its history: each
// completion and each skipped date as recorded, plus the planned date a
// late completion was done on. The current due date and
// the planned dates after it are computed: up to today (an overdue task)
// the current assignee, after that the rotation moves on once per date,
// matching what completing the task now would do. A start further than
// MaxWeekOffsetDays from today is ErrInvalid ("start").
func (s *Store) Week(ctx context.Context, sub policy.Subject, listIDs []string, start Date) (WeekView, error) {
	today := s.Today()
	if start.Before(today.AddDays(-MaxWeekOffsetDays)) || start.After(today.AddDays(MaxWeekOffsetDays)) {
		return WeekView{}, invalid("start")
	}
	end := start.AddDays(6)
	view := WeekView{Rows: []WeekRow{}}
	for i := range 7 {
		view.Days = append(view.Days, start.AddDays(i))
	}
	visible, err := s.VisibleLists(ctx, sub)
	if err != nil {
		return WeekView{}, err
	}
	want := map[string]bool{}
	for _, id := range listIDs {
		want[id] = true
	}
	listOrder := map[string]int{}
	args := []any{}
	for _, l := range visible {
		if len(listIDs) == 0 || want[l.ID] {
			listOrder[l.ID] = len(listOrder)
			args = append(args, l.ID)
		}
	}
	if len(args) == 0 {
		return view, nil
	}
	in := `(?` + strings.Repeat(",?", len(args)-1) + `)`

	rows, err := s.db.QueryContext(ctx, `SELECT `+taskCols+` FROM tasks
		WHERE recurrence != '' AND list_id IN `+in, args...)
	if err != nil {
		return WeekView{}, err
	}
	var tasks []Task
	persons := map[string]bool{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			rows.Close()
			return WeekView{}, err
		}
		tasks = append(tasks, t)
		for _, p := range t.Rotation {
			persons[p] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return WeekView{}, err
	}
	slices.SortFunc(tasks, func(a, b Task) int {
		if c := cmp.Compare(listOrder[a.ListID], listOrder[b.ListID]); c != 0 {
			return c
		}
		if c := devices.NaturalCompare(a.Title, b.Title); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	alive, err := existingPersons(ctx, s.db, mapKeys(persons))
	if err != nil {
		return WeekView{}, err
	}

	byID := make(map[string]Task, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	loc := s.loc()
	inWeek := func(d Date) bool { return !d.Before(start) && !d.After(end) }
	history := map[string][]WeekCell{}
	// Completions recorded for a date of the week, and those done during
	// the week (they may cover the planned date of their day, below).
	crows, err := s.db.QueryContext(ctx, `SELECT c.id, c.task_id, COALESCE(c.due_date,''), c.done_at,
		COALESCE(c.done_by,''), COALESCE(c.person_id,''), c.skipped
		FROM task_completions c JOIN tasks t ON t.id = c.task_id
		WHERE t.recurrence != '' AND t.list_id IN `+in+`
		AND ((c.due_date >= ? AND c.due_date <= ?) OR (c.skipped = 0 AND c.done_at >= ? AND c.done_at < ?))`,
		append(args, start.String(), end.String(),
			store.FormatTime(start.In(loc)), store.FormatTime(end.AddDays(1).In(loc)))...)
	if err != nil {
		return WeekView{}, err
	}
	for crows.Next() {
		c, err := scanCompletion(crows)
		if err != nil {
			crows.Close()
			return WeekView{}, err
		}
		d, err := ParseDate(c.DueDate)
		if err != nil {
			continue
		}
		if inWeek(d) {
			cell := WeekCell{Date: d, PersonID: c.PersonID, Done: !c.Skipped}
			if cell.Done {
				cell.DoneBy = c.DoneBy
			}
			history[c.TaskID] = append(history[c.TaskID], cell)
		}
		// Completing late on a planned date does that date too (Next
		// counts it as the one just done and neither skips nor keeps it):
		// it shows as done by the same completion.
		doneOn := DateOf(c.DoneAt, loc)
		if t, ok := byID[c.TaskID]; ok && !c.Skipped && inWeek(doneOn) && doneOn.After(d) &&
			len(Occurrences(*t.Rule, d, doneOn, doneOn)) > 0 {
			history[c.TaskID] = append(history[c.TaskID],
				WeekCell{Date: doneOn, PersonID: c.PersonID, Done: true, DoneBy: c.DoneBy})
		}
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return WeekView{}, err
	}

	for _, t := range tasks {
		row := WeekRow{TaskID: t.ID, Title: t.Title, ListID: t.ListID}
		due, err := ParseDate(t.DueDate)
		if err != nil {
			row.Cells = history[t.ID]
		} else {
			// History covers the dates before the current due date only, so
			// a date never gets a recorded and a computed cell.
			seen := map[Date]bool{}
			for _, c := range history[t.ID] {
				if c.Date.Before(due) && !seen[c.Date] {
					seen[c.Date] = true
					row.Cells = append(row.Cells, c)
				}
			}
			if due.Before(today) {
				row.Overdue, row.OverdueSince = true, due
			}
		}
		if err == nil && !due.After(end) {
			// Occurrences from the current due date on. Completing now jumps
			// to the first planned date after both the due date and today
			// (Next) and hands over once: the dates up to there stay with the
			// current assignee (done or skipped), each later one goes to the
			// next person of the rotation.
			jump := due
			if today.After(jump) {
				jump = today
			}
			// Dates before both start and jump neither show nor hand over.
			from := start
			if jump.Before(from) {
				from = jump
			}
			person := t.AssigneeID
			for _, d := range Occurrences(*t.Rule, due, from, end) {
				if d.After(jump) && len(t.Rotation) > 0 {
					person = nextAssignee(t.Rotation, person, alive)
				}
				if !d.Before(start) {
					row.Cells = append(row.Cells, WeekCell{Date: d, PersonID: person})
				}
			}
		}
		slices.SortFunc(row.Cells, func(a, b WeekCell) int { return a.Date.Compare(b.Date) })
		if row.Cells == nil {
			row.Cells = []WeekCell{}
		}
		view.Rows = append(view.Rows, row)
	}
	return view, nil
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
