package helpers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// Presence is the device "presence" of the helper source with one
// binary_sensor capability per person ("person:<id>", display hint
// "presence") and "anyone" ("Jemand zu Hause").
//
// A person is present as soon as one source is on and away only when every
// source has been off, without interruption, for the person's debounce time.
// A source that is unavailable never counts as away: with no source on and
// one unavailable the person keeps the last state, reported with
// "uncertain": true.
//
// Sources are capabilities of other devices whose state reads as presence:
//   - binary_sensor (HA binary_sensor presence/occupancy/motion, Zigbee
//     presence sensors): reported {"on": bool};
//   - generic capabilities reporting {"state": "home" | ...}, which is how
//     the Home Assistant bridge maps person and device_tracker entities:
//     "home" is present, any other value away.
const (
	presenceDeviceID = "presence"
	extPersonPrefix  = "person:"
	extAnyone        = "anyone"

	// DefaultDebounceSeconds is the debounce time of a new person.
	DefaultDebounceSeconds = 180
	maxDebounceSeconds     = 86400
	maxSources             = 20

	// resyncInterval is how often all persons are recomputed from the
	// registry: the bus drops events for slow subscribers and some
	// transitions (stale detection, bulk availability changes) may not
	// reach us, so the event path alone could leave presence wrong.
	resyncInterval = 60 * time.Second
)

// Person is a tracked person. Present and Uncertain are the live state.
type Person struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	UserID          string   `json:"user_id"` // linked user, "" if none
	DebounceSeconds int      `json:"debounce_seconds"`
	Sources         []string `json:"sources"` // capability IDs, sorted: manual and automatic
	// AutoSources are the sources the core assigned itself (the presence of
	// the phones the user registered); they are part of Sources, cannot be
	// removed by hand and vanish with the phone.
	AutoSources []string  `json:"auto_sources"`
	Present     bool      `json:"present"`
	Uncertain   bool      `json:"uncertain"`
	CreatedAt   time.Time `json:"created_at"`

	rowName string // the stored name (Name follows the user's display name)
}

// PersonInput creates a person. A nil DebounceSeconds means the default.
type PersonInput struct {
	Name            string
	UserID          string
	DebounceSeconds *int
	Sources         []string
}

// PersonPatch changes a person; nil fields stay. An empty UserID unlinks.
type PersonPatch struct {
	Name            *string
	UserID          *string
	DebounceSeconds *int
	Sources         *[]string
}

// personExt is the external ID of the capability of person id.
func personExt(id string) string { return extPersonPrefix + id }

// PresenceExternalID is the external capability ID of the presence of
// person id, or of "Jemand zu Hause" for id "anyone".
func PresenceExternalID(id string) string {
	if id == extAnyone {
		return extAnyone
	}
	return personExt(id)
}

// presenceState is the live state of one person; guarded by Service.mu.
type presenceState struct {
	id        string
	name      string
	debounce  time.Duration
	sources   []string
	present   bool
	uncertain bool
	offSince  time.Time // all sources off since (zero: not counting)
	timer     stopper
	gen       uint64 // invalidates timers already fired
}

func (st *presenceState) stopTimer() {
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	st.gen++
}

// anyoneState is what was last reported for "anyone".
type anyoneState struct {
	known, on, uncertain bool
}

func presenceJSON(present, uncertain bool) json.RawMessage {
	m := map[string]any{"on": present}
	if uncertain {
		m["uncertain"] = true
	}
	b, _ := json.Marshal(m)
	return b
}

// sourceOn reads a source's state as presence. ok is false while the source
// is unavailable or its state is not understood.
func sourceOn(cs devices.CapState) (on, ok bool) {
	if cs.Availability != devices.AvailAvailable || len(cs.Reported) == 0 {
		return false, false
	}
	var r struct {
		On    *bool   `json:"on"`
		State *string `json:"state"`
	}
	if json.Unmarshal(cs.Reported, &r) != nil {
		return false, false
	}
	switch {
	case r.On != nil:
		return *r.On, true
	case r.State != nil:
		switch *r.State {
		case "", "unknown", "unavailable":
			return false, false
		}
		return *r.State == "home", true
	}
	return false, false
}

