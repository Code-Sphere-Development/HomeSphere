package lovelace

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"smarthome/internal/dashboards"
)

// vis is where something is shown: hidden on some form factors (media
// queries) and/or only while one capability has a value (state conditions).
type vis struct {
	hide [3]bool
	cond *dashboards.VisibleIf
}

// mergeVis combines an outer and an inner visibility: hidden if either
// hides, the inner condition wins over the outer one (a widget has one).
func mergeVis(outer, inner vis) vis {
	v := outer
	for i := range v.hide {
		v.hide[i] = v.hide[i] || inner.hide[i]
	}
	if inner.cond != nil {
		v.cond = inner.cond
	}
	return v
}

var mediaQuery = regexp.MustCompile(`\(\s*(min|max)-width\s*:\s*(\d+)\s*px\s*\)`)

// mediaVisible evaluates a media query at the widths of the form factors;
// ok is false for a query it does not understand.
func mediaVisible(q string) (show [3]bool, ok bool) {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return show, false
	}
	// Only "(…) and (…)" of min-/max-width: anything else is not understood.
	rest := mediaQuery.ReplaceAllString(q, "")
	rest = strings.TrimSpace(strings.NewReplacer("and", "", "only", "", "screen", "").Replace(rest))
	if rest != "" || !mediaQuery.MatchString(q) {
		return show, false
	}
	show = [3]bool{true, true, true}
	for _, m := range mediaQuery.FindAllStringSubmatch(q, -1) {
		n, _ := strconv.Atoi(m[2])
		for i, w := range ffWidths {
			if (m[1] == "min" && w < n) || (m[1] == "max" && w > n) {
				show[i] = false
			}
		}
	}
	return show, true
}

// visibility reads the visibility conditions of a card, section or view
// (the new list form, or the conditions of a conditional card). Parts it
// cannot carry over are reported through note and the card stays visible.
func (t *translator) visibility(raw any, path string) vis {
	return t.visibilityNote(raw, func(code, detail string) {
		t.record(path, "visibility", Replaced, code, detail, "")
	})
}

func (t *translator) visibilityNote(raw any, note func(code, detail string)) vis {
	var v vis
	conds := list(raw)
	if len(conds) == 0 {
		return v
	}
	for _, c := range conds {
		cm, _ := c.(map[string]any)
		if cm == nil {
			continue
		}
		kind := str(cm, "condition")
		if kind == "" && cm["entity"] != nil { // conditions of the conditional card
			kind = "state"
		}
		switch kind {
		case "screen":
			show, ok := mediaVisible(str(cm, "media_query"))
			if !ok {
				note(CodeVisibility, "media_query: "+str(cm, "media_query"))
				continue
			}
			for i := range show {
				if !show[i] {
					v.hide[i] = true
				}
			}
		case "state", "numeric_state":
			ent := str(cm, "entity")
			cp, ok := t.r.Entity(ent)
			if !ok {
				note(CodeUnknownEntity, ent)
				continue
			}
			vi, ok := stateCond(cm, cp.ID, kind)
			if !ok {
				note(CodeVisibility, kind+": "+ent)
				continue
			}
			if v.cond != nil {
				note(CodeVisibility, "second condition: "+ent)
				continue
			}
			v.cond = vi
		default:
			note(CodeVisibility, kind)
		}
	}
	return v
}

func stateCond(cm map[string]any, capID, kind string) (*dashboards.VisibleIf, bool) {
	mk := func(op string, val any) (*dashboards.VisibleIf, bool) {
		raw, err := json.Marshal(val)
		if err != nil {
			return nil, false
		}
		return &dashboards.VisibleIf{CapabilityID: capID, Op: op, Value: raw}, true
	}
	if kind == "numeric_state" {
		if n, ok := num(cm["above"]); ok && cm["below"] == nil {
			return mk("gt", n)
		}
		if n, ok := num(cm["below"]); ok && cm["above"] == nil {
			return mk("lt", n)
		}
		return nil, false
	}
	if s, ok := cm["state"].(string); ok && cm["state_not"] == nil {
		return mk("eq", s)
	}
	if s, ok := cm["state_not"].(string); ok && cm["state"] == nil {
		return mk("ne", s)
	}
	return nil, false
}
