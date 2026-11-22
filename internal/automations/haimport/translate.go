// Package haimport translates the configuration of a Home Assistant
// automation (as returned by config/automation/config) into a platform
// rule (Spec TP4 §8).
//
// The configuration is untrusted input: its size and nesting are bounded,
// templates are recognized but never evaluated or executed, and nothing of
// it becomes a script action (scripts are administrator code). What cannot
// be translated into something the platform's validation accepts is left out
// and reported as a Gap with the path of the node; nothing is guessed.
package haimport

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"smarthome/internal/automations"
)

// Cap is the platform capability behind an HA entity.
type Cap struct {
	ID               string
	Type             string // devices.CapType, e.g. "light", "event"
	SecurityRelevant bool
	RequirePIN       bool
}

// Resolver maps a HA entity ID to the platform capability whose external ID
// (reported by the HA bridge) it is.
type Resolver interface {
	Resolve(entityID string) (Cap, bool)
}

// ResolverFunc is a Resolver as a function.
type ResolverFunc func(entityID string) (Cap, bool)

// Resolve implements Resolver.
func (f ResolverFunc) Resolve(entityID string) (Cap, bool) { return f(entityID) }

// Gap is something of the HA automation that was not translated (Severity
// "gap") or that the administrator should know (Severity "note"). Path is
// the node in the HA configuration ("actions[2].then[0]"), Code says what
// (see the Code constants), Detail carries the value concerned.
type Gap struct {
	Path     string `json:"path"`
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Detail   string `json:"detail,omitempty"`
}

// Translation states.
const (
	StatusTranslatable   = "translatable"   // everything translated (notes allowed)
	StatusPartial        = "partial"        // a valid rule, with parts left out
	StatusUntranslatable = "untranslatable" // no valid rule can be made
)

// Status classifies a translation: untranslatable without a definition,
// partial with a gap, translatable otherwise.
func Status(a automations.Automation, gaps []Gap) string {
	if len(a.Definition) == 0 {
		return StatusUntranslatable
	}
	for _, g := range gaps {
		if g.Severity == SeverityGap {
			return StatusPartial
		}
	}
	return StatusTranslatable
}

type translator struct {
	res    Resolver
	alias  string
	gaps   []Gap
	nodes  int // emitted nodes, against automations.MaxNodes
	visits int // visited HA nodes, against maxVisits
}

func (t *translator) gap(path, code, detail string) {
	t.gaps = append(t.gaps, Gap{Path: path, Code: code, Severity: SeverityGap, Detail: clip(detail, 200)})
}

