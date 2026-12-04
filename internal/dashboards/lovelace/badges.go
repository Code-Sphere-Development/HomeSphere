package lovelace

import (
	"fmt"
	"strings"

	"smarthome/internal/dashboards"
)

// badges turns the badges of a view into the widgets of the subheader:
// timers into timer infos, persons into one presence count, weather into
// the weather info, other entities into value infos.
func (t *translator) badges(badges []any, path string, parent vis) []subOut {
	var out []subOut
	persons := false
	for i, b := range badges {
		p := fmt.Sprintf("%s[%d]", path, i)
		var id, name, icon string
		var bv vis
		cs := &cardState{t: t, path: p}
		switch x := b.(type) {
		case string:
			id = x
		case map[string]any:
			id, name, icon = str(x, "entity"), strings.TrimSpace(str(x, "name")), iconOf(x)
			if str(x, "type") != "" && str(x, "type") != "entity" {
				cs.label = str(x, "type")
				cs.fail(CodeUnsupportedCard, "badge: "+str(x, "type"))
				t.finishBadge(cs)
				continue
			}
			bv = t.visibilityNote(x["visibility"], cs.replace)
		default:
			continue
		}
		cs.label = "badge · " + id
		v := mergeVis(parent, bv)
		if v.cond != nil {
			v.cond = nil
			cs.replace(CodeVisibility, "state")
		}
		if len(out) >= dashboards.MaxSubWidgets {
			cs.fail(CodeTooMany, fmt.Sprint(dashboards.MaxSubWidgets))
			t.finishBadge(cs)
			continue
		}
		cp, ok := t.resolve(cs, id)
		if !ok {
			t.finishBadge(cs)
			continue
		}
		w := dashboards.SubWidget{ID: t.newID()}
		cfg := map[string]any{"name": name, "icon": icon}
		switch dom := domain(id); {
		case dom == "person":
			if persons {
				cs.replace(CodeBadge, "person")
				t.finishBadge(cs)
				continue
			}
			persons = true
			w.Type = "info_count"
			w.Config = t.configFor("info_count", map[string]any{"display_type": "presence"})
			cs.replace(CodeBadge, "person")
		case dom == "timer":
			w.Type = "info_timer"
			w.CapabilityID = cp.ID
			w.Config = t.configFor("info_timer", cfg)
		case dom == "weather":
			w.Type = "info_weather"
			w.Config = t.configFor("info_weather", map[string]any{"capability_id": cp.ID})
		default:
			w.Type = "info_value"
			w.CapabilityID = cp.ID
			w.Config = t.configFor("info_value", map[string]any{"name": name})
			if icon != "" {
				cs.replace(CodeExtraOptions, "icon")
			}
		}
		t.finishBadge(cs)
		out = append(out, subOut{s: w, hide: v.hide})
	}
	return out
}

// finishBadge records the outcome of a badge: its notes or "adopted".
func (t *translator) finishBadge(cs *cardState) { t.finish(cs, nil, true) }
