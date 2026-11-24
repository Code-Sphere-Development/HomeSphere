package dashboards

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"smarthome/internal/devices"
)

// Marketplace templates (spec §7.2, §7.3) are JSON files: a layout whose
// widgets and sections name slots instead of capabilities, devices and
// areas. Applying a template fills the slots with the admin's choice and
// gives a normal layout; exporting a dashboard turns every reference into
// a slot. A dashboard made from a template is not linked to it afterwards.
//
// UNUSED ON PURPOSE: since Task 8 dashboards never come from outside (no
// export, no marketplace templates, no API route reaches this code). It
// stays with its unit tests for a possible later export.

// Limits and format of a marketplace template.
const (
	TemplateFormat   = 1
	MaxTemplateBytes = 1 << 20
	maxSlots         = 1000
	maxLabelRunes    = 100
	// templateLayoutV2 is the older layout of format 1: one grid of
	// sections, applied as the tab main. Templates written now use
	// version 3 (tabs with subheader and sections).
	templateLayoutV2 = 2
)

// Slot kinds.
const (
	SlotCapability = "capability"
	SlotDevice     = "device"
	SlotArea       = "area"
)

// Errors of templates.
var (
	// ErrInvalidTemplate: the file is not a valid template.
	ErrInvalidTemplate = errors.New("dashboards: invalid template")
	// ErrRealID: the template references a real capability, device or area
	// instead of a slot.
	ErrRealID = errors.New("dashboards: template contains a real capability, device or area id")
	// ErrSlotMissing: a required slot was not assigned.
	ErrSlotMissing = errors.New("dashboards: required slot not assigned")
	// ErrSlotUnknown: an assignment names a slot the template does not have.
	ErrSlotUnknown = errors.New("dashboards: unknown slot")
)

var (
	templateIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
	slotIDPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	// templateIconPattern keeps the icon within the dashboard icon length.
	templateIconPattern = regexp.MustCompile(`^mdi:[a-z0-9-]{1,60}$`)
)

// MarketTemplate is a template file. Layout is a LayoutV2 (version 2 or 3)
// whose widgets, subheader widgets and sections carry "slot" instead of
// capability_id, device_id and area_id. Tabs gives the titles of the tabs
// of a version 3 layout (same ids, same order); without it the layout has
// the one tab main.
type MarketTemplate struct {
	Format int               `json:"format"`
	ID     string            `json:"id"`
	Title  map[string]string `json:"title"`
	Icon   string            `json:"icon,omitempty"`
	Slots  []Slot            `json:"slots"`
	Tabs   []TemplateTab     `json:"tabs,omitempty"`
	Layout json.RawMessage   `json:"layout"`
}

// TemplateTab is a tab of a template with its title in de and en.
type TemplateTab struct {
	ID    string            `json:"id"`
	Title map[string]string `json:"title"`
}

// Slot is a place the admin fills when applying a template: a capability
// (of CapabilityType), a device or an area. An optional slot may stay
// empty; its widgets are dropped then.
type Slot struct {
	ID             string            `json:"id"`
	Kind           string            `json:"kind"`
	CapabilityType string            `json:"capability_type,omitempty"`
	Label          map[string]string `json:"label"`
	Optional       bool              `json:"optional"`
}

// tmplLayout is the layout of a template: version 2 has Sections, version
// 3 has Tabs. layout() always returns Tabs (version 2 as the tab main).
type tmplLayout struct {
	Version  int           `json:"version"`
	Fit      bool          `json:"fit"`
	Sections []tmplSection `json:"sections,omitempty"`
	Tabs     []tmplTab     `json:"tabs,omitempty"`
}

type tmplTab struct {
	ID        string        `json:"id"`
	Subheader []tmplSub     `json:"subheader,omitempty"`
	Sections  []tmplSection `json:"sections"`
}

type tmplSub struct {
	SubWidget
	Slot string `json:"slot,omitempty"`
}

