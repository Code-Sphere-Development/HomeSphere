package dashboards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/ids"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

// Errors returned by Service.
var (
	ErrNotFound = errors.New("dashboards: not found")
	ErrInvalid  = errors.New("dashboards: invalid")
	ErrConflict = errors.New("dashboards: conflict")
	// ErrNotConvertible: the standard dashboard follows each viewer's rights
	// (Aufgaben) and cannot be turned into a stored layout or a template.
	ErrNotConvertible = errors.New("dashboards: this standard dashboard cannot be converted")
	// ErrLayoutConflict: the layout was changed since the caller read it.
	ErrLayoutConflict = errors.New("dashboards: layout revision is stale")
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
	Background                     Background
	// FillGaps: the display moves widgets up when there is room above them.
	FillGaps bool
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
	// Background: kind "image" needs a stored image (SetBackgroundImage).
	Background *Background
	FillGaps   *bool
}

// TemplateInfo is a template and whether a dashboard of it exists now.
type TemplateInfo struct {
	Template
	Exists bool
}

// Service stores dashboards, layouts, access lists and navigation settings.
type Service struct {
	db      *store.DB
	now     func() time.Time
	catalog WidgetCatalog
	market  *TemplateStore // installed marketplace templates; nil: none
	bgDir   string         // background images (SetBackgroundDir); "": none
	bgMu    sync.Mutex     // serializes writes of background images; guards bgHash
	bgHash  map[string]hashEntry
	bgGen   map[string]uint64 // bumped on every write/removal; guards bgHash against stale fills
	// audience admits viewers to the dashboards of a template besides
	// their access lists (SetTemplateAudience).
	audience map[string]func(context.Context, policy.Subject) bool
}

// New returns a Service on db that knows the built-in widget types.
//
// The dashboards of the default templates that do not follow a viewer's
// rights on something else are open to every signed-in user.
func New(db *store.DB) *Service {
	s := &Service{db: db, now: time.Now, catalog: BuiltinCatalog(), audience: map[string]func(context.Context, policy.Subject) bool{}}
	for _, id := range defaultTemplates {
		if !followsViewer(id) {
			s.audience[id] = func(_ context.Context, sub policy.Subject) bool { return !sub.Disabled }
		}
	}
	return s
}

// SetCatalog replaces the registered widget types (built-in ones plus those
// of installed packages). Call before serving.
func (s *Service) SetCatalog(c WidgetCatalog) { s.catalog = c }

// SetMarketTemplates sets the store of installed marketplace templates.
// Call before serving.
func (s *Service) SetMarketTemplates(ts *TemplateStore) { s.market = ts }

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

const dashCols = `id, slug, title, icon, COALESCE(nav_icon,''), show_in_sidebar, position, COALESCE(template,''), created_at, background, fill_gaps`

type rowScanner interface{ Scan(...any) error }

func scanDashboard(r rowScanner) (Dashboard, error) {
	var d Dashboard
	var show, fill int
	var created, bg string
	if err := r.Scan(&d.ID, &d.Slug, &d.Title, &d.Icon, &d.NavIcon, &show, &d.Position, &d.Template, &created, &bg, &fill); err != nil {
		return Dashboard{}, err
	}
	d.Background = ParseBackground(bg)
	d.ShowInSidebar = show != 0
	d.FillGaps = fill != 0
	d.CreatedAt, _ = store.ParseTime(created)
	return d, nil
}

// Create adds a dashboard. ErrInvalid for bad input (including unknown or
// unavailable templates and reserved or malformed slugs), ErrConflict if the
// slug is taken or the template already has its dashboard.
func (s *Service) Create(ctx context.Context, n NewDashboard) (Dashboard, error) {
	return s.create(ctx, n, nil, nil)
}

