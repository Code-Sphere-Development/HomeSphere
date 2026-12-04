// Package lovelace translates the configuration of a Home Assistant
// (Lovelace) dashboard into a HomeSphere dashboard layout.
//
// The configuration is untrusted input: its size and nesting are bounded,
// templates are only read for the entity IDs they mention (never evaluated).
// Every card ends up in the report as adopted (1:1), replaced (an
// approximation, with a note) or impossible (with the reason); nothing is
// guessed silently. The result is a layout per form factor; the caller
// validates it like any other layout before storing it.
package lovelace

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"smarthome/internal/dashboards"
)

// Limits of the translation.
const (
	MaxConfigBytes = 2 << 20
	maxDepth       = 12
	maxCards       = dashboards.MaxWidgets
	maxViews       = dashboards.MaxTabs
)

// Cap is the HomeSphere capability behind a HA entity.
type Cap struct {
	ID       string
	Type     string // devices.CapType, e.g. "light", "sensor"
	Display  string // effective display type, e.g. "door", "temperature" (may be empty)
	Name     string
	DeviceID string
	AreaID   string
}

// Resolver maps what a HA configuration names to HomeSphere objects.
type Resolver interface {
	// Entity returns the capability the HA bridge reports for a HA entity ID.
	Entity(entityID string) (Cap, bool)
	// Calendar returns the HomeSphere calendar of a HA calendar entity.
	Calendar(entityID string) (string, bool)
	// Printer returns a 3D printer device, if there is one.
	Printer() (deviceID string, ok bool)
}

// Status of a card in the report.
type Status string

// Report states.
const (
	Adopted    Status = "adopted"    // übernommen: 1:1
	Replaced   Status = "replaced"   // ersetzt: an approximation
	Impossible Status = "impossible" // nicht möglich
)

// Item is one line of the report: what happened to a card (or badge).
// Code names the note (the UI has a text per code), Detail the value
// concerned.
type Item struct {
	View   string `json:"view"`
	Path   string `json:"path"`
	Card   string `json:"card"`
	Status Status `json:"status"`
	Code   string `json:"code,omitempty"`
	Detail string `json:"detail,omitempty"`
	Widget string `json:"widget,omitempty"` // the HomeSphere widget type (the first one)
}

// Report codes.
const (
	CodeUnsupportedCard = "unsupported_card"
	CodeUnknownEntity   = "unknown_entity"
	CodeNoEntity        = "no_entity"
	CodeTemplate        = "template"
	CodeSplit           = "split"
	CodeShowsAll        = "shows_all"
	CodeAction          = "action_lost"
	CodePill            = "pill_style"
	CodeBestEffort      = "best_effort"
	CodeVisibility      = "visibility"
	CodeNoPrinter       = "no_printer"
	CodeNoArea          = "no_area"
	CodeMarkdown        = "markdown_text"
	CodeCalendars       = "calendars_missing"
	CodeColors          = "colors_nearest"
	CodeExtraOptions    = "options_lost"
	CodeTooMany         = "too_many"
	CodeBadConfig       = "bad_config"
	CodeHeading         = "heading_text"
	CodeBadge           = "badge_replaced"
	CodeDynamic         = "dynamic_filter"
)

// Result is a translated dashboard. Tablet and Phone are nil when the form
// factor inherits the layout of the next one (Tablet: Desktop).
type Result struct {
	Title   string
	Desktop dashboards.LayoutV2
	Tablet  *dashboards.LayoutV2
	Phone   *dashboards.LayoutV2
	// Tabs is empty for a dashboard with one view (the implicit tab).
	Tabs  []dashboards.Tab
	Items []Item
}

// Layouts returns the layouts by form factor for dashboards.Service.CreateImported.
func (r Result) Layouts() map[dashboards.FormFactor]dashboards.LayoutV2 {
	out := map[dashboards.FormFactor]dashboards.LayoutV2{dashboards.FFDesktop: r.Desktop}
	if r.Tablet != nil {
		out[dashboards.FFTablet] = *r.Tablet
	}
	if r.Phone != nil {
		out[dashboards.FFPhone] = *r.Phone
	}
	return out
}

// Form factor indexes of the visibility flags.
const (
	ffPhone = iota
	ffTablet
	ffDesktop
)

// widths a media query is evaluated at (phone, tablet, desktop).
var ffWidths = [3]int{390, 820, 1440}

// wOut is a grid widget before sizing.
type wOut struct {
	w    dashboards.WidgetV2 // type, references, config, visible_if; no size
	frac int                 // share of the section width in twelfths; 0: default size
	rows int                 // HA rows; 0: default height
	hide [3]bool             // hidden on phone, tablet, desktop
}

type subOut struct {
	s    dashboards.SubWidget
	hide [3]bool
}

type secOut struct {
	title string
	w     int // width in dashboard columns of the desktop; 0 = full
	ws    []wOut
}

