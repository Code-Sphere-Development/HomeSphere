// Package tasks keeps task lists (cleaning plans, to-dos) with their
// three-level access lists, one-off and recurring tasks, and computes the
// next due date of a recurring task.
package tasks

import (
	"errors"
	"fmt"
	"time"
)

// Errors returned by Store.
var (
	ErrNotFound = errors.New("tasks: not found")
	ErrInvalid  = errors.New("tasks: invalid")
	// ErrForbidden: the subject sees the list but lacks the level the
	// operation needs (without view, callers get ErrNotFound instead).
	ErrForbidden = errors.New("tasks: forbidden")
	// ErrAlreadyDone: the task is no longer due on the expected date (it
	// was completed or changed meanwhile), or a one-off task is done.
	ErrAlreadyDone = errors.New("tasks: already done")
	// ErrUndoExpired: there is no completion within the undo window.
	ErrUndoExpired = errors.New("tasks: undo expired")
	// ErrConflict: the task changed since the version an edit was based
	// on (its updated_at differs from the expected one).
	ErrConflict = errors.New("tasks: conflict")
	// ErrSourceUnavailable: the list belongs to a plugin that is not
	// reachable (disabled, removed, not connected, timed out); the list is
	// read-only until it is back.
	ErrSourceUnavailable = errors.New("tasks: source unavailable")
	// ErrSource: the plugin refused or failed the operation; the mirror is
	// unchanged.
	ErrSource = errors.New("tasks: source failed")
)

// invalid is ErrInvalid naming the offending request field; the API shows
// the text after "tasks: invalid: " to the user.
func invalid(field string) error { return fmt.Errorf("%w: %s", ErrInvalid, field) }

// Level is the access level of a subject on a task list.
type Level string

// Levels in ascending order: view < complete < edit.
const (
	LevelNone     Level = ""
	LevelView     Level = "view"
	LevelComplete Level = "complete"
	LevelEdit     Level = "edit"
)

func (l Level) rank() int {
	switch l {
	case LevelView:
		return 1
	case LevelComplete:
		return 2
	case LevelEdit:
		return 3
	}
	return 0
}

// AtLeast reports whether l grants at least o.
func (l Level) AtLeast(o Level) bool { return l.rank() >= o.rank() }

// Valid reports whether l is one of the levels an access entry may grant.
func (l Level) Valid() bool { return l.rank() > 0 }

// Sources of a list (List.SourceKind).
const (
	SourceLocal  = "local"
	SourcePlugin = "plugin"
)

// List is a task list. AreaID and PersonID (a user) are optional (""). A list of
// SourceKind plugin mirrors the list ExternalID of the plugin PluginID
// (the plugin stays the truth, see plugin.go); SyncError is the error
// class of its last reconciliation ("" = fine).
type List struct {
	ID, Name, Icon, AreaID, PersonID string
	SourceKind, PluginID, ExternalID string
	SyncError                        string
	// HasDueDates is false for plugin checklists (items without due dates).
	HasDueDates bool
	// NotifyDue sends a reminder when a task becomes due;
	// NotifyOverdueTime (HH:MM) is the time of the daily overdue digest.
	NotifyDue            bool
	NotifyOverdueTime    string
	CreatedAt, UpdatedAt time.Time
}

// ListWithLevel is a list together with the subject's level on it.
type ListWithLevel struct {
	List
	Level Level
}

// IsPlugin reports whether the list mirrors a plugin's list.
func (l List) IsPlugin() bool { return l.SourceKind == SourcePlugin }

// Task is a one-off (Rule nil) or recurring task. DueDate is a local date
// of the platform time zone (YYYY-MM-DD, "" = undated), DueTime HH:MM or
// "". AssigneeID and Rotation hold user ids (the users taking turns); DoneAt is set on
// completed one-off tasks only (a recurring task advances instead).
type Task struct {
	ID, ListID, Title, Notes, DueDate, DueTime, AssigneeID string
	Rule                                                   *Rule
	Rotation                                               []string
	DoneAt                                                 *time.Time
	DoneBy, CreatedBy                                      string
	CreatedAt, UpdatedAt                                   time.Time
	// ExternalID is the ID of the task in the plugin of a plugin list ("":
	// local task); ExternalRecurring: the source repeats the task (the
	// task then has no Rule).
	ExternalID        string
	ExternalRecurring bool
	// AssignName and AssignEmail are what the source (or, after the
	// migration from helper persons, the earlier person) named as the
	// responsible one. NeedsAssignment: no unique user could be matched,
	// someone has to assign the task (a manual assignment clears it).
	// AssignSource identifies the assignee the source last reported: a
	// manual assignment stays until the source reports another one.
	AssignName, AssignEmail, AssignSource string
	NeedsAssignment                       bool
}