type tmplSection struct {
	ID          string       `json:"id"`
	Title       string       `json:"title"`
	AreaID      string       `json:"area_id,omitempty"`
	Slot        string       `json:"slot,omitempty"`
	Collapsible bool         `json:"collapsible"`
	W           int          `json:"w,omitempty"`
	Widgets     []tmplWidget `json:"widgets"`
}

type tmplWidget struct {
	WidgetV2
	Slot string `json:"slot,omitempty"`
}

func invalidTemplate(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidTemplate, fmt.Sprintf(format, a...))
}

// PortableWidgetType reports whether a template may use widget type t
// without knowing the installed packages: built-in types and foreign ones
// (p-…, x-…), which a published template must declare in the index
// "requires".
func PortableWidgetType(t string) bool {
	if _, ok := builtin.Lookup(t); ok {
		return true
	}
	return strings.HasPrefix(t, "p-") || strings.HasPrefix(t, "x-")
}

// IsCapabilityType reports whether t is a capability type of the platform.
func IsCapabilityType(t string) bool { return devices.KnownCapType(devices.CapType(t)) }

// ParseTemplate decodes and checks a template file: format 1, the id, de
// and en titles, slots (unique ids, kind capability with a known
// capability type, device or area, de and en labels), and a layout of
// version 2 or 3 with known widget types, slots instead of real ids
// (ErrRealID), only declared slots, area slots on sections and every slot
// used. Sizes and positions are checked when the template is applied.
func ParseTemplate(data []byte, knownWidget func(string) bool, capTypes func(string) bool) (MarketTemplate, error) {
	if len(data) > MaxTemplateBytes {
		return MarketTemplate{}, invalidTemplate("%d bytes, at most %d", len(data), MaxTemplateBytes)
	}
	var t MarketTemplate
	if err := json.Unmarshal(data, &t); err != nil {
		return MarketTemplate{}, invalidTemplate("not JSON: %v", err)
	}
	if err := t.check(knownWidget, capTypes); err != nil {
		return MarketTemplate{}, err
	}
	return t, nil
}

func validTexts(m map[string]string) bool {
	for _, l := range []string{"de", "en"} {
		s := strings.TrimSpace(m[l])
		if s == "" || len([]rune(s)) > maxLabelRunes {
			return false
		}
	}
	return true
}

func (t MarketTemplate) check(knownWidget func(string) bool, capTypes func(string) bool) error {
	if t.Format != TemplateFormat {
		return invalidTemplate("format %d is not supported", t.Format)
	}
	if !templateIDPattern.MatchString(t.ID) {
		return invalidTemplate("id %q invalid", t.ID)
	}
	if !validTexts(t.Title) {
		return invalidTemplate("title needs de and en (at most %d characters)", maxLabelRunes)
	}
	if t.Icon != "" && !templateIconPattern.MatchString(t.Icon) {
		return invalidTemplate("icon %q must be mdi:<name>", t.Icon)
	}
	if len(t.Slots) > maxSlots {
		return invalidTemplate("%d slots, at most %d", len(t.Slots), maxSlots)
	}
	slots := make(map[string]Slot, len(t.Slots))
	for _, s := range t.Slots {
		if !slotIDPattern.MatchString(s.ID) {
			return invalidTemplate("slot id %q invalid", s.ID)
		}
		if _, dup := slots[s.ID]; dup {
			return invalidTemplate("slot %q twice", s.ID)
		}
		switch s.Kind {
		case SlotCapability:
			if !capTypes(s.CapabilityType) {
				return invalidTemplate("slot %s: unknown capability_type %q", s.ID, s.CapabilityType)
			}
		case SlotDevice, SlotArea:
			if s.CapabilityType != "" {
				return invalidTemplate("slot %s: capability_type only for kind capability", s.ID)
			}
		default:
			return invalidTemplate("slot %s: kind %q must be capability, device or area", s.ID, s.Kind)
		}
		if !validTexts(s.Label) {
			return invalidTemplate("slot %s: label needs de and en (at most %d characters)", s.ID, maxLabelRunes)
		}
		slots[s.ID] = s
	}
	l, err := t.layout()
	if err != nil {
		return err
	}
	if err := t.checkTabs(l); err != nil {
		return err
	}
	used := map[string]bool{}
	use := func(id, where string) (Slot, error) {
		s, ok := slots[id]
		if !ok {
			return Slot{}, invalidTemplate("%s: slot %q is not declared", where, id)
		}
		used[id] = true
		return s, nil
	}
	for _, tab := range l.Tabs {
		for _, w := range tab.Subheader {
			if w.CapabilityID != "" || w.DeviceID != "" || w.AreaID != "" {
				return fmt.Errorf("%w: widget %s", ErrRealID, w.ID)
			}
			if !knownWidget(w.Type) {
				return invalidTemplate("widget %s: unknown type %q", w.ID, w.Type)
			}
			if w.Slot != "" {
				if _, err := use(w.Slot, "widget "+w.ID); err != nil {
					return err
				}
			}
		}
		for _, sec := range tab.Sections {
			if err := checkSection(sec, use, knownWidget); err != nil {
				return err
			}
		}
	}
	for _, s := range t.Slots {
		if !used[s.ID] {
			return invalidTemplate("slot %s is not used", s.ID)
		}
	}
	return nil
}