// startPresence builds the live state from the stored persons, subscribes to
// source states and reports everything (uncertain until the sources have
// spoken). s.mu is held.
func (s *Service) startPresence(ctx context.Context, persons []Person) error {
	s.presence = map[string]*presenceState{}
	for _, p := range persons {
		s.presence[p.ID] = &presenceState{
			id: p.ID, name: p.Name, debounce: time.Duration(p.DebounceSeconds) * time.Second,
			sources: p.Sources, present: p.Present, uncertain: true,
		}
	}
	s.reindex()
	lctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.sub = s.bus.SubscribeWithStats(256, events.KindState)
	s.scheduleResync()
	s.stopped = make(chan struct{})
	go s.listen(lctx, s.sub, s.stopped)
	if len(persons) == 0 {
		return nil
	}
	// The listener runs from here on; only the reports are repeated on
	// SQLITE_BUSY (a cold start writes a lot at once).
	return store.RetryBusy(ctx, StartBusyBudget, func(ctx context.Context) error {
		if err := s.syncDevice(ctx, persons); err != nil {
			return err
		}
		for _, p := range persons {
			if err := s.recompute(ctx, s.presence[p.ID], true); err != nil {
				return err
			}
		}
		return s.reportAnyone(ctx, true)
	})
}

// listen recomputes the persons whose source changed.
func (s *Service) listen(ctx context.Context, sub *events.Subscription, done chan struct{}) {
	defer close(done)
	var seenDropped uint64
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			se, ok := ev.Payload.(devices.StateEvent)
			if !ok {
				continue
			}
			s.mu.Lock()
			if d := sub.Dropped(); d > seenDropped {
				// Events were lost: recompute everything, not just this source.
				seenDropped = d
				s.resync(ctx)
			}
			for _, pid := range s.bySource[se.CapabilityID] {
				if st := s.presence[pid]; st != nil {
					if err := s.recompute(ctx, st, false); err != nil {
						slog.Error("helpers: presence", "person", pid, "err", err)
					}
				}
			}
			if len(s.bySource[se.CapabilityID]) > 0 {
				if err := s.reportAnyone(ctx, false); err != nil {
					slog.Error("helpers: presence anyone", "err", err)
				}
			}
			s.mu.Unlock()
		}
	}
}

// scheduleResync arms the next periodic resync. s.mu is held.
func (s *Service) scheduleResync() {
	s.resyncGen++
	gen := s.resyncGen
	s.resyncTimer = s.afterFunc(resyncInterval, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.resyncGen != gen {
			return
		}
		s.resync(context.Background())
		s.scheduleResync()
	})
}

// resync recomputes every person from the registry (and reloads the
// sources, so a deleted capability drops out), reporting only changes.
// s.mu is held.
func (s *Service) resync(ctx context.Context) {
	persons, err := s.persons(ctx)
	if err != nil {
		slog.Error("helpers: presence resync", "err", err)
		return
	}
	renamed := false
	for _, p := range persons {
		if st := s.presence[p.ID]; st != nil {
			if !slices.Equal(st.sources, p.Sources) { // a phone came or went: the capability lists the sources
				renamed = true
			}
			st.sources = p.Sources
			if st.name != p.Name {
				st.name, renamed = p.Name, true
			}
		}
		s.syncRowName(ctx, p)
	}
	if renamed { // a user was renamed: the capability follows
		if err := s.syncDevice(ctx, persons); err != nil {
			slog.Error("helpers: presence resync names", "err", err)
		}
	}
	s.reindex()
	for _, st := range s.presence {
		if err := s.recompute(ctx, st, false); err != nil {
			slog.Error("helpers: presence resync", "person", st.id, "err", err)
		}
	}
	if err := s.reportAnyone(ctx, false); err != nil {
		slog.Error("helpers: presence resync anyone", "err", err)
	}
}

// reindex rebuilds the source index. s.mu is held.
func (s *Service) reindex() {
	s.bySource = map[string][]string{}
	for id, st := range s.presence {
		for _, c := range st.sources {
			s.bySource[c] = append(s.bySource[c], id)
		}
	}
}

