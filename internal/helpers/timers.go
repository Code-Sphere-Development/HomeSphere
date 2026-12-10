package helpers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Timer states.
const (
	TimerIdle   = "idle"
	TimerActive = "active"
	TimerPaused = "paused"
)

const (
	extTimerPrefix = "timer:"
	// TimerEventFinished is the event a timer's event capability emits when
	// it runs out.
	TimerEventFinished = "finished"
	// MaxTimerSeconds is the longest a timer can run (a week, as the
	// automations' waits).
	MaxTimerSeconds = 7 * 24 * 3600
)

// Timer counts a duration down like Home Assistant's timer: start, pause
// (keeps the time left), cancel (back to idle without finishing) and finish
// (ends it at once). It survives restarts: the end time is stored. It is a
// virtual device with a select capability (idle, active, paused; the
// reported value also carries remaining, duration and finishes_at) that
// accepts select_option for start, pause and cancel, and an event capability
// that emits "finished" when the time is up.
type Timer struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DurationSeconds int    `json:"duration_seconds"`
	State           string `json:"state"`
	// RemainingSeconds is the time left, rounded up: counting down while
	// active, fixed while paused, 0 while idle.
	RemainingSeconds int `json:"remaining_seconds"`
	// FinishesAt is when an active timer runs out.
	FinishesAt *time.Time `json:"finishes_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

// TimerPatch changes a timer; nil fields stay. A new duration applies to the
// next start, not to a running timer.
type TimerPatch struct {
	Name            *string
	DurationSeconds *int
}

// TimerExternalID is the external ID of the state capability (and device) of
// timer id; TimerEventExternalID that of its event capability.
func TimerExternalID(id string) string      { return extTimerPrefix + id }
func TimerEventExternalID(id string) string { return extTimerPrefix + id + ":" + TimerEventFinished }

// timerRow is a timer as stored.
type timerRow struct {
	Timer
	remaining time.Duration // while paused
	endsAt    time.Time     // while active
}

func cleanDuration(sec int) error {
	if sec < 1 || sec > MaxTimerSeconds {
		return invalid("duration must be between 1 and %d seconds", MaxTimerSeconds)
	}
	return nil
}

// view fills the derived fields at now.
func (r timerRow) view(now time.Time) Timer {
	t := r.Timer
	switch t.State {
	case TimerActive:
		left := r.endsAt.Sub(now)
		if left < 0 {
			left = 0
		}
		t.RemainingSeconds = int(math.Ceil(left.Seconds()))
		end := r.endsAt
		t.FinishesAt = &end
	case TimerPaused:
		t.RemainingSeconds = int(math.Ceil(r.remaining.Seconds()))
	default:
		t.RemainingSeconds = 0
	}
	return t
}

// CreateTimer adds a timer (idle) and its device.
func (s *Service) CreateTimer(ctx context.Context, name string, durationSeconds int) (Timer, error) {
	name, err := cleanName(name)
	if err != nil {
		return Timer{}, err
	}
	if err := cleanDuration(durationSeconds); err != nil {
		return Timer{}, err
	}
	r := timerRow{Timer: Timer{ID: ids.New(), Name: name, DurationSeconds: durationSeconds, State: TimerIdle,
		CreatedAt: time.Now().UTC().Truncate(time.Second)}}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.ExecContext(ctx, `INSERT INTO helper_timers (id, name, duration_seconds, state, remaining_ms, ends_at, created_at) VALUES (?,?,?,?,?,?,?)`,
		r.ID, r.Name, r.DurationSeconds, r.State, 0, "", store.FormatTime(r.CreatedAt))
	if err != nil {
		if store.IsUniqueViolation(err) {
			return Timer{}, ErrDuplicate
		}
		return Timer{}, err
	}
	if err := s.publishTimer(ctx, r, false); err != nil {
		if _, derr := s.db.ExecContext(ctx, `DELETE FROM helper_timers WHERE id = ?`, r.ID); derr != nil {
			slog.Error("helpers: roll back timer", "timer", r.ID, "err", derr)
		}
		if rerr := s.reg.RemoveFromPlugin(ctx, devices.HelpersPluginID, TimerExternalID(r.ID)); rerr != nil && !errors.Is(rerr, devices.ErrNotFound) {
			slog.Error("helpers: remove device of rolled back timer", "timer", r.ID, "err", rerr)
		}
		return Timer{}, err
	}
	return r.view(s.now()), nil
}

// UpdateTimer renames a timer and/or changes its default duration.
func (s *Service) UpdateTimer(ctx context.Context, id string, p TimerPatch) (Timer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.timerRow(ctx, id)
	if err != nil {
		return Timer{}, err
	}
	if p.Name != nil {
		if r.Name, err = cleanName(*p.Name); err != nil {
			return Timer{}, err
		}
	}
	if p.DurationSeconds != nil {
		if err := cleanDuration(*p.DurationSeconds); err != nil {
			return Timer{}, err
		}
		r.DurationSeconds = *p.DurationSeconds
	}
	if err := s.storeTimer(ctx, r); err != nil {
		return Timer{}, err
	}
	if err := s.publishTimer(ctx, r, false); err != nil {
		return Timer{}, err
	}
	return r.view(s.now()), nil
}

// DeleteTimer removes the timer (a running one stops without finishing) and
// its device.
func (s *Service) DeleteTimer(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.timerRow(ctx, id); err != nil {
		return err
	}
	if err := s.reg.RemoveFromPlugin(ctx, devices.HelpersPluginID, TimerExternalID(id)); err != nil && !errors.Is(err, devices.ErrNotFound) {
		return err
	}
	s.stopTimerLocked(id)
	_, err := s.db.ExecContext(ctx, `DELETE FROM helper_timers WHERE id = ?`, id)
	return err
}

// Timers lists all timers sorted by name (case-insensitive), then ID.
func (s *Service) Timers(ctx context.Context) ([]Timer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.timerRows(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := make([]Timer, len(rows))
	for i, r := range rows {
		out[i] = r.view(now)
	}
	return out, nil
}

// Timer returns one timer.
func (s *Service) Timer(ctx context.Context, id string) (Timer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.timerRow(ctx, id)
	if err != nil {
		return Timer{}, err
	}
	return r.view(s.now()), nil
}

// StartTimer starts a timer. seconds is the duration of this run (0: the
// timer's own). An active timer restarts; a paused one continues with the
// time left unless a duration is given; an idle one starts.
func (s *Service) StartTimer(ctx context.Context, id string, seconds int) (Timer, error) {
	if seconds != 0 {
		if err := cleanDuration(seconds); err != nil {
			return Timer{}, err
		}
	}
	return s.control(ctx, id, func(r *timerRow) (bool, error) {
		now := s.now()
		var d time.Duration
		switch {
		case r.State == TimerPaused && seconds == 0:
			d = r.remaining
		case seconds > 0:
			d = time.Duration(seconds) * time.Second
		default:
			d = time.Duration(r.DurationSeconds) * time.Second
		}
		r.State, r.remaining, r.endsAt = TimerActive, 0, now.Add(d)
		return false, nil
	})
}

// PauseTimer pauses an active timer, keeping the time left; any other state
// is left alone.
func (s *Service) PauseTimer(ctx context.Context, id string) (Timer, error) {
	return s.control(ctx, id, func(r *timerRow) (bool, error) {
		if r.State != TimerActive {
			return false, errNoChange
		}
		left := r.endsAt.Sub(s.now())
		if left <= 0 {
			return true, nil // ran out meanwhile
		}
		r.State, r.remaining, r.endsAt = TimerPaused, left, time.Time{}
		return false, nil
	})
}

// CancelTimer stops a timer without finishing it (back to idle).
func (s *Service) CancelTimer(ctx context.Context, id string) (Timer, error) {
	return s.control(ctx, id, func(r *timerRow) (bool, error) {
		if r.State == TimerIdle {
			return false, errNoChange
		}
		r.State, r.remaining, r.endsAt = TimerIdle, 0, time.Time{}
		return false, nil
	})
}

// FinishTimer ends an active or paused timer at once: it emits "finished"
// as if the time had run out. An idle timer is left alone.
func (s *Service) FinishTimer(ctx context.Context, id string) (Timer, error) {
	return s.control(ctx, id, func(r *timerRow) (bool, error) {
		if r.State == TimerIdle {
			return false, errNoChange
		}
		return true, nil
	})
}

// ResumeTimers arms the running timers and finishes the ones that ran out
// while the core was not running (they emit "finished" now). Call it once
// the automation engine listens: Start arms nothing.
func (s *Service) ResumeTimers(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.timerRows(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, r := range rows {
		switch {
		case r.State != TimerActive:
		case !r.endsAt.After(now):
			// Ran out while the core was down (or just now): exactly one
			// "finished", the timer is idle afterwards.
			if err := s.finishLocked(ctx, r); err != nil {
				slog.Error("helpers: finish expired timer", "timer", r.ID, "err", err)
			}
		default:
			s.scheduleTimerLocked(r.ID, r.endsAt)
		}
	}
	return nil
}

var errNoChange = errors.New("helpers: nothing to change")

// control runs change on the stored timer under the lock and stores,
// reports and schedules the result. change returns true to finish the timer
// (instead of storing the changed row), errNoChange to leave it alone.
func (s *Service) control(ctx context.Context, id string, change func(*timerRow) (finish bool, err error)) (Timer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.timerRow(ctx, id)
	if err != nil {
		return Timer{}, err
	}
	finish, err := change(&r)
	if errors.Is(err, errNoChange) {
		// Nothing changes; the state is reported again, so a command that
		// asked for exactly this is confirmed.
		return r.view(s.now()), s.publishTimer(ctx, r, false)
	}
	if err != nil {
		return Timer{}, err
	}
	if finish {
		if err := s.finishLocked(ctx, r); err != nil {
			return Timer{}, err
		}
		r, err = s.timerRow(ctx, id)
		return r.view(s.now()), err
	}
	if err := s.storeTimer(ctx, r); err != nil {
		return Timer{}, err
	}
	if r.State == TimerActive {
		s.scheduleTimerLocked(r.ID, r.endsAt)
	} else {
		s.stopTimerLocked(r.ID)
	}
	if err := s.publishTimer(ctx, r, false); err != nil {
		return Timer{}, err
	}
	return r.view(s.now()), nil
}

// finishLocked sets the timer idle and emits "finished".
func (s *Service) finishLocked(ctx context.Context, r timerRow) error {
	r.State, r.remaining, r.endsAt = TimerIdle, 0, time.Time{}
	s.stopTimerLocked(r.ID)
	if err := s.storeTimer(ctx, r); err != nil {
		return err
	}
	return s.publishTimer(ctx, r, true)
}

// scheduleTimerLocked arms the run-out of timer id at end (replacing an
// earlier one).
func (s *Service) scheduleTimerLocked(id string, end time.Time) {
	s.stopTimerLocked(id)
	if s.timerRT == nil {
		s.timerRT = map[string]*timerRun{}
	}
	d := end.Sub(s.now())
	if d < 0 {
		d = 0
	}
	run := &timerRun{}
	run.stop = s.afterFunc(d, func() { s.timerExpired(id, run) })
	s.timerRT[id] = run
}

func (s *Service) stopTimerLocked(id string) {
	if run := s.timerRT[id]; run != nil {
		run.stop.Stop()
		delete(s.timerRT, id)
	}
}

// timerRun is the armed run-out of one timer (its identity tells a stale
// callback from the current one).
type timerRun struct{ stop stopper }

func (s *Service) timerExpired(id string, run *timerRun) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timerRT[id] != run {
		return // restarted, paused or cancelled meanwhile
	}
	delete(s.timerRT, id)
	ctx := context.Background()
	r, err := s.timerRow(ctx, id)
	if err != nil || r.State != TimerActive {
		return
	}
	if err := s.finishLocked(ctx, r); err != nil {
		slog.Error("helpers: finish timer", "timer", id, "err", err)
	}
}

const timerCols = `id, name, duration_seconds, state, remaining_ms, ends_at, created_at`

func scanTimer(sc scanner) (timerRow, error) {
	var r timerRow
	var remainingMS int64
	var ends, created string
	if err := sc.Scan(&r.ID, &r.Name, &r.DurationSeconds, &r.State, &remainingMS, &ends, &created); err != nil {
		return timerRow{}, err
	}
	r.remaining = time.Duration(remainingMS) * time.Millisecond
	var err error
	if ends != "" {
		if r.endsAt, err = store.ParseTime(ends); err != nil {
			return timerRow{}, err
		}
	}
	r.CreatedAt, err = store.ParseTime(created)
	return r, err
}

func (s *Service) timerRow(ctx context.Context, id string) (timerRow, error) {
	r, err := scanTimer(s.db.QueryRowContext(ctx, `SELECT `+timerCols+` FROM helper_timers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return timerRow{}, ErrNotFound
	}
	return r, err
}