func (t *translator) note(path, code, detail string) {
	t.gaps = append(t.gaps, Gap{Path: path, Code: code, Severity: SeverityNote, Detail: clip(detail, 200)})
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// visit counts a HA node; false once the budget is spent.
func (t *translator) visit(path string) bool {
	t.visits++
	if t.visits == maxVisits+1 {
		t.gap(path, CodeTooMany, "too many nodes in the configuration")
	}
	return t.visits <= maxVisits
}

// emit counts a platform node; false (with a gap) above the platform's limit.
func (t *translator) emit(path string) bool {
	if t.nodes >= automations.MaxNodes {
		if t.nodes == automations.MaxNodes {
			t.nodes++
			t.gap(path, CodeTooMany, fmt.Sprintf("more than %d nodes", automations.MaxNodes))
		}
		return false
	}
	t.nodes++
	return true
}

// Translate translates the configuration of a HA automation into an event
// rule: disabled, origin ha_import, run mode from the HA mode. Owner and
// OriginRef are the caller's. If no valid rule can be made (no usable
// trigger or action, bad configuration) the Definition is empty and the
// gaps say why. The result is not validated against the platform's
// references beyond what the resolver knows; callers validate it (Draft).
func Translate(cfg json.RawMessage, r Resolver) (automations.Automation, []Gap) {
	t := &translator{res: r}
	empty := automations.Automation{Origin: automations.OriginHAImport, Kind: automations.KindEvent}
	if len(cfg) > MaxConfigBytes {
		t.gap("", CodeTooLarge, strconv.Itoa(len(cfg))+" bytes")
		return empty, t.gaps
	}
	if depth(cfg) > MaxConfigDepth {
		t.gap("", CodeTooDeep, "nesting deeper than "+strconv.Itoa(MaxConfigDepth))
		return empty, t.gaps
	}
	var root map[string]any
	if err := json.Unmarshal(cfg, &root); err != nil || root == nil {
		t.gap("", CodeInvalidConfig, "not a JSON object")
		return empty, t.gaps
	}
	if _, ok := root["use_blueprint"]; ok {
		t.gap("use_blueprint", CodeInvalidConfig, "blueprint automations are not supported")
		return empty, t.gaps
	}
	id, _ := root["id"].(string)
	t.alias, _ = root["alias"].(string)
	t.alias = strings.TrimSpace(t.alias)
	name := t.alias
	if name == "" {
		name = "HA " + id
	}
	a := empty
	a.Name = clip(strings.TrimSpace(name), 100)
	if d, ok := root["description"].(string); ok {
		a.Description = clip(d, 2000)
	}
	a.RunMode, a.QueueLimit = runMode(t, root)
	a.Override = automations.DefaultOverride()
	for _, k := range []string{"variables", "trigger_variables"} {
		if m, ok := root[k].(map[string]any); ok && len(m) > 0 {
			t.note(k, CodeTemplate, "variables are not translated")
		}
	}

	trigKey, trigs := section(root, "triggers", "trigger")
	condKey, conds := section(root, "conditions", "condition")
	actKey, acts := section(root, "actions", "action")

	var def automations.EventDefinition
	def.Version = automations.DefinitionVersion
	def.Triggers = t.triggers(trigs, trigKey, 1)
	def.Conditions = t.conditions(conds, condKey, 1)
	def.Actions = t.actions(acts, actKey, 1)
	if def.Conditions == nil {
		def.Conditions = []automations.Node{}
	}
	switch {
	case len(def.Triggers) == 0:
		t.gap(trigKey, CodeNoTrigger, "no trigger could be translated")
		return a, t.gaps
	case len(def.Actions) == 0:
		t.gap(actKey, CodeNoActions, "no action could be translated")
		return a, t.gaps
	}
	raw, err := json.Marshal(def)
	if err != nil {
		t.gap("", CodeInvalidConfig, "internal: "+err.Error())
		return a, t.gaps
	}
	a.Definition = raw
	return a, t.gaps
}

// HasNoActions reports whether the configuration has an empty action list
// (an automation only toggled by others, e.g. as a presence flag), the
// signature of a platform mode. It returns false for configurations it
// cannot read.
func HasNoActions(cfg json.RawMessage) bool {
	var root map[string]any
	if len(cfg) > MaxConfigBytes || json.Unmarshal(cfg, &root) != nil || root == nil {
		return false
	}
	_, acts := section(root, "actions", "action")
	return len(acts) == 0
}

// depth returns the nesting depth of a JSON document by scanning it (no
// recursion, strings skipped).
func depth(raw []byte) int {
	d, max := 0, 0
	inStr, esc := false, false
	for _, c := range raw {
		switch {
		case esc:
			esc = false
		case inStr:
			if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '{' || c == '[':
			if d++; d > max {
				max = d
			}
		case c == '}' || c == ']':
			d--
		}
	}
	return max
}

// section returns the list under the first of the keys (HA renamed trigger,
// condition and action to their plurals in 2024.10; both are read). A single
// object counts as a list of one.
func section(root map[string]any, keys ...string) (string, []any) {
	for _, k := range keys {
		if v, ok := root[k]; ok {
			return k, asList(v)
		}
	}
	return keys[0], nil
}

func asList(v any) []any {
	switch x := v.(type) {
	case nil:
		return nil
	case []any:
		return x
	}
	return []any{v}
}

func runMode(t *translator, root map[string]any) (string, int) {
	limit := automations.DefaultQueueLimit
	if f, ok := root["max"].(float64); ok && f >= 1 {
		limit = int(math.Min(f, automations.MaxQueueLimit))
	}
	switch m, _ := root["mode"].(string); m {
	case "", "single":
		return automations.RunSingle, limit
	case "restart":
		return automations.RunRestart, limit
	case "queued":
		return automations.RunQueued, limit
	case "parallel":
		return automations.RunParallel, limit
	default:
		t.gap("mode", CodeBadValue, m)
		return automations.RunSingle, limit
	}
}

// ---- values ----------------------------------------------------------------

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// enabled reports whether a node is not switched off (enabled: false).
func enabled(m map[string]any) bool {
	b, ok := m["enabled"].(bool)
	return !ok || b
}

// entities returns the entity IDs of an entity_id value (a string, a
// comma separated string or a list). ok is false for templates and other
// shapes.
func entities(v any) (ids []string, ok bool) {
	switch x := v.(type) {
	case string:
		for _, p := range strings.Split(x, ",") {
			if p = strings.TrimSpace(p); p != "" {
				ids = append(ids, p)
			}
		}
	case []any:
		for _, e := range x {
			s, isStr := e.(string)
			if !isStr {
				return nil, false
			}
			if s = strings.TrimSpace(s); s != "" {
				ids = append(ids, s)
			}
		}
	default:
		return nil, false
	}
	for _, id := range ids {
		if isTemplate(id) || !strings.Contains(id, ".") || id == "all" || id == "none" {
			return nil, false
		}
	}
	return ids, len(ids) > 0
}

// durationSeconds reads a HA duration: seconds (number), "HH:MM", "HH:MM:SS",
// a signed variant of these (offsets) or a dict of days/hours/minutes/
// seconds/milliseconds. tmpl is true for templates.
func durationSeconds(v any) (secs float64, ok, tmpl bool) {
	switch x := v.(type) {
	case float64:
		return x, true, false
	case string:
		s := strings.TrimSpace(x)
		if isTemplate(s) {
			return 0, false, true
		}
		sign := 1.0
		if strings.HasPrefix(s, "-") {
			sign, s = -1, s[1:]
		} else if strings.HasPrefix(s, "+") {
			s = s[1:]
		}
		parts := strings.Split(s, ":")
		if len(parts) == 1 {
			f, err := strconv.ParseFloat(s, 64)
			return sign * f, err == nil, false
		}
		if len(parts) > 3 {
			return 0, false, false
		}
		var total float64
		mul := []float64{3600, 60, 1}
		for i, p := range parts {
			f, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if err != nil || f < 0 {
				return 0, false, false
			}
			total += f * mul[i]
		}
		return sign * total, true, false
	case map[string]any:
		units := map[string]float64{"days": 86400, "hours": 3600, "minutes": 60, "seconds": 1, "milliseconds": 0.001}
		var total float64
		for k, e := range x {
			u, known := units[k]
			if !known {
				return 0, false, false
			}
			if s, isStr := e.(string); isStr && isTemplate(s) {
				return 0, false, true
			}
			f, isNum := toFloat(e)
			if !isNum {
				return 0, false, false
			}
			total += f * u
		}
		return total, true, false
	}
	return 0, false, false
}

// seconds reads a non-negative duration up to the platform's maximum;
// problems are reported at path.
func (t *translator) seconds(v any, path, what string) (int, bool) {
	s, ok, tmpl := durationSeconds(v)
	switch {
	case tmpl:
		t.gap(path, CodeTemplate, what)
	case !ok || s < 0 || s > maxSeconds || math.IsNaN(s):
		t.gap(path, CodeBadValue, what)
	default:
		return int(math.Round(s)), true
	}
	return 0, false
}

// clock reads "HH:MM[:SS]" as the platform's "HH:MM"; withSecs says whether
// seconds were dropped.
func clock(v any) (hhmm string, droppedSeconds, ok bool) {
	s, isStr := v.(string)
	if !isStr {
		return "", false, false
	}
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return "", false, false
	}
	h, errH := strconv.Atoi(parts[0])
	m, errM := strconv.Atoi(parts[1])
	if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return "", false, false
	}
	if len(parts) == 3 {
		sec, err := strconv.ParseFloat(parts[2], 64)
		if err != nil || sec < 0 || sec >= 60 {
			return "", false, false
		}
		droppedSeconds = sec != 0
	}
	return fmt.Sprintf("%02d:%02d", h, m), droppedSeconds, true
}