type tabOut struct {
	id, title, icon string
	subs            []subOut
	secs            []secOut
}

type translator struct {
	r     Resolver
	specs map[string]dashboards.BuiltinSpec
	items []Item
	seq   int
	count int
	view  string
}

// Translate translates a HA dashboard configuration (the JSON of
// lovelace/config). fallbackTitle names the dashboard when the
// configuration has no title. An unusable configuration is an error.
func Translate(config json.RawMessage, r Resolver, fallbackTitle string) (Result, error) {
	if len(config) > MaxConfigBytes {
		return Result{}, fmt.Errorf("lovelace: configuration above %d bytes", MaxConfigBytes)
	}
	var cfg map[string]any
	if err := json.Unmarshal(config, &cfg); err != nil || cfg == nil {
		return Result{}, fmt.Errorf("lovelace: configuration is not a JSON object")
	}
	if depth(cfg, 0) > 40 {
		return Result{}, fmt.Errorf("lovelace: configuration nested too deep")
	}
	t := &translator{r: r, specs: map[string]dashboards.BuiltinSpec{}}
	for _, s := range dashboards.BuiltinSpecs() {
		t.specs[s.Type] = s
	}
	views := list(cfg["views"])
	if len(views) == 0 {
		return Result{}, fmt.Errorf("lovelace: no views")
	}
	title := strings.TrimSpace(str(cfg, "title"))
	if title == "" {
		title = fallbackTitle
	}
	var tabs []tabOut
	usedIDs := map[string]bool{}
	for i, v := range views {
		if i >= maxViews {
			t.items = append(t.items, Item{View: fmt.Sprintf("views[%d]", i), Path: fmt.Sprintf("views[%d]", i), Card: "view", Status: Impossible, Code: CodeTooMany, Detail: fmt.Sprint(maxViews)})
			continue
		}
		vm, _ := v.(map[string]any)
		if vm == nil {
			continue
		}
		tabs = append(tabs, t.view_(i, vm, len(views) > 1, usedIDs))
	}
	if len(tabs) == 0 {
		return Result{}, fmt.Errorf("lovelace: no usable views")
	}
	if len(tabs) == 1 {
		tabs[0].id, tabs[0].title, tabs[0].icon = dashboards.MainTab, "", ""
	}
	res := Result{Title: title, Items: t.items}
	if len(tabs) > 1 {
		for _, tb := range tabs {
			res.Tabs = append(res.Tabs, dashboards.Tab{ID: tb.id, Title: tb.title, Icon: tb.icon})
		}
	}
	res.Desktop = t.render(tabs, ffDesktop)
	tablet := false
	for _, tb := range tabs {
		for _, s := range tb.subs {
			tablet = tablet || s.hide[ffTablet] != s.hide[ffDesktop]
		}
		for _, sec := range tb.secs {
			for _, w := range sec.ws {
				tablet = tablet || w.hide[ffTablet] != w.hide[ffDesktop]
			}
		}
	}
	if tablet {
		l := t.render(tabs, ffTablet)
		res.Tablet = &l
	}
	p := t.render(tabs, ffPhone)
	res.Phone = &p
	return res, nil
}

func depth(v any, d int) int {
	if d > 40 {
		return d
	}
	m := d
	switch x := v.(type) {
	case map[string]any:
		for _, e := range x {
			if n := depth(e, d+1); n > m {
				m = n
			}
		}
	case []any:
		for _, e := range x {
			if n := depth(e, d+1); n > m {
				m = n
			}
		}
	}
	return m
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func tabID(i int, vm map[string]any, used map[string]bool) string {
	base := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(asciiFold(str(vm, "path"))), "-"), "-")
	if base == "" {
		base = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(asciiFold(str(vm, "title"))), "-"), "-")
	}
	if base == "" || base == dashboards.MainTab {
		base = fmt.Sprintf("view-%d", i+1)
	}
	if len(base) > 28 {
		base = strings.Trim(base[:28], "-")
	}
	id := base
	for n := 2; used[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	used[id] = true
	return id
}

func asciiFold(s string) string {
	r := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "ae", "Ö", "oe", "Ü", "ue")
	return r.Replace(s)
}

