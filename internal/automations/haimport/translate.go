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
	"unicode"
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

// AutomationResolver is implemented by a Resolver that also knows the rules
// the HA automations (entities automation.*) became: automation.turn_on,
// turn_off, toggle and states of automation entities are translated for the
// ones it resolves (an automation not imported yet cannot be named).
type AutomationResolver interface {
	// ResolveAutomation returns the ID of the platform rule that the HA
	// automation entity was imported as.
	ResolveAutomation(entityID string) (string, bool)
}

// SelfResolver is implemented by a Resolver that knows which HA automation
// entity is being translated: a rule never switches itself, so calls on that
// entity are a gap of their own.
type SelfResolver interface {
	SelfEntity() string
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
	partial := false
	for _, g := range gaps {
		switch g.Severity {
		case SeverityLoosened:
			return StatusUntranslatable
		case SeverityOmit:
			partial = true
		}
	}
	if partial {
		return StatusPartial
	}
	return StatusTranslatable
}

type translator struct {
	res    Resolver
	alias  string
	gaps   []Gap
	nodes  int // emitted nodes, against automations.MaxNodes
	visits int // visited HA nodes, against maxVisits

	// loosened is set once a gap of severity loosened exists: the result
	// would be looser than the HA automation, so no rule is made. It is
	// kept apart from gaps, which are capped.
	loosened bool
	// cut is set when a node was lost that others depend on (a guard, a
	// delay, a wait): the rest of every enclosing sequence is cut, so
	// nothing runs earlier or unguarded.
	cut bool
	// skipped: the action just translated is switched off or empty (a delay
	// of zero), not lost.
	skipped bool
	// gapCapped: the gap list reached maxGaps.
	gapCapped bool

	// Trigger IDs: while the rule's own triggers are translated
	// (registering), the HA id of each is mapped to the platform trigger
	// IDs it became (HA ids need not be unique, platform ones are);
	// condition: trigger reads the map afterwards.
	// referenced are the trigger ids named by condition: trigger anywhere in
	// the configuration; a trigger without id: gets its list index as id in
	// HA ("0", "1", …), which only matters if something names it.
	referenced  map[string]bool
	registering bool
	trigIDs     map[string][]string
	usedIDs     map[string]bool
}

func (t *translator) add(g Gap) {
	g.Detail = clip(g.Detail, 200)
	if g.Severity == SeverityLoosened {
		t.loosened = true
	} else if len(t.gaps) >= maxGaps {
		if !t.gapCapped {
			t.gapCapped = true
			t.gaps = append(t.gaps, Gap{Code: CodeTooManyGaps, Severity: SeverityOmit})
		}
		return
	}
	t.gaps = append(t.gaps, g)
}

// gap reports something left out (the rest of the rule is unchanged).
func (t *translator) gap(path, code, detail string) {
	t.add(Gap{Path: path, Code: code, Severity: SeverityOmit, Detail: detail})
}

// loose reports a node whose loss would make the rule looser.
func (t *translator) loose(path, code, detail string) {
	t.add(Gap{Path: path, Code: code, Severity: SeverityLoosened, Detail: detail})
}

func (t *translator) note(path, code, detail string) {
	t.add(Gap{Path: path, Code: code, Severity: SeverityNote, Detail: detail})
}