// CreateFromTemplate adds an own dashboard from the installed marketplace
// template n.Template with its slots filled from assign (Apply); empty
// Title and Icon default to the template's. The layout must pass Validate
// with refs and is stored for desktop (the other form factors inherit
// it). ErrInvalid for an unknown template, ErrSlotMissing or
// ErrSlotUnknown for a bad assignment, a *LayoutError for a refused
// layout. The dashboard does not stay linked to the template.
func (s *Service) CreateFromTemplate(ctx context.Context, n NewDashboard, assign map[string]string, refs RefChecker, lang string) (Dashboard, error) {
	if s.market == nil {
		return Dashboard{}, ErrInvalid
	}
	t, err := s.market.Get(n.Template)
	if errors.Is(err, ErrNotFound) {
		return Dashboard{}, ErrInvalid
	}
	if err != nil {
		return Dashboard{}, err
	}
	l, err := Apply(t, assign)
	if err != nil {
		return Dashboard{}, err
	}
	if err := validate(ctx, l, Columns(FFDesktop), s.catalog, refs, nil); err != nil {
		return Dashboard{}, err
	}
	var tabs []Tab
	for _, tt := range t.Tabs {
		title := strings.TrimSpace(tt.Title[lang])
		if title == "" {
			title = strings.TrimSpace(tt.Title["de"])
		}
		tabs = append(tabs, Tab{ID: tt.ID, Title: title})
	}
	if tabs, err = ValidateTabs(tabs); err != nil {
		return Dashboard{}, err
	}
	n.Template = ""
	if n.Title == "" {
		n.Title = t.Title["de"]
	}
	if n.Icon == "" {
		n.Icon = t.Icon
	}
	return s.create(ctx, n, map[FormFactor]LayoutV2{FFDesktop: l}, tabs)
}

// CreateImported adds an own dashboard with the given layouts (at least
// desktop; the form factors without one inherit) and tabs, e.g. translated
// from Home Assistant. Every layout must pass Validate for its form
// factor against refs (a *LayoutError otherwise), the tabs ValidateTabs. A
// taken slug is ErrConflict; an empty slug is made unique from the title.
func (s *Service) CreateImported(ctx context.Context, n NewDashboard, layouts map[FormFactor]LayoutV2, tabs []Tab, refs RefChecker) (Dashboard, error) {
	n.Template = ""
	if _, ok := layouts[FFDesktop]; !ok {
		return Dashboard{}, ErrInvalid
	}
	stored := make(map[FormFactor]LayoutV2, len(layouts))
	for ff, l := range layouts {
		if _, ok := ParseFormFactor(string(ff)); !ok {
			return Dashboard{}, ErrInvalid
		}
		l = storable(l)
		if err := validate(ctx, l, Columns(ff), s.catalog, refs, nil); err != nil {
			return Dashboard{}, err
		}
		stored[ff] = l
	}
	var err error
	if len(tabs) > 0 {
		if tabs, err = ValidateTabs(tabs); err != nil {
			return Dashboard{}, err
		}
	}
	return s.create(ctx, n, stored, tabs)
}

// MarketTemplates returns the installed marketplace templates by German
// title.
func (s *Service) MarketTemplates() []MarketTemplate {
	if s.market == nil {
		return []MarketTemplate{}
	}
	return s.market.List()
}

// ExportTemplate turns the desktop layout of d (own or inherited; for a
// standard dashboard the one generated from visible and lists) into a
// template with an id from the slug and the dashboard's title and icon.
// names and capType describe the referenced objects (see Export). The
// Aufgaben and Kalender dashboards are ErrNotConvertible.
func (s *Service) ExportTemplate(ctx context.Context, d Dashboard, visible []devices.DeviceView, lists []TaskList,
	names func(kind, id string) string, capType func(capID string) string) (MarketTemplate, error) {
	// Like Convert: a template of the Aufgaben dashboard would carry the
	// exporting admin's task lists; neither keeps its audience.
	if followsViewer(d.Template) {
		return MarketTemplate{}, ErrNotConvertible
	}
	l, tabs := EmptyLayout(), implicitTabs()
	if d.Template != "" {
		l = Generate(d.Template, visible, lists, FFDesktop)
	} else {
		var err error
		if tabs, err = s.Tabs(ctx, d.ID); err != nil {
			return MarketTemplate{}, err
		}
		if st, ok, err := s.StoredLayout(ctx, d.ID, FFDesktop); err != nil {
			return MarketTemplate{}, err
		} else if ok {
			l = st.Layout
		}
	}
	t, err := Export(l, tabs, names, capType)
	if err != nil {
		return MarketTemplate{}, err
	}
	title := truncateRunes(d.Title, maxLabelRunes)
	t.ID, t.Title = templateIDFromSlug(d.Slug), map[string]string{"de": title, "en": title}
	if templateIconPattern.MatchString(d.Icon) {
		t.Icon = d.Icon
	}
	return t, nil
}