// view_ translates one view into a tab.
func (t *translator) view_(i int, vm map[string]any, multi bool, used map[string]bool) tabOut {
	title := strings.TrimSpace(str(vm, "title"))
	if title == "" {
		title = strings.TrimSpace(str(vm, "path"))
	}
	if title == "" {
		title = fmt.Sprintf("Ansicht %d", i+1)
	}
	if utf8.RuneCountInString(title) > 40 {
		title = string([]rune(title)[:40])
	}
	t.view = title
	tab := tabOut{id: tabID(i, vm, used), title: title}
	if ic := str(vm, "icon"); ic != "" && utf8.RuneCountInString(ic) <= 64 {
		tab.icon = ic
	}
	base := fmt.Sprintf("views[%d]", i)
	vv := t.visibility(vm["visibility"], base)
	// badges -> subheader
	tab.subs = t.badges(list(vm["badges"]), base+".badges", vv)
	switch str(vm, "type") {
	case "sections":
		cols := 4
		if n, ok := num(vm["max_columns"]); ok && n >= 1 && n <= 12 {
			cols = int(n)
		}
		secs := list(vm["sections"])
		n := min(cols, len(secs))
		if n < 1 {
			n = 1
		}
		for si, s := range secs {
			sm, _ := s.(map[string]any)
			if sm == nil {
				continue
			}
			sp := fmt.Sprintf("%s.sections[%d]", base, si)
			span := 1
			if x, ok := num(sm["column_span"]); ok && x >= 1 && x <= 4 {
				span = int(x)
			}
			sw := (12 / n) * span
			if sw >= 12 || n == 1 {
				sw = 0
			}
			sec := secOut{w: sw}
			sv := t.visibility(sm["visibility"], sp)
			cards := list(sm["cards"])
			// A leading heading names the section.
			if len(cards) > 0 {
				if h, _ := cards[0].(map[string]any); h != nil && str(h, "type") == "heading" {
					if ht := strings.TrimSpace(str(h, "heading")); ht != "" {
						sec.title = ht
						cards = cards[1:]
						t.record(sp+".cards[0]", "heading · "+ht, Adopted, "", "", "")
						sec.ws = t.cards(cards, sp+".cards", ctx{frac: 12, sections: true, vis: mergeVis(vv, sv)}, 1)
						tab.secs = append(tab.secs, sec)
						continue
					}
				}
			}
			sec.ws = t.cards(cards, sp+".cards", ctx{frac: 12, sections: true, vis: mergeVis(vv, sv)}, 0)
			tab.secs = append(tab.secs, sec)
		}
	default: // masonry, panel, sidebar: one section, default sizes
		cards := list(vm["cards"])
		sec := secOut{}
		sec.ws = t.cards(cards, base+".cards", ctx{vis: vv}, 0)
		tab.secs = append(tab.secs, sec)
	}
	if len(tab.secs) == 0 {
		tab.secs = []secOut{}
	}
	return tab
}

// size is the grid size of a widget on a form factor with a section of cols columns.
func (t *translator) size(typ string, frac, rows, cols, ff int) (int, int) {
	sp, ok := t.specs[typ]
	if !ok {
		return 1, 1
	}
	key := [3]string{"phone", "tablet", "desktop"}[ff]
	d := sp.Sizes.Default[key]
	if d.W < 1 {
		d.W = max(sp.Sizes.Min.W, 1)
	}
	if d.H < 1 {
		d.H = max(sp.Sizes.Min.H, 1)
	}
	w, h := d.W, d.H
	if frac > 0 {
		w = int(math.Round(float64(frac) * float64(cols) / 12))
	}
	if rows > 0 {
		h = rows
	}
	w = max(w, min(sp.Sizes.Min.W, cols))
	if sp.Sizes.Max.W > 0 {
		w = min(w, sp.Sizes.Max.W)
	}
	w = max(min(w, cols), 1)
	h = max(h, sp.Sizes.Min.H)
	if sp.Sizes.Max.H > 0 {
		h = min(h, sp.Sizes.Max.H)
	}
	h = min(max(h, 1), 12)
	return w, h
}

// render builds the layout of a form factor.
func (t *translator) render(tabs []tabOut, ff int) dashboards.LayoutV2 {
	dashCols := [3]int{4, 8, 12}[ff]
	out := dashboards.LayoutV2{Version: dashboards.LayoutVersion}
	secN := 0
	for _, tb := range tabs {
		ot := dashboards.TabV3{ID: tb.id, Subheader: []dashboards.SubWidget{}, Sections: []dashboards.SectionV2{}}
		for _, s := range tb.subs {
			if !s.hide[ff] {
				ot.Subheader = append(ot.Subheader, s.s)
			}
		}
		for _, sec := range tb.secs {
			w := sec.w
			if ff == ffPhone || w >= dashCols {
				w = 0
			}
			cols := dashCols
			if w > 0 {
				cols = w
			}
			os := dashboards.SectionV2{Title: sec.title, W: w, Widgets: []dashboards.WidgetV2{}}
			for _, wo := range sec.ws {
				if wo.hide[ff] {
					continue
				}
				x := wo.w
				x.W, x.H = t.size(x.Type, wo.frac, wo.rows, cols, ff)
				os.Widgets = append(os.Widgets, x)
			}
			if len(os.Widgets) == 0 {
				continue
			}
			secN++
			os.ID = fmt.Sprintf("s%d", secN)
			ot.Sections = append(ot.Sections, os)
		}
		out.Tabs = append(out.Tabs, ot)
	}
	return out
}

func (t *translator) newID() string {
	t.seq++
	return fmt.Sprintf("w%d", t.seq)
}