// entityIDs reads an entity_id field: at most maxEntities. More are cut off
// (one gap) for triggers and actions; a condition (strict) refuses the whole
// field, as dropping an entity of a condition would loosen it.
func (t *translator) entityIDs(v any, path string, strict bool) ([]string, bool) {
	ids, ok := entities(v)
	if !ok {
		return nil, false
	}
	if len(ids) > maxEntities {
		if strict {
			t.gap(path, CodeTooManyEntities, strconv.Itoa(len(ids)))
			return nil, false
		}
		t.gap(path, CodeTooManyEntities, fmt.Sprintf("%d, only the first %d are taken", len(ids), maxEntities))
		ids = ids[:maxEntities]
	}
	return ids, true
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
	t.referenced = map[string]bool{}
	collectTriggerRefs(root, t.referenced)
	t.registering, t.trigIDs, t.usedIDs = true, map[string][]string{}, map[string]bool{}
	def.Triggers = t.triggers(trigs, trigKey, 1)
	t.registering = false
	def.Conditions, _ = t.conditions(conds, condKey, 1, true)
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
	if t.loosened {
		// An incomplete guard would make the rule looser than in HA.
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
// bad is true for an enabled that is no boolean (a template): such a node
// is treated like one with an unknown key.
func enabled(m map[string]any) (on, bad bool) {
	v, has := m["enabled"]
	if !has {
		return true, false
	}
	b, ok := v.(bool)
	if !ok {
		return false, true
	}
	return b, false
}

// badEnabled reports an enabled that is no boolean.
func (t *translator) badEnabled(m map[string]any, path string) {
	t.gap(path+".enabled", CodeUnsupportedOption, "enabled is not true or false: "+clip(fmt.Sprint(m["enabled"]), 80))
}

// attrKeys maps, per capability type, the HA attributes the bridge reports
// unchanged (same values and scale, maybe renamed) to their reported key
// (MapState of the HA bridge plugin, repo HSP-HA-Import). Others (brightness 0-255 vs 0-100, color
// temperatures, volume) differ and are not translated.
var attrKeys = map[string]map[string]string{
	"climate": {"current_temperature": "current_temperature", "temperature": "target_temperature", "hvac_action": "hvac_action"},
	"cover":   {"current_position": "position"},
	"fan":     {"percentage": "percentage"},
}

// stateKey is the reported key a HA comparison of an entity's state or
// attribute reads: HA's raw state, kept by the bridge as "state", without
// an attribute; the key of a whitelisted attribute; ok false otherwise.
func stateKey(c Cap, attr string) (string, bool) {
	if attr == "" {
		return "state", true
	}
	k, ok := attrKeys[c.Type][attr]
	return k, ok
}

// keyFor is stateKey that reports an attribute it cannot translate.
func (t *translator) keyFor(c Cap, attr, path string) (string, bool) {
	k, ok := stateKey(c, attr)
	if !ok {
		t.gap(path+".attribute", CodeUnsupportedOption, attr+": the bridge reports this attribute differently or not at all")
	}
	return k, ok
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
	h, m, sec, ok := clockParts(v)
	if !ok {
		return "", false, false
	}
	return fmt.Sprintf("%02d:%02d", h, m), sec != 0, true
}

// clockParts reads "HH:MM" or "HH:MM:SS".
func clockParts(v any) (h, m int, sec float64, ok bool) {
	s, isStr := v.(string)
	if !isStr {
		return 0, 0, 0, false
	}
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, false
	}
	h, errH := strconv.Atoi(parts[0])
	m, errM := strconv.Atoi(parts[1])
	if errH != nil || errM != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, 0, false
	}
	if len(parts) == 3 {
		var err error
		sec, err = strconv.ParseFloat(parts[2], 64)
		if err != nil || sec < 0 || sec >= 60 {
			return 0, 0, 0, false
		}
	}
	return h, m, sec, true
}

// isSelf reports whether entityID is the automation being translated.
func (t *translator) isSelf(entityID string) bool {
	sr, ok := t.res.(SelfResolver)
	return ok && sr.SelfEntity() != "" && sr.SelfEntity() == entityID
}

// resolveAutomation looks up the rule an HA automation entity was imported
// as; one that is not (yet) imported is reported like an unknown entity.
func (t *translator) resolveAutomation(entityID, path string) (string, bool) {
	if t.isSelf(entityID) {
		t.gap(path, CodeSelfReference, entityID)
		return "", false
	}
	if ar, ok := t.res.(AutomationResolver); ok {
		if id, found := ar.ResolveAutomation(entityID); found {
			return id, true
		}
	}
	t.gap(path, CodeUnknownEntity, entityID+": import this automation first")
	return "", false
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
		on, bad := enabled(m)
		if bad {
			t.badEnabled(m, path)
			continue // fewer triggers is stricter
		}
		if !on {
			t.note(path, CodeDisabledNode, "trigger is disabled in HA")
			continue
		}
		nodes := t.trigger(m, path, depth)
		if t.registering {
			t.tagTriggers(m, nodes, path, i)
		}
		out = append(out, nodes...)
	}
	return out
}

// collectTriggerRefs adds the ids named by condition: trigger nodes anywhere
// in v to refs.
func collectTriggerRefs(v any, refs map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		if x["condition"] == "trigger" {
			for _, raw := range asList(x["id"]) {
				if id, ok := triggerHAID(map[string]any{"id": raw}); ok {
					refs[id] = true
				}
			}
		}
		for _, e := range x {
			collectTriggerRefs(e, refs)
		}
	case []any:
		for _, e := range x {
			collectTriggerRefs(e, refs)
		}
	}
}

