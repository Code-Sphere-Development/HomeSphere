package calendar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/calendar/caldav"
	"smarthome/internal/calendar/ical"
	"smarthome/internal/events"
)

// ClassSecretMissing is the error class of a source whose password is
// missing (cleared by an import) or cannot be opened (spec §7).
const ClassSecretMissing = "secret_missing"

// Scheduling (spec §4, §7).
const (
	// MaxConcurrentSyncs sources are synced at the same time at most.
	MaxConcurrentSyncs = 3
	// DailyHour:DailyMinute is the platform time of the daily re-expansion
	// and trigger log cleanup.
	DailyHour, DailyMinute = 3, 30
	// TriggerLogKeep is how long trigger log entries are kept.
	TriggerLogKeep = 3 * 24 * time.Hour
	// maxSleep bounds one scheduler timer, so new sources, changed
	// intervals and clock jumps are noticed.
	maxSleep = time.Minute
)

// RemoteError is a failed exchange with a calendar server, by error class
// (spec §7). It never carries server text.
type RemoteError struct{ Class string }

func (e *RemoteError) Error() string { return "calendar: server: " + e.Class }

// ClientFactory builds the CalDAV/ICS client for a source.
type ClientFactory func(baseURL, username, password string) (*caldav.Client, error)

// DefaultClientFactory builds clients with the default HTTP settings.
func DefaultClientFactory(baseURL, username, password string) (*caldav.Client, error) {
	return caldav.New(baseURL, username, password, caldav.Options{})
}

// Service syncs the sources with their servers, re-expands occurrences
// daily and writes events (write.go). Syncs of one source never overlap,
// at most MaxConcurrentSyncs run at once, and everything that materializes
// a calendar holds its source's lock (Materialize reads outside its
// transaction).
type Service struct {
	st        *Store
	bus       *events.Bus
	clock     automations.Clock
	loc       func() *time.Location
	newClient ClientFactory

	sem chan struct{}

	mu          sync.Mutex
	locks       map[string]chan struct{} // per source
	lastAttempt map[string]time.Time     // per source, start of the last sync
	running     map[string]bool          // syncs started by Run
}

// NewService creates a Service. loc returns the platform time zone (nil
// result: UTC); newClient nil uses DefaultClientFactory.
func NewService(st *Store, bus *events.Bus, clock automations.Clock, loc func() *time.Location, newClient ClientFactory) *Service {
	if newClient == nil {
		newClient = DefaultClientFactory
	}
	if loc == nil {
		loc = func() *time.Location { return time.UTC }
	}
	return &Service{st: st, bus: bus, clock: clock, loc: loc, newClient: newClient,
		sem:   make(chan struct{}, MaxConcurrentSyncs),
		locks: map[string]chan struct{}{}, lastAttempt: map[string]time.Time{}, running: map[string]bool{}}
}

func (s *Service) location() *time.Location {
	if l := s.loc(); l != nil {
		return l
	}
	return time.UTC
}

// lockSource takes the lock of a source; the returned func releases it.
func (s *Service) lockSource(ctx context.Context, id string) (func(), error) {
	s.mu.Lock()
	ch := s.locks[id]
	if ch == nil {
		ch = make(chan struct{}, 1)
		s.locks[id] = ch
	}
	s.mu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Run schedules the syncs (each source every interval_min minutes, the
// first one right away when the last success is older than that), the
// daily re-expansion at 03:30 platform time and the daily trigger log
// cleanup. It returns when ctx ends, after the running work finished.
func (s *Service) Run(ctx context.Context) {
	wake := make(chan struct{}, 1)
	signal := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	nextDaily := nextDailyAt(s.clock.Now(), s.location())
	for {
		now := s.clock.Now()
		if !now.Before(nextDaily) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s.daily(ctx)
			}()
			nextDaily = nextDailyAt(now, s.location())
		}
		next := s.startDue(ctx, now, &wg, signal)
		if nextDaily.Before(next) {
			next = nextDaily
		}
		d := min(max(next.Sub(now), 0), maxSleep)
		t := s.clock.AfterFunc(d, signal)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-wake:
		}
		t.Stop()
	}
}

