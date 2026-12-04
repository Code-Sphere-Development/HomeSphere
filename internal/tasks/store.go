package tasks

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/ids"
	"smarthome/internal/provider"
	"smarthome/internal/store"
)

// Limits and defaults of lists and tasks.
const (
	DefaultIcon              = "mdi:format-list-checks"
	DefaultNotifyOverdueTime = "18:00"
	DefaultDoneVisibleDays   = 7
	DefaultHistoryDays       = 365

	// Length limits (runes; the icon in bytes) and the most persons of a
	// rotation; the backup import checks the same.
	MaxNameLen  = 100
	MaxIconLen  = 100
	MaxTitleLen = 200
	MaxNotesLen = 4000
	MaxRotation = 50
)

// Store keeps task lists, their access lists and tasks.
type Store struct {
	db              *store.DB
	now             func() time.Time
	loc             func() *time.Location
	doneVisibleDays func(context.Context) int
	historyDays     func(context.Context) int
	bus             *events.Bus
	// prov asks the plugins of plugin lists (nil: none are reachable).
	prov provider.Client
	// locks serialize reconciliation and writes per plugin list.
	locksMu sync.Mutex
	locks   map[string]chan struct{}
	kick    chan string // lists to reconcile soon (RunPluginSync)
	// pluginInterval is tasks.plugin_sync_minutes (nil: the default).
	pluginInterval func(context.Context) time.Duration
	// syncDelay is how long RunPluginSync collects lists to reconcile
	// before it does (0: DefaultSyncDelay).
	syncDelay time.Duration
}

// NewStore creates a Store. clock is the time source (nil: time.Now). The
// platform time zone defaults to the system zone and the visibility of
// completed one-off tasks to DefaultDoneVisibleDays, the history to
// DefaultHistoryDays; SetLocation, SetDoneVisibleDays and SetHistoryDays
// wire the settings.
func NewStore(db *store.DB, clock func() time.Time) *Store {
	if clock == nil {
		clock = time.Now
	}
	return &Store{
		db:              db,
		now:             clock,
		loc:             func() *time.Location { return time.Local },
		doneVisibleDays: func(context.Context) int { return DefaultDoneVisibleDays },
		historyDays:     func(context.Context) int { return DefaultHistoryDays },
		locks:           map[string]chan struct{}{},
		kick:            make(chan string, 64),
	}
}

// SetLocation sets the source of the platform time zone (SettingsGeo).
func (s *Store) SetLocation(loc func() *time.Location) {
	s.loc = func() *time.Location {
		if l := loc(); l != nil {
			return l
		}
		return time.Local
	}
}

// SetBus sets the bus completions are announced on (KindTaskCompleted).
func (s *Store) SetBus(b *events.Bus) { s.bus = b }

// SetDoneVisibleDays sets the source of tasks.done_visible_days.
func (s *Store) SetDoneVisibleDays(days func(context.Context) int) { s.doneVisibleDays = days }

// SetHistoryDays sets the source of tasks.history_days.
func (s *Store) SetHistoryDays(days func(context.Context) int) { s.historyDays = days }

// Today returns the current date in the platform time zone.
func (s *Store) Today() Date { return DateOf(s.now(), s.loc()) }

// NextDay returns the instant today ends in the platform time zone (when
// "today" of views and widgets changes).
func (s *Store) NextDay() time.Time { return s.Today().AddDays(1).In(s.loc()) }

// UntilNextDay returns how long until NextDay by the server's clock, so a
// client whose clock differs can still wait the right time.
func (s *Store) UntilNextDay() time.Duration {
	now := s.now()
	return DateOf(now, s.loc()).AddDays(1).In(s.loc()).Sub(now)
}

type rowScanner interface{ Scan(dest ...any) error }

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// validHHMM reports whether v is a time of day HH:MM.
func validHHMM(v string) bool {
	_, err := time.Parse("15:04", v)
	return err == nil && len(v) == 5
}

