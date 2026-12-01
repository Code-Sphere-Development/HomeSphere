// Package apps stores the web apps the platform embeds (external ones and
// those installed by the supervisor) and validates their settings.
package apps

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"smarthome/internal/dashboards"
	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Errors returned by Store.
var (
	ErrNotFound = errors.New("apps: not found")
	ErrInvalid  = errors.New("apps: invalid")
	// ErrConflict: the port, hostname or catalog entry is already in use.
	ErrConflict = errors.New("apps: conflict")
	// ErrInstalled: an installed app is removed by the supervisor only.
	ErrInstalled = errors.New("apps: installed app")
)

// invalid is ErrInvalid naming the offending request field; the API shows
// the text after "apps: invalid: " to the admin.
func invalid(field string) error { return fmt.Errorf("%w: %s", ErrInvalid, field) }

// Kinds of apps and ways to open them.
const (
	KindExternal  = "external"
	KindInstalled = "installed"
	OpenFrame     = "frame"
	OpenTab       = "tab"

	defaultIcon = "app"
	maxSlugLen  = 48
)

// reservedSlugs are routes next to /apps/{slug}.
var reservedSlugs = map[string]bool{"new": true, "admin": true}

// App is a web app. Port is 0 when the app is reached by Hostname.
type App struct {
	ID, Slug, Name, Icon, Kind, UpstreamURL, OpenMode, Hostname, CatalogID string
	TLSSkipVerify                                                          bool
	Port                                                                   int
	Position                                                               int
	CreatedAt, UpdatedAt                                                   time.Time
}

// NewApp describes an app to create. Empty Kind, Icon and OpenMode default
// to external, "app" and frame. With neither Port nor Hostname the lowest
// free port of the range is assigned. CatalogID is required for (and only
// allowed with) installed apps. Position 0 appends the app at the end
// (the highest position plus one).
type NewApp struct {
	Name, Icon, Kind, UpstreamURL, OpenMode, Hostname, CatalogID string
	TLSSkipVerify                                                bool
	Port                                                         int
	Position                                                     int
}

// Patch changes an app; nil fields stay. Port 0 removes the port and ""
// removes the hostname; exactly one of the two must remain.
type Patch struct {
	Name, Icon, UpstreamURL, OpenMode, Hostname *string
	TLSSkipVerify                               *bool
	Port                                        *int
}

// Store keeps the apps.
type Store struct {
	db           *store.DB
	access       *dashboards.Service
	ports        PortRange
	platformHost func(context.Context) string
	now          func() time.Time
}

// NewStore creates a Store. platformHost returns the platform's public
// address from the apps.platform_url setting (a URL, or a bare host), "" if
// it is not set; hostname mode needs it.
//
// A lone trailing "/" of the setting (which the validator accepts) is
// dropped here, so every reader sees scheme://host[:port].
func NewStore(db *store.DB, access *dashboards.Service, ports PortRange, platformHost func(context.Context) string) *Store {
	host := func(context.Context) string { return "" }
	if platformHost != nil {
		host = func(ctx context.Context) string { return strings.TrimSuffix(strings.TrimSpace(platformHost(ctx)), "/") }
	}
	return &Store{db: db, access: access, ports: ports, platformHost: host, now: time.Now}
}

const appCols = `id, slug, name, icon, kind, upstream_url, tls_skip_verify, open_mode,
	COALESCE(port,0), COALESCE(hostname,''), COALESCE(catalog_id,''), position, created_at, updated_at`

type rowScanner interface{ Scan(dest ...any) error }