// resolve looks the entity up; an unknown one is reported at path.
func (t *translator) resolve(entityID, path string) (Cap, bool) {
	c, ok := t.res.Resolve(entityID)
	if !ok {
		t.gap(path, CodeUnknownEntity, entityID)
	}
	return c, ok
}

// stateValue accepts the values the platform compares: strings, booleans and
// numbers; templates and structures are refused.
func stateValue(v any) (any, string) {
	switch x := v.(type) {
	case string:
		if isTemplate(x) {
			return nil, CodeTemplate
		}
		return x, ""
	case bool, float64:
		return x, ""
	}
	return nil, CodeBadValue
}

// ---- triggers --------------------------------------------------------------

func (t *translator) triggers(list []any, key string, depth int) []automations.Node {
	var out []automations.Node
	for i, raw := range list {
		path := fmt.Sprintf("%s[%d]", key, i)
		if !t.visit(path) {
			break
		}
		m := asMap(raw)
		if m == nil {
			t.gap(path, CodeUnsupportedTrig, "not an object")
			continue
		}
		if !enabled(m) {
			t.note(path, CodeDisabledNode, "trigger is disabled in HA")
			continue
		}
		out = append(out, t.trigger(m, path, depth)...)
	}
	return out
}

func (t *translator) trigger(m map[string]any, path string, depth int) []automations.Node {
	typ := str(m, "trigger")
	if typ == "" {
		typ = str(m, "platform")
	}
	switch typ {
	case "state":
		return t.stateTrigger(m, path)
	case "numeric_state":
		return t.numericTrigger(m, path)
	case "time":
		return t.timeTrigger(m, path)
	case "time_pattern":
		return t.patternTrigger(m, path)
	case "sun":
		return t.sunTrigger(m, path)
	case "device":
		return t.deviceTrigger(m, path)
	case "homeassistant":
		if str(m, "event") == "start" {
			t.note(path, CodeHAStart, "")
		} else {
			t.gap(path, CodeUnsupportedTrig, "homeassistant "+str(m, "event"))
		}
		return nil
	default:
		t.gap(path, CodeUnsupportedTrig, typ)
		return nil
	}
}

// one counts a node and returns it as a one-element list.
func (t *translator) one(path string, n automations.Node) []automations.Node {
	if !t.emit(path) {
		return nil
	}
	return []automations.Node{n}
}

func (t *translator) stateTrigger(m map[string]any, path string) []automations.Node {
	ids, ok := entities(m["entity_id"])
	if !ok {
		t.gap(path+".entity_id", CodeBadValue, fmt.Sprint(m["entity_id"]))
		return nil
	}
	for _, k := range []string{"not_to", "not_from", "match_all_attributes"} {
		if _, has := m[k]; has {
			t.gap(path+"."+k, CodeUnsupportedOption, k)
			return nil
		}
	}
	attr := str(m, "attribute")
	to, from := m["to"], m["from"]
	if _, isList := to.([]any); isList {
		t.gap(path+".to", CodeUnsupportedOption, "list of states")
		return nil
	}
	if _, isList := from.([]any); isList {
		t.gap(path+".from", CodeUnsupportedOption, "list of states")
		return nil
	}
	var forSecs int
	if f, has := m["for"]; has {
		s, ok := t.seconds(f, path+".for", "for")
		if !ok {
			return nil
		}
		forSecs = s
	}
	var toV, fromV any
	if to != nil {
		v, code := stateValue(to)
		if code != "" {
			t.gap(path+".to", code, fmt.Sprint(to))
			return nil
		}
		toV = v
	}
	if from != nil {
		v, code := stateValue(from)
		if code != "" {
			t.gap(path+".from", code, fmt.Sprint(from))
			return nil
		}
		fromV = v
	}
	if attr == "" {
		if s, _ := fromV.(string); s == "unavailable" || s == "unknown" {
			t.gap(path+".from", CodeUnsupportedOption, s+": state triggers never fire from "+s)
			return nil
		}
		if s, _ := toV.(string); s == "unknown" {
			t.gap(path+".to", CodeUnsupportedOption, s)
			return nil
		}
	}
	if attr != "" && toV == nil {
		t.gap(path+".attribute", CodeUnsupportedOption, "attribute without to")
		return nil
	}
	var out []automations.Node
	for _, id := range ids {
		c, ok := t.resolve(id, path+".entity_id")
		if !ok {
			continue
		}
		switch {
		case c.Type == "event" && attr == "event_type":
			s, isStr := toV.(string)
			if !isStr {
				t.gap(path+".to", CodeBadValue, "event type")
				continue
			}
			t.note(path, CodeEventName, id)
			out = append(out, t.one(path, automations.Node{Type: "event", CapabilityID: c.ID, Events: []string{s}})...)
		case c.Type == "event":
			t.gap(path, CodeUnsupportedOption, id+": state of an event entity")
		case attr == "" && toV == "unavailable":
			if forSecs > 0 || fromV != nil {
				t.gap(path, CodeUnsupportedOption, "unavailable with for/from")
				continue
			}
			out = append(out, t.one(path, automations.Node{Type: "availability", CapabilityID: c.ID, To: "unavailable"})...)
		default:
			out = append(out, t.one(path, automations.Node{Type: "state", CapabilityID: c.ID, Key: attr,
				From: fromV, To: toV, ForSeconds: forSecs})...)
		}
	}
	return out
}