// AccessEntry grants one user or one role (exactly one of UserID and
// RoleID is set) a level on a list.
type AccessEntry struct {
	UserID, RoleID string
	Level          Level
}

// Date is a calendar date without time and zone. The zero value is "no
// date".
type Date struct {
	Y int
	M time.Month
	D int
}

// dateLayout is the stored and transferred form of a Date.
const dateLayout = "2006-01-02"

// NewDate returns the date, normalizing overflowing months and days the
// way time.Date does (January 32 is February 1).
func NewDate(y int, m time.Month, d int) Date {
	return DateOf(time.Date(y, m, d, 0, 0, 0, 0, time.UTC), time.UTC)
}

// DateOf returns the calendar date of t in loc.
func DateOf(t time.Time, loc *time.Location) Date {
	y, m, d := t.In(loc).Date()
	return Date{y, m, d}
}

// ParseDate parses YYYY-MM-DD; it rejects dates that do not exist.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return Date{}, err
	}
	return DateOf(t, time.UTC), nil
}

// String returns YYYY-MM-DD, "" for the zero Date.
func (d Date) String() string {
	if d.IsZero() {
		return ""
	}
	return d.utc().Format(dateLayout)
}

// IsZero reports whether d is "no date".
func (d Date) IsZero() bool { return d == Date{} }

func (d Date) utc() time.Time { return time.Date(d.Y, d.M, d.D, 0, 0, 0, 0, time.UTC) }

// In returns the start of the day d in loc.
func (d Date) In(loc *time.Location) time.Time { return time.Date(d.Y, d.M, d.D, 0, 0, 0, 0, loc) }

// AddDays returns d plus n days (n may be negative).
func (d Date) AddDays(n int) Date { return NewDate(d.Y, d.M, d.D+n) }

// Weekday returns the day of the week of d.
func (d Date) Weekday() time.Weekday { return d.utc().Weekday() }

// Compare returns -1, 0 or +1 when d is before, equal to or after o.
func (d Date) Compare(o Date) int { return d.utc().Compare(o.utc()) }

// Before reports whether d is before o.
func (d Date) Before(o Date) bool { return d.Compare(o) < 0 }

// After reports whether d is after o.
func (d Date) After(o Date) bool { return d.Compare(o) > 0 }

// daysUntil returns the number of days from d to o (negative if o is
// earlier). Both are UTC midnights, so there is no DST to account for.
func (d Date) daysUntil(o Date) int { return int(o.utc().Sub(d.utc()) / (24 * time.Hour)) }

// daysIn returns the number of days of month m in year y.
func daysIn(y int, m time.Month) int { return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day() }

// clampedDate returns day d of the month, or the month's last day if the
// month is shorter (the 31st in April is April 30, Feb 29 in 2027 is Feb 28).
func clampedDate(y int, m time.Month, d int) Date {
	if n := daysIn(y, m); d > n {
		d = n
	}
	return Date{y, m, d}
}

// ChangedEvent is the payload of events.KindTasksChanged: lists or their
// tasks changed. Before holds the access entries a list had before the
// change, for lists deleted or whose access list was replaced, so the ones
// who could see it until now are told as well.
type ChangedEvent struct {
	ListIDs []string
	Before  map[string][]AccessEntry
}

// CompletedEvent is the payload of events.KindTaskCompleted: the task as
// it was due (DueDate "" for an undated one-off task), PersonID the user
// on duty and DoneBy the user who completed it.
type CompletedEvent struct {
	ListID, TaskID, Title, DueDate, PersonID, DoneBy string
}