// startDue starts the syncs that are due and returns when the next one
// is.
func (s *Service) startDue(ctx context.Context, now time.Time, wg *sync.WaitGroup, done func()) time.Time {
	next := now.Add(maxSleep)
	srcs, err := s.st.ListSources(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("calendar: list sources", "err", err)
		}
		return next
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	known := map[string]bool{}
	for _, src := range srcs {
		known[src.ID] = true
		if s.running[src.ID] {
			continue
		}
		interval := time.Duration(src.IntervalMin) * time.Minute
		due := now
		if at, ok := s.lastAttempt[src.ID]; ok {
			due = at.Add(interval)
		} else if src.LastSyncAt != nil {
			due = src.LastSyncAt.Add(interval)
		}
		if due.After(now) {
			if due.Before(next) {
				next = due
			}
			continue
		}
		s.running[src.ID] = true
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_ = s.SyncNow(ctx, id)
			s.mu.Lock()
			delete(s.running, id)
			s.mu.Unlock()
			done()
		}(src.ID)
	}
	for id := range s.lastAttempt {
		if !known[id] {
			delete(s.lastAttempt, id)
		}
	}
	return next
}

// nextDailyAt is the first 03:30 in loc after now.
func nextDailyAt(now time.Time, loc *time.Location) time.Time {
	y, m, d := now.In(loc).Date()
	t := time.Date(y, m, d, DailyHour, DailyMinute, 0, 0, loc)
	if !t.After(now) {
		t = time.Date(y, m, d+1, DailyHour, DailyMinute, 0, 0, loc)
	}
	return t
}

// daily re-expands every calendar (the window moves along) and prunes the
// trigger log.
func (s *Service) daily(ctx context.Context) {
	if err := s.Rematerialize(ctx); err != nil && ctx.Err() == nil {
		slog.Error("calendar: daily re-expansion", "err", err)
	}
	if err := s.st.PruneTriggerLog(ctx, s.clock.Now().Add(-TriggerLogKeep)); err != nil && ctx.Err() == nil {
		slog.Error("calendar: prune trigger log", "err", err)
	}
}

// Rematerialize runs Materialize for every calendar, each under its
// source's lock, and announces the calendars whose occurrences changed.
// A failing calendar does not stop the others; the errors are joined.
func (s *Service) Rematerialize(ctx context.Context) error {
	srcs, err := s.st.ListSources(ctx)
	if err != nil {
		return err
	}
	var errs []error
	var changed []string
	for _, src := range srcs {
		unlock, err := s.lockSource(ctx, src.ID)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		cals, err := s.st.ListCalendars(ctx, src.ID)
		if err != nil {
			errs = append(errs, err)
		}
		for _, c := range cals {
			ch, err := s.materialize(ctx, c.ID)
			if err != nil {
				errs = append(errs, err)
			}
			if ch {
				changed = append(changed, c.ID)
			}
		}
		unlock()
	}
	s.announce(changed)
	return errors.Join(errs...)
}

// materialize re-expands one calendar and reports whether its occurrences
// changed. The caller holds the source lock.
func (s *Service) materialize(ctx context.Context, calID string) (bool, error) {
	before, err := s.digest(ctx, calID)
	if err != nil {
		return false, err
	}
	if err := s.st.Materialize(ctx, calID, s.location()); err != nil {
		return false, err
	}
	after, err := s.digest(ctx, calID)
	if err != nil {
		return false, err
	}
	return before != after, nil
}

