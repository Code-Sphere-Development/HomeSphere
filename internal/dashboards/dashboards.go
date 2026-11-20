package dashboards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// Errors returned by Service.
var (
	ErrNotFound = errors.New("dashboards: not found")
	ErrInvalid  = errors.New("dashboards: invalid")
	ErrConflict = errors.New("dashboards: conflict")
)

const (
	maxSlugLen      = 48
	maxTitleLen     = 100
	maxIconLen      = 64
	defaultIcon     = "mdi:view-dashboard"
	flagDefaultsRun = "defaults_created"
)

// reservedSlugs are routes next to /dashboards/{slug} and the web UI.
var reservedSlugs = map[string]bool{"new": true, "admin": true, "templates": true}

var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Dashboard is a dashboard with its properties. Template is "" for own
// dashboards (stored layouts); NavIcon "" means the general icon.
type Dashboard struct {
	ID, Slug, Title, Icon, NavIcon string
	ShowInSidebar                  bool
	Position                       int
	Template                       string
	CreatedAt                      time.Time
}

// NewDashboard describes a dashboard to create. With Template, empty Title
// and Icon default to the template's. An empty Slug is made from the title.
type NewDashboard struct {
	Title, Icon, NavIcon string
	ShowInSidebar        bool
	Position             int
	Slug, Template       string
}

// Patch changes a dashboard; nil fields stay. NavIcon "" removes it.
type Patch struct {
	Title, Icon, NavIcon, Slug *string
	ShowInSidebar              *bool
	Position                   *int
}

// TemplateInfo is a template and whether a dashboard of it exists now.
type TemplateInfo struct {
	Template
	Exists bool
}

// Service stores dashboards, layouts, access lists and navigation settings.
type Service struct {
	db  *store.DB
	now func() time.Time
}

// New returns a Service on db.
func New(db *store.DB) *Service { return &Service{db: db, now: time.Now} }

var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "ae", "Ö", "oe", "Ü", "ue")

// Slugify makes a URL path segment from a title: lower case ASCII letters
// and digits, other runs become one dash, at most 48 characters. A title
// without usable characters gives "dashboard".
func Slugify(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(umlauts.Replace(title)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		} else {
			dash = true
		}
	}
	s := b.String()
	if len(s) > maxSlugLen {
		s = strings.TrimRight(s[:maxSlugLen], "-")
	}
	if s == "" {
		return "dashboard"
	}
	return s
}

func slugTaken(ctx context.Context, tx *sql.Tx, slug, exceptID string) (bool, error) {
	if reservedSlugs[slug] {
		return true, nil
	}
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM dashboards WHERE slug = ? AND id <> ?`, slug, exceptID).Scan(&n)
	return n > 0, err
}

// uniqueSlug returns base, or base-2, base-3, … (within 48 characters).
func uniqueSlug(ctx context.Context, tx *sql.Tx, base string) (string, error) {
	cand := base
	for n := 2; ; n++ {
		taken, err := slugTaken(ctx, tx, cand, "")
		if err != nil {
			return "", err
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

func validSlug(slug string) bool {
	return len(slug) <= maxSlugLen && slugRe.MatchString(slug) && !reservedSlugs[slug]
}

func validText(s string, max int) bool {
	return strings.TrimSpace(s) != "" && len([]rune(s)) <= max
}

const dashCols = `id, slug, title, icon, COALESCE(nav_icon,''), show_in_sidebar, position, COALESCE(template,''), created_at`

type rowScanner interface{ Scan(...any) error }

func scanDashboard(r rowScanner) (Dashboard, error) {
	var d Dashboard
	var show int
	var created string
	if err := r.Scan(&d.ID, &d.Slug, &d.Title, &d.Icon, &d.NavIcon, &show, &d.Position, &d.Template, &created); err != nil {
		return Dashboard{}, err
	}
	d.ShowInSidebar = show != 0
	d.CreatedAt, _ = store.ParseTime(created)
	return d, nil
}

// Create adds a dashboard. ErrInvalid for bad input (including unknown or
// unavailable templates and reserved or malformed slugs), ErrConflict if the
// slug is taken or the template already has its dashboard.
func (s *Service) Create(ctx context.Context, n NewDashboard) (Dashboard, error) {
	return s.create(ctx, n)
}

func (s *Service) create(ctx context.Context, n NewDashboard) (Dashboard, error) {
	if n.Template != "" {
		t, ok := LookupTemplate(n.Template)
		if !ok || !t.Available {
			return Dashboard{}, ErrInvalid
		}
		if n.Title == "" {
			n.Title = t.Title
		}
		if n.Icon == "" {
			n.Icon = t.Icon
		}
	}
	if n.Icon == "" {
		n.Icon = defaultIcon
	}
	if !validText(n.Title, maxTitleLen) || !validText(n.Icon, maxIconLen) || len([]rune(n.NavIcon)) > maxIconLen {
		return Dashboard{}, ErrInvalid
	}
	if n.Slug != "" && !validSlug(n.Slug) {
		return Dashboard{}, ErrInvalid
	}
	id := ids.New()
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		slug := n.Slug
		var err error
		if slug == "" {
			slug, err = uniqueSlug(ctx, tx, Slugify(n.Title))
		} else {
			var taken bool
			if taken, err = slugTaken(ctx, tx, slug, ""); err == nil && taken {
				err = ErrConflict
			}
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO dashboards(id, slug, title, icon, nav_icon, show_in_sidebar, position, template, created_at)
			VALUES (?,?,?,?,NULLIF(?,''),?,?,NULLIF(?,''),?)`,
			id, slug, strings.TrimSpace(n.Title), n.Icon, n.NavIcon, b2i(n.ShowInSidebar), n.Position, n.Template,
			store.FormatTime(s.now()))
		if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: dashboards.template") {
			return ErrConflict
		}
		return err
	})
	if err != nil {
		return Dashboard{}, err
	}
	return s.Get(ctx, id)
}