// recompute derives the person's state from the sources and reports and
// persists it if it changed (or force). s.mu is held.
func (s *Service) recompute(ctx context.Context, st *presenceState, force bool) error {
	var on, off, unavailable int
	for _, c := range st.sources {
		cs, err := s.reg.State(ctx, c)
		v, ok := false, false
		if err == nil {
			v, ok = sourceOn(cs)
		}
		switch {
		case !ok:
			unavailable++
		case v:
			on++
		default:
			off++
		}
	}
	wasPresent, wasUncertain := st.present, st.uncertain
	switch {
	case on > 0:
		st.stopTimer()
		st.offSince = time.Time{}
		st.present, st.uncertain = true, false
	case off > 0 && unavailable == 0:
		st.uncertain = false
		if !st.present {
			st.stopTimer()
			st.offSince = time.Time{}
			break
		}
		now := s.now()
		if st.offSince.IsZero() {
			st.offSince = now
		}
		if remaining := st.offSince.Add(st.debounce).Sub(now); remaining <= 0 {
			st.stopTimer()
			st.offSince = time.Time{}
			st.present = false
		} else if st.timer == nil {
			s.schedule(st, remaining)
		}
	case unavailable > 0:
		// Keep the last state; an unavailable source may be the one that
		// is on. The off time is not continuous any more.
		st.stopTimer()
		st.offSince = time.Time{}
		st.uncertain = true
	default: // no sources: nothing to follow
		st.stopTimer()
		st.offSince = time.Time{}
		st.uncertain = false
	}
	if st.present != wasPresent {
		if _, err := s.db.ExecContext(ctx, `UPDATE helper_persons SET present = ? WHERE id = ?`, st.present, st.id); err != nil {
			return err
		}
	}
	if force || st.present != wasPresent || st.uncertain != wasUncertain {
		return s.reg.ApplyStateFromPlugin(ctx, devices.HelpersPluginID, personExt(st.id), devices.AvailAvailable, "",
			presenceJSON(st.present, st.uncertain), s.now())
	}
	return nil
}

// schedule arms the debounce timer. s.mu is held.
func (s *Service) schedule(st *presenceState, d time.Duration) {
	st.gen++
	gen := st.gen
	st.timer = s.afterFunc(d, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if st.gen != gen || s.presence[st.id] != st {
			return
		}
		st.timer = nil
		ctx := context.Background()
		if err := s.recompute(ctx, st, false); err != nil {
			slog.Error("helpers: presence debounce", "person", st.id, "err", err)
			return
		}
		if err := s.reportAnyone(ctx, false); err != nil {
			slog.Error("helpers: presence anyone", "err", err)
		}
	})
}

// reportAnyone reports "Jemand zu Hause" if it changed (or force): on when
// any person is present, uncertain when nobody is present and some person is
// uncertain. s.mu is held.
func (s *Service) reportAnyone(ctx context.Context, force bool) error {
	if len(s.presence) == 0 {
		s.anyone = anyoneState{}
		return nil
	}
	var on, unc bool
	for _, st := range s.presence {
		on = on || st.present
		unc = unc || st.uncertain
	}
	unc = unc && !on
	if !force && s.anyone.known && s.anyone.on == on && s.anyone.uncertain == unc {
		return nil
	}
	if err := s.reg.ApplyStateFromPlugin(ctx, devices.HelpersPluginID, extAnyone, devices.AvailAvailable, "",
		presenceJSON(on, unc), s.now()); err != nil {
		return err
	}
	s.anyone = anyoneState{known: true, on: on, uncertain: unc}
	return nil
}

// syncDevice upserts the presence device with a capability per person (in
// the given order) and "anyone"; capabilities of persons no longer listed
// are dropped by the registry.
func (s *Service) syncDevice(ctx context.Context, persons []Person) error {
	caps := make([]devices.PluginCapability, 0, len(persons)+1)
	for _, p := range persons {
		caps = append(caps, devices.PluginCapability{
			ExternalID: personExt(p.ID), Key: personExt(p.ID), Name: p.Name,
			Type: devices.CapBinarySensor, DisplayHint: "presence",
			// The sources (capability IDs), so a widget can show a person's devices under the person.
			Attributes: map[string]any{"sources": sourcesOrEmpty(p.Sources)},
		})
	}
	caps = append(caps, devices.PluginCapability{
		ExternalID: extAnyone, Key: extAnyone, Name: "Jemand zu Hause",
		Type: devices.CapBinarySensor, DisplayHint: "presence",
	})
	return s.reg.UpsertFromPlugin(ctx, devices.HelpersPluginID, devices.PluginDevice{
		ExternalID: presenceDeviceID, Name: "Anwesenheit", Model: "Anwesenheit", Capabilities: caps,
	})
}

