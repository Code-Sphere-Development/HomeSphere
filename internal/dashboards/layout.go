package dashboards

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"smarthome/internal/devices"
)

// Layout limits.
const (
	MaxWidgets     = 500
	MaxLayoutBytes = 256 * 1024
	// maxWidgetH bounds the height of a widget (and with MaxWidgets the rows
	// of a section), so placement and checks stay cheap on hostile input.
	maxWidgetH    = 64
	LayoutVersion = 3
	// MaxSubWidgets bounds the subheader of one tab, MaxTabs the tabs.
	MaxSubWidgets = 12
	MaxTabs       = 12
	// MainTab is the tab of a dashboard without own tabs (and of every
	// layout read from version 0 to 2).
	MainTab = "main"
)

// tabIDPattern is the shape of a tab id.
var tabIDPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// Validation error codes (LayoutError.Code).
const (
	CodeTooManyWidgets   = "too_many_widgets"
	CodeTooLarge         = "too_large"
	CodeOverlap          = "overlap"
	CodeOutOfGrid        = "out_of_grid"
	CodeUnknownType      = "unknown_type"
	CodeUnknownRef       = "unknown_ref"
	CodeInvalidConfig    = "invalid_config"
	CodeTemplateReadOnly = "template_dashboard"
	// CodeZone: an info type outside a subheader or another type in one.
	CodeZone = "wrong_zone"
)

// LayoutV2 is a dashboard layout (version 3, the type keeps its name).
// Columns follow the form factor (Columns). Fit asks to scale the
// dashboard to the screen height.
type LayoutV2 struct {
	Version int     `json:"version"`
	Fit     bool    `json:"fit"`
	Tabs    []TabV3 `json:"tabs"`
}

// TabV3 is one tab of a layout: a subheader of info widgets (their order
// is their position) above the grid of sections.
type TabV3 struct {
	ID        string      `json:"id"`
	Subheader []SubWidget `json:"subheader"`
	Sections  []SectionV2 `json:"sections"`
}

// SubWidget is a widget of a subheader (an info type, zone "subheader"):
// no position and no size. ReadOnly is set like WidgetV2.ReadOnly.
type SubWidget struct {
	ID           string          `json:"id"`
	Type         string          `json:"type"`
	CapabilityID string          `json:"capability_id,omitempty"`
	DeviceID     string          `json:"device_id,omitempty"`
	AreaID       string          `json:"area_id,omitempty"`
	Config       json.RawMessage `json:"config,omitempty"`
	ReadOnly     bool            `json:"read_only,omitempty"`
	// VisibleIf is the same condition as on a grid widget: the chip is
	// shown only while it holds (the browser evaluates it).
	VisibleIf *VisibleIf `json:"visible_if,omitempty"`
}

// VisibleIf is an optional condition on a widget: it is shown on the
// dashboard only while the state value of capability CapabilityID compares
// true against Value (Op: eq, ne, gt, lt; gt and lt need a number). The
// browser evaluates it; the server only checks its shape.
type VisibleIf struct {
	CapabilityID string          `json:"capability_id"`
	Op           string          `json:"op"`
	Value        json.RawMessage `json:"value"`
}

// visibleOps are the comparisons of VisibleIf.
var visibleOps = map[string]bool{"eq": true, "ne": true, "gt": true, "lt": true}

// check validates the shape; the capability's existence is checked with the other references.
func (v *VisibleIf) check(where string) error {
	if v == nil {
		return nil
	}
	if v.CapabilityID == "" {
		return layoutErr(CodeInvalidConfig, "%s: visible_if needs a capability_id", where)
	}
	if !visibleOps[v.Op] {
		return layoutErr(CodeInvalidConfig, "%s: visible_if op must be eq, ne, gt or lt", where)
	}
	var val any
	if err := json.Unmarshal(v.Value, &val); err != nil {
		return layoutErr(CodeInvalidConfig, "%s: visible_if needs a value", where)
	}
	switch val.(type) {
	case float64:
	case string, bool:
		if v.Op == "gt" || v.Op == "lt" {
			return layoutErr(CodeInvalidConfig, "%s: visible_if gt/lt compare numbers", where)
		}
	default:
		return layoutErr(CodeInvalidConfig, "%s: visible_if value must be a number, string or boolean", where)
	}
	return nil
}