// digest fingerprints the occurrences of a calendar.
func (s *Service) digest(ctx context.Context, calID string) (string, error) {
	rows, err := s.st.db.QueryContext(ctx, `SELECT occ_key, href, uid, start_utc, end_utc, all_day, title, location,
		description, private, recurring FROM calendar_occurrences WHERE calendar_id = ? ORDER BY occ_key`, calID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := sha256.New()
	var v [11]string
	ptrs := make([]any, len(v))
	for i := range v {
		ptrs[i] = &v[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return "", err
		}
		for _, f := range v {
			h.Write([]byte(f))
			h.Write([]byte{0})
		}
		h.Write([]byte{1})
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Service) announce(calIDs []string) {
	if len(calIDs) == 0 || s.bus == nil {
		return
	}
	slices.Sort(calIDs)
	s.bus.Publish(events.Event{Kind: events.KindCalendarsChanged, Payload: ChangedEvent{CalendarIDs: calIDs},
		At: s.clock.Now()})
}

// SyncNow syncs one source right away: it waits for a running sync of the
// same source and for a free slot (MaxConcurrentSyncs). The outcome is
// recorded on the source (success: last_sync_at, last_error cleared;
// failure: the error class, the copy stays) and returned: nil, a
// *RemoteError, ErrNotFound or a context or database error.
func (s *Service) SyncNow(ctx context.Context, sourceID string) error {
	unlock, err := s.lockSource(ctx, sourceID)
	if err != nil {
		return err
	}
	defer unlock()
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.sem }()
	return s.syncLocked(ctx, sourceID)
}

// syncLocked syncs a source; the caller holds its lock and a slot.
func (s *Service) syncLocked(ctx context.Context, sourceID string) error {
	src, err := s.st.GetSource(ctx, sourceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.lastAttempt[sourceID] = s.clock.Now()
	s.mu.Unlock()
	cals, err := s.st.ListCalendars(ctx, sourceID)
	if err != nil {
		return err
	}
	var changed []string
	class, err := s.fetchSource(ctx, src, cals, &changed)
	s.announce(changed)
	if err != nil {
		return err // database or context error: nothing recorded
	}
	if err := s.st.SetSyncResult(ctx, sourceID, s.clock.Now(), class); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if class != "" {
		slog.Warn("calendar: sync failed", "source", sourceID, "class", class)
		return &RemoteError{Class: class}
	}
	return nil
}

// fetchSource fetches every calendar of a source and replaces the copies
// that changed (their ids go to changed). class is the error class of the
// first failing calendar ("" when all succeeded); the other calendars are
// still fetched. err is a local (database, context) failure.
func (s *Service) fetchSource(ctx context.Context, src Source, cals []Calendar, changed *[]string) (class string, err error) {
	if len(cals) == 0 {
		return "", nil
	}
	client, password, class, err := s.client(ctx, src, cals)
	if class != "" || err != nil {
		return class, err
	}
	for _, c := range cals {
		var cl string
		var ch bool
		var err error
		if src.Kind == KindICS {
			cl, ch, err = s.fetchICS(ctx, client, src, password, c)
		} else {
			cl, ch, err = s.fetchCalDAV(ctx, client, c)
		}
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue // calendar removed meanwhile
			}
			return "", err
		}
		if cl != "" && class == "" {
			class = cl
		}
		if ch {
			*changed = append(*changed, c.ID)
		}
	}
	return class, nil
}

// client builds the client of a source with its password and trusts the
// stored calendar URLs. A missing or unreadable password is class
// secret_missing.
func (s *Service) client(ctx context.Context, src Source, cals []Calendar) (*caldav.Client, string, string, error) {
	password, err := s.st.SourceSecret(ctx, src.ID)
	if errors.Is(err, ErrSecretUnreadable) || (err == nil && src.Username != "" && password == "") {
		return nil, "", ClassSecretMissing, nil
	}
	if err != nil {
		return nil, "", "", err
	}
	user, pass := src.Username, password
	if src.Kind == KindICS {
		user, pass = "", "" // FetchICS takes the credentials per call
	}
	client, err := s.newClient(src.URL, user, pass)
	if err != nil {
		return nil, "", caldav.ClassBadResponse, nil
	}
	for _, c := range cals {
		if src.Kind == KindCalDAV {
			if err := client.Trust(c.RemoteURL); err != nil {
				return nil, "", caldav.ClassBadResponse, nil
			}
		}
	}
	return client, password, "", nil
}

// fetchCalDAV syncs one CalDAV calendar: unchanged ctag → nothing, else
// the window is fetched, stored and expanded.
func (s *Service) fetchCalDAV(ctx context.Context, client *caldav.Client, c Calendar) (class string, changed bool, err error) {
	ctag, err := client.CTag(ctx, c.RemoteURL)
	if err != nil {
		return remoteClass(ctx, err)
	}
	if ctag != "" && ctag == c.CTag {
		return "", false, nil
	}
	from, to := Window(s.clock.Now())
	remote, err := client.FetchEvents(ctx, c.RemoteURL, from, to)
	if err != nil {
		return remoteClass(ctx, err)
	}
	objs := make([]Object, 0, len(remote))
	for _, o := range remote {
		objs = append(objs, Object{Href: o.Href, UID: objectUID(o.ICS), ETag: o.ETag, ICS: o.ICS})
	}
	return s.replace(ctx, c.ID, objs, ctag)
}