// create inserts the dashboard and, if given, its desktop layout.
func (s *Service) create(ctx context.Context, n NewDashboard, layouts map[FormFactor]LayoutV2, tabs []Tab) (Dashboard, error) {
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
		if err != nil || len(layouts) == 0 {
			return err
		}
		for _, ff := range []FormFactor{FFDesktop, FFTablet, FFPhone} {
			l, ok := layouts[ff]
			if !ok {
				continue
			}
			raw, err := json.Marshal(l)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO dashboard_layouts(dashboard_id, form_factor, layout_json, revision) VALUES (?,?,?,1)`,
				id, string(ff), string(raw)); err != nil {
				return err
			}
		}
		for i, t := range tabs {
			if _, err = tx.ExecContext(ctx, `INSERT INTO dashboard_tabs(dashboard_id, id, title, icon, position) VALUES (?,?,?,?,?)`,
				id, t.ID, t.Title, t.Icon, i); err != nil {
				return err
			}
		}
		return nil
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
	if p.Background != nil && ValidateBackground(*p.Background, s.hasBackgroundImage(id)) != nil {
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
		if p.Background != nil {
			d.Background = *p.Background
		}
		if p.FillGaps != nil {
			d.FillGaps = *p.FillGaps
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
		_, err = tx.ExecContext(ctx, `UPDATE dashboards SET slug=?, title=?, icon=?, nav_icon=NULLIF(?,''), show_in_sidebar=?, position=?, background=?, fill_gaps=? WHERE id=?`,
			d.Slug, d.Title, d.Icon, d.NavIcon, b2i(d.ShowInSidebar), d.Position, d.Background.JSON(), b2i(d.FillGaps), id)
		return err
	})
	if err != nil {
		return Dashboard{}, err
	}
	return s.Get(ctx, id)
}

// Delete removes a dashboard with its access entries, layouts and the
// navigation and start settings that point at it, and its background image.
func (s *Service) Delete(ctx context.Context, id string) error {
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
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
	if err != nil {
		return err
	}
	// The row is gone; a stale file is harmless (IDs are not reused).
	if err := s.removeBackgroundFile(id); err != nil {
		slog.Warn("dashboards: remove background image", "id", id, "err", err)
	}
	return nil
}

// EnsureDefaults creates the standard dashboards (Beleuchtung, Energie, Aufgaben,
// Kalender, Medien, Sicherheit, Raumklima, Rollläden, Wartung/Health, Karte) on the very first
// start. They are open to every signed-in user (New); Aufgaben only to
// whoever sees a task list, Kalender to whoever sees a calendar (see
// SetTemplateAudience). An explicit deny in the access list (user or role)
// restricts one, and each user can hide it from the sidebar (SetNavPrefs).
// A default that was deleted later is not created again.
func (s *Service) EnsureDefaults(ctx context.Context) error {
	var done int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM dashboard_flags WHERE name = ?`, flagDefaultsRun).Scan(&done); err != nil {
		return err
	}
	if done == 0 {
		for _, id := range defaultTemplates {
			if _, err := s.create(ctx, NewDashboard{Template: id, ShowInSidebar: true}, nil, nil); err != nil && !errors.Is(err, ErrConflict) {
				return err
			}
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO dashboard_flags(name) VALUES (?)`, flagDefaultsRun); err != nil {
			return err
		}
	}
	return s.ensureLateDefaults(ctx)
}

// lateDefaults are default templates added after installations existed:
// each is created once on those too (a fresh installation has it from the
// first start and only records the flag). A deleted one is not created
// again.
var lateDefaults = []string{TemplateEnergy, TemplateCovers, TemplateMap}

func (s *Service) ensureLateDefaults(ctx context.Context) error {
	for _, id := range lateDefaults {
		flag := "default_added:" + id
		res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO dashboard_flags(name) VALUES (?)`, flag)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			continue // done before
		}
		var have int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM dashboards WHERE template = ?`, id).Scan(&have); err != nil {
			return err
		}
		if have > 0 {
			continue
		}
		if _, err := s.create(ctx, NewDashboard{Template: id, ShowInSidebar: true}, nil, nil); err != nil && !errors.Is(err, ErrConflict) {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM dashboard_flags WHERE name = ?`, flag)
			return err
		}
	}
	return nil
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