// bound reads a numeric above/below: a number or a numeric string; entity
// references and templates are refused.
func (t *translator) bound(m map[string]any, key, path string) (float64, bool, bool) {
	v, has := m[key]
	if !has {
		return 0, false, true
	}
	if s, ok := v.(string); ok && isTemplate(s) {
		t.gap(path+"."+key, CodeTemplate, key)
		return 0, true, false
	}
	f, ok := toFloat(v)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		t.gap(path+"."+key, CodeBadValue, fmt.Sprint(v))
		return 0, true, false
	}
	return f, true, true
}

func (t *translator) numericTrigger(m map[string]any, path string) []automations.Node {
	if _, has := m["value_template"]; has {
		t.gap(path+".value_template", CodeTemplate, "value_template")
		return nil
	}
	ids, ok := entities(m["entity_id"])
	if !ok {
		t.gap(path+".entity_id", CodeBadValue, fmt.Sprint(m["entity_id"]))
		return nil
	}
	above, hasAbove, ok1 := t.bound(m, "above", path)
	below, hasBelow, ok2 := t.bound(m, "below", path)
	if !ok1 || !ok2 {
		return nil
	}
	if hasAbove == hasBelow {
		t.gap(path, CodeUnsupportedOption, "above and below together, or neither")
		return nil
	}
	op, val := "gt", above
	if hasBelow {
		op, val = "lt", below
	}
	var forSecs int
	if f, has := m["for"]; has {
		s, ok := t.seconds(f, path+".for", "for")
		if !ok {
			return nil
		}
		forSecs = s
	}
	var out []automations.Node
	for _, id := range ids {
		if c, ok := t.resolve(id, path+".entity_id"); ok {
			out = append(out, t.one(path, automations.Node{Type: "state", CapabilityID: c.ID, Key: str(m, "attribute"),
				Op: op, Value: val, ForSeconds: forSecs})...)
		}
	}
	return out
}

func (t *translator) timeTrigger(m map[string]any, path string) []automations.Node {
	var out []automations.Node
	for i, at := range asList(m["at"]) {
		p := fmt.Sprintf("%s.at[%d]", path, i)
		if _, isMap := at.(map[string]any); isMap {
			t.gap(p, CodeUnsupportedOption, "time from an entity")
			continue
		}
		hhmm, dropped, ok := clock(at)
		if !ok {
			t.gap(p, CodeUnsupportedOption, fmt.Sprint(at))
			continue
		}
		if dropped {
			t.note(p, CodeApproximation, "seconds dropped")
		}
		out = append(out, t.one(path, automations.Node{Type: "time", At: hhmm})...)
	}
	if len(out) == 0 && m["at"] == nil {
		t.gap(path, CodeUnsupportedOption, "time trigger without at")
	}
	return out
}

func (t *translator) patternTrigger(m map[string]any, path string) []automations.Node {
	mins, _ := m["minutes"].(string)
	for _, k := range []string{"hours", "seconds"} {
		if v, has := m[k]; has {
			if s, _ := v.(string); s != "*" && s != "0" && v != float64(0) {
				t.gap(path+"."+k, CodeUnsupportedOption, k)
				return nil
			}
		}
	}
	n, err := strconv.Atoi(strings.TrimPrefix(mins, "/"))
	if !strings.HasPrefix(mins, "/") || err != nil || n < 1 || n > maxSeconds/60 {
		t.gap(path+".minutes", CodeUnsupportedOption, mins)
		return nil
	}
	t.note(path, CodeApproximation, "interval counts from the start, not from the full hour")
	return t.one(path, automations.Node{Type: "interval", Minutes: n})
}

// offsetMinutes reads a sun offset as whole minutes (rounded, noted).
func (t *translator) offsetMinutes(m map[string]any, key, path string) (int, bool) {
	v, has := m[key]
	if !has {
		return 0, true
	}
	s, ok, tmpl := durationSeconds(v)
	switch {
	case tmpl:
		t.gap(path+"."+key, CodeTemplate, key)
		return 0, false
	case !ok || math.Abs(s) > 720*60:
		t.gap(path+"."+key, CodeBadValue, fmt.Sprint(v))
		return 0, false
	}
	mins := int(math.Round(s / 60))
	if math.Mod(s, 60) != 0 {
		t.note(path+"."+key, CodeApproximation, "offset rounded to whole minutes")
	}
	return mins, true
}