func (s *Service) timerRows(ctx context.Context) ([]timerRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+timerCols+` FROM helper_timers ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []timerRow
	for rows.Next() {
		r, err := scanTimer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) storeTimer(ctx context.Context, r timerRow) error {
	ends := ""
	if r.State == TimerActive {
		ends = store.FormatTime(r.endsAt)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE helper_timers SET name = ?, duration_seconds = ?, state = ?, remaining_ms = ?, ends_at = ? WHERE id = ?`,
		r.Name, r.DurationSeconds, r.State, r.remaining.Milliseconds(), ends, r.ID)
	if store.IsUniqueViolation(err) {
		return ErrDuplicate
	}
	return err
}

// publishTimer upserts the timer's device and reports its state; with
// finished it also emits the "finished" event.
func (s *Service) publishTimer(ctx context.Context, r timerRow, finished bool) error {
	ext, evExt := TimerExternalID(r.ID), TimerEventExternalID(r.ID)
	err := s.reg.UpsertFromPlugin(ctx, devices.HelpersPluginID, devices.PluginDevice{
		ExternalID: ext,
		Name:       "Timer: " + r.Name,
		Model:      "Timer",
		Capabilities: []devices.PluginCapability{
			{ExternalID: ext, Key: "timer", Name: r.Name, Type: devices.CapSelect,
				Attributes: map[string]any{"options": []string{TimerIdle, TimerActive, TimerPaused}}},
			{ExternalID: evExt, Key: "finished", Name: r.Name + " " + s.finishedWord(ctx), Type: devices.CapEvent,
				Attributes: map[string]any{"events": []string{TimerEventFinished}}},
		},
	})
	if err != nil {
		return err
	}
	now := s.now()
	v := r.view(now)
	state := map[string]any{"option": v.State, "duration": v.DurationSeconds, "remaining": v.RemainingSeconds}
	if v.FinishesAt != nil {
		state["finishes_at"] = v.FinishesAt.UTC().Format(time.RFC3339)
	}
	reported, _ := json.Marshal(state)
	if err := s.reg.ApplyStateFromPlugin(ctx, devices.HelpersPluginID, ext, devices.AvailAvailable, "", reported, now); err != nil {
		return err
	}
	// The event capability reports "no event" until one happens: a report
	// without an event name is no occurrence.
	ev := `{"event":"","seq":0}`
	if finished {
		s.timerSeq = max(s.timerSeq+1, now.UnixMilli())
		ev = fmt.Sprintf(`{"event":%q,"seq":%d}`, TimerEventFinished, s.timerSeq)
	}
	return s.reg.ApplyStateFromPlugin(ctx, devices.HelpersPluginID, evExt, devices.AvailAvailable, "", []byte(ev), now)
}