// fetchICS syncs an ICS subscription: conditional GET, one object per UID.
// The calendar's ctag column keeps "etag|last-modified" of the feed.
func (s *Service) fetchICS(ctx context.Context, client *caldav.Client, src Source, password string, c Calendar) (class string, changed bool, err error) {
	etag, lm := splitFeedTag(c.CTag)
	body, etag, lm, fresh, err := client.FetchICS(ctx, c.RemoteURL, src.Username, password, etag, lm)
	if err != nil {
		return remoteClass(ctx, err)
	}
	if !fresh {
		return "", false, nil
	}
	if _, err := ical.Parse(strings.NewReader(body)); err != nil {
		return caldav.ClassBadResponse, false, nil
	}
	return s.replace(ctx, c.ID, splitFeed(body), joinFeedTag(etag, lm))
}

// replace stores the new copy of a calendar and re-expands it.
func (s *Service) replace(ctx context.Context, calID string, objs []Object, ctag string) (string, bool, error) {
	if err := s.st.ReplaceObjects(ctx, calID, objs, ctag); err != nil {
		return "", false, err
	}
	ch, err := s.materialize(ctx, calID)
	return "", ch, err
}

// remoteClass classifies a client error; a cancelled sync is no remote
// failure but ends the sync.
func remoteClass(ctx context.Context, err error) (string, bool, error) {
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	return caldav.ErrorClass(err), false, nil
}

func splitFeedTag(tag string) (etag, lastModified string) {
	// Last-Modified (an HTTP date) never contains "|".
	i := strings.LastIndex(tag, "|")
	if i < 0 {
		return "", ""
	}
	return tag[:i], tag[i+1:]
}

func joinFeedTag(etag, lastModified string) string {
	if etag == "" && lastModified == "" {
		return ""
	}
	return etag + "|" + lastModified
}

// objectUID is the UID of the first VEVENT of a calendar object ("" when
// it has none or does not parse).
func objectUID(ics string) string {
	c, err := ical.Parse(strings.NewReader(ics))
	if err != nil {
		return ""
	}
	var find func(*ical.Component) string
	find = func(c *ical.Component) string {
		if c.Name == "VEVENT" {
			if p, ok := c.Prop("UID"); ok {
				return strings.TrimSpace(p.Value)
			}
			return ""
		}
		for _, ch := range c.Children {
			if uid := find(ch); uid != "" {
				return uid
			}
		}
		return ""
	}
	return find(c)
}

