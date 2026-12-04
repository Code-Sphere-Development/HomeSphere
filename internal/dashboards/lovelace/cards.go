package lovelace

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"smarthome/internal/dashboards"
)

// ctx is what a card inherits from its surroundings.
type ctx struct {
	frac     int  // width share in twelfths given by a stack; 0: none
	sections bool // card of a sections view (default: full section width)
	inStack  bool
	vis      vis
	depth    int
}

type note struct {
	st           Status
	code, detail string
}

// cardState collects what happens to one card for the report.
type cardState struct {
	t           *translator
	path, label string
	notes       []note
}

func (c *cardState) replace(code, detail string) {
	c.notes = append(c.notes, note{Replaced, code, detail})
}
func (c *cardState) fail(code, detail string) {
	c.notes = append(c.notes, note{Impossible, code, detail})
}

// record adds one item to the report.
func (t *translator) record(path, card string, st Status, code, detail, widget string) {
	t.items = append(t.items, Item{View: t.view, Path: path, Card: card, Status: st, Code: code, Detail: detail, Widget: widget})
}

// finish writes the card's notes (or "adopted") to the report; leaf is false
// for containers, which report only their notes.
func (t *translator) finish(cs *cardState, ws []wOut, leaf bool) {
	wt := ""
	if len(ws) > 0 {
		wt = ws[0].w.Type
	}
	if len(cs.notes) == 0 {
		if leaf {
			t.record(cs.path, cs.label, Adopted, "", "", wt)
		}
		return
	}
	for _, n := range cs.notes {
		t.record(cs.path, cs.label, n.st, n.code, n.detail, wt)
	}
}

func cardLabel(m map[string]any) string {
	typ := str(m, "type")
	for _, k := range []string{"title", "name", "heading", "entity"} {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			s = strings.TrimSpace(s)
			if len([]rune(s)) > 60 {
				s = string([]rune(s)[:60])
			}
			return typ + " · " + s
		}
	}
	return typ
}

type gridOpts struct{ frac, rows int }

func gridOf(m map[string]any) gridOpts {
	var g gridOpts
	o := mp(m["grid_options"])
	if o == nil {
		return g
	}
	if s, ok := o["columns"].(string); ok && s == "full" {
		g.frac = 12
	} else if n, ok := num(o["columns"]); ok && n >= 1 {
		g.frac = min(int(n), 12)
	}
	if n, ok := num(o["rows"]); ok && n >= 1 {
		g.rows = min(int(n), 12)
	}
	return g
}

// cards translates a list of cards; offset shifts the index in the path.
func (t *translator) cards(cards []any, path string, c ctx, offset int) []wOut {
	var out []wOut
	for i, raw := range cards {
		p := fmt.Sprintf("%s[%d]", path, i+offset)
		m := mp(raw)
		if m == nil {
			t.record(p, "?", Impossible, CodeBadConfig, "", "")
			continue
		}
		out = append(out, t.card(m, p, c)...)
	}
	return out
}

// tileish cards are half a section wide by default in a sections view.
var tileish = map[string]bool{"tile": true, "light": true, "climate": true, "lock": true, "cover": true, "number": true, "timer": true, "room": true}