func exists(ctx context.Context, q queryer, table, id string) (bool, error) {
	var n int
	// table is one of the constant names below, never user input.
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

// ---- Lists ----

const listCols = `id, name, icon, COALESCE(area_id,''), COALESCE(person_id,''), notify_due,
	notify_overdue_time, created_at, updated_at, source_kind, plugin_id, external_id, sync_error, has_due_dates`

func scanList(r rowScanner) (List, error) {
	var l List
	var notify, hasDue int
	var created, updated string
	if err := r.Scan(&l.ID, &l.Name, &l.Icon, &l.AreaID, &l.PersonID, &notify, &l.NotifyOverdueTime, &created, &updated,
		&l.SourceKind, &l.PluginID, &l.ExternalID, &l.SyncError, &hasDue); err != nil {
		return List{}, err
	}
	l.HasDueDates = hasDue != 0
	l.NotifyDue = notify != 0
	l.CreatedAt, _ = store.ParseTime(created)
	l.UpdatedAt, _ = store.ParseTime(updated)
	return l, nil
}

// sortLists orders lists by name (natural, case-insensitive), then id.
func sortLists(ls []List) {
	slices.SortFunc(ls, func(a, b List) int {
		if c := devices.NaturalCompare(a.Name, b.Name); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// ListLists returns all lists by name.
func (s *Store) ListLists(ctx context.Context) ([]List, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+listCols+` FROM task_lists`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []List{}
	for rows.Next() {
		l, err := scanList(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sortLists(out)
	return out, nil
}

// GetList returns a list or ErrNotFound.
func (s *Store) GetList(ctx context.Context, id string) (List, error) {
	l, err := scanList(s.db.QueryRowContext(ctx, `SELECT `+listCols+` FROM task_lists WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return List{}, ErrNotFound
	}
	return l, err
}

// normalizeList trims and checks the editable fields of l, filling the
// default of an empty icon. An empty overdue time turns the overdue digest
// off.
func (s *Store) normalizeList(ctx context.Context, l *List) error {
	l.Name = strings.TrimSpace(l.Name)
	if n := utf8.RuneCountInString(l.Name); n < 1 || n > MaxNameLen {
		return invalid("name")
	}
	l.Icon = strings.TrimSpace(l.Icon)
	if l.Icon == "" {
		l.Icon = DefaultIcon
	}
	if len(l.Icon) > MaxIconLen {
		return invalid("icon")
	}
	if l.NotifyOverdueTime != "" && !validHHMM(l.NotifyOverdueTime) {
		return invalid("notify_overdue_time")
	}
	if l.AreaID != "" {
		if ok, err := exists(ctx, s.db, "areas", l.AreaID); err != nil {
			return err
		} else if !ok {
			return invalid("area_id")
		}
	}
	if l.PersonID != "" {
		l.PersonID = s.ResolveUserRef(ctx, l.PersonID)
		if ok, err := exists(ctx, s.db, "users", l.PersonID); err != nil {
			return err
		} else if !ok {
			return invalid("person_id")
		}
	}
	return nil
}

// CreateList creates a list from the name, icon, area, person and
// notification fields of l (an empty icon takes the default, an empty
// overdue time is no digest).
func (s *Store) CreateList(ctx context.Context, l List) (List, error) {
	if err := s.normalizeList(ctx, &l); err != nil {
		return List{}, err
	}
	now := s.now()
	l.ID = ids.New()
	_, err := s.db.ExecContext(ctx, `INSERT INTO task_lists(id, name, icon, area_id, person_id, notify_due,
		notify_overdue_time, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?)`,
		l.ID, l.Name, l.Icon, nullStr(l.AreaID), nullStr(l.PersonID), b2i(l.NotifyDue), l.NotifyOverdueTime,
		store.FormatTime(now), store.FormatTime(now))
	if err != nil {
		return List{}, err
	}
	return s.GetList(ctx, l.ID)
}

// UpdateList replaces the editable fields of the list l.ID.
func (s *Store) UpdateList(ctx context.Context, l List) (List, error) {
	if err := s.normalizeList(ctx, &l); err != nil {
		return List{}, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE task_lists SET name = ?, icon = ?, area_id = ?, person_id = ?,
		notify_due = ?, notify_overdue_time = ?, updated_at = ? WHERE id = ?`,
		l.Name, l.Icon, nullStr(l.AreaID), nullStr(l.PersonID), b2i(l.NotifyDue), l.NotifyOverdueTime,
		store.FormatTime(s.now()), l.ID)
	if err != nil {
		return List{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return List{}, ErrNotFound
	}
	return s.GetList(ctx, l.ID)
}

// DeleteList deletes a list with its tasks, their history and its access
// list (ON DELETE CASCADE).
func (s *Store) DeleteList(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM task_lists WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.dropLock(id)
	return nil
}

// ---- Access ----

// loadAccess returns the access entries by list id, of one list or (with
// listID "") of all lists; user entries first, then role entries, each by
// id.
func loadAccess(ctx context.Context, q queryer, listID string) (map[string][]AccessEntry, error) {
	query := `SELECT list_id, COALESCE(user_id,''), COALESCE(role_id,''), level FROM task_list_access`
	args := []any{}
	if listID != "" {
		query += ` WHERE list_id = ?`
		args = append(args, listID)
	}
	rows, err := q.QueryContext(ctx, query+` ORDER BY user_id IS NULL, user_id, role_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]AccessEntry{}
	for rows.Next() {
		var id string
		var e AccessEntry
		if err := rows.Scan(&id, &e.UserID, &e.RoleID, &e.Level); err != nil {
			return nil, err
		}
		out[id] = append(out[id], e)
	}
	return out, rows.Err()
}

// Access returns the access list of a list: user entries first, then role
// entries, each by id. A missing list is ErrNotFound.
func (s *Store) Access(ctx context.Context, listID string) ([]AccessEntry, error) {
	if ok, err := exists(ctx, s.db, "task_lists", listID); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNotFound
	}
	m, err := loadAccess(ctx, s.db, listID)
	if err != nil {
		return nil, err
	}
	if m[listID] == nil {
		return []AccessEntry{}, nil
	}
	return m[listID], nil
}

// AllAccess returns the access list of every list by list id; a list
// without entries maps to an empty slice.
func (s *Store) AllAccess(ctx context.Context) (map[string][]AccessEntry, error) {
	lists, err := s.ListLists(ctx)
	if err != nil {
		return nil, err
	}
	m, err := loadAccess(ctx, s.db, "")
	if err != nil {
		return nil, err
	}
	out := make(map[string][]AccessEntry, len(lists))
	for _, l := range lists {
		out[l.ID] = m[l.ID]
		if out[l.ID] == nil {
			out[l.ID] = []AccessEntry{}
		}
	}
	return out, nil
}

// SetAccess replaces the access list of a list. Each entry names exactly
// one existing user or role, once, with a valid level; otherwise
// ErrInvalid and nothing changes.
func (s *Store) SetAccess(ctx context.Context, listID string, entries []AccessEntry) error {
	seen := map[string]bool{}
	for _, e := range entries {
		if (e.UserID == "") == (e.RoleID == "") || !e.Level.Valid() {
			return invalid("access")
		}
		key := "u" + e.UserID + "r" + e.RoleID
		if seen[key] {
			return invalid("access")
		}
		seen[key] = true
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if ok, err := exists(ctx, tx, "task_lists", listID); err != nil {
			return err
		} else if !ok {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM task_list_access WHERE list_id = ?`, listID); err != nil {
			return err
		}
		for _, e := range entries {
			table, id := "users", e.UserID
			if e.RoleID != "" {
				table, id = "roles", e.RoleID
			}
			if ok, err := exists(ctx, tx, table, id); err != nil {
				return err
			} else if !ok {
				return invalid("access")
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO task_list_access(list_id, user_id, role_id, level)
				VALUES (?,?,?,?)`, listID, nullStr(e.UserID), nullStr(e.RoleID), string(e.Level)); err != nil {
				return err
			}
		}
		return nil
	})
}

// ---- Tasks ----

const taskCols = `id, list_id, title, notes, COALESCE(due_date,''), COALESCE(due_time,''),
	COALESCE(assignee_id,''), recurrence, rotation, done_at, COALESCE(done_by,''), COALESCE(created_by,''),
	created_at, updated_at, external_id, external_recurring, assign_name, assign_email, needs_assignment, assign_source`

func scanTask(r rowScanner) (Task, error) {
	var t Task
	var rule, rotation, created, updated string
	var doneAt sql.NullString
	var extRecurring, needs int
	if err := r.Scan(&t.ID, &t.ListID, &t.Title, &t.Notes, &t.DueDate, &t.DueTime, &t.AssigneeID,
		&rule, &rotation, &doneAt, &t.DoneBy, &t.CreatedBy, &created, &updated, &t.ExternalID, &extRecurring,
		&t.AssignName, &t.AssignEmail, &needs, &t.AssignSource); err != nil {
		return Task{}, err
	}
	t.ExternalRecurring = extRecurring != 0
	t.NeedsAssignment = needs != 0
	var err error
	if t.Rule, err = ParseRule(rule); err != nil {
		return Task{}, err
	}
	if rotation != "" {
		if err := json.Unmarshal([]byte(rotation), &t.Rotation); err != nil {
			return Task{}, err
		}
	}
	if doneAt.Valid {
		at, _ := store.ParseTime(doneAt.String)
		t.DoneAt = &at
	}
	t.CreatedAt, _ = store.ParseTime(created)
	t.UpdatedAt, _ = store.ParseTime(updated)
	return t, nil
}

// compareTasks is the standard order: open tasks before completed ones;
// open by due date (the overdue ones come first that way, undated last),
// then due time (untimed after timed ones of the day), then title
// (natural, case-insensitive); completed ones newest first; finally id.
func compareTasks(a, b Task) int {
	if (a.DoneAt == nil) != (b.DoneAt == nil) {
		if a.DoneAt == nil {
			return -1
		}
		return 1
	}
	if a.DoneAt != nil {
		if c := b.DoneAt.Compare(*a.DoneAt); c != 0 {
			return c
		}
	} else {
		if c := cmpEmptyLast(a.DueDate, b.DueDate); c != 0 {
			return c
		}
		if c := cmpEmptyLast(a.DueTime, b.DueTime); c != 0 {
			return c
		}
	}
	if c := devices.NaturalCompare(a.Title, b.Title); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

// SortTasks orders tasks in the standard order of compareTasks (also across
// several lists, for the combined view).
func SortTasks(ts []Task) { slices.SortFunc(ts, compareTasks) }

func cmpEmptyLast(a, b string) int {
	if (a == "") != (b == "") {
		if a == "" {
			return 1
		}
		return -1
	}
	return cmp.Compare(a, b)
}

// ListTasks returns the tasks of a list in the standard order: the open
// ones, and with includeDone also the completed one-off tasks done within
// the last tasks.done_visible_days days before today.
func (s *Store) ListTasks(ctx context.Context, listID string, includeDone bool, today Date) ([]Task, error) {
	query := `SELECT ` + taskCols + ` FROM tasks WHERE list_id = ? AND (done_at IS NULL`
	args := []any{listID}
	if includeDone {
		days := max(s.doneVisibleDays(ctx), 0)
		query += ` OR done_at >= ?`
		args = append(args, store.FormatTime(today.AddDays(-days).In(s.loc())))
	}
	rows, err := s.db.QueryContext(ctx, query+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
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

// GetTask returns a task or ErrNotFound.
func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	t, err := scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	return t, err
}

// normalizeTask trims and checks the editable fields of t. A rotation
// without assignee starts with its first person.
func (s *Store) normalizeTask(ctx context.Context, t *Task) error {
	t.Title = strings.TrimSpace(t.Title)
	if n := utf8.RuneCountInString(t.Title); n < 1 || n > MaxTitleLen {
		return invalid("title")
	}
	if utf8.RuneCountInString(t.Notes) > MaxNotesLen {
		return invalid("notes")
	}
	if t.DueDate != "" {
		if _, err := ParseDate(t.DueDate); err != nil {
			return invalid("due_date")
		}
	}
	if t.DueTime != "" && (t.DueDate == "" || !validHHMM(t.DueTime)) {
		return invalid("due_time")
	}
	if t.Rule != nil {
		if err := t.Rule.Validate(); err != nil {
			return err
		}
		if t.DueDate == "" {
			return invalid("due_date")
		}
	}
	if len(t.Rotation) > 0 && t.Rule == nil {
		return invalid("rotation")
	}
	if len(t.Rotation) > MaxRotation {
		return invalid("rotation")
	}
	seen := map[string]bool{}
	for i, p := range t.Rotation {
		if p != "" {
			p = s.ResolveUserRef(ctx, p)
			t.Rotation[i] = p
		}
		if p == "" || seen[p] {
			return invalid("rotation")
		}
		seen[p] = true
		if ok, err := exists(ctx, s.db, "users", p); err != nil {
			return err
		} else if !ok {
			return invalid("rotation")
		}
	}
	if t.AssigneeID == "" && len(t.Rotation) > 0 {
		t.AssigneeID = t.Rotation[0]
	}
	if t.AssigneeID != "" {
		t.AssigneeID = s.ResolveUserRef(ctx, t.AssigneeID)
		if ok, err := exists(ctx, s.db, "users", t.AssigneeID); err != nil {
			return err
		} else if !ok {
			return invalid("assignee_id")
		}
	}
	return nil
}

func ruleJSON(r *Rule) string {
	if r == nil {
		return ""
	}
	return r.JSON()
}

func rotationJSON(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	b, _ := json.Marshal(ids)
	return string(b)
}

// CreateTask creates a task in t.ListID (ErrNotFound if the list does not
// exist) from its editable fields and CreatedBy.
func (s *Store) CreateTask(ctx context.Context, t Task) (Task, error) {
	l, err := s.GetList(ctx, t.ListID)
	if err != nil {
		return Task{}, err
	}
	if l.IsPlugin() {
		return s.createPluginTask(ctx, l, t)
	}
	if err := s.normalizeTask(ctx, &t); err != nil {
		return Task{}, err
	}
	now := store.FormatTime(s.now())
	t.ID = ids.New()
	_, err = s.db.ExecContext(ctx, `INSERT INTO tasks(id, list_id, title, notes, due_date, due_time, assignee_id,
		recurrence, rotation, created_by, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.ID, t.ListID, t.Title, t.Notes, nullStr(t.DueDate), nullStr(t.DueTime), nullStr(t.AssigneeID),
		ruleJSON(t.Rule), rotationJSON(t.Rotation), nullStr(t.CreatedBy), now, now)
	if err != nil {
		return Task{}, err
	}
	return s.GetTask(ctx, t.ID)
}

// UpdateTask replaces the editable fields of the task t.ID: title, notes,
// due date and time, assignee, rule and rotation. The list, the completion
// state (except below) and the creator stay. Setting a rule clears the
// completion of a done one-off task: a recurring task is never "done", it
// advances instead.
func (s *Store) UpdateTask(ctx context.Context, t Task) (Task, error) {
	return s.UpdateTaskIfUnchanged(ctx, t, time.Time{})
}

// UpdateTaskIfUnchanged is UpdateTask that only writes while the task's
// updated_at is still expected (zero: no check); otherwise it is
// ErrConflict and nothing changes. An edit based on an older version so
// cannot roll back a completion (due date, person on duty) or another
// edit made meanwhile.
func (s *Store) UpdateTaskIfUnchanged(ctx context.Context, t Task, expected time.Time) (Task, error) {
	if l, ok, err := s.pluginListOfTask(ctx, t.ID); err != nil {
		return Task{}, err
	} else if ok {
		return s.updatePluginTask(ctx, l, t, expected)
	}
	if err := s.normalizeTask(ctx, &t); err != nil {
		return Task{}, err
	}
	query := `UPDATE tasks SET title = ?, notes = ?, due_date = ?, due_time = ?,
		assignee_id = ?, needs_assignment = CASE WHEN ? <> '' THEN 0 ELSE needs_assignment END,
		recurrence = ?, rotation = ?, updated_at = ?,
		done_at = CASE WHEN ? THEN NULL ELSE done_at END, done_by = CASE WHEN ? THEN NULL ELSE done_by END
		WHERE id = ?`
	args := []any{t.Title, t.Notes, nullStr(t.DueDate), nullStr(t.DueTime), nullStr(t.AssigneeID), t.AssigneeID,
		ruleJSON(t.Rule), rotationJSON(t.Rotation), store.FormatTime(s.now()), b2i(t.Rule != nil), b2i(t.Rule != nil), t.ID}
	if !expected.IsZero() {
		query += ` AND updated_at = ?`
		args = append(args, store.FormatTime(expected))
	}
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return Task{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if expected.IsZero() {
			return Task{}, ErrNotFound
		}
		if ok, err := exists(ctx, s.db, "tasks", t.ID); err != nil {
			return Task{}, err
		} else if !ok {
			return Task{}, ErrNotFound
		}
		return Task{}, ErrConflict
	}
	return s.GetTask(ctx, t.ID)
}

// pluginListOfTask returns the plugin list a task belongs to (ok false for
// a local task; a missing task is ErrNotFound only when it is needed, the
// callers find out themselves).
func (s *Store) pluginListOfTask(ctx context.Context, taskID string) (List, bool, error) {
	var listID string
	err := s.db.QueryRowContext(ctx, `SELECT list_id FROM tasks WHERE id = ? AND external_id <> ''`, taskID).Scan(&listID)
	if errors.Is(err, sql.ErrNoRows) {
		return List{}, false, nil
	}
	if err != nil {
		return List{}, false, err
	}
	l, err := s.GetList(ctx, listID)
	return l, err == nil, err
}

// DeleteTask deletes a task with its history and sent reminders; a task of
// a plugin list is deleted in the plugin first.
func (s *Store) DeleteTask(ctx context.Context, id string) error {
	if l, ok, err := s.pluginListOfTask(ctx, id); err != nil {
		return err
	} else if ok {
		t, err := s.GetTask(ctx, id)
		if err != nil {
			return err
		}
		return s.deletePluginTask(ctx, l, t)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListCount is the number of open tasks of a list and how many of them
// are overdue (due before today).
type ListCount struct {
	Open, Overdue int
}

// ListCounts returns the ListCount of every list having open tasks.
func (s *Store) ListCounts(ctx context.Context, today Date) (map[string]ListCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT list_id, COUNT(*),
		COALESCE(SUM(due_date IS NOT NULL AND due_date < ?), 0) FROM tasks WHERE done_at IS NULL GROUP BY list_id`,
		today.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ListCount{}
	for rows.Next() {
		var id string
		var c ListCount
		if err := rows.Scan(&id, &c.Open, &c.Overdue); err != nil {
			return nil, err
		}
		out[id] = c
	}
	return out, rows.Err()
}

// RecurringLists returns the ids of the lists that hold recurring tasks
// (the cleaning plan of the Aufgaben dashboard shows those).
func (s *Store) RecurringLists(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT list_id FROM tasks WHERE recurrence <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// ResolveUserRef maps a reference to a user: a user id stays; an id of a
// helper person (older automations, backups and clients) becomes the user
// linked to that person; anything else stays as it is (and fails validation
// where it is used).
func (s *Store) ResolveUserRef(ctx context.Context, id string) string {
	return resolveUserRef(ctx, s.db, id)
}

func resolveUserRef(ctx context.Context, q queryer, id string) string {
	if id == "" {
		return ""
	}
	if ok, err := exists(ctx, q, "users", id); err != nil || ok {
		return id
	}
	var uid sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT user_id FROM helper_persons WHERE id = ?`, id).Scan(&uid); err == nil && uid.Valid {
		return uid.String
	}
	return id
}

// UserNames maps user ids to display names (the assignees of views).
func (s *Store) UserNames(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, display_name FROM users`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// AssignableUser is a user a task can be assigned to.
type AssignableUser struct{ ID, Name string }

// AssignableUsers returns the enabled persons (no service accounts) by
// display name, then id.
func (s *Store) AssignableUsers(ctx context.Context) ([]AssignableUser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, display_name FROM users WHERE kind = 'person' AND disabled = 0
		ORDER BY lower(trim(display_name)), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AssignableUser
	for rows.Next() {
		var u AssignableUser
		if err := rows.Scan(&u.ID, &u.Name); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
