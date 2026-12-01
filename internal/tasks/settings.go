package tasks

import (
	"context"
	"errors"
	"time"

	"smarthome/internal/settings"
)

// Settings keys of the tasks package.
const (
	// SettingDoneVisibleDays: how many days a completed one-off task stays
	// visible as done.
	SettingDoneVisibleDays = "tasks.done_visible_days"
	// SettingHistoryDays: how many days the completion history is kept.
	SettingHistoryDays = "tasks.history_days"
	// SettingDefaultReminderTime (HH:MM): when the reminder of a task due
	// on a day without due time is sent.
	SettingDefaultReminderTime = "tasks.default_reminder_time"
)

// (SettingPluginSyncMinutes, tasks.plugin_sync_minutes, is in plugin.go.)

// DefaultReminderTime is the default of SettingDefaultReminderTime.
const DefaultReminderTime = "08:00"

// RegisterSettings declares the settings of the tasks package.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingDoneVisibleDays, DefaultDoneVisibleDays, settings.MinInt(0))
	s.Register(SettingHistoryDays, DefaultHistoryDays, settings.MinInt(1))
	s.Register(SettingPluginSyncMinutes, DefaultPluginSyncMinutes, settings.MinInt(1))
	s.Register(SettingDefaultReminderTime, DefaultReminderTime, func(v any) error {
		if t, _ := v.(string); !validHHMM(t) {
			return errors.New("must be a time of day HH:MM")
		}
		return nil
	})
}

// UseSettings wires tasks.done_visible_days and tasks.history_days; a
// value that cannot be read falls back to its default.
func (s *Store) UseSettings(st *settings.Service) {
	s.SetDoneVisibleDays(func(ctx context.Context) int {
		if n, err := st.GetInt(ctx, SettingDoneVisibleDays); err == nil {
			return n
		}
		return DefaultDoneVisibleDays
	})
	s.SetPluginSyncInterval(func(ctx context.Context) time.Duration {
		if n, err := st.GetInt(ctx, SettingPluginSyncMinutes); err == nil && n >= 1 {
			return time.Duration(n) * time.Minute
		}
		return time.Duration(DefaultPluginSyncMinutes) * time.Minute
	})
	s.SetHistoryDays(func(ctx context.Context) int {
		if n, err := st.GetInt(ctx, SettingHistoryDays); err == nil {
			return n
		}
		return DefaultHistoryDays
	})
}

// ReminderTimeSetting returns the source of tasks.default_reminder_time
// for NewReminder; a value that cannot be read is DefaultReminderTime.
func ReminderTimeSetting(st *settings.Service) func(context.Context) string {
	return func(ctx context.Context) string {
		if v, err := st.GetString(ctx, SettingDefaultReminderTime); err == nil && validHHMM(v) {
			return v
		}
		return DefaultReminderTime
	}
}
