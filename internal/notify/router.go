package notify

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/identity"
)

// Start resumes the repetitions of critical messages still waiting for
// acknowledgement (their due time was stored); overdue ones are repeated
// at once, once, and continue from now.
func (n *Notifier) Start(ctx context.Context) error {
	n.timerMu.Lock()
	n.closed = false
	n.timerMu.Unlock()
	n.disp.reopen()
	n.runRepeats()
	return nil
}

// Close stops the repetition timer.
func (n *Notifier) Close() {
	n.timerMu.Lock()
	n.closed = true
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	n.timerMu.Unlock()
	// Wait for a running repetition, then stop the delivery worker (bounded).
	n.repeatMu.Lock()
	n.repeatMu.Unlock() //nolint:staticcheck // barrier only
	n.disp.close()
}

// armRepeat (re)sets the timer to the earliest pending repetition.
func (n *Notifier) armRepeat() {
	// The query runs under the lock: whoever arms last reads fresh state,
	// so a concurrent Ack cannot stop the timer of a newer critical Send.
	n.timerMu.Lock()
	defer n.timerMu.Unlock()
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
	if n.closed {
		return
	}
	next, ok, err := n.db.nextRepeat(context.Background())
	if err != nil {
		slog.Error("notify: next repetition", "err", err)
		return
	}
	if n.afterNextRepeat != nil {
		n.afterNextRepeat()
	}
	if !ok {
		return
	}
	d := max(next.Sub(n.cfg.Clock.Now()), 0)
	n.timer = n.cfg.Clock.AfterFunc(d, n.runRepeats)
}

// runRepeats repeats every critical entry whose repetition is due: through
// the channels (the center entry exists), up to MaxRepeats times. A user
// who was disabled or lost the view right stops it.
func (n *Notifier) runRepeats() {
	n.repeatMu.Lock()
	defer n.repeatMu.Unlock()
	ctx := context.Background()
	now := n.cfg.Clock.Now()
	due, err := n.db.dueRepeats(ctx, now)
	if err != nil {
		slog.Error("notify: due repetitions", "err", err)
		return
	}
	for _, e := range due {
		cnt := e.repeats + 1
		var next *time.Time
		if cnt < MaxRepeats {
			t := now.Add(RepeatEvery)
			next = &t
		}
		ok, err := n.stillEntitled(ctx, e)
		send := ok && err == nil
		switch {
		case err != nil:
			// Not decidable now: nothing is sent, the next repetition
			// stays due (it is not counted).
			slog.Warn("notify: repetition postponed, recipient not checkable", "id", e.ID, "user", e.UserID, "err", err)
			t := now.Add(RepeatEvery)
			next, cnt = &t, e.repeats
		case !ok:
			next, cnt = nil, e.repeats
		}
		// Recorded first: an entry acknowledged meanwhile is not sent.
		applied, err := n.db.setRepeat(ctx, e.ID, cnt, next)
		if err != nil {
			slog.Error("notify: store repetition", "id", e.ID, "err", err)
			continue
		}
		if send && applied {
			n.toChannels(e.UserID, e, cnt)
		}
	}
	n.armRepeat()
}