// triggerHAID reads the id of a HA trigger: a text or a number.
func triggerHAID(m map[string]any) (string, bool) {
	switch x := m["id"].(type) {
	case string:
		return x, true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return "", false
}

// validTriggerID mirrors the platform's rule for a trigger id.
func validTriggerID(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && utf8.RuneCountInString(s) <= automations.MaxTriggerIDLen &&
		!strings.ContainsFunc(s, unicode.IsControl)
}

// tagTriggers gives the platform triggers a HA trigger became its id. HA ids
// are shared freely between triggers; platform ids are unique within a rule,
// so later ones get a numeric suffix (the trigger condition accepts all of
// them).
func (t *translator) tagTriggers(m map[string]any, nodes []automations.Node, path string, index int) {
	haID, has := triggerHAID(m)
	if !has {
		// HA's default id of a trigger is its index in the list; it is
		// taken only if a condition names it.
		if def := strconv.Itoa(index); t.referenced[def] {
			haID, has = def, true
		}
	}
	if !has || len(nodes) == 0 {
		return
	}
	if !validTriggerID(haID) {
		t.note(path+".id", CodeBadValue, "trigger id is not usable: "+clip(haID, 80))
		return
	}
	for i := range nodes {
		id := haID
		for k := 2; t.usedIDs[id]; k++ {
			suffix := "-" + strconv.Itoa(k)
			id = string([]rune(haID)[:min(utf8.RuneCountInString(haID), automations.MaxTriggerIDLen-len(suffix))]) + suffix
		}
		t.usedIDs[id] = true
		nodes[i].ID = id
		t.trigIDs[haID] = append(t.trigIDs[haID], id)
	}
}

func (t *translator) trigger(m map[string]any, path string, depth int) []automations.Node {
	typ := str(m, "trigger")
	if typ == "" {
		typ = str(m, "platform")
	}
	if keys, known := triggerKeys[typ]; known && t.unknownKeys(m, keys, path) {
		return nil // fewer triggers is stricter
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

// unknownKeys reports the keys of m outside allowed (one gap); true if any.
func (t *translator) unknownKeys(m map[string]any, allowed map[string]bool, path string) bool {
	var bad []string
	for k := range m {
		if !allowed[k] {
			bad = append(bad, k)
		}
	}
	if len(bad) == 0 {
		return false
	}
	sort.Strings(bad)
	t.gap(path, CodeUnsupportedOption, "unknown key "+strings.Join(bad, ", "))
	return true
}

// one counts a node and returns it as a one-element list.
func (t *translator) one(path string, n automations.Node) []automations.Node {
	if !t.emit(path) {
		return nil
	}
	return []automations.Node{n}
}

func (t *translator) stateTrigger(m map[string]any, path string) []automations.Node {
	ids, ok := t.entityIDs(m["entity_id"], path+".entity_id", false)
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
	// Without to, the trigger compares the main value (any change fires
	// in HA anyway, attributes included); from or for would compare it as
	// HA's state, which it is not for every type.
	if attr == "" && toV == nil && (fromV != nil || forSecs > 0) {
		t.gap(path, CodeUnsupportedOption, "from or for without to")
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
			if fromV != nil {
				t.gap(path, CodeUnsupportedOption, "unavailable with from")
				continue
			}
			out = append(out, t.one(path, automations.Node{Type: "availability", CapabilityID: c.ID, To: "unavailable", ForSeconds: forSecs})...)
		case toV == nil:
			out = append(out, t.one(path, automations.Node{Type: "state", CapabilityID: c.ID})...)
		default:
			key, ok := t.keyFor(c, attr, path)
			if !ok {
				continue // fewer triggers is stricter
			}
			out = append(out, t.one(path, automations.Node{Type: "state", CapabilityID: c.ID, Key: key,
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
	ids, ok := t.entityIDs(m["entity_id"], path+".entity_id", false)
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
		c, ok := t.resolve(id, path+".entity_id")
		if !ok {
			continue
		}
		key, ok := t.keyFor(c, str(m, "attribute"), path)
		if !ok {
			continue
		}
		out = append(out, t.one(path, automations.Node{Type: "state", CapabilityID: c.ID, Key: key,
			Op: op, Value: val, ForSeconds: forSecs})...)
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
	// hours: only every hour ("*"); hours 0 would be once a day, not an
	// interval. seconds: at second 0 or every second (the interval fires
	// at most as often).
	if v, has := m["hours"]; has {
		if s, _ := v.(string); s != "*" {
			t.gap(path+".hours", CodeUnsupportedOption, "hours "+fmt.Sprint(v))
			return nil
		}
	}
	if v, has := m["seconds"]; has {
		if s, _ := v.(string); s != "*" && s != "0" && v != float64(0) {
			t.gap(path+".seconds", CodeUnsupportedOption, "seconds")
			return nil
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

// offsetMinutes reads a sun offset as whole minutes (rounded, noted); round
// is math.Round for a trigger, math.Ceil or math.Floor for a condition
// window, which must never widen.
func (t *translator) offsetMinutes(m map[string]any, key, path string, round func(float64) float64) (int, bool) {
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
	mins := int(round(s / 60))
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
	off, ok := t.offsetMinutes(m, "offset", path, math.Round)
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
		return t.one(path, automations.Node{Type: "state", CapabilityID: c.ID, Key: "state", To: to, ForSeconds: forSecs})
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
