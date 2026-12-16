package pluginsdk

import (
	"context"
	"encoding/json"
	"time"
	"unicode"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// Provider kinds (ProviderRequest.kind, plugin.yaml provides:).
const (
	ProvideTasks    = "tasks"
	ProvideCalendar = "calendar"
)

// Operations of kind tasks. Request and result types are the ones below;
// all payloads are JSON.
const (
	OpTaskLists      = "lists"      // -> []TaskList
	OpTaskItems      = "items"      // ItemsRequest -> []TaskItem
	OpTaskCreate     = "create"     // CreateTaskRequest -> TaskItem
	OpTaskUpdate     = "update"     // UpdateTaskRequest -> TaskItem
	OpTaskDelete     = "delete"     // DeleteTaskRequest -> null
	OpTaskComplete   = "complete"   // CompleteTaskRequest -> TaskItem
	OpTaskUncomplete = "uncomplete" // CompleteTaskRequest -> TaskItem
)

// Operations of kind calendar. The write operations are sent only for
// calendars the plugin reported with Writable (see CalendarWriter); a plugin
// without the interface answers "unsupported".
const (
	OpCalendars   = "calendars"   // -> []CalendarInfo
	OpOccurrences = "occurrences" // OccurrencesRequest -> []Occurrence

	OpEventCreate = "create_event" // CreateEventRequest -> CreatedEvent
	OpEventUpdate = "update_event" // UpdateEventRequest -> null
	OpEventDelete = "delete_event" // DeleteEventRequest -> null
)

// Error codes a CalendarWriter answers with (an *Error, see Errorf); the
// core turns them into the conflict, read-only and recurring answers of the
// calendar API. Any other code is a failure of the source.
const (
	CodeEventConflict  = "conflict"  // changed (or gone) in the source meanwhile
	CodeEventNotFound  = "not_found" // no such event: treated like a conflict
	CodeEventReadOnly  = "read_only" // the calendar or event cannot be written
	CodeEventRecurring = "recurring" // a recurring event cannot be changed
)

// CodeAuthFailed is the code any provider operation (calendars,
// occurrences, writes) answers with when the sign-in at the service behind
// the plugin is gone, expired or refused (for example a revoked or expired
// refresh token): the administrator has to connect the account again in the
// plugin. The core shows the source as "sign-in expired" (error class
// plugin_auth) instead of a generic plugin error.
const CodeAuthFailed = "auth_failed"

// TaskList is a list of a task source. HasDueDates is false for plain
// checklists (items without due dates).
type TaskList struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	HasDueDates bool   `json:"has_due_dates"`
}

// TaskCompletion is one completion of a task made in the source: Planned
// names the occurrence that was completed (the due date "YYYY-MM-DD" or, with
// a due time, "YYYY-MM-DDTHH:MM"; empty for an item without due date) and
// DoneAt when it was completed. The pair identifies the completion: the core
// remembers it, so every completion fires task_completed exactly once, also
// after a restart.
type TaskCompletion struct {
	Planned string    `json:"planned"`
	DoneAt  time.Time `json:"done_at"`
}

// TaskItem is one task. DueDate is a date (YYYY-MM-DD), DueTime a time of
// day (HH:MM); both are wall-clock values in the time zone of the core
// (no zone), DueTime needs DueDate. Recurring only says the source repeats the
// task: the core shows it and Complete/Uncomplete go to the source, the next
// due date arrives with the next report of Items. DoneAt (RFC 3339) is the
// time of completion of a Done item; the core uses "now" if it is absent.
//
// Completions are the last completions of the item in the source (a few
// are enough, newest first or in any order). The core announces each one
// it has not seen yet exactly once (task_completed); moving a due date is
// never a completion. A nil Completions (the field is "null" in JSON) means
// the plugin does not report completions: the core then falls back to
// guessing (done turned on, or the due date of an open recurring item moved
// forward). An empty, non-nil slice means "no completions" and never
// guesses. Initialize it, e.g. Completions: []pluginsdk.TaskCompletion{}.
//
// Assignee (optional) names who is responsible for the item in the source.
// The core assigns the task to the one user whose e-mail (user name) or name
// (display name, user name) matches, ignoring case; without exactly one match
// the task is left unassigned and marked "assignment needed" for an
// administrator. A manual assignment in the core stays until the source
// reports a different Assignee. Omit it (or leave both fields empty) when the
// source has no assignee.
type TaskItem struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Notes       string           `json:"notes"`
	DueDate     string           `json:"due_date,omitempty"`
	DueTime     string           `json:"due_time,omitempty"`
	Recurring   bool             `json:"recurring"`
	Done        bool             `json:"done"`
	DoneAt      *time.Time       `json:"done_at,omitempty"`
	Completions []TaskCompletion `json:"completions"`
	Assignee    *TaskAssignee    `json:"assignee,omitempty"`
}

