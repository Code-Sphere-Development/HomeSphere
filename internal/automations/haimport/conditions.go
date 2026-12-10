package haimport

import (
	"fmt"
	"math"
	"strings"

	"smarthome/internal/automations"
)

// Conditions. The rule of the import: a condition is translated completely
// or not at all. A condition that lost a part (a template, an unknown
// entity, a nested group that lost a member) is incomplete, and an
// incomplete condition used as a guard would loosen the rule, so it is
// never used in part: and/or/not give up as a whole, and the caller decides
// what that means (top-level: no rule; if/choose: the node is left out;
// condition step: the sequence is cut).

// conditions translates a list of conditions that must all hold. complete
// is false if any of them is incomplete. With top, every incomplete
// condition is reported as loosened (the rule's own conditions).
func (t *translator) conditions(list []any, key string, depth int, top bool) ([]automations.Node, bool) {
	var out []automations.Node
	complete := true
	for i, raw := range list {
		path := fmt.Sprintf("%s[%d]", key, i)
		n, ok := t.condition(raw, path, depth)
		switch {
		case !ok:
			complete = false
			if top {
				t.loose(path, CodeIncompleteCond, "")
			}
		case n != nil:
			out = append(out, *n)
		}
	}
	return out, complete
}

// guard translates the condition(s) of an if, choose option or condition
// step: all of them, completely. ok is false for an empty or incomplete
// list.
func (t *translator) guard(v any, path string, depth int) (*automations.Node, bool) {
	list := asList(v)
	if len(list) == 0 {
		return nil, false
	}
	nodes, complete := t.conditions(list, path, depth, false)
	if !complete || len(nodes) == 0 {
		return nil, false
	}
	return t.group("and", path, nodes)
}

// group combines nodes as and/or; one node stands for itself. ok is false if
// the node budget is spent.
func (t *translator) group(typ, path string, items []automations.Node) (*automations.Node, bool) {
	switch len(items) {
	case 0:
		return nil, false
	case 1:
		return &items[0], true
	}
	if !t.emit(path) {
		return nil, false
	}
	return &automations.Node{Type: typ, Items: items}, true
}

// leaf wraps the result of a leaf translator: nil means incomplete.
func leaf(n *automations.Node) (*automations.Node, bool) { return n, n != nil }

// condition translates one condition. ok is false if it is incomplete; ok
// with a nil node means it is switched off in HA and counts as absent.
func (t *translator) condition(raw any, path string, depth int) (*automations.Node, bool) {
	if !t.visit(path) {
		return nil, false
	}
	if depth > automations.MaxDepth {
		t.gap(path, CodeTooDeep, "")
		return nil, false
	}
	if s, ok := raw.(string); ok {
		if isTemplate(s) {
			t.gap(path, CodeTemplate, "template condition")
		} else {
			t.gap(path, CodeUnsupportedCond, "shorthand condition")
		}
		return nil, false
	}
	m := asMap(raw)
	if m == nil {
		t.gap(path, CodeUnsupportedCond, "not an object")
		return nil, false
	}
	on, bad := enabled(m)
	if bad {
		t.badEnabled(m, path)
		return nil, false
	}
	if !on {
		t.note(path, CodeDisabledNode, "condition is disabled in HA")
		return nil, true
	}
	typ := str(m, "condition")
	if keys, known := conditionKeys[typ]; known && t.unknownKeys(m, keys, path) {
		return nil, false
	}
	switch typ {
	case "state":
		return leaf(t.stateCondition(m, path))
	case "numeric_state":
		return leaf(t.numericCondition(m, path))
	case "time":
		return leaf(t.timeCondition(m, path))
	case "sun":
		return leaf(t.sunCondition(m, path))
	case "device":
		return leaf(t.deviceCondition(m, path))
	case "trigger":
		return leaf(t.triggerCondition(m, path))
	case "and", "or":
		list := asList(m["conditions"])
		if len(list) == 0 {
			t.gap(path, CodeUnsupportedCond, typ+" without conditions")
			return nil, false
		}
		items, complete := t.conditions(list, path+".conditions", depth+1, false)
		if !complete {
			t.gap(path, CodeIncompleteCond, typ)
			return nil, false
		}
		if len(items) == 0 {
			if typ == "or" {
				// An or without a member that can hold is false in HA.
				t.gap(path, CodeIncompleteCond, "or without enabled conditions")
				return nil, false
			}
			return nil, true
		}
		return t.group(typ, path, items)
	case "not":
		list := asList(m["conditions"])
		items, complete := t.conditions(list, path+".conditions", depth+1, false)
		if !complete || len(items) == 0 {
			t.gap(path, CodeIncompleteCond, "not")
			return nil, false
		}
		inner, ok := t.group("or", path, items)
		if !ok || !t.emit(path) {
			return nil, false
		}
		return &automations.Node{Type: "not", Items: []automations.Node{*inner}}, true
	case "template":
		t.gap(path, CodeTemplate, "template condition")
	default:
		t.gap(path, CodeUnsupportedCond, typ)
	}
	return nil, false
}