// Get returns a dashboard by ID.
func (s *Service) Get(ctx context.Context, id string) (Dashboard, error) {
	return s.one(ctx, `id = ?`, id)
}

// GetBySlug returns a dashboard by its path.
func (s *Service) GetBySlug(ctx context.Context, slug string) (Dashboard, error) {
	return s.one(ctx, `slug = ?`, slug)
}

func (s *Service) one(ctx context.Context, where string, arg any) (Dashboard, error) {
	d, err := scanDashboard(s.db.QueryRowContext(ctx, `SELECT `+dashCols+` FROM dashboards WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return Dashboard{}, ErrNotFound
	}
	return d, err
}

// defaultLess is the standard order: templates in specification order, then
// own dashboards alphabetically (ID as the last tie-break).
func defaultLess(a, b Dashboard) bool {
	if (a.Template == "") != (b.Template == "") {
		return a.Template != ""
	}
	if a.Template != "" && a.Template != b.Template {
		return templateIndex(a.Template) < templateIndex(b.Template)
	}
	if at, bt := strings.ToLower(a.Title), strings.ToLower(b.Title); at != bt {
		return at < bt
	}
	return a.ID < b.ID
}

// List returns all dashboards in the standard order (templates in
// specification order, then own ones alphabetically).
func (s *Service) List(ctx context.Context) ([]Dashboard, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+dashCols+` FROM dashboards`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Dashboard{}
	for rows.Next() {
		d, err := scanDashboard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return defaultLess(out[i], out[j]) })
	return out, nil
}

// Update changes the properties of a dashboard and returns it.
func (s *Service) Update(ctx context.Context, id string, p Patch) (Dashboard, error) {
	if (p.Title != nil && !validText(*p.Title, maxTitleLen)) || (p.Icon != nil && !validText(*p.Icon, maxIconLen)) ||
		(p.NavIcon != nil && len([]rune(*p.NavIcon)) > maxIconLen) || (p.Slug != nil && !validSlug(*p.Slug)) {
		return Dashboard{}, ErrInvalid
	}
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		d, err := scanDashboard(tx.QueryRowContext(ctx, `SELECT `+dashCols+` FROM dashboards WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if p.Title != nil {
			d.Title = strings.TrimSpace(*p.Title)
		}
		if p.Icon != nil {
			d.Icon = *p.Icon
		}
		if p.NavIcon != nil {
			d.NavIcon = *p.NavIcon
		}
		if p.ShowInSidebar != nil {
			d.ShowInSidebar = *p.ShowInSidebar
		}
		if p.Position != nil {
			d.Position = *p.Position
		}
		if p.Slug != nil {
			taken, err := slugTaken(ctx, tx, *p.Slug, id)
			if err != nil {
				return err
			}
			if taken {
				return ErrConflict
			}
			d.Slug = *p.Slug
		}
		_, err = tx.ExecContext(ctx, `UPDATE dashboards SET slug=?, title=?, icon=?, nav_icon=NULLIF(?,''), show_in_sidebar=?, position=? WHERE id=?`,
			d.Slug, d.Title, d.Icon, d.NavIcon, b2i(d.ShowInSidebar), d.Position, id)
		return err
	})
	if err != nil {
		return Dashboard{}, err
	}
	return s.Get(ctx, id)
}

// Delete removes a dashboard with its access entries, layouts and the
// navigation and start settings that point at it.
func (s *Service) Delete(ctx context.Context, id string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM dashboards WHERE id = ?`, id) // cascades layouts and prefs
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM access_entries WHERE resource_kind = ? AND resource_id = ?`, KindDashboard, id)
		return err
	})
}