// TaskAssignee is the responsible person of a TaskItem as the source knows
// them; either field may be empty.
type TaskAssignee struct {
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
}

// ItemsRequest asks for all open items of a list and its recent completions.
type ItemsRequest struct {
	ListID string `json:"list_id"`
}

// CreateTaskRequest creates an item.
type CreateTaskRequest struct {
	ListID  string `json:"list_id"`
	Title   string `json:"title"`
	Notes   string `json:"notes"`
	DueDate string `json:"due_date,omitempty"`
	DueTime string `json:"due_time,omitempty"`
}

// UpdateTaskRequest changes an item; a nil field stays, an empty string
// clears DueDate and DueTime (and sets Notes to empty).
type UpdateTaskRequest struct {
	ListID  string  `json:"list_id"`
	ID      string  `json:"id"`
	Title   *string `json:"title,omitempty"`
	Notes   *string `json:"notes,omitempty"`
	DueDate *string `json:"due_date,omitempty"`
	DueTime *string `json:"due_time,omitempty"`
}

// DeleteTaskRequest deletes an item.
type DeleteTaskRequest struct {
	ListID string `json:"list_id"`
	ID     string `json:"id"`
}

// CompleteTaskRequest completes or reopens an item. Planned names the due
// occurrence of a recurring item the core completes or reopens: the due
// date ("YYYY-MM-DD") or, with a due time, "YYYY-MM-DDTHH:MM"; empty for an
// item without due date.
type CompleteTaskRequest struct {
	ListID  string `json:"list_id"`
	ID      string `json:"id"`
	Planned string `json:"planned,omitempty"`
}

// CalendarInfo is a calendar of a calendar source. Color is "#rrggbb" or
// empty. Writable is reserved for the (not yet used) event write operations.
type CalendarInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color,omitempty"`
	Writable bool   `json:"writable"`
}

// OccurrencesRequest asks for the occurrences overlapping [Start, End) of a
// calendar (RFC 3339). The core asks for 30 days back to 400 days ahead.
type OccurrencesRequest struct {
	CalendarID string    `json:"calendar_id"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
}

// Occurrence is one instance of an event; recurrences are already
// resolved by the plugin. Key identifies the instance stably (the same
// instance keeps its key between reports) and is unique per calendar. Start
// and End (End exclusive) are RFC 3339 instants, or wall-clock times without
// zone ("2006-01-02T15:04:05", read in the time zone of the core), or for
// AllDay events dates ("2006-01-02", End exclusive; a one-day event may leave
// End empty).
type Occurrence struct {
	Key         string `json:"key"`
	UID         string `json:"uid"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Location    string `json:"location,omitempty"`
	Start       string `json:"start"`
	End         string `json:"end"`
	AllDay      bool   `json:"all_day"`
	Recurring   bool   `json:"recurring"`
}