func (t *translator) sunTrigger(m map[string]any, path string) []automations.Node {
	ev := str(m, "event")
	if ev != "sunrise" && ev != "sunset" {
		t.gap(path+".event", CodeBadValue, ev)
		return nil
	}
	off, ok := t.offsetMinutes(m, "offset", path)
	if !ok {
		return nil
	}
	return t.one(path, automations.Node{Type: "sun", Event: ev, OffsetMinutes: off})
}

// deviceTrigger: a device trigger names HA's device registry; only one that
// carries a resolvable entity can be translated (an event entity's event,
// or turned_on/turned_off).
func (t *translator) deviceTrigger(m map[string]any, path string) []automations.Node {
	typ, sub := str(m, "type"), str(m, "subtype")
	id := str(m, "entity_id")
	if id == "" || !strings.Contains(id, ".") {
		t.gap(path, CodeUnsupportedTrig, "device trigger "+typ+" (HA device "+"without entity)")
		return nil
	}
	c, ok := t.resolve(id, path+".entity_id")
	if !ok {
		return nil
	}
	switch {
	case typ == "turned_on" || typ == "turned_off":
		to := "on"
		if typ == "turned_off" {
			to = "off"
		}
		var forSecs int
		if f, has := m["for"]; has {
			s, ok := t.seconds(f, path+".for", "for")
			if !ok {
				return nil
			}
			forSecs = s
		}
		return t.one(path, automations.Node{Type: "state", CapabilityID: c.ID, To: to, ForSeconds: forSecs})
	case c.Type == "event":
		name := sub
		if name == "" {
			name = typ
		}
		if name == "" || isTemplate(name) {
			t.gap(path, CodeUnsupportedTrig, "device trigger without type")
			return nil
		}
		t.note(path, CodeEventName, name)
		return t.one(path, automations.Node{Type: "event", CapabilityID: c.ID, Events: []string{name}})
	}
	t.gap(path, CodeUnsupportedTrig, "device trigger "+typ)
	return nil
}

// ---- conditions ------------------------------------------------------------

// conditions translates a list of conditions that must all hold; one that
// cannot be translated is left out (and reported).
func (t *translator) conditions(list []any, key string, depth int) []automations.Node {
	var out []automations.Node
	for i, raw := range list {
		path := fmt.Sprintf("%s[%d]", key, i)
		if n := t.condition(raw, path, depth); n != nil {
			out = append(out, *n)
		}
	}
	return out
}

// allConditions translates a condition list and reports whether every
// condition was translated (needed where leaving one out would change the
// meaning, e.g. under "not" or as a guard of actions).
func (t *translator) allConditions(v any, path string, depth int) ([]automations.Node, bool) {
	list := asList(v)
	if len(list) == 0 {
		return nil, false
	}
	nodes := t.conditions(list, path, depth)
	return nodes, len(nodes) == len(list) && len(nodes) > 0
}

// group combines nodes as and/or; one node stands for itself.
func (t *translator) group(typ, path string, items []automations.Node) *automations.Node {
	switch len(items) {
	case 0:
		return nil
	case 1:
		return &items[0]
	}
	if !t.emit(path) {
		return nil
	}
	return &automations.Node{Type: typ, Items: items}
}

func (t *translator) condition(raw any, path string, depth int) *automations.Node {
	if !t.visit(path) {
		return nil
	}
	if depth > automations.MaxDepth {
		t.gap(path, CodeTooDeep, "")
		return nil
	}
	if s, ok := raw.(string); ok {
		if isTemplate(s) {
			t.gap(path, CodeTemplate, "template condition")
		} else {
			t.gap(path, CodeUnsupportedCond, "shorthand condition")
		}
		return nil
	}
	m := asMap(raw)
	if m == nil {
		t.gap(path, CodeUnsupportedCond, "not an object")
		return nil
	}
	if !enabled(m) {
		t.note(path, CodeDisabledNode, "condition is disabled in HA")
		return nil
	}
	switch typ := str(m, "condition"); typ {
	case "state":
		return t.stateCondition(m, path)
	case "numeric_state":
		return t.numericCondition(m, path)
	case "time":
		return t.timeCondition(m, path)
	case "sun":
		return t.sunCondition(m, path)
	case "and", "or":
		items := t.conditions(asList(m["conditions"]), path+".conditions", depth+1)
		if len(items) == 0 {
			t.gap(path, CodeUnsupportedCond, typ+" without translatable conditions")
			return nil
		}
		return t.group(typ, path, items)
	case "not":
		items, ok := t.allConditions(m["conditions"], path+".conditions", depth+1)
		if !ok {
			t.gap(path, CodeUnsupportedCond, "not with a condition that cannot be translated")
			return nil
		}
		inner := t.group("or", path, items)
		if inner == nil || !t.emit(path) {
			return nil
		}
		return &automations.Node{Type: "not", Items: []automations.Node{*inner}}
	case "template":
		t.gap(path, CodeTemplate, "template condition")
	case "device":
		return t.deviceCondition(m, path)
	default:
		t.gap(path, CodeUnsupportedCond, typ)
	}
	return nil
}

