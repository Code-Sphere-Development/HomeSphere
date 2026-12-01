// Package calendar keeps calendar sources (CalDAV accounts, ICS
// subscriptions), their calendars with per-user access, the raw copy of the
// calendar objects and the occurrences computed from them for a window
// around now.
package calendar

import (
	"errors"
	"fmt"
	"time"
)

// Errors returned by Store.
var (
	ErrNotFound = errors.New("calendar: not found")
	ErrInvalid  = errors.New("calendar: invalid")
	// ErrLimit: 20 sources or 50 calendars would be exceeded.
	ErrLimit = errors.New("calendar: limit reached")
	// ErrSecretUnreadable: the stored password cannot be opened (database
	// restored without its secret key).
	ErrSecretUnreadable = errors.New("calendar: secret unreadable")
)

// invalid is ErrInvalid naming the offending field.
func invalid(field string) error { return fmt.Errorf("%w: %s", ErrInvalid, field) }

// Limits (spec §5, §7).
const (
	MaxSources     = 20
	MaxCalendars   = 50
	MaxObjects     = 5000    // calendar objects per calendar
	MaxObjectBytes = 1 << 20 // stored ICS data of one object

	// MaxOccurrencesPerCalendar is the total occurrence budget of a calendar
	// within the window (on top of 1000 per event).
	MaxOccurrencesPerCalendar = 50000
	MaxNameLen                = 100 // source name
	MaxCalNameLen             = 80  // calendar name
	MaxURLLen                 = 2000
	MaxUserLen                = 200
	MaxPasswordLen            = 500

	DefaultIntervalMin = 15
	MinIntervalMin     = 5
	MaxIntervalMin     = 1440

	WindowBack    = 30 * 24 * time.Hour
	WindowForward = 400 * 24 * time.Hour
)

// Window is the range occurrences are materialised for: 30 days before to
// 400 days after now. The CalDAV time-range query uses the same range.
func Window(now time.Time) (from, to time.Time) {
	return now.Add(-WindowBack), now.Add(WindowForward)
}

// Source kinds.
const (
	KindCalDAV = "caldav"
	KindICS    = "ics"
	// KindPlugin: the calendars of a plugin that provides calendars (see
	// plugin.go); Source.PluginID names it, URL and password are empty.
	KindPlugin = "plugin"
)

// Object problems (the values of ical.Problem*), highest priority first.
const (
	ProblemRRuleUnsupported = "rrule_unsupported"
	ProblemTruncated        = "truncated"
	ProblemTZUnknown        = "tz_unknown"
)

// Level is the access level of a subject on a calendar.
type Level string

// Levels in ascending order: view < edit.
const (
	LevelNone Level = ""
	LevelView Level = "view"
	LevelEdit Level = "edit"
)

func (l Level) rank() int {
	switch l {
	case LevelView:
		return 1
	case LevelEdit:
		return 2
	}
	return 0
}

// AtLeast reports whether l grants at least o.
func (l Level) AtLeast(o Level) bool { return l.rank() >= o.rank() }

// Valid reports whether l is a level an access entry may grant.
func (l Level) Valid() bool { return l.rank() > 0 }

// Source is a CalDAV account or an ICS subscription. The password is never
// part of it; HasSecret tells whether one is stored.
type Source struct {
	ID, Kind, Name, URL, Username string
	PluginID                      string // KindPlugin only
	HasSecret                     bool
	IntervalMin                   int
	LastSyncAt                    *time.Time
	LastError                     string // error class, "" = last sync ok
	CreatedAt, UpdatedAt          time.Time
}

// SourcePatch changes a source; nil fields stay. Password nil keeps the
// stored one, "" clears it.
type SourcePatch struct {
	Name, URL, Username, Password *string
	IntervalMin                   *int
}

// RemoteCalendar is a calendar found on (or chosen from) a server.
type RemoteCalendar struct {
	RemoteURL, Name, Color string
	Writable               bool
}

// Calendar is an adopted calendar of a source.
type Calendar struct {
	ID, SourceID, RemoteURL, Name, Color, CTag string
	Writable                                   bool
	CreatedAt, UpdatedAt                       time.Time
}

// CalendarPatch changes name and color of a calendar; nil fields stay.
type CalendarPatch struct{ Name, Color *string }

// CalendarWithLevel is a calendar together with the subject's level.
type CalendarWithLevel struct {
	Calendar
	Level Level
}

// AccessEntry grants one user or one role (exactly one of UserID and
// RoleID is set) a level on a calendar.
type AccessEntry struct {
	UserID, RoleID string
	Level          Level
}

// Object is one calendar object (.ics resource) of a calendar. Problem is
// filled by Materialize.
type Object struct {
	Href, UID, ETag, ICS, Problem string
}

// Occurrence is one instance of an event as the API shows it (spec §9).
// For a private event and a viewer below edit, Title, Location and
// Description are empty and Private is true; the client renders the label.
// All-day occurrences have Start and End at local midnight of the platform
// zone (as instants).
type Occurrence struct {
	CalendarID   string    `json:"calendar_id"`
	UID          string    `json:"uid"`
	Key          string    `json:"occ_key"`
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	AllDay       bool      `json:"all_day"`
	Title        string    `json:"title"`
	Location     string    `json:"location"`
	Description  string    `json:"description"`
	Recurring    bool      `json:"recurring"`
	Private      bool      `json:"private"`
	Editable     bool      `json:"editable"`
	CalendarName string    `json:"calendar_name"`
	Color        string    `json:"color"`
	Href         string    `json:"-"`
}

// ChangedEvent is the payload of events.KindCalendarsChanged: calendars or
// their occurrences changed. Before holds the access entries a calendar had
// before the change, for calendars deleted or whose access list was
// replaced, so the ones who could see it until now are told as well.
type ChangedEvent struct {
	CalendarIDs []string
	Before      map[string][]AccessEntry
}