// stillEntitled reports whether the entry's user is still enabled and may
// view the entry's capabilities. Only a deleted or disabled user and a
// missing view right say no; a failed lookup is returned as error.
func (n *Notifier) stillEntitled(ctx context.Context, e Entry) (bool, error) {
	u, err := n.cfg.Users.GetUser(ctx, e.UserID)
	switch {
	case errors.Is(err, identity.ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	case u.Disabled:
		return false, nil
	}
	return n.viewCheck(ctx, e.UserID, e.CapabilityIDs)
}

// quiet reports whether now is within the user's quiet hours.
func (n *Notifier) quiet(ctx context.Context, userID string, now time.Time) (bool, error) {
	p, err := n.db.prefs(ctx, userID)
	if err != nil {
		return false, err
	}
	return inQuietHours(p, now.In(n.cfg.Location())), nil
}

// parseClock reads "HH:MM" as minutes after midnight.
func parseClock(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// inQuietHours: from <= t < to on the local clock; a range with from > to
// spans midnight; from == to or no range is never quiet.
func inQuietHours(p Prefs, local time.Time) bool {
	from, ok1 := parseClock(p.QuietFrom)
	to, ok2 := parseClock(p.QuietTo)
	if !ok1 || !ok2 || from == to {
		return false
	}
	m := local.Hour()*60 + local.Minute()
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

// User-facing operations (the API serves a user's own entries only).

// List returns the user's entries newest first and the cursor of the next
// page ("" at the end), with the total unread count.
func (n *Notifier) List(ctx context.Context, userID string, limit int, cursor string) (entries []Entry, next string, unread int, err error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if entries, next, err = n.db.list(ctx, userID, limit, cursor); err != nil {
		return nil, "", 0, err
	}
	unread, err = n.db.unread(ctx, userID)
	return entries, next, unread, err
}

// MarkRead marks one of the user's entries read.
func (n *Notifier) MarkRead(ctx context.Context, userID, id string) error {
	if err := n.db.markRead(ctx, userID, id, n.cfg.Clock.Now()); err != nil {
		return err
	}
	n.publish(userID, nil)
	return nil
}

// Ack acknowledges one of the user's entries (it ends the repetitions of a
// critical message).
func (n *Notifier) Ack(ctx context.Context, userID, id string) error {
	if err := n.db.ack(ctx, userID, id, n.cfg.Clock.Now()); err != nil {
		return err
	}
	n.armRepeat()
	n.publish(userID, nil)
	return nil
}

// MarkAllRead marks all of the user's entries read.
func (n *Notifier) MarkAllRead(ctx context.Context, userID string) error {
	if err := n.db.readAll(ctx, userID, n.cfg.Clock.Now()); err != nil {
		return err
	}
	n.publish(userID, nil)
	return nil
}

// Delete removes one of the user's entries. A critical entry that is not
// yet acknowledged is kept (ErrNotDeletable): it must be acknowledged first.
func (n *Notifier) Delete(ctx context.Context, userID, id string) error {
	if err := n.db.deleteOne(ctx, userID, id); err != nil {
		return err
	}
	n.publish(userID, nil)
	return nil
}

// DeleteRead removes the user's read entries (not those awaiting
// acknowledgement) and returns how many were removed.
func (n *Notifier) DeleteRead(ctx context.Context, userID string) (int, error) {
	deleted, err := n.db.deleteRead(ctx, userID)
	if err != nil {
		return 0, err
	}
	n.publish(userID, nil)
	return deleted, nil
}

// Prefs returns the user's notification settings.
func (n *Notifier) Prefs(ctx context.Context, userID string) (Prefs, error) {
	return n.db.prefs(ctx, userID)
}

// SetPrefs stores the user's quiet hours: both "HH:MM" and different, or
// both empty.
func (n *Notifier) SetPrefs(ctx context.Context, userID string, p Prefs) error {
	p.QuietFrom, p.QuietTo = strings.TrimSpace(p.QuietFrom), strings.TrimSpace(p.QuietTo)
	if p.QuietFrom != "" || p.QuietTo != "" {
		from, ok1 := parseClock(p.QuietFrom)
		to, ok2 := parseClock(p.QuietTo)
		if !ok1 || !ok2 || from == to {
			return ErrInvalidPrefs
		}
	}
	if _, err := n.cfg.Users.GetUser(ctx, userID); err != nil {
		return err
	}
	return n.db.putPrefs(ctx, userID, p)
}

// AutomationNotifier adapts the service to the notifier of the automation
// engine (origin "automation:<id>").
func (n *Notifier) AutomationNotifier() automations.Notifier { return automationNotifier{n} }

type automationNotifier struct{ n *Notifier }

func (a automationNotifier) Send(ctx context.Context, m automations.Notification, origin string) error {
	_, err := a.n.Send(ctx, Notification{
		Level: m.Level, Title: m.Title, Body: m.Body, Key: m.Key, CapabilityIDs: m.CapabilityIDs, Channels: m.Channels,
		Recipients: Recipients{UserIDs: m.Recipients.UserIDs, RoleIDs: m.Recipients.RoleIDs, GroupIDs: m.Recipients.GroupIDs,
			AllUsers: m.Recipients.AllUsers, Admins: m.Recipients.Admins},
	}, origin)
	return err
}