func sourcesOrEmpty(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func cleanDebounce(v *int) (int, error) {
	if v == nil {
		return DefaultDebounceSeconds, nil
	}
	if *v < 0 || *v > maxDebounceSeconds {
		return 0, invalid("debounce must be 0 to %d seconds", maxDebounceSeconds)
	}
	return *v, nil
}

// checkUser verifies a linked user exists ("" is none).
func (s *Service) checkUser(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("unknown user")
	}
	return err
}

// checkUserFree verifies that no other person than except already belongs to
// the user: a user has one presence.
func (s *Service) checkUserFree(ctx context.Context, userID, except string) error {
	if userID == "" {
		return nil
	}
	var other string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM helper_persons WHERE user_id = ? AND id <> ?`, userID, except).Scan(&other)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return invalid("the user already has a presence")
}

// userPersonName is the name a user's presence is stored under: the display
// name, extended by the username (then the ID) if another person already
// has it (names of persons are unique).
func (s *Service) userPersonName(ctx context.Context, userID, except string) (row, display string, err error) {
	var username string
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(display_name, ''), username), username FROM users WHERE id = ?`, userID).
		Scan(&display, &username); err != nil {
		return "", "", err
	}
	for _, cand := range []string{display, display + " (" + username + ")"} {
		if n := []rune(cand); len(n) > maxNameLen {
			cand = string(n[:maxNameLen])
		}
		var one int
		err := s.db.QueryRowContext(ctx, `SELECT 1 FROM helper_persons WHERE name = ? COLLATE NOCASE AND id <> ?`, cand, except).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return cand, display, nil
		}
		if err != nil {
			return "", "", err
		}
	}
	return userID, display, nil // IDs are unique
}

// without returns list minus the elements of drop (order kept).
func without(list, drop []string) []string {
	d := map[string]bool{}
	for _, c := range drop {
		d[c] = true
	}
	out := []string{}
	for _, c := range list {
		if !d[c] {
			out = append(out, c)
		}
	}
	return out
}