// card translates one card (a container yields its children's widgets).
func (t *translator) card(m map[string]any, path string, c ctx) []wOut {
	typ := str(m, "type")
	cs := &cardState{t: t, path: path, label: cardLabel(m)}
	if t.count >= maxCards {
		if t.count == maxCards {
			t.count++
			t.record(path, cs.label, Impossible, CodeTooMany, fmt.Sprint(maxCards), "")
		}
		return nil
	}
	t.count++
	if c.depth > maxDepth {
		cs.fail(CodeBadConfig, "depth")
		t.finish(cs, nil, true)
		return nil
	}
	c.depth++
	c.vis = mergeVis(c.vis, t.visibilityNote(m["visibility"], cs.replace))
	own := gridOf(m)
	share := c.frac
	if own.frac > 0 {
		share = own.frac
	}

	switch typ {
	case "vertical-stack", "horizontal-stack", "grid", "custom:vertical-stack-in-card", "custom:stack-in-card":
		sub := list(m["cards"])
		cc := c
		cc.inStack = true
		cc.frac = share
		if cc.frac == 0 && c.sections {
			cc.frac = 12
		}
		switch typ {
		case "horizontal-stack", "grid":
			n := len(sub)
			if typ == "grid" {
				n = 2
				if x, ok := num(m["columns"]); ok && x >= 1 {
					n = int(x)
				}
			}
			if n > 0 && cc.frac > 0 {
				cc.frac = max(cc.frac/n, 1)
			}
		}
		var out []wOut
		for i, raw := range sub {
			cm := mp(raw)
			p := fmt.Sprintf("%s.cards[%d]", path, i)
			if cm == nil {
				t.record(p, "?", Impossible, CodeBadConfig, "", "")
				continue
			}
			out = append(out, t.card(cm, p, cc)...)
		}
		t.finish(cs, out, false)
		return out
	case "conditional":
		cc := c
		cc.vis = mergeVis(c.vis, t.visibilityNote(m["conditions"], cs.replace))
		var out []wOut
		if cm := mp(m["card"]); cm != nil {
			out = t.card(cm, path+".card", cc)
		}
		t.finish(cs, out, false)
		return out
	}

	var ws []wOut
	switch {
	case typ == "weather-forecast":
		ws = t.weather(cs, m)
	case typ == "glance", typ == "entities", typ == "custom:entities-background-card":
		ws = t.entitiesCard(cs, m, typ)
	case typ == "custom:auto-entities":
		ws = t.autoEntities(cs, m)
	case typ == "tile", typ == "button", typ == "light", typ == "entity", typ == "thermostat", typ == "alarm-panel",
		typ == "sensor", typ == "gauge", typ == "statistic", typ == "humidifier", typ == "custom:button-card":
		ws = t.tileCard(cs, m, typ)
	case typ == "custom:bubble-card":
		ws = t.bubble(cs, m)
	case typ == "custom:mushroom-template-card":
		ws = t.mushroomTemplate(cs, m)
	case strings.HasPrefix(typ, "custom:mushroom-") && typ != "custom:mushroom-title-card" && typ != "custom:mushroom-chips-card":
		cs.replace(CodeBestEffort, "mushroom")
		ws = t.tileCard(cs, m, typ)
	case typ == "custom:mushroom-title-card":
		ws = t.titleText(cs, strings.TrimSpace(str(m, "title")))
		cs.replace(CodeHeading, "")
	case typ == "media-control", typ == "custom:mini-media-player":
		ws = t.media(cs, m, typ)
	case typ == "picture-entity", typ == "picture-glance", typ == "picture":
		ws = t.picture(cs, m, typ)
	case typ == "calendar", typ == "custom:calendar-card-pro":
		ws = t.calendar(cs, m, typ)
	case typ == "markdown":
		ws = t.markdown(cs, m)
	case typ == "heading":
		ws = t.titleText(cs, strings.TrimSpace(str(m, "heading")))
	case strings.HasPrefix(typ, "custom:ha-bambulab-print"):
		ws = t.printer(cs)
	case typ == "history-graph":
		ws = t.historyGraph(cs, m)
	case typ == "clock":
		ws = []wOut{{w: dashboards.WidgetV2{ID: t.newID(), Type: "clock"}}}
	case strings.HasPrefix(typ, "energy-"):
		cs.replace(CodeBestEffort, "energy")
		ws = []wOut{{w: dashboards.WidgetV2{ID: t.newID(), Type: "energy_usage"}}}
	default:
		cs.fail(CodeUnsupportedCard, typ)
	}

	// Position, size and visibility of what the card yielded.
	for i := range ws {
		w := &ws[i]
		if w.frac == 0 {
			switch {
			case own.frac > 0:
				w.frac = own.frac
			case c.frac > 0 && c.inStack:
				w.frac = c.frac
			case c.sections && tileish[w.w.Type]:
				w.frac = 6
			case c.sections:
				w.frac = 12
			}
		}
		if w.rows == 0 {
			w.rows = own.rows
		}
		for j := range w.hide {
			w.hide[j] = w.hide[j] || c.vis.hide[j]
		}
		if w.w.VisibleIf == nil {
			w.w.VisibleIf = c.vis.cond
		}
	}
	t.finish(cs, ws, true)
	return ws
}