// asWidget is s as a grid widget without size, for the checks both share.
func (s SubWidget) asWidget() WidgetV2 {
	return WidgetV2{ID: s.ID, Type: s.Type, CapabilityID: s.CapabilityID, DeviceID: s.DeviceID, AreaID: s.AreaID, Config: s.Config, ReadOnly: s.ReadOnly, VisibleIf: s.VisibleIf}
}

// layoutV2 is the stored shape of version 2: one grid of sections.
type layoutV2 struct {
	Version  int         `json:"version"`
	Fit      bool        `json:"fit"`
	Sections []SectionV2 `json:"sections"`
}

// singleTab is a layout with sections in its only tab, main, and an empty
// subheader.
func singleTab(fit bool, sections []SectionV2) LayoutV2 {
	if sections == nil {
		sections = []SectionV2{}
	}
	return LayoutV2{Version: LayoutVersion, Fit: fit, Tabs: []TabV3{{ID: MainTab, Subheader: []SubWidget{}, Sections: sections}}}
}

// EmptyLayout is the layout of a dashboard without one: an empty tab main.
func EmptyLayout() LayoutV2 { return singleTab(false, nil) }

// SectionV2 groups widgets; its grid starts at row 0. W is its width in
// dashboard columns (0 = the full width): sections flow left to right in
// their order and wrap when a row is full, so narrow ones stand side by
// side. Its widget grid has as many columns as the section is wide.
type SectionV2 struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	AreaID      string `json:"area_id"`
	Collapsible bool   `json:"collapsible"`
	// Action is a button in the section heading acting on the section's
	// widgets ("" or SectionActionLightsOff); the web decides what it may do.
	Action  string     `json:"action,omitempty"`
	W       int        `json:"w,omitempty"`
	Widgets []WidgetV2 `json:"widgets"`
}

// SectionActionLightsOff switches off the lights shown in the section.
const SectionActionLightsOff = "lights_off"

// Cols is the width of the section's widget grid on a dashboard of cols
// columns: its own width, at most cols (0 or wider: the full width).
func (s SectionV2) Cols(cols int) int {
	if s.W <= 0 || s.W >= cols {
		return cols
	}
	return s.W
}

// WidgetV2 is one widget. X and Y are optional (missing: placed
// automatically). ReadOnly is only set when reading, for the viewer's level;
// it is never stored.
type WidgetV2 struct {
	ID           string          `json:"id"`
	Type         string          `json:"type"`
	X            *int            `json:"x,omitempty"`
	Y            *int            `json:"y,omitempty"`
	W            int             `json:"w"`
	H            int             `json:"h"`
	CapabilityID string          `json:"capability_id,omitempty"`
	DeviceID     string          `json:"device_id,omitempty"`
	AreaID       string          `json:"area_id,omitempty"`
	Config       json.RawMessage `json:"config,omitempty"`
	ReadOnly     bool            `json:"read_only,omitempty"`
	VisibleIf    *VisibleIf      `json:"visible_if,omitempty"`
}

// LayoutError is a refused layout; Code is one of the Code* constants. It
// matches ErrInvalid.
type LayoutError struct {
	Code    string
	Message string
}

func (e *LayoutError) Error() string        { return "dashboards: layout " + e.Code + ": " + e.Message }
func (e *LayoutError) Is(target error) bool { return target == ErrInvalid }

func layoutErr(code, format string, a ...any) error {
	return &LayoutError{Code: code, Message: fmt.Sprintf(format, a...)}
}

// RefChecker tells whether referenced objects exist (deleted or merged ones
// do not).
type RefChecker interface {
	CapabilityExists(ctx context.Context, id string) (bool, error)
	DeviceExists(ctx context.Context, id string) (bool, error)
	AreaExists(ctx context.Context, id string) (bool, error)
}

type registryRefs struct{ reg *devices.Registry }

// NewRegistryRefs checks references against the device registry.
func NewRegistryRefs(reg *devices.Registry) RefChecker { return registryRefs{reg} }

func (r registryRefs) CapabilityExists(ctx context.Context, id string) (bool, error) {
	_, err := r.reg.GetCapability(ctx, id)
	return found(err)
}

func (r registryRefs) DeviceExists(ctx context.Context, id string) (bool, error) {
	_, err := r.reg.GetDevice(ctx, id)
	return found(err)
}