// CreateEventRequest creates an event. The core has checked the texts (title
// 1-200, location up to 200, description up to 4000 characters). A timed
// event has Start and End as RFC 3339 instants (End after Start); an all-day
// event has them as dates "2006-01-02" with End exclusive (at least one
// day later), as Occurrence reports them. Recurrence is not part of it.
type CreateEventRequest struct {
	CalendarID  string `json:"calendar_id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Location    string `json:"location,omitempty"`
	Start       string `json:"start"`
	End         string `json:"end"`
	AllDay      bool   `json:"all_day"`
}

// CreatedEvent answers a create: UID is the UID the event has in the next
// Occurrences report, which the core uses to address it afterwards.
type CreatedEvent struct {
	UID string `json:"uid"`
}

// UpdateEventRequest changes the event UID (as Occurrence.UID) of a
// calendar: only the fields that are set. Start, End and AllDay are set
// together when a time changes (then in the form CreateEventRequest
// describes, for the resulting event); an empty Location or Description
// removes it.
type UpdateEventRequest struct {
	CalendarID  string  `json:"calendar_id"`
	UID         string  `json:"uid"`
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	Location    *string `json:"location,omitempty"`
	Start       *string `json:"start,omitempty"`
	End         *string `json:"end,omitempty"`
	AllDay      *bool   `json:"all_day,omitempty"`
}

// DeleteEventRequest deletes the event UID of a calendar.
type DeleteEventRequest struct {
	CalendarID string `json:"calendar_id"`
	UID        string `json:"uid"`
}

// TaskProvider is implemented, in addition to Handler, by a plugin that
// declares provides: [tasks]. Items of lists the plugin reports appear in the
// core's task lists (the source stays the truth). Return an *Error to give a
// code; a plugin without the interface answers "unsupported".
type TaskProvider interface {
	TaskLists(ctx context.Context) ([]TaskList, error)
	TaskItems(ctx context.Context, listID string) ([]TaskItem, error)
	CreateTask(ctx context.Context, req CreateTaskRequest) (TaskItem, error)
	UpdateTask(ctx context.Context, req UpdateTaskRequest) (TaskItem, error)
	DeleteTask(ctx context.Context, listID, id string) error
	CompleteTask(ctx context.Context, req CompleteTaskRequest) (TaskItem, error)
	UncompleteTask(ctx context.Context, req CompleteTaskRequest) (TaskItem, error)
}

// CalendarProvider is implemented, in addition to Handler, by a plugin that
// declares provides: [calendar]. The core shows the occurrences in its
// calendar; it is read only unless the plugin also implements CalendarWriter
// and reports calendars with Writable.
type CalendarProvider interface {
	Calendars(ctx context.Context) ([]CalendarInfo, error)
	Occurrences(ctx context.Context, calendarID string, start, end time.Time) ([]Occurrence, error)
}

// CalendarWriter is implemented, in addition to CalendarProvider, by a plugin
// that lets the core create, change and delete one-off events of the
// calendars it reports as Writable. Occurrences of those calendars must carry
// the event's UID in Occurrence.UID (a recurring event is reported with
// Recurring and is never written). Errors: see the Code* constants of
// OpEventCreate. The core syncs the calendar after each write.
type CalendarWriter interface {
	CreateEvent(ctx context.Context, req CreateEventRequest) (CreatedEvent, error)
	UpdateEvent(ctx context.Context, req UpdateEventRequest) error
	DeleteEvent(ctx context.Context, req DeleteEventRequest) error
}

// ProviderChanged tells the core that tasks or calendar data changed in the
// source, so it reconciles the lists or calendars at once instead of at the
// next poll. kind is ProvideTasks or ProvideCalendar; ids are the list or
// calendar IDs concerned (none: all of the plugin's).
func (c *Client) ProviderChanged(kind string, ids ...string) error {
	return c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_ProviderChanged{
		ProviderChanged: &pluginpb.ProviderChanged{Kind: kind, Ids: ids}}})
}

// providerRequest answers one ProviderRequest.
func (c *Client) providerRequest(ctx context.Context, h Handler, m *pluginpb.ProviderRequest) {
	res := &pluginpb.ProviderResult{RequestId: m.GetRequestId()}
	// The core stops waiting after timeout_ms: so does the handler.
	if ms := m.GetTimeoutMs(); ms > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
		defer cancel()
	}
	ctx = context.WithValue(ctx, requestIDKey{}, m.GetRequestId())
	var out any
	err := safeCall(func() error {
		var err error
		out, err = dispatchProvider(ctx, h, m)
		return err
	})
	if err == nil {
		var b []byte
		if b, err = json.Marshal(out); err != nil {
			err = Errorf("invalid_result", "result cannot be encoded: %v", err)
		} else {
			res.Ok, res.PayloadJson = true, string(b)
		}
	}
	if err != nil {
		res.ErrorCode, _ = errorCode(err)
	}
	_ = c.send(&pluginpb.PluginMessage{Msg: &pluginpb.PluginMessage_ProviderResult{ProviderResult: res}})
	if err != nil {
		// Only the code: the error text may carry URLs with tokens, response
		// bodies or user content.
		c.Logf("warn", "provider request %s/%s failed with code %s", sanitizeLog(m.GetKind()), sanitizeLog(m.GetOp()), res.ErrorCode)
	}
}

// maxLogToken bounds a value taken from a message before it is logged.
const maxLogToken = 32

// sanitizeLog drops control characters from s and cuts it to maxLogToken
// runes, so a value from a message cannot forge log lines or flood them.
func sanitizeLog(s string) string {
	out := make([]rune, 0, maxLogToken)
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		if len(out) == maxLogToken {
			return string(out) + "…"
		}
		out = append(out, r)
	}
	return string(out)
}

type requestIDKey struct{}

// RequestID returns the request ID of the provider request a handler
// method serves ("" elsewhere). It is unique per request and the same if
// the core repeats the request: use it as idempotency key of create and
// complete (remember the result for a while and answer a repeat with it).
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

var errUnsupported = &Error{Code: "unsupported", Message: "operation not supported"}

// decode reads the payload of a request into T.
func decode[T any](m *pluginpb.ProviderRequest) (T, error) {
	var v T
	if m.GetPayloadJson() == "" {
		return v, nil
	}
	if err := json.Unmarshal([]byte(m.GetPayloadJson()), &v); err != nil {
		return v, Errorf("invalid_payload", "payload: %v", err)
	}
	return v, nil
}

// slice makes a nil slice encode as [] instead of null.
func slice[T any](s []T, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	if s == nil {
		s = []T{}
	}
	return s, nil
}

func dispatchProvider(ctx context.Context, h Handler, m *pluginpb.ProviderRequest) (any, error) {
	switch m.GetKind() {
	case ProvideTasks:
		p, ok := h.(TaskProvider)
		if !ok {
			return nil, errUnsupported
		}
		switch m.GetOp() {
		case OpTaskLists:
			return slice(p.TaskLists(ctx))
		case OpTaskItems:
			r, err := decode[ItemsRequest](m)
			if err != nil {
				return nil, err
			}
			return slice(p.TaskItems(ctx, r.ListID))
		case OpTaskCreate:
			r, err := decode[CreateTaskRequest](m)
			if err != nil {
				return nil, err
			}
			return p.CreateTask(ctx, r)
		case OpTaskUpdate:
			r, err := decode[UpdateTaskRequest](m)
			if err != nil {
				return nil, err
			}
			return p.UpdateTask(ctx, r)
		case OpTaskDelete:
			r, err := decode[DeleteTaskRequest](m)
			if err != nil {
				return nil, err
			}
			return nil, p.DeleteTask(ctx, r.ListID, r.ID)
		case OpTaskComplete:
			r, err := decode[CompleteTaskRequest](m)
			if err != nil {
				return nil, err
			}
			return p.CompleteTask(ctx, r)
		case OpTaskUncomplete:
			r, err := decode[CompleteTaskRequest](m)
			if err != nil {
				return nil, err
			}
			return p.UncompleteTask(ctx, r)
		}
	case ProvideCalendar:
		p, ok := h.(CalendarProvider)
		if !ok {
			return nil, errUnsupported
		}
		switch m.GetOp() {
		case OpCalendars:
			return slice(p.Calendars(ctx))
		case OpOccurrences:
			r, err := decode[OccurrencesRequest](m)
			if err != nil {
				return nil, err
			}
			return slice(p.Occurrences(ctx, r.CalendarID, r.Start, r.End))
		case OpEventCreate:
			w, ok := h.(CalendarWriter)
			if !ok {
				return nil, errUnsupported
			}
			r, err := decode[CreateEventRequest](m)
			if err != nil {
				return nil, err
			}
			return w.CreateEvent(ctx, r)
		case OpEventUpdate:
			w, ok := h.(CalendarWriter)
			if !ok {
				return nil, errUnsupported
			}
			r, err := decode[UpdateEventRequest](m)
			if err != nil {
				return nil, err
			}
			return nil, w.UpdateEvent(ctx, r)
		case OpEventDelete:
			w, ok := h.(CalendarWriter)
			if !ok {
				return nil, errUnsupported
			}
			r, err := decode[DeleteEventRequest](m)
			if err != nil {
				return nil, err
			}
			return nil, w.DeleteEvent(ctx, r)
		}
	}
	return nil, errUnsupported
}
