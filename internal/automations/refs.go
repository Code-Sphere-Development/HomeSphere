package automations

import (
	"context"
	"errors"

	"smarthome/internal/devices"
	"smarthome/internal/helpers"
	"smarthome/internal/identity"
)

// UserLookup is what the reference checks use of the identity service
// (*identity.Service).
type UserLookup interface {
	GetUser(ctx context.Context, id string) (identity.User, error)
}

// TaskChecker is implemented by a RefChecker that knows the task lists
// (internal/tasks). A RefChecker without it treats every task list as
// unknown (fail closed).
type TaskChecker interface {
	// TaskListExists reports whether the task list exists (rules run as the
	// system and may use every list).
	TaskListExists(ctx context.Context, listID string) (bool, error)
	// TaskListOf returns the list of a task; ok is false if there is no
	// such task.
	TaskListOf(ctx context.Context, taskID string) (listID string, ok bool, err error)
}

// UserChecker is implemented by a RefChecker that knows the users (the
// person_id of task nodes is a user).
type UserChecker interface {
	UserExists(ctx context.Context, id string) (bool, error)
}

// CalendarChecker is implemented by a RefChecker that knows the calendars
// (internal/calendar). A RefChecker without it treats every calendar as
// unknown (fail closed).
type CalendarChecker interface {
	// CalendarExists reports whether the calendar exists (rules run as the
	// system and see every calendar).
	CalendarExists(ctx context.Context, calendarID string) (bool, error)
}

type registryRefs struct {
	reg       *devices.Registry
	h         *helpers.Service
	users     UserLookup
	tasks     TaskChecker
	calendars CalendarChecker
}

// NewRegistryRefs checks references against the device registry (capabilities,
// devices), the helpers service (modes, persons), the identity service
// (whether a user exists), tasks (task lists; nil: no task list exists) and
// calendars (nil: no calendar exists).
func NewRegistryRefs(reg *devices.Registry, h *helpers.Service, users UserLookup, tasks TaskChecker, calendars CalendarChecker) RefChecker {
	return registryRefs{reg, h, users, tasks, calendars}
}

// CalendarExists implements CalendarChecker.
func (r registryRefs) CalendarExists(ctx context.Context, calendarID string) (bool, error) {
	if r.calendars == nil {
		return false, nil
	}
	return r.calendars.CalendarExists(ctx, calendarID)
}

// TaskListExists implements TaskChecker.
func (r registryRefs) TaskListExists(ctx context.Context, listID string) (bool, error) {
	if r.tasks == nil {
		return false, nil
	}
	return r.tasks.TaskListExists(ctx, listID)
}

// TaskListOf implements TaskChecker.
func (r registryRefs) TaskListOf(ctx context.Context, taskID string) (string, bool, error) {
	if r.tasks == nil {
		return "", false, nil
	}
	return r.tasks.TaskListOf(ctx, taskID)
}

func (r registryRefs) Capability(ctx context.Context, id string) (CapInfo, bool, error) {
	c, err := r.reg.GetCapability(ctx, id)
	if errors.Is(err, devices.ErrNotFound) {
		return CapInfo{}, false, nil
	}
	if err != nil {
		return CapInfo{}, false, err
	}
	info := CapInfo{SecurityRelevant: c.SecurityRelevant, RequirePIN: c.RequirePIN, Type: string(c.Type)}
	if d, err := r.reg.GetDevice(ctx, c.DeviceID); err == nil {
		info.Group = d.IsGroup
	}
	return info, true, nil
}

// AreaExists implements AreaChecker.
func (r registryRefs) AreaExists(ctx context.Context, id string) (bool, error) {
	areas, err := r.reg.ListAreas(ctx)
	if err != nil {
		return false, err
	}
	for _, a := range areas {
		if a.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func (r registryRefs) DeviceExists(ctx context.Context, id string) (bool, error) {
	_, err := r.reg.GetDevice(ctx, id)
	return found(err, devices.ErrNotFound)
}

func (r registryRefs) ModeExists(ctx context.Context, id string) (bool, error) {
	_, err := r.h.Mode(ctx, id)
	return found(err, helpers.ErrNotFound)
}

// TimerExists implements TimerChecker.
func (r registryRefs) TimerExists(ctx context.Context, id string) (bool, error) {
	_, err := r.h.Timer(ctx, id)
	return found(err, helpers.ErrNotFound)
}

func (r registryRefs) PersonExists(ctx context.Context, id string) (bool, error) {
	_, err := r.h.Person(ctx, id)
	return found(err, helpers.ErrNotFound)
}

func (r registryRefs) UserExists(ctx context.Context, id string) (bool, error) {
	if r.users == nil {
		return false, nil
	}
	_, err := r.users.GetUser(ctx, id)
	return found(err, identity.ErrNotFound)
}

func found(err, notFound error) (bool, error) {
	if errors.Is(err, notFound) {
		return false, nil
	}
	return err == nil, err
}