func (t *translator) stateCondition(m map[string]any, path string) *automations.Node {
	ids, ok := entities(m["entity_id"])
	if !ok {
		t.gap(path+".entity_id", CodeBadValue, fmt.Sprint(m["entity_id"]))
		return nil
	}
	if _, has := m["match"]; has {
		t.gap(path+".match", CodeUnsupportedOption, "match")
		return nil
	}
	states := asList(m["state"])
	if len(states) == 0 {
		t.gap(path+".state", CodeBadValue, "missing")
		return nil
	}
	var vals []any
	for _, s := range states {
		v, code := stateValue(s)
		if code != "" {
			t.gap(path+".state", code, fmt.Sprint(s))
			return nil
		}
		if x, _ := v.(string); x == "unavailable" || x == "unknown" {
			t.gap(path+".state", CodeUnsupportedOption, x)
			return nil
		}
		vals = append(vals, v)
	}
	var forSecs int
	if f, has := m["for"]; has {
		s, ok := t.seconds(f, path+".for", "for")
		if !ok {
			return nil
		}
		forSecs = s
	}
	attr := str(m, "attribute")
	var per []automations.Node
	for _, id := range ids {
		c, ok := t.resolve(id, path+".entity_id")
		if !ok {
			continue
		}
		var alts []automations.Node
		for _, v := range vals {
			if t.emit(path) {
				alts = append(alts, automations.Node{Type: "state", CapabilityID: c.ID, Key: attr, To: v, ForSeconds: forSecs})
			}
		}
		if n := t.group("or", path, alts); n != nil {
			per = append(per, *n)
		}
	}
	return t.group("and", path, per)
}

func (t *translator) numericCondition(m map[string]any, path string) *automations.Node {
	if _, has := m["value_template"]; has {
		t.gap(path+".value_template", CodeTemplate, "value_template")
		return nil
	}
	ids, ok := entities(m["entity_id"])
	if !ok {
		t.gap(path+".entity_id", CodeBadValue, fmt.Sprint(m["entity_id"]))
		return nil
	}
	above, hasAbove, ok1 := t.bound(m, "above", path)
	below, hasBelow, ok2 := t.bound(m, "below", path)
	if !ok1 || !ok2 {
		return nil
	}
	if !hasAbove && !hasBelow {
		t.gap(path, CodeUnsupportedOption, "numeric_state without above or below")
		return nil
	}
	var per []automations.Node
	for _, id := range ids {
		c, ok := t.resolve(id, path+".entity_id")
		if !ok {
			continue
		}
		var parts []automations.Node
		if hasAbove && t.emit(path) {
			parts = append(parts, automations.Node{Type: "state", CapabilityID: c.ID, Key: str(m, "attribute"), Op: "gt", Value: above})
		}
		if hasBelow && t.emit(path) {
			parts = append(parts, automations.Node{Type: "state", CapabilityID: c.ID, Key: str(m, "attribute"), Op: "lt", Value: below})
		}
		if n := t.group("and", path, parts); n != nil {
			per = append(per, *n)
		}
	}
	return t.group("and", path, per)
}

func (t *translator) timeCondition(m map[string]any, path string) *automations.Node {
	var parts []automations.Node
	after, hasAfter := m["after"]
	before, hasBefore := m["before"]
	if hasAfter || hasBefore {
		from, to := "00:00", "23:59"
		okTime := true
		read := func(key string, v any, dst *string) {
			hhmm, dropped, ok := clock(v)
			if !ok {
				t.gap(path+"."+key, CodeUnsupportedOption, fmt.Sprint(v))
				okTime = false
				return
			}
			if dropped {
				t.note(path+"."+key, CodeApproximation, "seconds dropped")
			}
			*dst = hhmm
		}
		if hasAfter {
			read("after", after, &from)
		}
		if hasBefore {
			read("before", before, &to)
		}
		if okTime {
			if hasAfter != hasBefore {
				t.note(path, CodeApproximation, "open end of the time window set to midnight")
			}
			if t.emit(path) {
				parts = append(parts, automations.Node{Type: "time_window", From: from, To: to})
			}
		}
	}
	if w, has := m["weekday"]; has {
		var days []string
		for _, d := range asList(w) {
			s, _ := d.(string)
			if !weekdayNames[s] {
				t.gap(path+".weekday", CodeBadValue, fmt.Sprint(d))
				days = nil
				break
			}
			days = append(days, s)
		}
		if len(days) > 0 && t.emit(path) {
			parts = append(parts, automations.Node{Type: "weekday", Weekdays: days})
		}
	}
	if len(parts) == 0 {
		t.gap(path, CodeUnsupportedCond, "time condition")
		return nil
	}
	return t.group("and", path, parts)
}

func (t *translator) sunCondition(m map[string]any, path string) *automations.Node {
	var parts []automations.Node
	for _, side := range []string{"after", "before"} {
		ev, has := m[side]
		if !has {
			continue
		}
		s, _ := ev.(string)
		if s != "sunrise" && s != "sunset" {
			t.gap(path+"."+side, CodeBadValue, fmt.Sprint(ev))
			return nil
		}
		off, ok := t.offsetMinutes(m, side+"_offset", path)
		if !ok {
			return nil
		}
		if t.emit(path) {
			parts = append(parts, automations.Node{Type: "sun", Event: s, When: side, OffsetMinutes: off})
		}
	}
	if len(parts) == 0 {
		t.gap(path, CodeUnsupportedCond, "sun condition without after or before")
		return nil
	}
	return t.group("and", path, parts)
}