func checkSection(sec tmplSection, use func(id, where string) (Slot, error), knownWidget func(string) bool) error {
	if sec.AreaID != "" {
		return fmt.Errorf("%w: section %s", ErrRealID, sec.ID)
	}
	if sec.W < 0 || sec.W > Columns(FFDesktop) {
		return invalidTemplate("section %s: width %d outside 0 (full) to %d", sec.ID, sec.W, Columns(FFDesktop))
	}
	if sec.Slot != "" {
		s, err := use(sec.Slot, "section "+sec.ID)
		if err != nil {
			return err
		}
		if s.Kind != SlotArea {
			return invalidTemplate("section %s: slot %s must be of kind area", sec.ID, s.ID)
		}
	}
	for _, w := range sec.Widgets {
		if w.CapabilityID != "" || w.DeviceID != "" || w.AreaID != "" {
			return fmt.Errorf("%w: widget %s", ErrRealID, w.ID)
		}
		if !knownWidget(w.Type) {
			return invalidTemplate("widget %s: unknown type %q", w.ID, w.Type)
		}
		if w.Slot != "" {
			if _, err := use(w.Slot, "widget "+w.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkTabs checks the tabs of the layout against the template's tab list.
func (t MarketTemplate) checkTabs(l tmplLayout) error {
	if len(l.Tabs) == 0 || len(l.Tabs) > MaxTabs {
		return invalidTemplate("layout: %d tabs, 1 to %d", len(l.Tabs), MaxTabs)
	}
	seen := map[string]bool{}
	for _, tab := range l.Tabs {
		if !tabIDPattern.MatchString(tab.ID) || seen[tab.ID] {
			return invalidTemplate("tab id %q invalid or twice", tab.ID)
		}
		seen[tab.ID] = true
	}
	if l.Version == templateLayoutV2 {
		if len(t.Tabs) > 0 {
			return invalidTemplate("tabs need a layout of version %d", LayoutVersion)
		}
		return nil
	}
	if len(t.Tabs) == 0 {
		if len(l.Tabs) != 1 || l.Tabs[0].ID != MainTab {
			return invalidTemplate("tabs missing: the layout has other tabs than %s", MainTab)
		}
		return nil
	}
	if len(t.Tabs) != len(l.Tabs) {
		return invalidTemplate("tabs: %d titles for %d layout tabs", len(t.Tabs), len(l.Tabs))
	}
	for i, tt := range t.Tabs {
		if tt.ID != l.Tabs[i].ID {
			return invalidTemplate("tabs[%d]: id %q, the layout has %q", i, tt.ID, l.Tabs[i].ID)
		}
		for _, lang := range []string{"de", "en"} {
			if n := len([]rune(strings.TrimSpace(tt.Title[lang]))); n == 0 || n > maxTabTitleLen {
				return invalidTemplate("tab %s: title needs de and en (1 to %d characters)", tt.ID, maxTabTitleLen)
			}
		}
	}
	return nil
}

func (t MarketTemplate) layout() (tmplLayout, error) {
	var l tmplLayout
	if len(t.Layout) == 0 || string(t.Layout) == "null" {
		return l, invalidTemplate("layout missing")
	}
	if err := json.Unmarshal(t.Layout, &l); err != nil {
		return l, invalidTemplate("layout: %v", err)
	}
	switch l.Version {
	case templateLayoutV2:
		if l.Tabs != nil {
			return l, invalidTemplate("layout version %d has sections, not tabs", l.Version)
		}
		secs := l.Sections
		if secs == nil {
			secs = []tmplSection{}
		}
		l.Tabs, l.Sections = []tmplTab{{ID: MainTab, Sections: secs}}, nil
	case LayoutVersion:
		if l.Sections != nil {
			return l, invalidTemplate("layout version %d has tabs, not sections", l.Version)
		}
	default:
		return l, invalidTemplate("layout version must be %d or %d", templateLayoutV2, LayoutVersion)
	}
	return l, nil
}

// Apply fills the slots of a parsed template with the assigned ids (slot
// id → capability, device or area id) and returns the layout. A required
// slot without an id is ErrSlotMissing, an assignment of an undeclared
// slot ErrSlotUnknown. A widget whose optional slot stays empty is
// dropped, and so is a subheader widget; a section keeps no area then. A
// version 2 layout is the one tab main. The caller validates the result
// (Validate with the RefChecker).
func Apply(t MarketTemplate, assign map[string]string) (LayoutV2, error) {
	l, err := t.layout()
	if err != nil {
		return LayoutV2{}, err
	}
	kinds := make(map[string]string, len(t.Slots))
	for _, s := range t.Slots {
		kinds[s.ID] = s.Kind
	}
	unknown := []string{}
	for k := range assign {
		if _, ok := kinds[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return LayoutV2{}, fmt.Errorf("%w: %s", ErrSlotUnknown, strings.Join(unknown, ", "))
	}
	for _, s := range t.Slots {
		if !s.Optional && strings.TrimSpace(assign[s.ID]) == "" {
			return LayoutV2{}, fmt.Errorf("%w: %s", ErrSlotMissing, s.ID)
		}
	}
	idOf := func(slot string) string { return strings.TrimSpace(assign[slot]) }
	// fill sets the reference of slot on w; false: optional and empty.
	fill := func(slot string, capID, devID, areaID *string) bool {
		if slot == "" {
			return true
		}
		id := idOf(slot)
		if id == "" {
			return false
		}
		switch kinds[slot] {
		case SlotCapability:
			*capID = id
		case SlotDevice:
			*devID = id
		case SlotArea:
			*areaID = id
		}
		return true
	}
	out := LayoutV2{Version: LayoutVersion, Fit: l.Fit, Tabs: make([]TabV3, 0, len(l.Tabs))}
	for _, tab := range l.Tabs {
		nt := TabV3{ID: tab.ID, Subheader: make([]SubWidget, 0, len(tab.Subheader)), Sections: make([]SectionV2, 0, len(tab.Sections))}
		for _, ts := range tab.Subheader {
			w := ts.SubWidget
			w.CapabilityID, w.DeviceID, w.AreaID, w.ReadOnly = "", "", "", false
			if fill(ts.Slot, &w.CapabilityID, &w.DeviceID, &w.AreaID) {
				nt.Subheader = append(nt.Subheader, w)
			}
		}
		for _, sec := range tab.Sections {
			ns := SectionV2{ID: sec.ID, Title: sec.Title, Collapsible: sec.Collapsible, W: sec.W, Widgets: make([]WidgetV2, 0, len(sec.Widgets))}
			if sec.Slot != "" {
				ns.AreaID = idOf(sec.Slot)
			}
			for _, tw := range sec.Widgets {
				w := tw.WidgetV2
				w.CapabilityID, w.DeviceID, w.AreaID, w.ReadOnly = "", "", "", false
				if fill(tw.Slot, &w.CapabilityID, &w.DeviceID, &w.AreaID) {
					ns.Widgets = append(ns.Widgets, w)
				}
			}
			nt.Sections = append(nt.Sections, ns)
		}
		out.Tabs = append(out.Tabs, nt)
	}
	return out, nil
}

// Export turns a layout into a template (Format, Slots and Layout; the
// caller sets ID, Title and Icon). tabs gives the titles of the tabs of l
// (by id); the template lists them unless l is the single implicit tab
// main. Every distinct reference becomes a
// required slot s1, s2, … in the order of first use (a section before its
// widgets, top to bottom), labelled with names(kind, id) in de and en; a
// capability slot gets capType(id). A reference names does not know (""),
// or a capability without a type, is gone: its widget is dropped, a
// section keeps no area; a subheader widget is dropped. A widget with more
// than one reference is refused. The layout is written as version 3.
func Export(l LayoutV2, tabs []Tab, names func(kind, id string) string, capType func(capID string) string) (MarketTemplate, error) {
	type ref struct{ kind, id string }
	slotOf := map[ref]string{}
	var slots []Slot
	slot := func(kind, id string) string {
		k := ref{kind, id}
		if s, ok := slotOf[k]; ok {
			return s
		}
		name := truncateRunes(strings.TrimSpace(names(kind, id)), maxLabelRunes)
		if name == "" {
			return ""
		}
		s := Slot{ID: "s" + strconv.Itoa(len(slots)+1), Kind: kind, Label: map[string]string{"de": name, "en": name}}
		if kind == SlotCapability {
			if s.CapabilityType = capType(id); s.CapabilityType == "" {
				return ""
			}
		}
		slots = append(slots, s)
		slotOf[k] = s.ID
		return s.ID
	}
	// ref returns the single reference of a widget (n counts them).
	refOf := func(capID, devID, areaID string) (kind, id string, n int) {
		for _, r := range []ref{{SlotCapability, capID}, {SlotDevice, devID}, {SlotArea, areaID}} {
			if r.id != "" {
				kind, id = r.kind, r.id
				n++
			}
		}
		return
	}
	out := tmplLayout{Version: LayoutVersion, Fit: l.Fit, Tabs: make([]tmplTab, 0, len(l.Tabs))}
	var tplTabs []TemplateTab
	for _, tab := range l.Tabs {
		nt := tmplTab{ID: tab.ID, Subheader: make([]tmplSub, 0, len(tab.Subheader)), Sections: make([]tmplSection, 0, len(tab.Sections))}
		for _, w := range tab.Subheader {
			kind, id, n := refOf(w.CapabilityID, w.DeviceID, w.AreaID)
			if n > 1 {
				return MarketTemplate{}, layoutErr(CodeInvalidConfig, "widget %s has more than one reference", w.ID)
			}
			ts := tmplSub{SubWidget: w}
			ts.CapabilityID, ts.DeviceID, ts.AreaID, ts.ReadOnly = "", "", "", false
			if n == 1 {
				if ts.Slot = slot(kind, id); ts.Slot == "" {
					continue // the referenced object is gone
				}
			}
			nt.Subheader = append(nt.Subheader, ts)
		}
		for _, sec := range tab.Sections {
			ns := tmplSection{ID: sec.ID, Title: sec.Title, Collapsible: sec.Collapsible, W: sec.W, Widgets: make([]tmplWidget, 0, len(sec.Widgets))}
			if sec.AreaID != "" {
				ns.Slot = slot(SlotArea, sec.AreaID)
			}
			for _, w := range sec.Widgets {
				kind, id, n := refOf(w.CapabilityID, w.DeviceID, w.AreaID)
				if n > 1 {
					return MarketTemplate{}, layoutErr(CodeInvalidConfig, "widget %s has more than one reference", w.ID)
				}
				tw := tmplWidget{WidgetV2: w}
				tw.CapabilityID, tw.DeviceID, tw.AreaID, tw.ReadOnly = "", "", "", false
				if n == 1 {
					if tw.Slot = slot(kind, id); tw.Slot == "" {
						continue // the referenced object is gone
					}
				}
				ns.Widgets = append(ns.Widgets, tw)
			}
			nt.Sections = append(nt.Sections, ns)
		}
		out.Tabs = append(out.Tabs, nt)
		title := tab.ID
		for _, t := range tabs {
			if t.ID == tab.ID && strings.TrimSpace(t.Title) != "" {
				title = t.Title
			}
		}
		title = truncateRunes(strings.TrimSpace(title), maxTabTitleLen)
		tplTabs = append(tplTabs, TemplateTab{ID: tab.ID, Title: map[string]string{"de": title, "en": title}})
	}
	if len(tplTabs) == 1 && tplTabs[0].ID == MainTab {
		tplTabs = nil // the implicit tab needs no list
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return MarketTemplate{}, err
	}
	if slots == nil {
		slots = []Slot{}
	}
	return MarketTemplate{Format: TemplateFormat, Slots: slots, Tabs: tplTabs, Layout: raw}, nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n]))
}

// templateIDFromSlug makes a template id from a dashboard slug.
func templateIDFromSlug(slug string) string {
	id := slug
	if id == "" || id[0] < 'a' || id[0] > 'z' {
		id = "d-" + id
	}
	if len(id) > 32 {
		id = id[:32]
	}
	id = strings.TrimRight(id, "-")
	if !templateIDPattern.MatchString(id) {
		return "dashboard"
	}
	return id
}

// TemplateStore keeps the installed marketplace templates as
// <Dir>/<id>.json (<data>/core/market/templates).
type TemplateStore struct {
	Dir string
	mu  sync.Mutex // serializes writes
}

// NewTemplateStore returns a store on dir (created on the first Put).
func NewTemplateStore(dir string) *TemplateStore { return &TemplateStore{Dir: dir} }

func (s *TemplateStore) path(id string) (string, error) {
	if !templateIDPattern.MatchString(id) {
		return "", invalidTemplate("id %q invalid", id)
	}
	return filepath.Join(s.Dir, id+".json"), nil
}

// Put checks data as template id (ParseTemplate with PortableWidgetType;
// the installer checks the declared requirements before) and stores it,
// replacing an installed version.
func (s *TemplateStore) Put(id string, data []byte) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	t, err := ParseTemplate(data, PortableWidgetType, IsCapabilityType)
	if err != nil {
		return err
	}
	if t.ID != id {
		return invalidTemplate("template is %q, expected %q", t.ID, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Dir, ".put-*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), p)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// Remove deletes template id; a missing one is no error.
func (s *TemplateStore) Remove(id string) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Has reports whether the file of template id exists.
func (s *TemplateStore) Has(id string) bool {
	p, err := s.path(id)
	if err != nil {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// Taken reports a built-in template id (market templates must not use one).
func (s *TemplateStore) Taken(id string) bool {
	_, ok := LookupTemplate(id)
	return ok
}

// Get reads template id; ErrNotFound if it is not installed.
func (s *TemplateStore) Get(id string) (MarketTemplate, error) {
	p, err := s.path(id)
	if err != nil {
		return MarketTemplate{}, ErrNotFound
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return MarketTemplate{}, ErrNotFound
	}
	if err != nil {
		return MarketTemplate{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxTemplateBytes+1))
	if err != nil {
		return MarketTemplate{}, err
	}
	t, err := ParseTemplate(data, PortableWidgetType, IsCapabilityType)
	if err != nil {
		return MarketTemplate{}, err
	}
	if t.ID != id {
		return MarketTemplate{}, invalidTemplate("file %s holds template %q", filepath.Base(p), t.ID)
	}
	return t, nil
}

// List returns the installed templates by German title, then id. A file
// that cannot be read is logged and skipped.
func (s *TemplateStore) List() []MarketTemplate {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Error("dashboards: list templates", "err", err)
		}
		return []MarketTemplate{}
	}
	out := []MarketTemplate{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !e.Type().IsRegular() || !templateIDPattern.MatchString(id) {
			continue
		}
		t, err := s.Get(id)
		if err != nil {
			slog.Warn("dashboards: skip template", "id", id, "err", err)
			continue
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Title["de"]), strings.ToLower(out[j].Title["de"])
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}