// finishedWord is "abgelaufen" or "finished" in the instance's language.
func (s *Service) finishedWord(ctx context.Context) string {
	if s.Locale != nil && s.Locale(ctx) == "en" {
		return "finished"
	}
	return "abgelaufen"
}

// startTimers reports every timer (Start). Nothing is armed and nothing
// finishes here: the automations listen only later, so ResumeTimers arms the
// running ones and finishes the expired ones once they do.
func (s *Service) startTimers(ctx context.Context) error {
	rows, err := s.timerRows(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err := s.publishTimer(ctx, r, false); err != nil {
			return fmt.Errorf("helpers: report timer %s: %w", r.ID, err)
		}
	}
	return nil
}

// dispatchTimer applies select_option to a timer: active starts (or resumes),
// paused pauses, idle cancels.
func (s *Service) dispatchTimer(ctx context.Context, id string, cmd devices.Command) error {
	if cmd.Name != "select_option" {
		return invalid("a timer does not accept %q", cmd.Name)
	}
	opt, _ := cmd.Args["option"].(string)
	var err error
	switch strings.TrimSpace(opt) {
	case TimerActive:
		_, err = s.StartTimer(ctx, id, 0)
	case TimerPaused:
		_, err = s.PauseTimer(ctx, id)
	case TimerIdle:
		_, err = s.CancelTimer(ctx, id)
	default:
		err = invalid("option %q is not offered by the timer", opt)
	}
	return err
}