func (t *translator) stateCondition(m map[string]any, path string) *automations.Node {
	ids, ok := t.entityIDs(m["entity_id"], path+".entity_id", true)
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
		if strings.HasPrefix(id, "automation.") {
			n := t.automationState(id, vals, attr, forSecs, path)
			if n == nil {
				return nil // a conjunct is lost: incomplete
			}
			per = append(per, *n)
			continue
		}
		c, ok := t.resolve(id, path+".entity_id")
		if !ok {
			return nil // a conjunct is lost: incomplete
		}
		key, ok := t.keyFor(c, attr, path)
		if !ok {
			return nil
		}
		var alts []automations.Node
		for _, v := range vals {
			if !t.emit(path) {
				return nil
			}
			alts = append(alts, automations.Node{Type: "state", CapabilityID: c.ID, Key: key, To: v, ForSeconds: forSecs})
		}
		n, ok := t.group("or", path, alts)
		if !ok {
			return nil
		}
		per = append(per, *n)
	}
	n, _ := t.group("and", path, per)
	return n
}

// automationState: the state of an imported automation entity ("on": the
// rule is switched on) becomes automation_active. Only one state (on or
// off) without attribute or duration can be read; nil if not translatable.
func (t *translator) automationState(id string, vals []any, attr string, forSecs int, path string) *automations.Node {
	if attr != "" || forSecs > 0 {
		t.gap(path, CodeUnsupportedOption, id+": automation state with attribute or for")
		return nil
	}
	on := func(v any) (bool, bool) {
		switch x := v.(type) {
		case bool:
			return x, true
		case string:
			return x == "on", x == "on" || x == "off"
		}
		return false, false
	}
	want, ok := on(vals[0])
	for _, v := range vals[1:] {
		w, ok2 := on(v)
		ok = ok && ok2 && w == want
	}
	if !ok {
		t.gap(path+".state", CodeBadValue, id+": only on or off")
		return nil
	}
	rule, found := t.resolveAutomation(id, path+".entity_id")
	if !found || !t.emit(path) {
		return nil
	}
	return &automations.Node{Type: "automation_active", AutomationIDs: []string{rule}, Enabled: &want}
}

func (t *translator) numericCondition(m map[string]any, path string) *automations.Node {
	if _, has := m["value_template"]; has {
		t.gap(path+".value_template", CodeTemplate, "value_template")
		return nil
	}
	ids, ok := t.entityIDs(m["entity_id"], path+".entity_id", true)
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
			return nil
		}
		key, ok := t.keyFor(c, str(m, "attribute"), path)
		if !ok {
			return nil
		}
		var parts []automations.Node
		if hasAbove {
			if !t.emit(path) {
				return nil
			}
			parts = append(parts, automations.Node{Type: "state", CapabilityID: c.ID, Key: key, Op: "gt", Value: above})
		}
		if hasBelow {
			if !t.emit(path) {
				return nil
			}
			parts = append(parts, automations.Node{Type: "state", CapabilityID: c.ID, Key: key, Op: "lt", Value: below})
		}
		n, ok := t.group("and", path, parts)
		if !ok {
			return nil
		}
		per = append(per, *n)
	}
	n, _ := t.group("and", path, per)
	return n
}