// EnsureDefaults creates the standard dashboards (Beleuchtung, Medien,
// Sicherheit, Raumklima, Wartung/Health) on the very first start. They are
// open to admins only until access is granted. A default that was deleted
// later is not created again.
func (s *Service) EnsureDefaults(ctx context.Context) error {
	var done int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM dashboard_flags WHERE name = ?`, flagDefaultsRun).Scan(&done); err != nil {
		return err
	}
	if done > 0 {
		return nil
	}
	for _, id := range defaultTemplates {
		if _, err := s.create(ctx, NewDashboard{Template: id, ShowInSidebar: true}); err != nil && !errors.Is(err, ErrConflict) {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO dashboard_flags(name) VALUES (?)`, flagDefaultsRun)
	return err
}

// Templates returns every template, deleted ones included, with whether a
// dashboard of it exists.
func (s *Service) Templates(ctx context.Context) ([]TemplateInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT template FROM dashboards WHERE template IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		have[t] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]TemplateInfo, 0, len(templates))
	for _, t := range templates {
		out = append(out, TemplateInfo{Template: t, Exists: have[t.ID]})
	}
	return out, nil
}

// Layouts.

// StoredLayout returns the stored layout for ff, falling back along
// FallbackOrder; ok is false if the dashboard has none for any form factor.
func (s *Service) StoredLayout(ctx context.Context, dashboardID string, ff FormFactor) (Layout, bool, error) {
	for _, f := range FallbackOrder(ff) {
		var raw string
		err := s.db.QueryRowContext(ctx, `SELECT layout_json FROM dashboard_layouts WHERE dashboard_id = ? AND form_factor = ?`,
			dashboardID, string(f)).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return Layout{}, false, err
		}
		var l Layout
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			return Layout{}, false, err
		}
		if l.Sections == nil {
			l.Sections = []Section{}
		}
		return l, true, nil
	}
	return Layout{}, false, nil
}

// SetLayout stores the layout of an own dashboard for one form factor (the
// editor that calls this comes later).
func (s *Service) SetLayout(ctx context.Context, dashboardID string, ff FormFactor, l Layout) error {
	if _, ok := ParseFormFactor(string(ff)); !ok {
		return ErrInvalid
	}
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO dashboard_layouts(dashboard_id, form_factor, layout_json) VALUES (?,?,?)
		ON CONFLICT(dashboard_id, form_factor) DO UPDATE SET layout_json = excluded.layout_json`, dashboardID, string(ff), string(raw))
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
		return ErrNotFound
	}
	return err
}

// LayoutFor returns what the viewer sees on the dashboard for ff. Template
// dashboards are generated from visible; own dashboards use their stored
// layout (restricted to what the viewer may see) or, without one, a single
// placeholder widget ("Editor folgt").
func (s *Service) LayoutFor(ctx context.Context, d Dashboard, visible []devices.DeviceView, ff FormFactor) (Layout, error) {
	if d.Template != "" {
		return Generate(d.Template, visible, ff), nil
	}
	l, ok, err := s.StoredLayout(ctx, d.ID, ff)
	if err != nil {
		return Layout{}, err
	}
	if !ok {
		return Layout{Sections: []Section{{Compact: ff == FFPhone, Widgets: []Widget{{Kind: WidgetPlaceholder, ReadOnly: true}}}}}, nil
	}
	return restrictToVisible(l, visible, ff), nil
}

// HandleDeviceMerged points device references of stored layouts at the
// surviving device (register with devices.Registry.OnDeviceMerged).
func (s *Service) HandleDeviceMerged(ctx context.Context, fromID, intoID string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT dashboard_id, form_factor, layout_json FROM dashboard_layouts WHERE instr(layout_json, ?) > 0`, fromID)
		if err != nil {
			return err
		}
		type upd struct{ id, ff, raw string }
		var todo []upd
		for rows.Next() {
			var id, ff, raw string
			if err := rows.Scan(&id, &ff, &raw); err != nil {
				rows.Close()
				return err
			}
			var l Layout
			if err := json.Unmarshal([]byte(raw), &l); err != nil {
				continue
			}
			changed := false
			for i := range l.Sections {
				for j := range l.Sections[i].Widgets {
					if w := &l.Sections[i].Widgets[j]; w.DeviceID == fromID {
						w.DeviceID, changed = intoID, true
					}
				}
			}
			if changed {
				nr, err := json.Marshal(l)
				if err != nil {
					rows.Close()
					return err
				}
				todo = append(todo, upd{id, ff, string(nr)})
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, u := range todo {
			if _, err := tx.ExecContext(ctx, `UPDATE dashboard_layouts SET layout_json = ? WHERE dashboard_id = ? AND form_factor = ?`,
				u.raw, u.id, u.ff); err != nil {
				return err
			}
		}
		return nil
	})
}