func scanApp(r rowScanner) (App, error) {
	var a App
	var created, updated string
	var skip int
	err := r.Scan(&a.ID, &a.Slug, &a.Name, &a.Icon, &a.Kind, &a.UpstreamURL, &skip, &a.OpenMode,
		&a.Port, &a.Hostname, &a.CatalogID, &a.Position, &created, &updated)
	if err != nil {
		return App{}, err
	}
	a.TLSSkipVerify = skip != 0
	a.CreatedAt, _ = store.ParseTime(created)
	a.UpdatedAt, _ = store.ParseTime(updated)
	return a, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

func validOpenMode(m string) bool { return m == OpenFrame || m == OpenTab }

// less is the standard order: position, name (case-insensitive), id.
func less(a, b App) bool {
	if a.Position != b.Position {
		return a.Position < b.Position
	}
	if an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name); an != bn {
		return an < bn
	}
	return a.ID < b.ID
}

// List returns all apps by position, then name (case-insensitive), then ID.
func (s *Store) List(ctx context.Context) ([]App, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+appCols+` FROM apps`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []App{}
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out, nil
}

// Get returns an app by ID.
func (s *Store) Get(ctx context.Context, id string) (App, error) {
	return s.one(ctx, s.db, `id = ?`, id)
}

// GetBySlug returns an app by its slug.
func (s *Store) GetBySlug(ctx context.Context, slug string) (App, error) {
	return s.one(ctx, s.db, `slug = ?`, slug)
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (s *Store) one(ctx context.Context, q queryRower, where string, arg any) (App, error) {
	a, err := scanApp(q.QueryRowContext(ctx, `SELECT `+appCols+` FROM apps WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, ErrNotFound
	}
	return a, err
}

// uniqueSlug returns base, or base-2, base-3, … (within 48 characters).
func uniqueSlug(ctx context.Context, tx *sql.Tx, base string) (string, error) {
	cand := base
	for n := 2; ; n++ {
		taken := reservedSlugs[cand]
		if !taken {
			var c int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM apps WHERE slug = ?`, cand).Scan(&c); err != nil {
				return "", err
			}
			taken = c > 0
		}
		if !taken {
			return cand, nil
		}
		suffix := "-" + strconv.Itoa(n)
		b := base
		if len(b)+len(suffix) > maxSlugLen {
			b = strings.TrimRight(b[:maxSlugLen-len(suffix)], "-")
		}
		cand = b + suffix
	}
}

// HostnameInUse reports whether an app uses the host of platformURL (an
// apps.platform_url value) as its hostname: the platform must never be
// reachable under an app's name.
func (s *Store) HostnameInUse(ctx context.Context, platformURL string) (bool, error) {
	h := hostOf(platformURL)
	if h == "" {
		return false, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM apps WHERE hostname = ?`, h).Scan(&n)
	return n > 0, err
}

// slugBase is the slug an app name starts from; a name without a usable
// character gives "app".
func slugBase(name string) string {
	// Slugify falls back to "dashboard"; a probe prefix tells an empty
	// result apart from a name that really is "Dashboard".
	if dashboards.Slugify("x"+name) == "x" {
		return "app"
	}
	return dashboards.Slugify(name)
}

// checkHostname validates h (lower-case) including the platform host rule.
func (s *Store) checkHostname(ctx context.Context, h string) error {
	if err := validHostname(h); err != nil {
		return invalid("hostname")
	}
	ph := hostOf(s.platformHost(ctx))
	if ph == "" || h == ph {
		return invalid("hostname") // hostname mode needs the platform address; never the platform itself
	}
	return nil
}

func portTaken(ctx context.Context, tx *sql.Tx, port int, exceptID string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM apps WHERE port = ? AND id <> ?`, port, exceptID).Scan(&n)
	return n > 0, err
}

func hostnameTaken(ctx context.Context, tx *sql.Tx, h, exceptID string) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM apps WHERE hostname = ? AND id <> ?`, h, exceptID).Scan(&n)
	return n > 0, err
}

// lowestFreePort returns the smallest unused port of the range.
func (s *Store) lowestFreePort(ctx context.Context, tx *sql.Tx) (int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT port FROM apps WHERE port BETWEEN ? AND ? ORDER BY port`, s.ports.From, s.ports.To)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	next := s.ports.From
	for rows.Next() {
		var p int
		if err := rows.Scan(&p); err != nil {
			return 0, err
		}
		if p != next {
			break
		}
		next++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if next > s.ports.To {
		return 0, ErrConflict // range exhausted
	}
	return next, nil
}