// StoredLayout is a stored layout as read for one form factor.
type StoredLayout struct {
	Layout LayoutV2
	// From is the form factor the layout is stored for (the requested one or
	// the one it falls back to along FallbackOrder).
	From FormFactor
	// Revision is the revision of the layout stored for exactly the requested
	// form factor, 0 if there is none (inherited) or it predates revisions.
	Revision int
}

// LayoutView is what a viewer gets: the layout, the revision of the own
// layout for the requested form factor and the form factor an inherited
// layout comes from ("" if the layout is the own one or generated).
type LayoutView struct {
	Layout        LayoutV2
	Revision      int
	InheritedFrom FormFactor
}

// ParseLayout reads a stored layout of version 0 to 3 as version 3
// (ConvertLayout).
func ParseLayout(raw string) (LayoutV2, error) { return ConvertLayout([]byte(raw)) }

// StoredLayout returns the stored layout for ff, falling back along
// FallbackOrder, as version 3 with all widgets placed on the grid of the
// form factor it is stored for; ok is false if the dashboard has none for
// any form factor.
func (s *Service) StoredLayout(ctx context.Context, dashboardID string, ff FormFactor) (StoredLayout, bool, error) {
	for _, f := range FallbackOrder(ff) {
		var raw string
		var rev int
		err := s.db.QueryRowContext(ctx, `SELECT layout_json, revision FROM dashboard_layouts WHERE dashboard_id = ? AND form_factor = ?`,
			dashboardID, string(f)).Scan(&raw, &rev)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return StoredLayout{}, false, err
		}
		l, err := ParseLayout(raw)
		if err != nil {
			return StoredLayout{}, false, fmt.Errorf("dashboards: layout %s/%s: %w", dashboardID, f, err)
		}
		tabs, err := tabsOf(ctx, s.db, dashboardID)
		if err != nil {
			return StoredLayout{}, false, err
		}
		out := StoredLayout{Layout: Place(normalizeTabs(l, tabs), Columns(f)), From: f}
		if f == ff {
			out.Revision = rev
		}
		return out, true, nil
	}
	return StoredLayout{}, false, nil
}

// storable is l as it is stored: version 3, empty lists instead of
// missing ones, no ReadOnly flags. The slices of l are not changed.
func storable(l LayoutV2) LayoutV2 {
	l.Version = LayoutVersion
	tabs := make([]TabV3, len(l.Tabs))
	for i, t := range l.Tabs {
		subs := make([]SubWidget, len(t.Subheader))
		for j, w := range t.Subheader {
			w.ReadOnly = false
			subs[j] = w
		}
		secs := make([]SectionV2, len(t.Sections))
		for j, sec := range t.Sections {
			ws := append([]WidgetV2{}, sec.Widgets...)
			for k := range ws {
				ws[k].ReadOnly = false
			}
			sec.Widgets = ws
			secs[j] = sec
		}
		tabs[i] = TabV3{ID: t.ID, Subheader: subs, Sections: secs}
	}
	l.Tabs = tabs
	return l
}