// configFor keeps only the properties the widget type's schema knows.
func (t *translator) configFor(typ string, cfg map[string]any) json.RawMessage {
	sp, ok := t.specs[typ]
	if !ok {
		return nil
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	_ = json.Unmarshal(sp.ConfigSchema, &schema)
	out := map[string]any{}
	for k, v := range cfg {
		if _, known := schema.Properties[k]; !known || v == nil {
			continue
		}
		if s, ok := v.(string); ok && s == "" {
			continue
		}
		out[k] = v
	}
	return raw(out)
}

func (t *translator) widget(typ string, cfg map[string]any) wOut {
	return wOut{w: dashboards.WidgetV2{ID: t.newID(), Type: typ, Config: t.configFor(typ, cfg)}}
}

func (t *translator) capWidget(typ string, cp Cap, cfg map[string]any) wOut {
	w := t.widget(typ, cfg)
	w.w.CapabilityID = cp.ID
	return w
}

// resolve finds the capability of an entity; a miss is reported.
func (t *translator) resolve(cs *cardState, id string) (Cap, bool) {
	cp, ok := Cap{}, false
	if entityRe.MatchString(id) {
		cp, ok = t.r.Entity(id)
	}
	if !ok {
		cs.fail(CodeUnknownEntity, id)
	}
	return cp, ok
}

func (t *translator) titleText(cs *cardState, title string) []wOut {
	if title == "" {
		cs.fail(CodeBadConfig, "title")
		return nil
	}
	return []wOut{t.widget("text", map[string]any{"text": title})}
}

// withTitle puts the title of a card as a text widget before its widgets.
func (t *translator) withTitle(title string, ws []wOut) []wOut {
	title = strings.TrimSpace(title)
	if title == "" || strings.Contains(title, "{") {
		return ws
	}
	return append([]wOut{t.widget("text", map[string]any{"text": title})}, ws...)
}

// ---- entities ------------------------------------------------------------

type entRef struct{ id, name, icon, color string }

// entRefs reads the entity rows of a card: strings or {entity, name, icon}.
func entRefs(v any) []entRef {
	var out []entRef
	for _, e := range list(v) {
		switch x := e.(type) {
		case string:
			out = append(out, entRef{id: x})
		case map[string]any:
			if id := str(x, "entity"); id != "" {
				out = append(out, entRef{id: id, name: strings.TrimSpace(str(x, "name")), icon: iconOf(x), color: str(x, "color")})
			}
		}
	}
	return out
}

var (
	openingRe   = regexp.MustCompile(`(contact|window|fenster|door|_tur(_|$)|garage|opening)`)
	occupancyRe = regexp.MustCompile(`(presence|occupancy|belegung|motion|anwesen)`)
	batteryRe   = regexp.MustCompile(`(battery|batterie|akku)`)
	measureRe   = regexp.MustCompile(`(temperature|temperatur|humidity|luftfeuchtigkeit|pressure|luftdruck)`)
)

// kindOf sorts an entity into what a HomeSphere list widget shows.
func kindOf(id string, cp Cap) string {
	dom := domain(id)
	switch cp.Display {
	case "door", "window":
		return "opening"
	case "temperature", "humidity":
		return "measure"
	case "battery":
		return "battery"
	case "presence", "motion":
		if dom == "person" || dom == "device_tracker" {
			return "person"
		}
		return "occupancy"
	}
	switch dom {
	case "person", "device_tracker":
		return "person"
	case "binary_sensor":
		switch {
		case occupancyRe.MatchString(id):
			return "occupancy"
		case openingRe.MatchString(id):
			return "opening"
		}
	case "sensor":
		switch {
		case batteryRe.MatchString(id):
			return "battery"
		case measureRe.MatchString(id):
			return "measure"
		}
	}
	return "other"
}

type opts struct{ vertical, hideState, pill bool }

// single is the widget of one entity: by capability type.
func (t *translator) single(ref entRef, cp Cap, o opts) wOut {
	typ := "tile"
	switch cp.Type {
	case "light":
		typ = "light"
	case "climate":
		typ = "climate"
	case "lock":
		typ = "lock"
	case "cover":
		typ = "cover"
	case "media_player":
		typ = "media"
	case "camera":
		typ = "camera"
	case "number":
		typ = "number"
	case "sensor":
		typ = "value"
	}
	if domain(ref.id) == "timer" {
		typ = "timer"
	}
	cfg := map[string]any{"name": ref.name, "icon": ref.icon}
	switch typ {
	case "tile", "light", "climate", "cover", "lock", "timer":
		if o.hideState {
			cfg["show_state"] = false
		}
	case "number":
		if o.hideState {
			cfg["show_value"] = false
		}
	}
	switch typ {
	case "tile", "light", "climate":
		if o.vertical {
			cfg["layout"] = "vertical"
		}
		if o.pill {
			cfg["style"] = "pill"
		}
	}
	return t.capWidget(typ, cp, cfg)
}

type group struct {
	idx            int
	ids            []string
	labels, icons  map[string]string
	colors         map[string]string
	hasName, extra bool
}

// entitiesCard is glance, entities and entities-background-card: lists of
// entities become the list widget that fits their kind, the rest tiles.
func (t *translator) entitiesCard(cs *cardState, m map[string]any, typ string) []wOut {
	refs := entRefs(m["entities"])
	if len(refs) == 0 {
		cs.fail(CodeNoEntity, "")
		return nil
	}
	var out []wOut
	groups := map[string]*group{}
	var order []string
	singles := 0
	for _, ref := range refs {
		cp, ok := t.resolve(cs, ref.id)
		if !ok {
			continue
		}
		k := kindOf(ref.id, cp)
		if k == "occupancy" {
			area := cp.AreaID
			if area == "" {
				cs.replace(CodeNoArea, ref.id)
				out = append(out, t.single(ref, cp, opts{}))
				singles++
				continue
			}
			w := t.widget("room", map[string]any{"name": ref.name, "icon": ref.icon, "occupancy_capability_id": cp.ID})
			w.w.AreaID = area
			out = append(out, w)
			singles++
			continue
		}
		if k == "other" {
			out = append(out, t.single(ref, cp, opts{hideState: !flag(m, "show_state", true)}))
			singles++
			continue
		}
		g := groups[k]
		if g == nil {
			g = &group{idx: len(out), labels: map[string]string{}, icons: map[string]string{}, colors: map[string]string{}}
			groups[k] = g
			order = append(order, k)
			out = append(out, wOut{}) // placeholder, filled below
		}
		g.ids = append(g.ids, cp.ID)
		if ref.name != "" {
			g.labels[cp.ID] = ref.name
		}
		if ref.icon != "" {
			g.icons[cp.ID] = ref.icon
		}
		if ref.color != "" {
			if n := hexColorName(ref.color); n != "" {
				g.colors[cp.ID] = n
			}
		}
	}
	for _, k := range order {
		g := groups[k]
		cfg := map[string]any{}
		if len(g.labels) > 0 {
			cfg["labels"] = g.labels
		}
		if len(g.icons) > 0 {
			cfg["icons"] = g.icons
		}
		var wt string
		switch k {
		case "opening":
			wt = "opening_list"
			cfg["layout"] = "list"
			if typ == "glance" {
				cfg["layout"] = "grid"
				if n, ok := num(m["columns"]); ok && n >= 2 {
					cfg["columns"] = min(int(n), 8)
				}
			}
			cfg["show_status"] = flag(m, "show_state", true)
			cfg["show_icon"] = flag(m, "show_icon", true)
			cs.replace(CodeShowsAll, "opening_list")
		case "battery":
			wt = "battery_list"
			cfg["include_ids"] = g.ids
		case "measure":
			wt = "temperature_list"
			cfg["include_ids"] = g.ids
			if typ == "custom:entities-background-card" {
				cfg["show_sparkline"] = true
			}
			if len(g.colors) > 0 {
				cfg["colors"] = g.colors
				cs.replace(CodeColors, "")
			}
		case "person":
			wt = "presence"
			cfg["show_detail"] = flag(m, "show_state", true)
			cs.replace(CodeShowsAll, "presence")
		}
		out[g.idx] = t.widget(wt, cfg)
	}
	if singles > 0 && len(out) > 1 || len(order) > 1 {
		cs.replace(CodeSplit, "")
	}
	return t.withTitle(str(m, "title"), out)
}

var globChars = regexp.MustCompile(`[*?\[]`)

// autoEntities reads auto-entities: only the battery filter becomes a
// list (weakest first, limit); a static entities list is a normal one.
func (t *translator) autoEntities(cs *cardState, m map[string]any) []wOut {
	filter := mp(m["filter"])
	title := ""
	if c := mp(m["card"]); c != nil {
		title = str(c, "title")
	}
	var out []wOut
	if len(list(m["entities"])) > 0 {
		sub := map[string]any{"entities": m["entities"], "title": title}
		out = t.entitiesCard(cs, sub, "entities")
	}
	battery := false
	for _, inc := range list(filter["include"]) {
		im := mp(inc)
		if im == nil {
			continue
		}
		attrs := mp(im["attributes"])
		dc := str(im, "device_class")
		if attrs != nil && dc == "" {
			dc = str(attrs, "device_class")
		}
		if dc == "battery" || batteryRe.MatchString(str(im, "entity_id")) {
			battery = true
		}
	}
	if !battery {
		if len(out) == 0 {
			cs.fail(CodeDynamic, "")
		}
		return out
	}
	cfg := map[string]any{}
	sortM := mp(m["sort"])
	if n, ok := num(sortM["count"]); ok && n >= 1 {
		cfg["limit"] = min(int(n), 500)
	}
	if flag(sortM, "reverse", false) {
		cs.replace(CodeExtraOptions, "sort.reverse")
	}
	var ex []string
	for _, e := range list(filter["exclude"]) {
		em := mp(e)
		id := str(em, "entity_id")
		if id == "" {
			continue
		}
		if globChars.MatchString(id) {
			cs.replace(CodeExtraOptions, "exclude: "+id)
			continue
		}
		if cp, ok := t.r.Entity(id); ok {
			ex = append(ex, cp.ID)
		}
	}
	if len(ex) > 0 {
		cfg["exclude_ids"] = ex
	}
	cs.replace(CodeBestEffort, "battery_list")
	return append(t.withTitle(title, nil), append(out, t.widget("battery_list", cfg))...)
}

// ---- single entities --------------------------------------------------------

// actionLost reports a tap action HomeSphere tiles do not have.
func actionLost(cs *cardState, m map[string]any) {
	for _, k := range []string{"tap_action", "hold_action", "double_tap_action"} {
		a := mp(m[k])
		if a == nil {
			continue
		}
		switch str(a, "action") {
		case "", "more-info", "toggle", "none", "default":
		default:
			cs.replace(CodeAction, str(a, "action"))
			return
		}
		if a["confirmation"] != nil {
			cs.replace(CodeAction, "confirmation")
			return
		}
	}
}

func (t *translator) tileCard(cs *cardState, m map[string]any, typ string) []wOut {
	id := str(m, "entity")
	if id == "" {
		cs.fail(CodeNoEntity, "")
		return nil
	}
	cp, ok := t.resolve(cs, id)
	if !ok {
		return nil
	}
	ref := entRef{id: id, name: strings.TrimSpace(str(m, "name")), icon: iconOf(m)}
	if strings.Contains(ref.name, "{") {
		ref.name = ""
		cs.replace(CodeTemplate, "name")
	}
	o := opts{vertical: flag(m, "vertical", false), hideState: flag(m, "hide_state", false) || m["show_state"] == false}
	actionLost(cs, m)
	if typ == "sensor" || typ == "gauge" || typ == "statistic" {
		if typ == "sensor" && mp(m["graph"]) != nil || str(m, "graph") != "" {
			cs.replace(CodeExtraOptions, "graph")
		}
	}
	w := t.single(ref, cp, o)
	return []wOut{w}
}

// ---- bubble-card ---------------------------------------------------------------

func (t *translator) bubble(cs *cardState, m map[string]any) []wOut {
	switch str(m, "card_type") {
	case "separator":
		cs.replace(CodeHeading, "")
		return t.titleText(cs, strings.TrimSpace(str(m, "name")))
	case "empty-column":
		cs.replace(CodeBestEffort, "spacer")
		return []wOut{t.widget("spacer", nil)}
	case "button", "climate", "cover", "media-player":
	default:
		cs.fail(CodeUnsupportedCard, "custom:bubble-card/"+str(m, "card_type"))
		return nil
	}
	id := str(m, "entity")
	if id == "" {
		cs.fail(CodeNoEntity, "")
		return nil
	}
	cp, ok := t.resolve(cs, id)
	if !ok {
		return nil
	}
	ref := entRef{id: id, name: strings.TrimSpace(str(m, "name")), icon: iconOf(m)}
	actionLost(cs, m)
	o := opts{pill: true}
	if m["show_state"] == false {
		o.hideState = true
	}
	if str(m, "button_type") == "slider" {
		// A slider fills the pill with the value: a number or a light's brightness.
		switch cp.Type {
		case "number":
			cs.replace(CodePill, "slider")
			return []wOut{t.single(ref, cp, opts{})}
		case "light":
		default:
			cs.replace(CodeExtraOptions, "slider")
		}
	}
	cs.replace(CodePill, "")
	return []wOut{t.single(ref, cp, o)}
}

// ---- mushroom template -------------------------------------------------------------

var (
	quotedEntity = regexp.MustCompile(`['"]([a-z0-9_]+\.[a-z0-9_]+)['"]`)
	tplBlock     = regexp.MustCompile(`(?s)\{\{.*?\}\}|\{%.*?%\}`)
	mdiLiteral   = regexp.MustCompile(`mdi:[a-z0-9-]+`)
)

func (t *translator) mushroomTemplate(cs *cardState, m map[string]any) []wOut {
	var texts []string
	for _, k := range []string{"entity", "primary", "secondary", "icon", "icon_color", "badge_icon", "badge_color", "content"} {
		if s := str(m, k); s != "" {
			texts = append(texts, s)
		}
	}
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if !seen[id] && entityRe.MatchString(id) {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	add(str(m, "entity"))
	for _, s := range texts {
		for _, mm := range quotedEntity.FindAllStringSubmatch(s, -1) {
			add(mm[1])
		}
	}
	var occ []entRef
	caps := map[string]Cap{}
	var temp, hum *Cap
	for _, id := range ids {
		cp, ok := t.r.Entity(id)
		if !ok {
			cs.replace(CodeUnknownEntity, id)
			continue
		}
		caps[id] = cp
		c := cp
		switch k := kindOf(id, cp); {
		case k == "occupancy":
			occ = append(occ, entRef{id: id})
		case k == "measure" && (cp.Display == "temperature" || strings.Contains(id, "temperatur")) && temp == nil:
			temp = &c
		case k == "measure" && (cp.Display == "humidity" || strings.Contains(id, "humidity") || strings.Contains(id, "luftfeuchtigkeit")) && hum == nil:
			hum = &c
		}
	}
	name := strings.TrimSpace(tplBlock.ReplaceAllString(str(m, "primary"), ""))
	icon := iconOf(m)
	if icon == "" {
		icon = mdiLiteral.FindString(str(m, "icon"))
	}
	if len(occ) == 0 {
		// Without a presence entity the card is a plain tile of the first entity.
		for _, id := range ids {
			if cp, ok := caps[id]; ok {
				cs.replace(CodeTemplate, "")
				return []wOut{t.single(entRef{id: id, name: name, icon: icon}, cp, opts{})}
			}
		}
		cs.fail(CodeTemplate, "")
		return nil
	}
	main := caps[occ[0].id]
	cfg := map[string]any{"name": name, "icon": icon, "occupancy_capability_id": main.ID}
	if len(occ) > 1 {
		b := strings.ToLower(str(m, "badge_icon") + str(m, "secondary"))
		if strings.Contains(b, "sleep") || strings.Contains(b, "bed") || strings.Contains(b, "bett") || strings.Contains(b, "schlaf") {
			cfg["bed_capability_id"] = caps[occ[1].id].ID
		} else {
			cs.replace(CodeExtraOptions, occ[1].id)
		}
	}
	area := main.AreaID
	if temp != nil {
		cfg["temperature_capability_id"] = temp.ID
		if area == "" {
			area = temp.AreaID
		}
	}
	if hum != nil {
		cfg["humidity_capability_id"] = hum.ID
		if area == "" {
			area = hum.AreaID
		}
	}
	cs.replace(CodeBestEffort, "room")
	if area == "" {
		cs.replace(CodeNoArea, occ[0].id)
		return []wOut{t.single(entRef{id: occ[0].id, name: name, icon: icon}, main, opts{})}
	}
	w := t.widget("room", cfg)
	w.w.AreaID = area
	return []wOut{w}
}

// ---- media, camera, calendar, weather, printer ------------------------------------------

var shortcutKinds = map[string]string{"playlist": "playlists", "playlists": "playlists", "artist": "artists", "artists": "artists",
	"album": "albums", "albums": "albums", "track": "tracks", "tracks": "tracks"}

func (t *translator) media(cs *cardState, m map[string]any, typ string) []wOut {
	id := str(m, "entity")
	if id == "" {
		cs.fail(CodeNoEntity, "")
		return nil
	}
	cp, ok := t.resolve(cs, id)
	if !ok {
		return nil
	}
	cfg := map[string]any{"name": strings.TrimSpace(str(m, "name"))}
	var sc []any
	if s := mp(m["shortcuts"]); s != nil {
		for _, b := range list(s["buttons"]) {
			bm := mp(b)
			kind := shortcutKinds[strings.ToLower(str(bm, "type"))]
			name := strings.TrimSpace(str(bm, "name"))
			if kind == "" || name == "" {
				cs.replace(CodeExtraOptions, "shortcut: "+name)
				continue
			}
			e := map[string]any{"name": name, "kind": kind}
			if sid := str(bm, "id"); sid != "" {
				e["id"] = sid
			}
			if len(sc) < 8 {
				sc = append(sc, e)
			}
		}
	}
	if len(sc) > 0 {
		cfg["shortcuts"] = sc
	}
	return []wOut{t.capWidget("media", cp, cfg)}
}

func (t *translator) picture(cs *cardState, m map[string]any, typ string) []wOut {
	id := str(m, "entity")
	if id == "" {
		if typ == "picture" {
			cs.fail(CodeUnsupportedCard, typ)
		} else {
			cs.fail(CodeNoEntity, "")
		}
		return nil
	}
	cp, ok := t.resolve(cs, id)
	if !ok {
		return nil
	}
	if cp.Type != "camera" {
		cs.replace(CodeBestEffort, "tile")
		return []wOut{t.single(entRef{id: id, name: strings.TrimSpace(str(m, "name"))}, cp, opts{})}
	}
	if typ == "picture-glance" && len(list(m["entities"])) > 0 {
		cs.replace(CodeExtraOptions, "entities")
	}
	return []wOut{t.capWidget("camera", cp, map[string]any{"name": strings.TrimSpace(str(m, "name"))})}
}

func (t *translator) weather(cs *cardState, m map[string]any) []wOut {
	id := str(m, "entity")
	cp, ok := t.resolve(cs, id)
	if !ok {
		return nil
	}
	cfg := map[string]any{"capability_id": cp.ID}
	if str(m, "forecast_type") == "hourly" {
		cfg["show_hourly"] = true
	}
	return []wOut{t.widget("weather", cfg)}
}

func (t *translator) calendar(cs *cardState, m map[string]any, typ string) []wOut {
	var ids []string
	missing := 0
	for _, ref := range entRefs(m["entities"]) {
		if id, ok := t.r.Calendar(ref.id); ok {
			ids = append(ids, id)
		} else {
			missing++
			cs.replace(CodeCalendars, ref.id)
		}
	}
	if len(ids) == 0 && missing > 0 {
		cs.fail(CodeCalendars, "")
		return nil
	}
	cfg := map[string]any{}
	if len(ids) > 0 {
		cfg["calendar_ids"] = ids
	}
	if typ == "calendar" {
		if strings.Contains(strings.ToLower(str(m, "initial_view")), "month") {
			return []wOut{t.widget("calendar_month", cfg)}
		}
		return []wOut{t.widget("calendar_agenda", cfg)}
	}
	if n, ok := num(m["days_to_show"]); ok && n >= 1 {
		cfg["days"] = min(int(n), 31)
	}
	if n, ok := num(m["compact_events_to_show"]); ok && n >= 1 {
		cfg["max_events"] = min(int(n), 50)
		cfg["compact"] = true
	} else if n, ok := num(m["max_events_to_show"]); ok && n >= 1 {
		cfg["max_events"] = min(int(n), 50)
	}
	if wm := mp(m["weather"]); wm != nil {
		wid := str(wm, "entity")
		if cp, ok := t.r.Entity(wid); ok {
			cfg["weather_capability_id"] = cp.ID
		} else if wid != "" {
			cs.replace(CodeExtraOptions, "weather: "+wid)
		}
	}
	return []wOut{t.widget("calendar_agenda", cfg)}
}

func (t *translator) printer(cs *cardState) []wOut {
	dev, ok := t.r.Printer()
	if !ok {
		cs.fail(CodeNoPrinter, "")
		return nil
	}
	w := t.widget("printer", nil)
	w.w.DeviceID = dev
	cs.replace(CodeBestEffort, "printer")
	return []wOut{w}
}

func (t *translator) historyGraph(cs *cardState, m map[string]any) []wOut {
	refs := entRefs(m["entities"])
	var out []wOut
	for _, ref := range refs {
		cp, ok := t.resolve(cs, ref.id)
		if !ok {
			continue
		}
		if len(out) > 0 {
			cs.replace(CodeSplit, ref.id)
			break
		}
		rng := "24h"
		if n, ok := num(m["hours_to_show"]); ok {
			switch {
			case n <= 1:
				rng = "1h"
			case n > 24:
				rng = "7d"
			}
		}
		out = append(out, t.capWidget("graph", cp, map[string]any{"name": ref.name, "range": rng}))
	}
	if len(out) == 0 && len(cs.notes) == 0 {
		cs.fail(CodeNoEntity, "")
	}
	return out
}
