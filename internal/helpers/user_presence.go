package helpers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// Presence belongs to users: a user's presence is the person (table
// helper_persons, kept for its stable IDs: the capability "person:<id>" is
// referenced by automations, dashboards and tasks) that carries the user's
// ID. Its sources are the presence capabilities an administrator assigned to
// the user plus the phones the user registered (automatic, see
// autoSourcesByUser). Persons without a user are the legacy kind: they keep
// working and are shown as "not assigned" until an administrator links them
// to a user or deletes them.

// UserPresence is the presence of a user. A user without sources has none;
// the result then is empty with the default debounce time and no ID.
func (s *Service) UserPresence(ctx context.Context, userID string) (Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.userPresenceLocked(ctx, userID)
}

func (s *Service) userPresenceLocked(ctx context.Context, userID string) (Person, error) {
	all, err := s.personsWhere(ctx, `WHERE p.user_id = ?`, userID)
	if err != nil {
		return Person{}, err
	}
	if len(all) == 0 {
		auto, err := s.autoSources(ctx, userID)
		if err != nil {
			return Person{}, err
		}
		return Person{UserID: userID, DebounceSeconds: DefaultDebounceSeconds, Sources: auto, AutoSources: auto}, nil
	}
	p := all[0]
	s.overlay(&p)
	return p, nil
}

// UserPresencePatch changes the presence of a user; nil fields stay.
type UserPresencePatch struct {
	Sources         *[]string
	DebounceSeconds *int
}

// SetUserPresence sets the sources (the manual ones: the phones are always
// part of it) and the debounce time of the user's presence, creating it on
// first use. The actor must be able to see every new source capability.
func (s *Service) SetUserPresence(ctx context.Context, actor policy.Actor, userID string, patch UserPresencePatch) (Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if userID == "" {
		return Person{}, invalid("no user")
	}
	if err := s.checkUser(ctx, userID); err != nil {
		return Person{}, err
	}
	var existing string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM helper_persons WHERE user_id = ?`, userID).Scan(&existing)
	switch {
	case err == nil:
		return s.updatePersonLocked(ctx, actor, existing, PersonPatch{Sources: patch.Sources, DebounceSeconds: patch.DebounceSeconds})
	case !errors.Is(err, sql.ErrNoRows):
		return Person{}, err
	}
	in := PersonInput{UserID: userID, DebounceSeconds: patch.DebounceSeconds}
	if patch.Sources != nil {
		in.Sources = *patch.Sources
	}
	auto, err := s.autoSources(ctx, userID)
	if err != nil {
		return Person{}, err
	}
	if len(in.Sources) == 0 && len(auto) == 0 {
		// Nothing to follow: no presence is created (the debounce time
		// alone is not worth a capability).
		return s.userPresenceLocked(ctx, userID)
	}
	return s.createPersonLocked(ctx, actor, in)
}

// EnsureUserPresence makes the presence of the user follow what the core
// assigns itself: it creates the presence if the user has phones and none
// yet, and picks up new phones at once (otherwise with the next resync).
// Called after a phone was registered; failures are the caller's to log.
func (s *Service) EnsureUserPresence(ctx context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var existing string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM helper_persons WHERE user_id = ?`, userID).Scan(&existing)
	switch {
	case err == nil:
		s.resync(ctx)
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	auto, err := s.autoSources(ctx, userID)
	if err != nil || len(auto) == 0 {
		return err
	}
	_, err = s.createPersonLocked(ctx, policy.Actor{}, PersonInput{UserID: userID})
	return err
}

// backfillUserPresence gives every user with a phone a presence (users that
// registered a phone before presence belonged to users). s.mu is held; the
// presence state is not started yet, so only rows are written.
func (s *Service) backfillUserPresence(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id FROM users u
		WHERE EXISTS (SELECT 1 FROM mobile_devices md WHERE md.user_id = u.id)
		  AND NOT EXISTS (SELECT 1 FROM helper_persons p WHERE p.user_id = u.id)
		ORDER BY u.created_at, u.id`)
	if err != nil {
		return err
	}
	var users []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		users = append(users, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, uid := range users {
		name, _, err := s.userPersonName(ctx, uid, "")
		if err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO helper_persons (id, name, user_id, debounce_seconds, present, created_at) VALUES (?,?,?,?,0,?)`,
			ids.New(), name, uid, DefaultDebounceSeconds, store.FormatTime(time.Now().UTC().Truncate(time.Second))); err != nil {
			return err
		}
	}
	return nil
}

// syncRowName keeps the stored name of a user's person in line with the
// user's display name (the stored name stays when the user is deleted).
// Best effort: s.mu is held.
func (s *Service) syncRowName(ctx context.Context, p Person) {
	if p.UserID == "" {
		return
	}
	want, _, err := s.userPersonName(ctx, p.UserID, p.ID)
	if err != nil || want == p.rowName {
		return
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE helper_persons SET name = ? WHERE id = ?`, want, p.ID); err != nil {
		slog.Warn("helpers: rename person", "person", p.ID, "err", err)
	}
}