// SetLayout stores the layout of an own dashboard for one form factor if
// revision is the current revision of that layout (0 if there is none) and
// returns the new revision. A stale revision gives ErrLayoutConflict, a
// template dashboard (code template_dashboard) or a layout that fails
// Validate (a *LayoutError) gives ErrInvalid, a missing dashboard ErrNotFound. The viewer-only ReadOnly flag
// is not stored. A widget of an unknown foreign type (removed package,
// disabled plugin) is accepted only unchanged from the stored layout.
func (s *Service) SetLayout(ctx context.Context, dashboardID string, ff FormFactor, revision int, l LayoutV2, refs RefChecker) (int, error) {
	if _, ok := ParseFormFactor(string(ff)); !ok || revision < 0 {
		return 0, ErrInvalid
	}
	d, err := s.Get(ctx, dashboardID)
	if err != nil {
		return 0, err
	}
	if d.Template != "" {
		return 0, layoutErr(CodeTemplateReadOnly, "a standard dashboard has no own layout; convert it first")
	}
	l = storable(l)
	// Widgets of a foreign type that is gone meanwhile may stay as they
	// are (they are compared with the layout the editor started from).
	var stored map[string]WidgetV2
	if st, ok, err := s.StoredLayout(ctx, dashboardID, ff); err != nil {
		return 0, err
	} else if ok {
		stored = map[string]WidgetV2{}
		for _, t := range st.Layout.Tabs {
			for _, sec := range t.Sections {
				for _, w := range sec.Widgets {
					stored[w.ID] = w
				}
			}
		}
	}
	if err := validate(ctx, l, Columns(ff), s.catalog, refs, stored); err != nil {
		return 0, err
	}
	var newRev int // the new revision, set by the committed run
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		// The transaction may run again: work on copies.
		l, next := l, revision+1
		// Content of tabs the dashboard does not have (a stale editor
		// after SetTabs) is dropped, so no orphans come back later.
		tabs, err := tabsOf(ctx, tx, dashboardID)
		if err != nil {
			return err
		}
		keep := map[string]bool{}
		for _, t := range tabs {
			keep[t.ID] = true
		}
		kept := make([]TabV3, 0, len(l.Tabs))
		for _, t := range l.Tabs {
			if keep[t.ID] {
				kept = append(kept, t)
			}
		}
		l.Tabs = kept
		raw, err := json.Marshal(l)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE dashboard_layouts SET layout_json = ?, revision = ? WHERE dashboard_id = ? AND form_factor = ? AND revision = ?`,
			string(raw), next, dashboardID, string(ff), revision)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			newRev = next
			return nil
		}
		if revision != 0 {
			return ErrLayoutConflict
		}
		// A layout deleted earlier leaves its last revision behind.
		var floor int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(revision),0) FROM dashboard_layout_floor WHERE dashboard_id = ? AND form_factor = ?`,
			dashboardID, string(ff)).Scan(&floor); err != nil {
			return err
		}
		next = floor + 1
		res, err = tx.ExecContext(ctx, `INSERT INTO dashboard_layouts(dashboard_id, form_factor, layout_json, revision) VALUES (?,?,?,?)
			ON CONFLICT(dashboard_id, form_factor) DO NOTHING`, dashboardID, string(ff), string(raw), next)
		if err != nil {
			if strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
				return ErrNotFound
			}
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrLayoutConflict // someone stored a layout meanwhile
		}
		newRev = next
		return nil
	})
	if err != nil {
		return 0, err
	}
	return newRev, nil
}

// DeleteLayout removes the own layout of a dashboard for ff (it inherits
// again). Without one it does nothing; a missing dashboard is ErrNotFound.
func (s *Service) DeleteLayout(ctx context.Context, dashboardID string, ff FormFactor) error {
	if _, ok := ParseFormFactor(string(ff)); !ok {
		return ErrInvalid
	}
	if _, err := s.Get(ctx, dashboardID); err != nil {
		return err
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO dashboard_layout_floor(dashboard_id, form_factor, revision)
			SELECT dashboard_id, form_factor, revision FROM dashboard_layouts WHERE dashboard_id = ? AND form_factor = ?
			ON CONFLICT(dashboard_id, form_factor) DO UPDATE SET revision = MAX(revision, excluded.revision)`,
			dashboardID, string(ff)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM dashboard_layouts WHERE dashboard_id = ? AND form_factor = ?`, dashboardID, string(ff))
		return err
	})
}

