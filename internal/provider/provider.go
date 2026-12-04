// Package provider is the core's side of the plugin task and calendar
// providers: the interface the task and calendar services use to ask a
// plugin (implemented by the plugin host), the errors of such a request
// and the payload types, which the Go SDK defines.
package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// Kinds of providers (Manifest.Provides, ProviderRequest.kind).
const (
	KindTasks    = pluginsdk.ProvideTasks
	KindCalendar = pluginsdk.ProvideCalendar
)

// Valid reports whether kind is a provider kind.
func Valid(kind string) bool { return kind == KindTasks || kind == KindCalendar }

// Errors of a provider request.
var (
	// ErrUnavailable: the plugin is not running (disabled, removed, not
	// connected or not ready) or did not answer in time.
	ErrUnavailable = errors.New("provider: plugin unavailable")
	// ErrUnsupported: the plugin does not provide the kind or cannot do the
	// operation.
	ErrUnsupported = errors.New("provider: unsupported")
	// ErrInvalidReply: the plugin's answer is not what the operation returns.
	ErrInvalidReply = errors.New("provider: invalid reply")
)

// Error is a failure the plugin reports (its error_code); "unsupported"
// is also ErrUnsupported.
type Error struct {
	PluginID, Code string
}

func (e *Error) Error() string { return fmt.Sprintf("provider: plugin %s: %s", e.PluginID, e.Code) }

// Is makes code "unsupported" match ErrUnsupported.
func (e *Error) Is(target error) bool { return target == ErrUnsupported && e.Code == "unsupported" }

// Info describes a plugin that provides a kind. Available is true while it
// is connected and ready.
type Info struct {
	ID, Name  string
	Available bool
}

// Client asks the plugins. The plugin host implements it.
type Client interface {
	// Request sends operation op of kind to the plugin pluginID with the
	// JSON encoding of in (nil: no payload) and decodes the result into
	// out (nil: ignore it). See the errors above.
	Request(ctx context.Context, pluginID, kind, op string, in, out any) error
	// Providers returns the enabled plugins that declare provides: [kind],
	// by name (in the language of the context) then ID.
	Providers(ctx context.Context, kind string) []Info
	// Available reports whether the plugin is connected and ready.
	Available(pluginID string) bool
}

// ChangedEvent is the payload of events.KindProviderChanged: a plugin
// reported that its data changed (empty IDs: everything of the kind).
type ChangedEvent struct {
	PluginID, Kind string
	IDs            []string
}

// StatusEvent is implemented by the payload of events.KindPluginStatus (a
// plugin started, stopped or failed); the task and calendar services use
// it to look at the sources of that plugin.
type StatusEvent interface{ ProviderPluginID() string }

// Payload types (defined by the SDK so plugin authors and the core agree).
type (
	TaskList            = pluginsdk.TaskList
	TaskItem            = pluginsdk.TaskItem
	TaskAssignee        = pluginsdk.TaskAssignee
	TaskCompletion      = pluginsdk.TaskCompletion
	ItemsRequest        = pluginsdk.ItemsRequest
	CreateTaskRequest   = pluginsdk.CreateTaskRequest
	UpdateTaskRequest   = pluginsdk.UpdateTaskRequest
	DeleteTaskRequest   = pluginsdk.DeleteTaskRequest
	CompleteTaskRequest = pluginsdk.CompleteTaskRequest
	CalendarInfo        = pluginsdk.CalendarInfo
	OccurrencesRequest  = pluginsdk.OccurrencesRequest
	Occurrence          = pluginsdk.Occurrence
	CreateEventRequest  = pluginsdk.CreateEventRequest
	CreatedEvent        = pluginsdk.CreatedEvent
	UpdateEventRequest  = pluginsdk.UpdateEventRequest
	DeleteEventRequest  = pluginsdk.DeleteEventRequest
)

// Operations.
const (
	OpTaskLists      = pluginsdk.OpTaskLists
	OpTaskItems      = pluginsdk.OpTaskItems
	OpTaskCreate     = pluginsdk.OpTaskCreate
	OpTaskUpdate     = pluginsdk.OpTaskUpdate
	OpTaskDelete     = pluginsdk.OpTaskDelete
	OpTaskComplete   = pluginsdk.OpTaskComplete
	OpTaskUncomplete = pluginsdk.OpTaskUncomplete
	OpCalendars      = pluginsdk.OpCalendars
	OpOccurrences    = pluginsdk.OpOccurrences
	OpEventCreate    = pluginsdk.OpEventCreate
	OpEventUpdate    = pluginsdk.OpEventUpdate
	OpEventDelete    = pluginsdk.OpEventDelete
)
