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

// Operations of kind calendar. The write operations are reserved: the core
// does not send them yet, a plugin answers "unsupported" if it ever gets one.
const (
	OpCalendars   = "calendars"   // -> []CalendarInfo
	OpOccurrences = "occurrences" // OccurrencesRequest -> []Occurrence

	OpEventCreate = "create_event" // reserved
	OpEventUpdate = "update_event" // reserved
	OpEventDelete = "delete_event" // reserved
)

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
// calendar (read only).
type CalendarProvider interface {
	Calendars(ctx context.Context) ([]CalendarInfo, error)
	Occurrences(ctx context.Context, calendarID string, start, end time.Time) ([]Occurrence, error)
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
		}
	}
	return nil, errUnsupported
}