// Convert turns a standard dashboard into an own one: the layouts generated
// from visible and lists (the devices and task lists of the converting
// admin) for all three form factors are stored and the template link is
// cleared, so the template is offered again. ErrInvalid for a dashboard
// that is not a template one.
func (s *Service) Convert(ctx context.Context, dashboardID string, visible []devices.DeviceView, lists []TaskList) (Dashboard, error) {
	d, err := s.Get(ctx, dashboardID)
	if err != nil {
		return Dashboard{}, err
	}
	// Only a standard dashboard of a template this version generates: an
	// unknown one (from a newer version's backup) would come out empty.
	// Dashboards made from marketplace templates are own ones (no template).
	if t, ok := LookupTemplate(d.Template); !ok || !t.Available {
		return Dashboard{}, ErrInvalid
	}
	// The Aufgaben dashboard is made of the viewer's task lists and open to
	// whoever sees one: a stored copy would carry the converting admin's
	// lists to everyone and lose that rule. The Kalender dashboard would
	// lose its audience (whoever sees a calendar) the same way.
	if followsViewer(d.Template) {
		return Dashboard{}, ErrNotConvertible
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE dashboards SET template = NULL WHERE id = ? AND template IS NOT NULL`, dashboardID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrConflict // converted meanwhile
		}
		for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
			l := Generate(d.Template, visible, lists, ff)
			raw, err := json.Marshal(storable(l))
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO dashboard_layouts(dashboard_id, form_factor, layout_json, revision) VALUES (?,?,?,1)
				ON CONFLICT(dashboard_id, form_factor) DO UPDATE SET layout_json = excluded.layout_json, revision = revision + 1`,
				dashboardID, string(ff), string(raw)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Dashboard{}, err
	}
	return s.Get(ctx, dashboardID)
}

// LayoutFor returns what the viewer sees on the dashboard for ff. Template
// dashboards are generated from visible and lists (the viewer's task
// lists, used by the Aufgaben dashboard); own dashboards use their stored
// layout (own or inherited, restricted to what the viewer may see) or,
// without one, an empty layout. extraAreas are area ids treated as visible
// besides those of visible devices (administrators pass all areas).
func (s *Service) LayoutFor(ctx context.Context, d Dashboard, visible []devices.DeviceView, lists []TaskList, ff FormFactor, extraAreas ...string) (LayoutView, error) {
	if d.Template != "" {
		l := Generate(d.Template, visible, lists, ff)
		return LayoutView{Layout: l}, nil
	}
	st, ok, err := s.StoredLayout(ctx, d.ID, ff)
	if err != nil {
		return LayoutView{}, err
	}
	if !ok {
		tabs, err := tabsOf(ctx, s.db, d.ID)
		if err != nil {
			return LayoutView{}, err
		}
		return LayoutView{Layout: normalizeTabs(EmptyLayout(), tabs)}, nil
	}
	v := LayoutView{Layout: restrictToVisible(st.Layout, visible, s.catalog, extraAreas...), Revision: st.Revision}
	if st.From != ff {
		v.InheritedFrom = st.From
	}
	return v, nil
}

// HandleDeviceMerged points device references of stored layouts at the
// surviving device (register with devices.Registry.OnDeviceMerged). A stored
// layout that cannot be read is left alone and reported in the returned
// error; the others are still updated. Rewritten layouts get a new revision
// so open editors see a conflict, and are stored as version 3.
func (s *Service) HandleDeviceMerged(ctx context.Context, fromID, intoID string) error {
	var bad []error
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		bad = nil // the transaction may run again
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
			l, err := ParseLayout(raw)
			if err != nil {
				bad = append(bad, fmt.Errorf("layout %s/%s: %w", id, ff, err))
				continue
			}
			changed := false
			for ti := range l.Tabs {
				t := &l.Tabs[ti]
				for i := range t.Subheader {
					if w := &t.Subheader[i]; w.DeviceID == fromID {
						w.DeviceID, changed = intoID, true
					}
				}
				for i := range t.Sections {
					for j := range t.Sections[i].Widgets {
						if w := &t.Sections[i].Widgets[j]; w.DeviceID == fromID {
							w.DeviceID, changed = intoID, true
						}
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
			if _, err := tx.ExecContext(ctx, `UPDATE dashboard_layouts SET layout_json = ?, revision = revision + 1 WHERE dashboard_id = ? AND form_factor = ?`,
				u.raw, u.id, u.ff); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return errors.Join(bad...)
}