func (r registryRefs) AreaExists(ctx context.Context, id string) (bool, error) {
	list, err := r.reg.ListAreas(ctx)
	if err != nil {
		return false, err
	}
	for _, a := range list {
		if a.ID == id {
			return true, nil
		}
	}
	return false, nil
}

func found(err error) (bool, error) {
	if errors.Is(err, devices.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Columns returns the grid width of a form factor: 4, 8 or 12.
func Columns(ff FormFactor) int {
	switch ff {
	case FFPhone:
		return 4
	case FFTablet:
		return 8
	}
	return 12
}

// ConvertLayout reads a layout of version 0 to 3 and returns it as version
// 3. Versions 0 to 2 become one tab main with an empty subheader. In
// version 0/1 capability widgets become 2×1 tiles, groups 2×1 groups,
// health summary 4×1, health list 4×3, the placeholder a text widget;
// order is kept, positions are left to Place. Missing lists read as empty
// ones.
func ConvertLayout(raw []byte) (LayoutV2, error) {
	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return LayoutV2{}, err
	}
	switch head.Version {
	case LayoutVersion:
		var l LayoutV2
		if err := json.Unmarshal(raw, &l); err != nil {
			return LayoutV2{}, err
		}
		if l.Tabs == nil {
			l.Tabs = []TabV3{}
		}
		for i := range l.Tabs {
			if l.Tabs[i].Subheader == nil {
				l.Tabs[i].Subheader = []SubWidget{}
			}
			if l.Tabs[i].Sections == nil {
				l.Tabs[i].Sections = []SectionV2{}
			}
		}
		return l, nil
	case 2:
		var l layoutV2
		if err := json.Unmarshal(raw, &l); err != nil {
			return LayoutV2{}, err
		}
		return singleTab(l.Fit, l.Sections), nil
	case 0, 1:
		var v1 Layout
		if err := json.Unmarshal(raw, &v1); err != nil {
			return LayoutV2{}, err
		}
		return singleTab(false, convertSections(v1)), nil
	}
	return LayoutV2{}, fmt.Errorf("dashboards: unknown layout version %d", head.Version)
}

// DecodeLayout reads a layout sent by a client: version 3, or version 2
// (an older client) as one tab main. Other versions, unknown fields and
// malformed JSON are a *LayoutError (code invalid_config).
func DecodeLayout(raw []byte) (LayoutV2, error) {
	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return LayoutV2{}, layoutErr(CodeInvalidConfig, "layout is not a JSON object")
	}
	strict := func(dst any) error {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(dst); err != nil {
			return layoutErr(CodeInvalidConfig, "layout: %v", err)
		}
		return nil
	}
	switch head.Version {
	case LayoutVersion:
		var l LayoutV2
		if err := strict(&l); err != nil {
			return LayoutV2{}, err
		}
		return l, nil
	case 2:
		var l layoutV2
		if err := strict(&l); err != nil {
			return LayoutV2{}, err
		}
		return singleTab(l.Fit, l.Sections), nil
	}
	return LayoutV2{}, layoutErr(CodeInvalidConfig, "version must be %d (or 2)", LayoutVersion)
}

func convertSections(v1 Layout) []SectionV2 {
	out := make([]SectionV2, 0, len(v1.Sections))
	n := 0
	for i, s := range v1.Sections {
		ns := SectionV2{ID: "s" + strconv.Itoa(i+1), Title: s.Title, AreaID: s.AreaID, Widgets: make([]WidgetV2, 0, len(s.Widgets))}
		for _, w := range s.Widgets {
			n++
			nw := WidgetV2{ID: "w" + strconv.Itoa(n), W: 2, H: 1, CapabilityID: w.CapabilityID, DeviceID: w.DeviceID, ReadOnly: w.ReadOnly}
			switch w.Kind {
			case WidgetGroup:
				nw.Type = "group"
			case WidgetHealthSummary:
				nw.Type, nw.W = "health_summary", 4
			case WidgetHealthList:
				nw.Type, nw.W, nw.H = "health_list", 4, 3
			case WidgetPlaceholder:
				nw.Type, nw.W = "text", 4
			default:
				nw.Type = "tile"
			}
			ns.Widgets = append(ns.Widgets, nw)
		}
		out = append(out, ns)
	}
	return out
}