func (t *translator) timeCondition(m map[string]any, path string) *automations.Node {
	var parts []automations.Node
	after, hasAfter := m["after"]
	before, hasBefore := m["before"]
	if hasAfter || hasBefore {
		from, to := "00:00", "23:59"
		// Seconds never widen the window: after rounds up to the next
		// minute, before down.
		read := func(key string, v any, dst *string) bool {
			h, mi, sec, ok := clockParts(v)
			if !ok {
				t.gap(path+"."+key, CodeUnsupportedOption, fmt.Sprint(v))
				return false
			}
			if sec != 0 {
				if key == "after" {
					if mi++; mi == 60 {
						mi, h = 0, h+1
					}
					if h == 24 {
						t.gap(path+".after", CodeUnsupportedOption, fmt.Sprint(v)+": rounding up passes midnight")
						return false
					}
					t.note(path+"."+key, CodeApproximation, "seconds rounded up to the next minute")
				} else {
					t.note(path+"."+key, CodeApproximation, "seconds dropped")
				}
			}
			*dst = fmt.Sprintf("%02d:%02d", h, mi)
			return true
		}
		if hasAfter && !read("after", after, &from) || hasBefore && !read("before", before, &to) {
			return nil
		}
		if from == to {
			// The platform reads an empty window as the whole day.
			t.gap(path, CodeUnsupportedOption, "time window "+from+" to "+to+" is empty or the whole day")
			return nil
		}
		if hasAfter != hasBefore {
			t.note(path, CodeApproximation, "open end of the time window set to midnight")
		}
		if !t.emit(path) {
			return nil
		}
		parts = append(parts, automations.Node{Type: "time_window", From: from, To: to})
	}
	if w, has := m["weekday"]; has {
		var days []string
		for _, d := range asList(w) {
			s, _ := d.(string)
			if !weekdayNames[s] {
				t.gap(path+".weekday", CodeBadValue, fmt.Sprint(d))
				return nil
			}
			days = append(days, s)
		}
		if len(days) == 0 || !t.emit(path) {
			return nil
		}
		parts = append(parts, automations.Node{Type: "weekday", Weekdays: days})
	}
	if len(parts) == 0 {
		t.gap(path, CodeUnsupportedCond, "time condition")
		return nil
	}
	n, ok := t.group("and", path, parts)
	if !ok {
		return nil
	}
	return n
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
		// after: the window starts at the event; rounding up never widens
		// it. before: it ends there; rounding down.
		round := math.Ceil
		if side == "before" {
			round = math.Floor
		}
		off, ok := t.offsetMinutes(m, side+"_offset", path, round)
		if !ok || !t.emit(path) {
			return nil
		}
		parts = append(parts, automations.Node{Type: "sun", Event: s, When: side, OffsetMinutes: off})
	}
	if len(parts) == 0 {
		t.gap(path, CodeUnsupportedCond, "sun condition without after or before")
		return nil
	}
	n, ok := t.group("and", path, parts)
	if !ok {
		return nil
	}
	return n
}

// triggerCondition: condition: trigger with one id or a list holds when one
// of the named triggers started the run. An id no translated trigger carries
// (the trigger was left out, or never existed) can never match and is
// dropped from the list; without any usable id the condition is incomplete.
func (t *translator) triggerCondition(m map[string]any, path string) *automations.Node {
	var ids []string
	for i, raw := range asList(m["id"]) {
		haID, ok := triggerHAID(map[string]any{"id": raw})
		if !ok || haID == "" {
			t.gap(fmt.Sprintf("%s.id", path), CodeBadValue, fmt.Sprint(m["id"]))
			return nil
		}
		platform := t.trigIDs[haID]
		if len(platform) == 0 {
			t.note(fmt.Sprintf("%s.id[%d]", path, i), CodeUnknownTriggerID, haID)
			continue
		}
		ids = append(ids, platform...)
	}
	if len(ids) == 0 {
		t.gap(path, CodeUnknownTriggerID, fmt.Sprint(m["id"]))
		return nil
	}
	if !t.emit(path) {
		return nil
	}
	return &automations.Node{Type: "trigger", IDs: ids}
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
	return &automations.Node{Type: "state", CapabilityID: c.ID, Key: "state", To: to}
}