// mapUnique turns a violated UNIQUE constraint into ErrConflict.
func mapUnique(err error) error {
	if store.IsUniqueViolation(err) {
		return ErrConflict
	}
	return err
}

// Create adds an app. ErrInvalid for bad input, ErrConflict if the port,
// hostname or catalog entry is taken (or no port is left in the range).
func (s *Store) Create(ctx context.Context, n NewApp) (App, error) {
	if n.Kind == "" {
		n.Kind = KindExternal
	}
	if n.Icon == "" {
		n.Icon = defaultIcon
	}
	if n.OpenMode == "" {
		n.OpenMode = OpenFrame
	}
	n.Name = strings.TrimSpace(n.Name)
	n.Hostname = strings.ToLower(strings.TrimSpace(n.Hostname))
	switch {
	case !validText(n.Name, maxNameLen):
		return App{}, invalid("name")
	case !validText(n.Icon, maxIconLen):
		return App{}, invalid("icon")
	case !validOpenMode(n.OpenMode):
		return App{}, invalid("open_mode")
	case validUpstreamURL(n.UpstreamURL) != nil:
		return App{}, invalid("upstream_url")
	case n.Port != 0 && n.Hostname != "":
		return App{}, invalid("port")
	}
	switch n.Kind {
	case KindExternal:
		if n.CatalogID != "" {
			return App{}, invalid("catalog_id")
		}
	case KindInstalled:
		if n.CatalogID == "" {
			return App{}, invalid("catalog_id")
		}
	default:
		return App{}, invalid("kind")
	}
	if n.Port != 0 && !s.ports.Contains(n.Port) {
		return App{}, invalid("port")
	}
	if n.Hostname != "" {
		if err := s.checkHostname(ctx, n.Hostname); err != nil {
			return App{}, err
		}
	}
	id := ids.New()
	now := store.FormatTime(s.now())
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		n := n // the transaction may run again: Position and Port are set on a copy
		slug, err := uniqueSlug(ctx, tx, slugBase(n.Name))
		if err != nil {
			return err
		}
		if n.Position == 0 {
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position) + 1, 0) FROM apps`).Scan(&n.Position); err != nil {
				return err
			}
		}
		switch {
		case n.Hostname != "":
			taken, err := hostnameTaken(ctx, tx, n.Hostname, "")
			if err != nil {
				return err
			}
			if taken {
				return ErrConflict
			}
		case n.Port != 0:
			taken, err := portTaken(ctx, tx, n.Port, "")
			if err != nil {
				return err
			}
			if taken {
				return ErrConflict
			}
		default:
			if n.Port, err = s.lowestFreePort(ctx, tx); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO apps(id, slug, name, icon, kind, upstream_url, tls_skip_verify, open_mode,
			port, hostname, catalog_id, position, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, slug, n.Name, n.Icon, n.Kind, n.UpstreamURL, b2i(n.TLSSkipVerify), n.OpenMode,
			nullInt(n.Port), nullStr(n.Hostname), nullStr(n.CatalogID), n.Position, now, now)
		return mapUnique(err)
	})
	if err != nil {
		return App{}, err
	}
	return s.Get(ctx, id)
}

// Update changes an app and returns it. ErrNotFound, ErrInvalid or
// ErrConflict as for Create; the result must have exactly one of port and
// hostname.
func (s *Store) Update(ctx context.Context, id string, p Patch) (App, error) {
	if p.Name != nil {
		name := strings.TrimSpace(*p.Name)
		p.Name = &name
	}
	switch {
	case p.Name != nil && !validText(*p.Name, maxNameLen):
		return App{}, invalid("name")
	case p.Icon != nil && !validText(*p.Icon, maxIconLen):
		return App{}, invalid("icon")
	case p.OpenMode != nil && !validOpenMode(*p.OpenMode):
		return App{}, invalid("open_mode")
	case p.UpstreamURL != nil && validUpstreamURL(*p.UpstreamURL) != nil:
		return App{}, invalid("upstream_url")
	}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		a, err := s.one(ctx, tx, `id = ?`, id)
		if err != nil {
			return err
		}
		if p.Name != nil {
			a.Name = *p.Name
		}
		if p.Icon != nil {
			a.Icon = *p.Icon
		}
		if p.UpstreamURL != nil {
			a.UpstreamURL = *p.UpstreamURL
		}
		if p.OpenMode != nil {
			a.OpenMode = *p.OpenMode
		}
		if p.TLSSkipVerify != nil {
			a.TLSSkipVerify = *p.TLSSkipVerify
		}
		oldPort, oldHost := a.Port, a.Hostname
		if p.Port != nil {
			a.Port = *p.Port
		}
		if p.Hostname != nil {
			a.Hostname = strings.ToLower(strings.TrimSpace(*p.Hostname))
		}
		if (a.Port != 0) == (a.Hostname != "") {
			return invalid("port") // exactly one of port and hostname
		}
		if a.Port != 0 && a.Port != oldPort {
			if !s.ports.Contains(a.Port) {
				return invalid("port")
			}
			if taken, err := portTaken(ctx, tx, a.Port, id); err != nil {
				return err
			} else if taken {
				return ErrConflict
			}
		}
		if a.Hostname != "" && a.Hostname != oldHost {
			if err := s.checkHostname(ctx, a.Hostname); err != nil {
				return err
			}
			if taken, err := hostnameTaken(ctx, tx, a.Hostname, id); err != nil {
				return err
			} else if taken {
				return ErrConflict
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE apps SET name=?, icon=?, upstream_url=?, tls_skip_verify=?, open_mode=?,
			port=?, hostname=?, updated_at=? WHERE id=?`,
			a.Name, a.Icon, a.UpstreamURL, b2i(a.TLSSkipVerify), a.OpenMode,
			nullInt(a.Port), nullStr(a.Hostname), store.FormatTime(s.now()), id)
		return mapUnique(err)
	})
	if err != nil {
		return App{}, err
	}
	return s.Get(ctx, id)
}