func ptrInt(v int) *int { return &v }

// Place gives every widget without x/y (or with only one of them) the first
// free spot in its section's grid (SectionV2.Cols of cols columns),
// scanning row by row, left to right, around the widgets that have
// positions. Widgets that cannot fit the grid (w or h below 1, w above the
// section's columns) stay unplaced; Validate refuses them. Every tab is
// placed on its own; subheaders are left as they are. The input is not
// changed.
func Place(l LayoutV2, dashCols int) LayoutV2 {
	out := l
	out.Tabs = make([]TabV3, len(l.Tabs))
	for i, t := range l.Tabs {
		out.Tabs[i] = t
		out.Tabs[i].Sections = placeSections(t.Sections, dashCols)
	}
	return out
}

func placeSections(sections []SectionV2, dashCols int) []SectionV2 {
	out := make([]SectionV2, len(sections))
	for i, s := range sections {
		cols := s.Cols(dashCols)
		inBounds := func(w WidgetV2) bool {
			return w.W >= 1 && w.W <= cols && w.H >= 1 && w.H <= maxWidgetH &&
				w.X != nil && w.Y != nil && *w.X >= 0 && *w.X < cols && *w.Y >= 0 && *w.Y < MaxWidgets*maxWidgetH
		}
		ns := s
		ns.Widgets = append([]WidgetV2(nil), s.Widgets...)
		occ := map[[2]int]bool{}
		mark := func(x, y, w, h int) {
			for dy := 0; dy < h; dy++ {
				for dx := 0; dx < w; dx++ {
					occ[[2]int{x + dx, y + dy}] = true
				}
			}
		}
		for j := range ns.Widgets {
			w := &ns.Widgets[j]
			if w.X == nil || w.Y == nil {
				w.X, w.Y = nil, nil
				continue
			}
			if inBounds(*w) { // out-of-bounds ones are refused by Validate
				mark(*w.X, *w.Y, w.W, w.H)
			}
		}
		for j := range ns.Widgets {
			w := &ns.Widgets[j]
			if w.X != nil || w.W < 1 || w.H < 1 || w.W > cols {
				continue
			}
			x, y := firstFit(occ, w.W, w.H, cols)
			w.X, w.Y = ptrInt(x), ptrInt(y)
			mark(x, y, w.W, w.H)
		}
		out[i] = ns
	}
	return out
}

func firstFit(occ map[[2]int]bool, w, h, cols int) (int, int) {
	for y := 0; ; y++ {
		for x := 0; x+w <= cols; x++ {
			free := true
			for dy := 0; dy < h && free; dy++ {
				for dx := 0; dx < w; dx++ {
					if occ[[2]int{x + dx, y + dy}] {
						free = false
						break
					}
				}
			}
			if free {
				return x, y
			}
		}
	}
}

// memoRefs asks the RefChecker once per id.
type memoRefs struct {
	ctx  context.Context
	refs RefChecker
	seen map[string]bool
}

func (m *memoRefs) check(kind, id string, fn func(context.Context, string) (bool, error)) (bool, error) {
	key := kind + ":" + id
	if ok, done := m.seen[key]; done {
		return ok, nil
	}
	ok, err := fn(m.ctx, id)
	if err != nil {
		return false, err
	}
	m.seen[key] = ok
	return ok, nil
}

// Validate checks l for a grid of cols columns: the version, at most 12
// tabs with unique ids of the tab id shape, at most 500 widgets (grid and
// subheader together) and 256 KB of JSON, at most 12 widgets per
// subheader, ids of sections and widgets non-empty and unique across all
// tabs, section widths from 0 (full) to cols, registered types in their
// zone (info types only in a subheader, all others only in sections),
// sizes within the type's limits and the section's grid, no overlap after
// auto-placement, existing references (and the one the type is bound to)
// and a config that matches the type's schema. It returns a *LayoutError
// for a refused layout and any other error for a failed lookup.
func Validate(l LayoutV2, cols int, known WidgetCatalog, refs RefChecker) error {
	return validate(context.Background(), l, cols, known, refs, nil)
}