// mergeSources is the sorted union of a and b.
func mergeSources(a, b []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, l := range [][]string{a, b} {
		for _, c := range l {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	sort.Strings(out)
	return out
}

// cleanSources normalizes the source list and checks the capabilities not in
// existing: the actor must see them, they must read as presence (binary_sensor
// or generic) and must not belong to the helper source (a person cannot
// follow presence itself).
func (s *Service) cleanSources(ctx context.Context, actor policy.Actor, in, existing []string) ([]string, error) {
	had := map[string]bool{}
	for _, c := range existing {
		had[c] = true
	}
	seen := map[string]bool{}
	out := []string{}
	for _, c := range in {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
		if had[c] {
			continue
		}
		lvl, err := s.reg.CapabilityLevel(ctx, actor, c)
		if errors.Is(err, devices.ErrNotFound) || err == nil && lvl < policy.LevelView {
			return nil, invalid("unknown capability %q", c)
		}
		if err != nil {
			return nil, err
		}
		cp, err := s.reg.GetCapability(ctx, c)
		if err != nil {
			return nil, err
		}
		if cp.Type != devices.CapBinarySensor && cp.Type != devices.CapGeneric {
			return nil, invalid("capability %q (%s) is not a presence source", c, cp.Type)
		}
		var one int
		err = s.db.QueryRowContext(ctx, `SELECT 1 FROM capability_sources WHERE capability_id = ? AND plugin_id = ?`,
			c, devices.HelpersPluginID).Scan(&one)
		if err == nil {
			return nil, invalid("capability %q belongs to the helpers", c)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if len(out) > maxSources {
		return nil, invalid("at most %d sources", maxSources)
	}
	sort.Strings(out)
	return out, nil
}

// CreatePerson adds a person with its sources; actor must be able to see
// every source capability (admins see all).
//
// A person with a user is that user's presence: it is named after the user
// (in.Name is ignored) and the phones of the user are added as sources by
// the core. A person without a user is the legacy kind ("not assigned").
func (s *Service) CreatePerson(ctx context.Context, actor policy.Actor, in PersonInput) (Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.createPersonLocked(ctx, actor, in)
}

// createPersonLocked is CreatePerson with s.mu held.
func (s *Service) createPersonLocked(ctx context.Context, actor policy.Actor, in PersonInput) (Person, error) {
	debounce, err := cleanDebounce(in.DebounceSeconds)
	if err != nil {
		return Person{}, err
	}
	if err := s.checkUser(ctx, in.UserID); err != nil {
		return Person{}, err
	}
	if err := s.checkUserFree(ctx, in.UserID, ""); err != nil {
		return Person{}, err
	}
	var name, display string
	if in.UserID != "" {
		name, display, err = s.userPersonName(ctx, in.UserID, "")
	} else {
		name, err = cleanName(in.Name)
	}
	if err != nil {
		return Person{}, err
	}
	auto, err := s.autoSources(ctx, in.UserID)
	if err != nil {
		return Person{}, err
	}
	manual, err := s.cleanSources(ctx, actor, without(in.Sources, auto), nil)
	if err != nil {
		return Person{}, err
	}
	if display == "" {
		display = name
	}
	p := Person{ID: ids.New(), Name: display, rowName: name, UserID: in.UserID, DebounceSeconds: debounce,
		Sources: mergeSources(manual, auto), AutoSources: auto, CreatedAt: time.Now().UTC().Truncate(time.Second)}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO helper_persons (id, name, user_id, debounce_seconds, present, created_at) VALUES (?,?,?,?,0,?)`,
			p.ID, p.Name, nullString(p.UserID), p.DebounceSeconds, store.FormatTime(p.CreatedAt)); err != nil {
			return err
		}
		return insertSources(ctx, tx, p.ID, manual)
	})
	if err != nil {
		if store.IsUniqueViolation(err) {
			return Person{}, ErrDuplicate
		}
		return Person{}, err
	}
	all, err := s.persons(ctx)
	if err == nil {
		err = s.syncDevice(ctx, all)
	}
	if err != nil {
		if _, derr := s.db.ExecContext(ctx, `DELETE FROM helper_persons WHERE id = ?`, p.ID); derr != nil {
			slog.Error("helpers: roll back person", "person", p.ID, "err", derr)
		}
		return Person{}, err
	}
	st := &presenceState{id: p.ID, name: p.Name, debounce: time.Duration(debounce) * time.Second, sources: p.Sources, uncertain: true}
	s.presence[p.ID] = st
	s.reindex()
	err = s.recompute(ctx, st, true)
	if err == nil {
		err = s.reportAnyone(ctx, true)
	}
	if err != nil {
		s.rollbackPerson(ctx, st)
		return Person{}, err
	}
	p.Present, p.Uncertain = st.present, st.uncertain
	return p, nil
}

// rollbackPerson undoes a CreatePerson that failed after the commit: row,
// live state and capability. s.mu is held.
func (s *Service) rollbackPerson(ctx context.Context, st *presenceState) {
	st.stopTimer()
	delete(s.presence, st.id)
	s.reindex()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM helper_persons WHERE id = ?`, st.id); err != nil {
		slog.Error("helpers: roll back person", "person", st.id, "err", err)
	}
	rest, err := s.persons(ctx)
	if err == nil {
		if len(rest) == 0 {
			err = s.reg.RemoveFromPlugin(ctx, devices.HelpersPluginID, presenceDeviceID)
			if errors.Is(err, devices.ErrNotFound) {
				err = nil
			}
		} else {
			err = s.syncDevice(ctx, rest)
		}
	}
	if err != nil {
		slog.Error("helpers: roll back person device (Start repairs it)", "person", st.id, "err", err)
	}
	if err := s.reportAnyone(ctx, false); err != nil {
		slog.Error("helpers: roll back person anyone", "err", err)
	}
}

// UpdatePerson renames a person, relinks the user, changes the debounce time
// or replaces the sources.
func (s *Service) UpdatePerson(ctx context.Context, actor policy.Actor, id string, patch PersonPatch) (Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updatePersonLocked(ctx, actor, id, patch)
}

// updatePersonLocked is UpdatePerson with s.mu held.
func (s *Service) updatePersonLocked(ctx context.Context, actor policy.Actor, id string, patch PersonPatch) (Person, error) {
	p, err := s.person(ctx, id)
	if err != nil {
		return Person{}, err
	}
	oldName := p.Name
	debounceChanged, sourcesChanged := false, false
	// The stored sources are the manual ones; the automatic ones follow
	// the user and are added on top.
	manual := without(p.Sources, p.AutoSources)
	if patch.Name != nil && p.UserID == "" {
		if p.Name, err = cleanName(*patch.Name); err != nil {
			return Person{}, err
		}
		p.rowName = p.Name
	}
	if patch.UserID != nil && *patch.UserID != p.UserID {
		if err := s.checkUser(ctx, *patch.UserID); err != nil {
			return Person{}, err
		}
		if err := s.checkUserFree(ctx, *patch.UserID, p.ID); err != nil {
			return Person{}, err
		}
		p.UserID = *patch.UserID
		sourcesChanged = true // the automatic sources change with the user
	}
	if p.UserID != "" {
		// Named after the user (also after a rename of the user).
		if p.rowName, p.Name, err = s.userPersonName(ctx, p.UserID, p.ID); err != nil {
			return Person{}, err
		}
	}
	if patch.DebounceSeconds != nil {
		if p.DebounceSeconds, err = cleanDebounce(patch.DebounceSeconds); err != nil {
			return Person{}, err
		}
		debounceChanged = true
	}
	if p.AutoSources, err = s.autoSources(ctx, p.UserID); err != nil {
		return Person{}, err
	}
	if patch.Sources != nil {
		if manual, err = s.cleanSources(ctx, actor, without(*patch.Sources, p.AutoSources), manual); err != nil {
			return Person{}, err
		}
		sourcesChanged = true
	}
	p.Sources = mergeSources(manual, p.AutoSources)
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE helper_persons SET name = ?, user_id = ?, debounce_seconds = ? WHERE id = ?`,
			p.rowName, nullString(p.UserID), p.DebounceSeconds, p.ID); err != nil {
			return err
		}
		if !sourcesChanged {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM helper_person_sources WHERE person_id = ?`, p.ID); err != nil {
			return err
		}
		return insertSources(ctx, tx, p.ID, manual)
	})
	if err != nil {
		if store.IsUniqueViolation(err) {
			return Person{}, ErrDuplicate
		}
		return Person{}, err
	}
	if p.Name != oldName {
		all, err := s.persons(ctx)
		if err == nil {
			err = s.syncDevice(ctx, all)
		}
		if err != nil {
			return Person{}, err
		}
	}
	st := s.stateOf(p)
	st.name, st.debounce, st.sources = p.Name, time.Duration(p.DebounceSeconds)*time.Second, p.Sources
	s.reindex()
	if debounceChanged || sourcesChanged {
		st.stopTimer()
		st.offSince = time.Time{}
	}
	if err := s.recompute(ctx, st, false); err != nil {
		return Person{}, err
	}
	if err := s.reportAnyone(ctx, false); err != nil {
		return Person{}, err
	}
	p.Present, p.Uncertain = st.present, st.uncertain
	return p, nil
}