// Delete removes an app with its access entries. Installed apps are
// refused with ErrInstalled; the supervisor uses DeleteInstalled.
func (s *Store) Delete(ctx context.Context, id string) error { return s.delete(ctx, id, false) }

// DeleteInstalled removes an app of any kind with its access entries.
func (s *Store) DeleteInstalled(ctx context.Context, id string) error { return s.delete(ctx, id, true) }

func (s *Store) delete(ctx context.Context, id string, force bool) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		a, err := s.one(ctx, tx, `id = ?`, id)
		if err != nil {
			return err
		}
		if a.Kind == KindInstalled && !force {
			return ErrInstalled
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM apps WHERE id = ?`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM access_entries WHERE resource_kind = ? AND resource_id = ?`, dashboards.KindApp, id)
		return err
	})
}

// SetOrder sets the position of every app to its index in ids. ids must
// name every app exactly once, else ErrInvalid.
func (s *Store) SetOrder(ctx context.Context, ids []string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM apps`)
		if err != nil {
			return err
		}
		var have []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			have = append(have, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		want := slices.Clone(ids)
		slices.Sort(want)
		slices.Sort(have)
		if !slices.Equal(want, have) { // also catches duplicates
			return invalid("ids")
		}
		now := store.FormatTime(s.now())
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE apps SET position = ?, updated_at = ? WHERE id = ?`, i, now, id); err != nil {
				return err
			}
		}
		return nil
	})
}