func (t *translator) deviceCondition(m map[string]any, path string) *automations.Node {
	id := str(m, "entity_id")
	typ := str(m, "type")
	if (typ != "is_on" && typ != "is_off") || !strings.Contains(id, ".") {
		t.gap(path, CodeUnsupportedCond, "device condition "+typ)
		return nil
	}
	c, ok := t.resolve(id, path+".entity_id")
	if !ok || !t.emit(path) {
		return nil
	}
	to := "on"
	if typ == "is_off" {
		to = "off"
	}
	return &automations.Node{Type: "state", CapabilityID: c.ID, To: to}
}

// ---- actions ---------------------------------------------------------------

func (t *translator) actions(list []any, key string, depth int) []automations.Node {
	var out []automations.Node
	for i, raw := range list {
		out = append(out, t.action(raw, fmt.Sprintf("%s[%d]", key, i), depth)...)
	}
	return out
}

// has reports which of the keys is present in m.
func has(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return k
		}
	}
	return ""
}

func (t *translator) action(raw any, path string, depth int) []automations.Node {
	if !t.visit(path) {
		return nil
	}
	if depth > automations.MaxDepth {
		t.gap(path, CodeTooDeep, "")
		return nil
	}
	m := asMap(raw)
	if m == nil {
		t.gap(path, CodeUnsupportedAction, "not an object")
		return nil
	}
	if !enabled(m) {
		t.note(path, CodeDisabledNode, "action is disabled in HA")
		return nil
	}
	switch has(m, "action", "service", "delay", "wait_for_trigger", "wait_template", "choose", "if", "condition",
		"stop", "sequence", "scene", "repeat", "parallel", "event", "variables") {
	case "action", "service":
		svc := str(m, "action")
		if svc == "" {
			svc = str(m, "service")
		}
		return t.serviceCall(m, svc, path, depth)
	case "scene":
		return t.serviceCall(map[string]any{"target": map[string]any{"entity_id": m["scene"]}}, "scene.turn_on", path, depth)
	case "delay":
		s, ok := t.seconds(m["delay"], path+".delay", "delay")
		if !ok || s == 0 {
			return nil
		}
		return t.one(path, automations.Node{Type: "delay", Seconds: s})
	case "wait_for_trigger":
		return t.waitForTrigger(m, path, depth)
	case "wait_template":
		t.gap(path, CodeTemplate, "wait_template")
		return nil
	case "choose":
		return t.choose(m, path, depth)
	case "if":
		return t.ifAction(m, path, depth)
	case "condition":
		return t.conditionStep(m, path, depth)
	case "stop":
		return t.one(path, automations.Node{Type: "stop"})
	case "sequence":
		return t.actions(asList(m["sequence"]), path+".sequence", depth)
	case "":
		t.gap(path, CodeUnsupportedAction, "unknown action")
	default:
		t.gap(path, CodeUnsupportedAction, has(m, "repeat", "parallel", "event", "variables"))
	}
	return nil
}

// targetEntities collects the entity IDs a service call targets (target,
// entity_id, data.entity_id); area, device and label targets are reported.
func (t *translator) targetEntities(m map[string]any, data map[string]any, path string) []string {
	var ids []string
	add := func(v any, p string) {
		if v == nil {
			return
		}
		list, ok := entities(v)
		if !ok {
			t.gap(p, CodeBadValue, fmt.Sprint(v))
			return
		}
		ids = append(ids, list...)
	}
	target := asMap(m["target"])
	add(target["entity_id"], path+".target.entity_id")
	add(m["entity_id"], path+".entity_id")
	add(data["entity_id"], path+".data.entity_id")
	for _, k := range []string{"area_id", "device_id", "label_id", "floor_id"} {
		if target[k] != nil || m[k] != nil || data[k] != nil {
			t.gap(path+".target."+k, CodeTargetScope, k)
		}
	}
	seen := map[string]bool{}
	var uniq []string
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	return uniq
}

func (t *translator) serviceCall(m map[string]any, svc, path string, depth int) []automations.Node {
	domain, service, ok := strings.Cut(svc, ".")
	if !ok || domain == "" || service == "" || isTemplate(svc) {
		t.gap(path, CodeUnsupportedSvc, svc)
		return nil
	}
	data := asMap(m["data"])
	if data == nil {
		data = asMap(m["service_data"])
	}
	if domain == "notify" || (domain == "persistent_notification" && service == "create") {
		return t.notify(svc, data, path)
	}
	var ids []string
	if domain == "script" && service != "turn_on" && service != "turn_off" && service != "toggle" && service != "reload" {
		// script.<name> runs the script <name>.
		ids, service = []string{"script." + service}, "turn_on"
	} else {
		ids = t.targetEntities(m, data, path)
	}
	if len(ids) == 0 {
		t.gap(path, CodeUnsupportedSvc, svc+": no entity target")
		return nil
	}
	var out []automations.Node
	for _, id := range ids {
		d, s := domain, service
		entDomain, _, _ := strings.Cut(id, ".")
		if d == "homeassistant" {
			d = entDomain
		}
		handler, known := services[d][s]
		if !known || entDomain != d {
			t.gap(path, CodeUnsupportedSvc, svc+" on "+id)
			continue
		}
		cmds, used, err := t.runHandler(handler, data)
		if err != nil {
			if _, isTmpl := err.(errTemplate); isTmpl {
				t.gap(path, CodeTemplate, err.Error())
			} else {
				t.gap(path, CodeBadValue, err.Error())
			}
			continue
		}
		c, ok := t.resolve(id, path)
		if !ok {
			continue
		}
		if securityDomains[entDomain] || c.SecurityRelevant {
			t.gap(path, CodeSecurity, id)
			continue
		}
		if c.RequirePIN {
			t.gap(path, CodePIN, id)
			continue
		}
		var ignored []string
		for k := range data {
			if k != "entity_id" && !used[k] {
				ignored = append(ignored, k)
			}
		}
		sort.Strings(ignored)
		for _, k := range ignored {
			if harmlessData[k] {
				t.note(path+".data."+k, CodeIgnoredData, k)
			} else {
				t.gap(path+".data."+k, CodeIgnoredData, k)
			}
		}
		for _, cmd := range cmds {
			n := automations.Node{Type: "command", CapabilityID: c.ID, Name: cmd.name}
			if len(cmd.args) > 0 {
				n.Args, _ = json.Marshal(cmd.args)
			}
			out = append(out, t.one(path, n)...)
		}
	}
	return out
}