// splitFeed cuts an ICS feed into one object per UID (href = UID): a
// VCALENDAR with the feed's VERSION, PRODID and CALSCALE, the VTIMEZONEs
// its events name and every VEVENT of that UID, line for line as in the
// feed. VEVENTs without UID are dropped. Objects keep the order of their
// UIDs' first appearance.
func splitFeed(body string) []Object {
	body = strings.TrimPrefix(body, "\ufeff")
	type block struct {
		kind, key string // key: UID of a VEVENT, TZID of a VTIMEZONE
		raw, flat strings.Builder
	}
	var header strings.Builder
	seenHeader := map[string]bool{}
	var zones []*block
	events := map[string][]*block{}
	var order []string
	var stack []string
	var cur *block

	handle := func(raw, flat string) {
		name, value, _ := strings.Cut(flat, ":")
		if i := strings.IndexByte(name, ';'); i >= 0 {
			name = name[:i]
		}
		name = strings.ToUpper(strings.TrimSpace(name))
		value = strings.TrimSpace(value)
		inCal := len(stack) >= 1 && stack[0] == "VCALENDAR"
		switch name {
		case "BEGIN":
			comp := strings.ToUpper(value)
			if cur == nil && inCal && len(stack) == 1 && (comp == "VEVENT" || comp == "VTIMEZONE") {
				cur = &block{kind: comp}
			}
			stack = append(stack, comp)
		case "END":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default:
			if cur != nil && len(stack) == 2 {
				if (cur.kind == "VEVENT" && name == "UID") || (cur.kind == "VTIMEZONE" && name == "TZID") {
					if cur.key == "" {
						cur.key = value
					}
				}
			}
			if cur == nil && inCal && len(stack) == 1 && !seenHeader[name] &&
				(name == "VERSION" || name == "PRODID" || name == "CALSCALE") {
				seenHeader[name] = true
				header.WriteString(raw)
			}
		}
		if cur != nil {
			cur.raw.WriteString(raw)
			cur.flat.WriteString(flat)
			cur.flat.WriteByte('\n')
			if len(stack) == 1 { // the block's END
				switch {
				case cur.key == "":
				case cur.kind == "VTIMEZONE":
					zones = append(zones, cur)
				default:
					if events[cur.key] == nil {
						order = append(order, cur.key)
					}
					events[cur.key] = append(events[cur.key], cur)
				}
				cur = nil
			}
		}
	}

	var raw, flat strings.Builder
	flush := func() {
		if raw.Len() > 0 {
			handle(raw.String(), flat.String())
		}
		raw.Reset()
		flat.Reset()
	}
	for len(body) > 0 {
		line := body
		if i := strings.IndexByte(body, '\n'); i >= 0 {
			line, body = body[:i+1], body[i+1:]
		} else {
			body = ""
		}
		content := strings.TrimRight(line, "\r\n")
		if !strings.HasSuffix(line, "\n") {
			line += "\r\n"
		}
		if content != "" && (content[0] == ' ' || content[0] == '\t') && raw.Len() > 0 {
			raw.WriteString(line)
			flat.WriteString(content[1:])
			continue
		}
		flush()
		if content == "" {
			continue
		}
		raw.WriteString(line)
		flat.WriteString(content)
	}
	flush()

	hdr := header.String()
	if !seenHeader["VERSION"] {
		hdr = "VERSION:2.0\r\n" + hdr
	}
	out := make([]Object, 0, len(order))
	for _, uid := range order {
		var b strings.Builder
		b.WriteString("BEGIN:VCALENDAR\r\n")
		b.WriteString(hdr)
		var evs strings.Builder
		for _, e := range events[uid] {
			evs.WriteString(e.raw.String())
		}
		var flatEvs strings.Builder
		for _, e := range events[uid] {
			flatEvs.WriteString(e.flat.String())
		}
		for _, z := range zones {
			if strings.Contains(flatEvs.String(), z.key) {
				b.WriteString(z.raw.String())
			}
		}
		b.WriteString(evs.String())
		b.WriteString("END:VCALENDAR\r\n")
		out = append(out, Object{Href: uid, UID: uid, ICS: b.String()})
	}
	return out
}

// Discover checks a connection without storing anything. CalDAV: the
// calendars of the account, sorted by name. ICS: the feed as one
// read-only calendar (named by X-WR-CALNAME when present) and the number
// of its events (distinct UIDs). Failures are a *RemoteError; an unknown
// kind is ErrInvalid.
func (s *Service) Discover(ctx context.Context, kind, url, username, password string) ([]caldav.RemoteCalendar, int, error) {
	switch kind {
	case KindCalDAV:
		client, err := s.newClient(url, username, password)
		if err != nil {
			return nil, 0, invalid("url")
		}
		cals, err := client.Discover(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			return nil, 0, &RemoteError{Class: caldav.ErrorClass(err)}
		}
		return cals, 0, nil
	case KindICS:
		client, err := s.newClient(url, "", "")
		if err != nil {
			return nil, 0, invalid("url")
		}
		body, _, _, _, err := client.FetchICS(ctx, url, username, password, "", "")
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			return nil, 0, &RemoteError{Class: caldav.ErrorClass(err)}
		}
		comp, err := ical.Parse(strings.NewReader(body))
		if err != nil {
			return nil, 0, &RemoteError{Class: caldav.ClassBadResponse}
		}
		name := ""
		if p, ok := comp.Prop("X-WR-CALNAME"); ok {
			name = strings.TrimSpace(p.Value)
		}
		return []caldav.RemoteCalendar{{URL: url, Name: name}}, len(splitFeed(body)), nil
	}
	return nil, 0, invalid("kind")
}