// DeletePerson removes the person and its capability (the whole presence
// device with the last person). The device goes first, so a failure leaves
// the person in place instead of an orphan device.
func (s *Service) DeletePerson(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.person(ctx, id); err != nil {
		return err
	}
	all, err := s.persons(ctx)
	if err != nil {
		return err
	}
	rest := make([]Person, 0, len(all))
	for _, p := range all {
		if p.ID != id {
			rest = append(rest, p)
		}
	}
	if len(rest) == 0 {
		if err := s.reg.RemoveFromPlugin(ctx, devices.HelpersPluginID, presenceDeviceID); err != nil && !errors.Is(err, devices.ErrNotFound) {
			return err
		}
	} else if err := s.syncDevice(ctx, rest); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM helper_persons WHERE id = ?`, id); err != nil {
		return err
	}
	if st := s.presence[id]; st != nil {
		st.stopTimer()
		delete(s.presence, id)
	}
	s.reindex()
	return s.reportAnyone(ctx, false)
}

// Persons lists all persons sorted by name (case-insensitive), then ID.
func (s *Service) Persons(ctx context.Context) ([]Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ps, err := s.persons(ctx)
	for i := range ps {
		s.overlay(&ps[i])
	}
	return ps, err
}

// Person returns one person.
func (s *Service) Person(ctx context.Context, id string) (Person, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.person(ctx, id)
	if err == nil {
		s.overlay(&p)
	}
	return p, err
}

// overlay sets the live state. s.mu is held.
func (s *Service) overlay(p *Person) {
	if st := s.presence[p.ID]; st != nil {
		p.Present, p.Uncertain = st.present, st.uncertain
	}
}

// stateOf returns the live state of p, creating it if missing (a service
// that was not started). s.mu is held.
func (s *Service) stateOf(p Person) *presenceState {
	if st := s.presence[p.ID]; st != nil {
		return st
	}
	st := &presenceState{id: p.ID, name: p.Name, present: p.Present, uncertain: true}
	s.presence[p.ID] = st
	return st
}

func nullString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func insertSources(ctx context.Context, tx *sql.Tx, personID string, sources []string) error {
	for _, c := range sources {
		if _, err := tx.ExecContext(ctx, `INSERT INTO helper_person_sources (person_id, capability_id) VALUES (?,?)`, personID, c); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) person(ctx context.Context, id string) (Person, error) {
	all, err := s.personsWhere(ctx, `WHERE p.id = ?`, id)
	if err != nil {
		return Person{}, err
	}
	if len(all) == 0 {
		return Person{}, ErrNotFound
	}
	return all[0], nil
}

func (s *Service) persons(ctx context.Context) ([]Person, error) { return s.personsWhere(ctx, ``) }

func (s *Service) personsWhere(ctx context.Context, where string, args ...any) ([]Person, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, COALESCE(NULLIF(u.display_name, ''), u.username, p.name), p.name,
		COALESCE(p.user_id, ''), p.debounce_seconds, p.present, p.created_at
		FROM helper_persons p LEFT JOIN users u ON u.id = p.user_id `+where+` ORDER BY 2 COLLATE NOCASE, p.id`, args...)
	if err != nil {
		return nil, err
	}
	out := []Person{}
	for rows.Next() {
		var p Person
		var created string
		if err := rows.Scan(&p.ID, &p.Name, &p.rowName, &p.UserID, &p.DebounceSeconds, &p.Present, &created); err != nil {
			rows.Close()
			return nil, err
		}
		if p.CreatedAt, err = store.ParseTime(created); err != nil {
			rows.Close()
			return nil, err
		}
		p.Sources, p.AutoSources = []string{}, []string{}
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byID := map[string]*Person{}
	for i := range out {
		byID[out[i].ID] = &out[i]
	}
	srows, err := s.db.QueryContext(ctx, `SELECT person_id, capability_id FROM helper_person_sources ORDER BY person_id, capability_id`)
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	for srows.Next() {
		var pid, cid string
		if err := srows.Scan(&pid, &cid); err != nil {
			return nil, err
		}
		if p := byID[pid]; p != nil {
			p.Sources = append(p.Sources, cid)
		}
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}
	auto, err := s.autoSourcesByUser(ctx)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if list := auto[out[i].UserID]; out[i].UserID != "" && len(list) > 0 {
			out[i].AutoSources = list
			out[i].Sources = mergeSources(out[i].Sources, list)
		}
	}
	return out, nil
}

// mobilePresenceKey is the key of the presence capability of a phone
// (internal/mobile, KeyPresence; its external ID is "<device>:presence").
const mobilePresenceKey = "presence"

// autoSourcesByUser maps every user to the presence capabilities of the
// phones they registered (sorted): their devices count for the user's
// presence without any manual step and are gone with the phone.
func (s *Service) autoSourcesByUser(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT md.user_id, cs.capability_id
		FROM mobile_devices md JOIN capability_sources cs
		  ON cs.plugin_id = ? AND cs.external_capability_id = md.id || ':' || ?
		ORDER BY md.user_id, cs.capability_id`, devices.MobileAppPluginID, mobilePresenceKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var uid, cid string
		if err := rows.Scan(&uid, &cid); err != nil {
			return nil, err
		}
		out[uid] = append(out[uid], cid)
	}
	return out, rows.Err()
}

// autoSources are the automatic sources of one user (none for "").
func (s *Service) autoSources(ctx context.Context, userID string) ([]string, error) {
	if userID == "" {
		return []string{}, nil
	}
	all, err := s.autoSourcesByUser(ctx)
	if err != nil {
		return nil, err
	}
	if all[userID] == nil {
		return []string{}, nil
	}
	return all[userID], nil
}