func (t *translator) runHandler(h serviceHandler, data map[string]any) ([]serviceCmd, map[string]bool, error) {
	used := map[string]bool{}
	cmds, err := h(data, used)
	return cmds, used, err
}

// notify: a HA notification service becomes a notification to the
// administrators; the HA target (a phone, a group) has no equivalent.
func (t *translator) notify(svc string, data map[string]any, path string) []automations.Node {
	t.note(path, CodeNotifyTarget, svc)
	title, body := t.text(data, "title", path), t.text(data, "message", path)
	if title == "" {
		title = t.alias
	}
	if title == "" {
		title = "Home Assistant"
	}
	if body == "" {
		body = title
	}
	return t.one(path, automations.Node{Type: "notify", Level: "info", Title: clip(title, maxTitleRunes), Body: clip(body, maxTextRunes),
		Recipients: &automations.NotifyRecipients{Admins: true}})
}

// text reads a plain text of the service data; a template is reported and
// yields "".
func (t *translator) text(data map[string]any, key, path string) string {
	v, ok := data[key]
	if !ok {
		return ""
	}
	s, isStr := v.(string)
	switch {
	case !isStr:
		t.gap(path+".data."+key, CodeBadValue, key)
	case isTemplate(s):
		t.gap(path+".data."+key, CodeTemplate, key)
	default:
		return strings.TrimSpace(s)
	}
	return ""
}

func (t *translator) waitForTrigger(m map[string]any, path string, depth int) []automations.Node {
	var timeout int
	if v, has := m["timeout"]; has {
		s, ok := t.seconds(v, path+".timeout", "timeout")
		if !ok {
			return nil
		}
		timeout = s
	}
	trigs := t.triggers(asList(m["wait_for_trigger"]), path+".wait_for_trigger", depth+1)
	switch {
	case len(trigs) == 0:
		return nil
	case len(trigs) > 1:
		t.gap(path, CodeUnsupportedOption, "wait for several triggers")
		return nil
	}
	n := automations.Node{Type: "wait", Until: &trigs[0], TimeoutSeconds: timeout}
	if cont, ok := m["continue_on_timeout"].(bool); ok && !cont {
		no := false
		n.ContinueOnTimeout = &no
	}
	return t.one(path, n)
}

func (t *translator) choose(m map[string]any, path string, depth int) []automations.Node {
	var opts []automations.Option
	for i, raw := range asList(m["choose"]) {
		p := fmt.Sprintf("%s.choose[%d]", path, i)
		om := asMap(raw)
		if om == nil {
			t.gap(p, CodeUnsupportedAction, "not an object")
			continue
		}
		conds, ok := t.allConditions(om["conditions"], p+".conditions", depth+1)
		if !ok {
			t.gap(p, CodeUnsupportedAction, "option without a translatable condition")
			continue
		}
		cond := t.group("and", p, conds)
		acts := t.actions(asList(om["sequence"]), p+".sequence", depth+1)
		if cond == nil || len(acts) == 0 {
			t.gap(p, CodeUnsupportedAction, "option without translatable actions")
			continue
		}
		opts = append(opts, automations.Option{Condition: cond, Actions: acts})
	}
	if len(opts) == 0 {
		t.gap(path, CodeUnsupportedAction, "choose without a translatable option")
		return nil
	}
	n := automations.Node{Type: "choose", Options: opts, Default: t.actions(asList(m["default"]), path+".default", depth+1)}
	return t.one(path, n)
}

func (t *translator) ifAction(m map[string]any, path string, depth int) []automations.Node {
	conds, ok := t.allConditions(m["if"], path+".if", depth+1)
	if !ok {
		t.gap(path, CodeUnsupportedAction, "if without a translatable condition")
		return nil
	}
	cond := t.group("and", path, conds)
	then := t.actions(asList(m["then"]), path+".then", depth+1)
	if cond == nil || len(then) == 0 {
		t.gap(path, CodeUnsupportedAction, "if without translatable actions")
		return nil
	}
	n := automations.Node{Type: "if", Condition: cond, Then: then, Else: t.actions(asList(m["else"]), path+".else", depth+1)}
	return t.one(path, n)
}

// conditionStep: a condition among the actions ends the run if it fails:
// "if not <condition> then stop".
func (t *translator) conditionStep(m map[string]any, path string, depth int) []automations.Node {
	c := t.condition(m, path, depth+2)
	if c == nil || !t.emit(path) || !t.emit(path) || !t.emit(path) {
		return nil
	}
	not := automations.Node{Type: "not", Items: []automations.Node{*c}}
	return []automations.Node{{Type: "if", Condition: &not, Then: []automations.Node{{Type: "stop"}}}}
}
