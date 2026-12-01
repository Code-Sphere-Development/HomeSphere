package calendar

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"smarthome/internal/devices"
	"smarthome/internal/ids"
	"smarthome/internal/secrets"
	"smarthome/internal/store"
)

// Store keeps sources, calendars, access lists, objects and occurrences.
type Store struct {
	db  *store.DB
	box *secrets.Box
	now func() time.Time
}

// NewStore creates a Store. box seals the source passwords; clock is the
// time source (nil: time.Now).
func NewStore(db *store.DB, box *secrets.Box, clock func() time.Time) *Store {
	if clock == nil {
		clock = time.Now
	}
	return &Store{db: db, box: box, now: clock}
}

type rowScanner interface{ Scan(dest ...any) error }

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func exists(ctx context.Context, q queryer, table, id string) (bool, error) {
	var n int
	// table is one of the constant names below, never user input.
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

func count(ctx context.Context, q queryer, table string) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n)
	return n, err
}

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// ---- Sources ----

const sourceCols = `id, kind, name, url, username, secret != '', interval_min, last_sync_at, last_error,
	created_at, updated_at, plugin_id`

func scanSource(r rowScanner) (Source, error) {
	var s Source
	var last sql.NullString
	var created, updated string
	if err := r.Scan(&s.ID, &s.Kind, &s.Name, &s.URL, &s.Username, &s.HasSecret, &s.IntervalMin, &last,
		&s.LastError, &created, &updated, &s.PluginID); err != nil {
		return Source{}, err
	}
	if last.Valid {
		if t, err := store.ParseTime(last.String); err == nil {
			s.LastSyncAt = &t
		}
	}
	s.CreatedAt, _ = store.ParseTime(created)
	s.UpdatedAt, _ = store.ParseTime(updated)
	return s, nil
}