// validate is Validate; stored holds the widgets of the layout stored so
// far (by id): a grid widget of an unknown foreign type (package removed,
// plugin disabled) that is unchanged from it is kept without the checks
// its type would need.
func validate(ctx context.Context, l LayoutV2, cols int, known WidgetCatalog, refs RefChecker, stored map[string]WidgetV2) error {
	if l.Version != LayoutVersion {
		return layoutErr(CodeInvalidConfig, "version must be %d", LayoutVersion)
	}
	if len(l.Tabs) > MaxTabs {
		return layoutErr(CodeInvalidConfig, "%d tabs, at most %d", len(l.Tabs), MaxTabs)
	}
	count := 0
	for _, t := range l.Tabs {
		if len(t.Subheader) > MaxSubWidgets {
			return layoutErr(CodeTooManyWidgets, "tab %s: %d subheader widgets, at most %d", t.ID, len(t.Subheader), MaxSubWidgets)
		}
		count += len(t.Subheader)
		for _, s := range t.Sections {
			count += len(s.Widgets)
		}
	}
	if count > MaxWidgets {
		return layoutErr(CodeTooManyWidgets, "%d widgets, at most %d", count, MaxWidgets)
	}
	if raw, err := json.Marshal(l); err != nil {
		return layoutErr(CodeInvalidConfig, "layout cannot be encoded: %v", err)
	} else if len(raw) > MaxLayoutBytes {
		return layoutErr(CodeTooLarge, "%d bytes, at most %d", len(raw), MaxLayoutBytes)
	}
	m := &memoRefs{ctx: ctx, refs: refs, seen: map[string]bool{}}
	ref := func(kind, id string, fn func(context.Context, string) (bool, error), where string) error {
		if id == "" {
			return nil
		}
		ok, err := m.check(kind, id, fn)
		if err != nil {
			return err
		}
		if !ok {
			return layoutErr(CodeUnknownRef, "%s: unknown %s %q", where, kind, id)
		}
		return nil
	}
	// refsOf checks the references of a widget (or sub widget).
	refsOf := func(w WidgetV2) error {
		where := "widget " + w.ID
		if err := ref("capability", w.CapabilityID, refs.CapabilityExists, where); err != nil {
			return err
		}
		if err := ref("device", w.DeviceID, refs.DeviceExists, where); err != nil {
			return err
		}
		if err := w.VisibleIf.check(where); err != nil {
			return err
		}
		if w.VisibleIf != nil {
			if err := ref("capability", w.VisibleIf.CapabilityID, refs.CapabilityExists, where+" visible_if"); err != nil {
				return err
			}
		}
		return ref("area", w.AreaID, refs.AreaExists, where)
	}
	tabIDs, sectionIDs, widgetIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, t := range l.Tabs {
		if !tabIDPattern.MatchString(t.ID) || tabIDs[t.ID] {
			return layoutErr(CodeInvalidConfig, "tab id %q invalid or duplicate", t.ID)
		}
		tabIDs[t.ID] = true
		for _, s := range t.Sections {
			if s.ID == "" || sectionIDs[s.ID] {
				return layoutErr(CodeInvalidConfig, "section id %q empty or duplicate", s.ID)
			}
			sectionIDs[s.ID] = true
			if s.Action != "" && s.Action != SectionActionLightsOff {
				return layoutErr(CodeInvalidConfig, "section %s: unknown action %q", s.ID, s.Action)
			}
			if s.W < 0 || s.W > cols {
				return layoutErr(CodeOutOfGrid, "section %s: width %d outside 0 (full) to %d columns", s.ID, s.W, cols)
			}
			if err := ref("area", s.AreaID, refs.AreaExists, "section "+s.ID); err != nil {
				return err
			}
		}
	}
	// Bounds first: Place and the overlap check walk every cell.
	for _, t := range l.Tabs {
		for _, s := range t.Sections {
			sc := s.Cols(cols)
			for _, w := range s.Widgets {
				if w.W < 1 || w.W > sc || w.H < 1 || w.H > maxWidgetH ||
					(w.X != nil && (*w.X < 0 || *w.X >= sc)) || (w.Y != nil && (*w.Y < 0 || *w.Y >= MaxWidgets*maxWidgetH)) {
					return layoutErr(CodeOutOfGrid, "widget %s: size or position outside the %d columns of section %s", w.ID, sc, s.ID)
				}
			}
		}
	}
	for _, t := range Place(l, cols).Tabs {
		for _, sw := range t.Subheader {
			w := sw.asWidget()
			if w.ID == "" || widgetIDs[w.ID] {
				return layoutErr(CodeInvalidConfig, "widget id %q empty or duplicate", w.ID)
			}
			widgetIDs[w.ID] = true
			spec, ok := known.Lookup(w.Type)
			if !ok {
				return layoutErr(CodeUnknownType, "widget %s: unknown type %q", w.ID, w.Type)
			}
			if spec.Zone != ZoneSubheader {
				return layoutErr(CodeZone, "widget %s: type %s is not allowed in a subheader", w.ID, w.Type)
			}
			if err := checkBinding(w, spec); err != nil {
				return err
			}
			if err := refsOf(w); err != nil {
				return err
			}
			if err := checkConfig(w, spec); err != nil {
				return err
			}
		}
		for _, s := range t.Sections {
			sc := s.Cols(cols)
			occ := map[[2]int]string{}
			for _, w := range s.Widgets {
				if w.ID == "" || widgetIDs[w.ID] {
					return layoutErr(CodeInvalidConfig, "widget id %q empty or duplicate", w.ID)
				}
				widgetIDs[w.ID] = true
				spec, ok := known.Lookup(w.Type)
				if !ok && !unchangedForeign(w, stored) {
					return layoutErr(CodeUnknownType, "widget %s: unknown type %q", w.ID, w.Type)
				}
				if ok && spec.Zone == ZoneSubheader {
					return layoutErr(CodeZone, "widget %s: type %s is only allowed in a subheader", w.ID, w.Type)
				}
				if ok {
					if err := checkSize(w, spec, sc); err != nil {
						return err
					}
				}
				if w.X == nil || w.Y == nil || *w.X < 0 || *w.Y < 0 || *w.X+w.W > sc {
					return layoutErr(CodeOutOfGrid, "widget %s does not fit the %d columns of section %s", w.ID, sc, s.ID)
				}
				for dy := 0; dy < w.H; dy++ {
					for dx := 0; dx < w.W; dx++ {
						c := [2]int{*w.X + dx, *w.Y + dy}
						if other, taken := occ[c]; taken {
							return layoutErr(CodeOverlap, "widgets %s and %s overlap", other, w.ID)
						}
						occ[c] = w.ID
					}
				}
				if ok {
					if err := checkBinding(w, spec); err != nil {
						return err
					}
				}
				if err := refsOf(w); err != nil {
					return err
				}
				if ok {
					if err := checkConfig(w, spec); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// unchangedForeign reports whether w has a foreign type (p-…, x-…) and is
// stored with the same id, type, size, references and config.
func unchangedForeign(w WidgetV2, stored map[string]WidgetV2) bool {
	if !strings.HasPrefix(w.Type, "p-") && !strings.HasPrefix(w.Type, "x-") {
		return false
	}
	old, ok := stored[w.ID]
	return ok && old.Type == w.Type && old.W == w.W && old.H == w.H &&
		old.CapabilityID == w.CapabilityID && old.DeviceID == w.DeviceID && old.AreaID == w.AreaID &&
		sameJSON(old.Config, w.Config)
}

// sameJSON compares two JSON values by content (absent equals null).
func sameJSON(a, b json.RawMessage) bool {
	var va, vb any
	if len(a) > 0 && json.Unmarshal(a, &va) != nil {
		return false
	}
	if len(b) > 0 && json.Unmarshal(b, &vb) != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

func checkSize(w WidgetV2, spec WidgetSpec, cols int) error {
	minW := min(spec.MinW, cols)
	if w.W < 1 || w.H < 1 || w.W > cols {
		return layoutErr(CodeOutOfGrid, "widget %s: size %d×%d outside the %d columns", w.ID, w.W, w.H, cols)
	}
	if w.W < minW || w.H < spec.MinH || (spec.MaxW > 0 && w.W > spec.MaxW) || (spec.MaxH > 0 && w.H > spec.MaxH) {
		return layoutErr(CodeOutOfGrid, "widget %s: size %d×%d outside %d×%d to %d×%d of type %s",
			w.ID, w.W, w.H, minW, spec.MinH, spec.MaxW, spec.MaxH, w.Type)
	}
	return nil
}

func checkBinding(w WidgetV2, spec WidgetSpec) error {
	ok := true
	switch spec.Binding {
	case BindCapability:
		ok = w.CapabilityID != ""
	case BindDevice:
		ok = w.DeviceID != ""
	case BindGroup:
		ok = w.DeviceID != "" || w.CapabilityID != ""
	case BindArea:
		ok = w.AreaID != ""
	}
	if !ok {
		return layoutErr(CodeUnknownRef, "widget %s: type %s needs a %s reference", w.ID, w.Type, spec.Binding)
	}
	return nil
}

func checkConfig(w WidgetV2, spec WidgetSpec) error {
	var cfg any = map[string]any{}
	if t := strings.TrimSpace(string(w.Config)); t != "" && t != "null" {
		if err := json.Unmarshal(w.Config, &cfg); err != nil {
			return layoutErr(CodeInvalidConfig, "widget %s: config is not JSON", w.ID)
		}
		if _, isObj := cfg.(map[string]any); !isObj {
			return layoutErr(CodeInvalidConfig, "widget %s: config must be an object", w.ID)
		}
	}
	if len(spec.ConfigSchema) == 0 {
		return nil
	}
	var schema map[string]any
	if err := json.Unmarshal(spec.ConfigSchema, &schema); err != nil {
		return fmt.Errorf("dashboards: schema of %s: %w", w.Type, err)
	}
	if msg := schemaCheck(schema, cfg, "config"); msg != "" {
		return layoutErr(CodeInvalidConfig, "widget %s: %s", w.ID, msg)
	}
	return nil
}

// schemaCheck validates v against a JSON Schema subset (type, enum, properties,
// required, additionalProperties as bool or schema, maxProperties, items, maxItems,
// minimum, maximum, minLength, maxLength) and returns the first
// problem, or "".
func schemaCheck(schema map[string]any, v any, path string) string {
	if t, ok := schema["type"].(string); ok && !typeMatches(t, v) {
		return path + " must be " + t
	}
	if en, ok := schema["enum"].([]any); ok {
		match := false
		for _, e := range en {
			if fmt.Sprint(e) == fmt.Sprint(v) {
				match = true
			}
		}
		if !match {
			return path + " not one of the allowed values"
		}
	}
	switch x := v.(type) {
	case map[string]any:
		props, _ := schema["properties"].(map[string]any)
		if req, ok := schema["required"].([]any); ok {
			for _, r := range req {
				if name, _ := r.(string); name != "" {
					if _, has := x[name]; !has {
						return path + "." + name + " is required"
					}
				}
			}
		}
		if lim, ok := schema["maxProperties"].(float64); ok && float64(len(x)) > lim {
			return path + " has too many properties"
		}
		// Deterministic order, so the first problem reported is stable.
		names := make([]string, 0, len(x))
		for name := range x {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			val := x[name]
			sub, known := props[name].(map[string]any)
			if !known {
				switch ap := schema["additionalProperties"].(type) {
				case bool:
					if !ap {
						return path + "." + name + " is not allowed"
					}
				case map[string]any:
					// Every further property (a map of names to values) must match this schema.
					if msg := schemaCheck(ap, val, path+"."+name); msg != "" {
						return msg
					}
				}
				continue
			}
			if msg := schemaCheck(sub, val, path+"."+name); msg != "" {
				return msg
			}
		}
	case []any:
		if lim, ok := schema["maxItems"].(float64); ok && float64(len(x)) > lim {
			return path + " has too many items"
		}
		if items, ok := schema["items"].(map[string]any); ok {
			for i, val := range x {
				if msg := schemaCheck(items, val, path+"["+strconv.Itoa(i)+"]"); msg != "" {
					return msg
				}
			}
		}
	case float64:
		if lim, ok := schema["minimum"].(float64); ok && x < lim {
			return path + " below minimum"
		}
		if lim, ok := schema["maximum"].(float64); ok && x > lim {
			return path + " above maximum"
		}
	case string:
		n := float64(len([]rune(x)))
		if lim, ok := schema["minLength"].(float64); ok && n < lim {
			return path + " too short"
		}
		if lim, ok := schema["maxLength"].(float64); ok && n > lim {
			return path + " too long"
		}
	}
	return ""
}

func typeMatches(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == math.Trunc(f)
	case "null":
		return v == nil
	}
	return true
}