// ListSources returns all sources by name (natural, case-insensitive).
func (s *Store) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sourceCols+` FROM calendar_sources`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b Source) int {
		if c := devices.NaturalCompare(a.Name, b.Name); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

// GetSource returns one source; a missing one is ErrNotFound.
func (s *Store) GetSource(ctx context.Context, id string) (Source, error) {
	src, err := scanSource(s.db.QueryRowContext(ctx, `SELECT `+sourceCols+` FROM calendar_sources WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, ErrNotFound
	}
	return src, err
}

// ValidSourceURL reports whether raw is an acceptable source or calendar URL
// for a source of the given kind (the check the store applies).
func ValidSourceURL(kind, raw string) bool { return validSourceURL(kind, raw) }

// ValidColor reports whether v is a #rrggbb colour.
func ValidColor(v string) bool { return colorRe.MatchString(v) }

func validSourceURL(kind, raw string) bool {
	if raw == "" || len(raw) > MaxURLLen {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return true
	case "webcal":
		return kind == KindICS
	}
	return false
}

func validName(v string, max int) bool {
	n := utf8.RuneCountInString(v)
	return strings.TrimSpace(v) == v && n >= 1 && n <= max
}

func (s *Store) seal(password string) (string, error) {
	if password == "" {
		return "", nil
	}
	if utf8.RuneCountInString(password) > MaxPasswordLen {
		return "", invalid("password")
	}
	if s.box == nil {
		return "", errors.New("calendar: no secret box")
	}
	return s.box.Seal([]byte(password))
}

// normalizeRemote validates a remote calendar and fills defaults: a name
// is shortened to the limit (empty: the fallback), an invalid color is
// dropped. ICS calendars are never writable.
func normalizeRemote(rc RemoteCalendar, kind, fallbackName string) (RemoteCalendar, error) {
	if kind == KindPlugin {
		// RemoteURL is the plugin's calendar id, not a URL.
		if rc.RemoteURL == "" || len(rc.RemoteURL) > MaxURLLen || strings.ContainsFunc(rc.RemoteURL, unicode.IsControl) {
			return rc, invalid("calendars")
		}
	} else if !validSourceURL(kind, rc.RemoteURL) {
		return rc, invalid("calendars")
	}
	rc.Name = strings.TrimSpace(rc.Name)
	if rc.Name == "" {
		rc.Name = fallbackName
	}
	if r := []rune(rc.Name); len(r) > MaxCalNameLen {
		rc.Name = string(r[:MaxCalNameLen])
	}
	if rc.Color != "" && !colorRe.MatchString(rc.Color) {
		rc.Color = ""
	}
	rc.Color = strings.ToLower(rc.Color)
	if kind == KindICS || kind == KindPlugin {
		rc.Writable = false
	}
	return rc, nil
}

// addCalendars inserts the calendars of a source inside tx, checking the
// overall limit of 50.
func (s *Store) addCalendars(ctx context.Context, tx *sql.Tx, sourceID string, rcs []RemoteCalendar) error {
	n, err := count(ctx, tx, "calendars")
	if err != nil {
		return err
	}
	if n+len(rcs) > MaxCalendars {
		return ErrLimit
	}
	now := store.FormatTime(s.now())
	for _, rc := range rcs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO calendars(id, source_id, remote_url, name, color, writable, ctag,
			created_at, updated_at) VALUES (?,?,?,?,?,?,'',?,?)`,
			ids.New(), sourceID, rc.RemoteURL, rc.Name, rc.Color, b2i(rc.Writable), now, now); err != nil {
			return err
		}
	}
	return nil
}

func dedupeRemote(rcs []RemoteCalendar, kind, fallback string) ([]RemoteCalendar, error) {
	seen := map[string]bool{}
	out := make([]RemoteCalendar, 0, len(rcs))
	for _, rc := range rcs {
		rc, err := normalizeRemote(rc, kind, fallback)
		if err != nil {
			return nil, err
		}
		if seen[rc.RemoteURL] {
			continue
		}
		seen[rc.RemoteURL] = true
		out = append(out, rc)
	}
	return out, nil
}

// CreateSource stores a source with its sealed password (nil or "": none)
// and the chosen calendars in one transaction. Kind, Name and URL are
// required; IntervalMin 0 means the default 15. An ICS source always gets
// exactly one calendar (its URL, named like the source). More than
// 20 sources or 50 calendars is ErrLimit.
func (s *Store) CreateSource(ctx context.Context, src Source, password *string, calendars []RemoteCalendar) (Source, error) {
	src.Name = strings.TrimSpace(src.Name)
	switch {
	case src.Kind != KindCalDAV && src.Kind != KindICS && src.Kind != KindPlugin:
		return Source{}, invalid("kind")
	case !validName(src.Name, MaxNameLen):
		return Source{}, invalid("name")
	case src.Kind == KindPlugin && (!pluginIDRe.MatchString(src.PluginID) || src.URL != "" || src.Username != ""):
		return Source{}, invalid("plugin_id")
	case src.Kind == KindPlugin && len(calendars) == 0:
		return Source{}, invalid("calendars")
	case src.Kind != KindPlugin && !validSourceURL(src.Kind, src.URL):
		return Source{}, invalid("url")
	case utf8.RuneCountInString(src.Username) > MaxUserLen:
		return Source{}, invalid("username")
	}
	if src.Kind != KindPlugin {
		src.PluginID = ""
	}
	if src.IntervalMin == 0 {
		src.IntervalMin = DefaultIntervalMin
		if src.Kind == KindPlugin {
			src.IntervalMin = DefaultPluginIntervalMin
		}
	}
	if src.IntervalMin < MinIntervalMin || src.IntervalMin > MaxIntervalMin {
		return Source{}, invalid("interval_min")
	}
	if src.Kind == KindICS {
		// A subscription is exactly its feed: the given list is ignored.
		calendars = []RemoteCalendar{{RemoteURL: src.URL, Name: src.Name}}
	}
	rcs, err := dedupeRemote(calendars, src.Kind, src.Name)
	if err != nil {
		return Source{}, err
	}
	var sealed string
	if password != nil && src.Kind != KindPlugin {
		if sealed, err = s.seal(*password); err != nil {
			return Source{}, err
		}
	}
	id := ids.New()
	now := store.FormatTime(s.now())
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		n, err := count(ctx, tx, "calendar_sources")
		if err != nil {
			return err
		}
		if n >= MaxSources {
			return ErrLimit
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO calendar_sources(id, kind, name, url, username, secret,
			interval_min, last_error, created_at, updated_at, plugin_id) VALUES (?,?,?,?,?,?,?,'',?,?,?)`,
			id, src.Kind, src.Name, src.URL, src.Username, sealed, src.IntervalMin, now, now, src.PluginID); err != nil {
			return err
		}
		return s.addCalendars(ctx, tx, id, rcs)
	})
	if err != nil {
		return Source{}, err
	}
	return s.GetSource(ctx, id)
}

// UpdateSource applies a patch. Password nil keeps the stored one (unless
// URL or username change: then it is dropped), ""
// clears it.
func (s *Store) UpdateSource(ctx context.Context, id string, p SourcePatch) (Source, error) {
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		cur, err := scanSource(tx.QueryRowContext(ctx, `SELECT `+sourceCols+` FROM calendar_sources WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if p.Name != nil {
			cur.Name = strings.TrimSpace(*p.Name)
			if !validName(cur.Name, MaxNameLen) {
				return invalid("name")
			}
		}
		// A changed URL or username without a new password drops the stored
		// one: the write-only password must not be sent to another address
		// or account (the source shows secret_missing until re-entered).
		dropSecret := (p.URL != nil && *p.URL != cur.URL) || (p.Username != nil && *p.Username != cur.Username)
		if cur.Kind == KindPlugin && ((p.URL != nil && *p.URL != "") || (p.Username != nil && *p.Username != "") ||
			(p.Password != nil && *p.Password != "")) {
			return invalid("url") // a plugin source has no address, account or password
		}
		if p.URL != nil && cur.Kind != KindPlugin {
			urlChanged := *p.URL != cur.URL
			cur.URL = *p.URL
			if !validSourceURL(cur.Kind, cur.URL) {
				return invalid("url")
			}
			if cur.Kind == KindICS && urlChanged {
				// An ICS calendar's remote_url is the source URL. The stored
				// "etag|last-modified" belongs to the old feed: clear it, or
				// the new feed could answer 304 to a foreign validator.
				if _, err := tx.ExecContext(ctx, `UPDATE calendars SET remote_url = ?, ctag = '' WHERE source_id = ?`, cur.URL, id); err != nil {
					return err
				}
			}
		}
		if p.Username != nil {
			cur.Username = *p.Username
			if utf8.RuneCountInString(cur.Username) > MaxUserLen {
				return invalid("username")
			}
		}
		if p.IntervalMin != nil {
			cur.IntervalMin = *p.IntervalMin
			if cur.IntervalMin < MinIntervalMin || cur.IntervalMin > MaxIntervalMin {
				return invalid("interval_min")
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE calendar_sources SET name=?, url=?, username=?, interval_min=?, updated_at=?
			WHERE id = ?`, cur.Name, cur.URL, cur.Username, cur.IntervalMin, store.FormatTime(s.now()), id); err != nil {
			return err
		}
		if p.Password == nil && dropSecret {
			if _, err := tx.ExecContext(ctx, `UPDATE calendar_sources SET secret = '' WHERE id = ?`, id); err != nil {
				return err
			}
		}
		if p.Password != nil {
			sealed, err := s.seal(*p.Password)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE calendar_sources SET secret = ? WHERE id = ?`, sealed, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Source{}, err
	}
	return s.GetSource(ctx, id)
}

// DeleteSource removes a source with its calendars, objects, occurrences
// and access entries (cascade).
func (s *Store) DeleteSource(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM calendar_sources WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SourceSecret returns the plaintext password of a source ("" if none).
// For the sync only; it never reaches an API response. A password that
// cannot be opened is ErrSecretUnreadable.
func (s *Store) SourceSecret(ctx context.Context, id string) (string, error) {
	var sealed string
	err := s.db.QueryRowContext(ctx, `SELECT secret FROM calendar_sources WHERE id = ?`, id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if sealed == "" {
		return "", nil
	}
	if s.box == nil {
		return "", ErrSecretUnreadable
	}
	raw, err := s.box.Open(sealed)
	if err != nil {
		return "", ErrSecretUnreadable
	}
	return string(raw), nil
}

// SetSyncResult records the outcome of a sync: the time of the attempt
// when it succeeded (lastError "") and the error class otherwise. A failed
// sync keeps the time of the last success.
func (s *Store) SetSyncResult(ctx context.Context, id string, at time.Time, lastError string) error {
	q := `UPDATE calendar_sources SET last_error = ? WHERE id = ?`
	args := []any{lastError, id}
	if lastError == "" {
		q = `UPDATE calendar_sources SET last_error = '', last_sync_at = ? WHERE id = ?`
		args = []any{store.FormatTime(at), id}
	}
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- Calendars ----

const calendarCols = `id, source_id, remote_url, name, color, writable, ctag, created_at, updated_at`

func scanCalendar(r rowScanner) (Calendar, error) {
	var c Calendar
	var created, updated string
	if err := r.Scan(&c.ID, &c.SourceID, &c.RemoteURL, &c.Name, &c.Color, &c.Writable, &c.CTag, &created, &updated); err != nil {
		return Calendar{}, err
	}
	c.CreatedAt, _ = store.ParseTime(created)
	c.UpdatedAt, _ = store.ParseTime(updated)
	return c, nil
}

func sortCalendars(cs []Calendar) {
	slices.SortFunc(cs, func(a, b Calendar) int {
		if c := devices.NaturalCompare(a.Name, b.Name); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// ListCalendars returns the calendars of a source (sourceID "": of all
// sources) by name.
func (s *Store) ListCalendars(ctx context.Context, sourceID string) ([]Calendar, error) {
	q, args := `SELECT `+calendarCols+` FROM calendars`, []any{}
	if sourceID != "" {
		q += ` WHERE source_id = ?`
		args = append(args, sourceID)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Calendar{}
	for rows.Next() {
		c, err := scanCalendar(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sortCalendars(out)
	return out, nil
}

// CalendarProblems returns the distinct problem codes (rrule_unsupported,
// tz_unknown, truncated) over the objects of each calendar, sorted; a
// calendar without problems is absent.
func (s *Store) CalendarProblems(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT calendar_id, problem FROM calendar_objects WHERE problem <> '' ORDER BY calendar_id, problem`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		out[id] = append(out[id], p)
	}
	return out, rows.Err()
}

// GetCalendar returns one calendar; a missing one is ErrNotFound.
func (s *Store) GetCalendar(ctx context.Context, id string) (Calendar, error) {
	c, err := scanCalendar(s.db.QueryRowContext(ctx, `SELECT `+calendarCols+` FROM calendars WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Calendar{}, ErrNotFound
	}
	return c, err
}

// ResetCTag clears the stored change tag of a calendar, so the next sync
// fetches it in full. A missing calendar is no error.
func (s *Store) ResetCTag(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE calendars SET ctag = '' WHERE id = ?`, id)
	return err
}

// UpdateCalendar changes name (1-80) and color (#rrggbb or empty).
func (s *Store) UpdateCalendar(ctx context.Context, id string, p CalendarPatch) (Calendar, error) {
	cur, err := s.GetCalendar(ctx, id)
	if err != nil {
		return Calendar{}, err
	}
	if p.Name != nil {
		cur.Name = strings.TrimSpace(*p.Name)
		if !validName(cur.Name, MaxCalNameLen) {
			return Calendar{}, invalid("name")
		}
	}
	if p.Color != nil {
		if *p.Color != "" && !colorRe.MatchString(*p.Color) {
			return Calendar{}, invalid("color")
		}
		cur.Color = strings.ToLower(*p.Color)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE calendars SET name = ?, color = ?, updated_at = ? WHERE id = ?`,
		cur.Name, cur.Color, store.FormatTime(s.now()), id); err != nil {
		return Calendar{}, err
	}
	return s.GetCalendar(ctx, id)
}

// SetCalendars makes the calendars of a source match want: unknown remote
// URLs are added, missing ones removed (with objects, occurrences and
// access), existing ones keep name and color but take the server's writable
// flag. More than 50 calendars overall is ErrLimit and nothing changes.
func (s *Store) SetCalendars(ctx context.Context, sourceID string, want []RemoteCalendar) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var kind, name string
		err := tx.QueryRowContext(ctx, `SELECT kind, name FROM calendar_sources WHERE id = ?`, sourceID).Scan(&kind, &name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		rcs, err := dedupeRemote(want, kind, name)
		if err != nil {
			return err
		}
		wanted := map[string]RemoteCalendar{}
		for _, rc := range rcs {
			wanted[rc.RemoteURL] = rc
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, remote_url FROM calendars WHERE source_id = ?`, sourceID)
		if err != nil {
			return err
		}
		have := map[string]string{} // remote_url -> id
		for rows.Next() {
			var id, u string
			if err := rows.Scan(&id, &u); err != nil {
				rows.Close()
				return err
			}
			have[u] = id
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		now := store.FormatTime(s.now())
		for u, id := range have {
			rc, ok := wanted[u]
			if !ok {
				if _, err := tx.ExecContext(ctx, `DELETE FROM calendars WHERE id = ?`, id); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE calendars SET writable = ?, updated_at = ? WHERE id = ?`,
				b2i(rc.Writable), now, id); err != nil {
				return err
			}
		}
		var add []RemoteCalendar
		for _, rc := range rcs {
			if _, ok := have[rc.RemoteURL]; !ok {
				add = append(add, rc)
			}
		}
		return s.addCalendars(ctx, tx, sourceID, add)
	})
}

// ---- Trigger log ----

// PruneTriggerLog removes the trigger log entries planned before the
// given time (the daily cleanup keeps 3 days).
func (s *Store) PruneTriggerLog(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM calendar_trigger_log WHERE fire_at < ?`, store.FormatTime(before))
	return err
}
