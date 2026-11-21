package main

import "sort"

// Thresholds of the mesh hints (design §7.7).
const (
	fewRoutersMax        = 3  // fewer routers than this ...
	fewRoutersDevices    = 10 // ... with more devices than this
	weakLinkLQI          = 30 // end device link quality below this
	coordinatorMaxChilds = 20 // more direct children than this
)

// Hint kinds.
const (
	hintFewRouters      = "few_routers"
	hintWeakLink        = "weak_link"
	hintCoordOverloaded = "coordinator_overloaded"
	hintMissingFromMap  = "missing_from_map"
)

// hint is a note on the network map; the page turns kind and params into
// text.
type hint struct {
	Kind   string         `json:"kind"`
	IEEE   string         `json:"ieee,omitempty"`
	Params map[string]any `json:"params"`
	name   string         // sort key
}

// meshHints derives the hints from a network map: few routers, weak links of
// end devices, an overloaded coordinator and known devices missing from the
// map. They are sorted by kind, then name.
func meshHints(m networkMap) []hint {
	type dev struct{ ieee, name, typ string }
	devs := map[string]dev{}
	var coords []dev
	for _, n := range append(append([]mapNode(nil), m.Nodes...), m.Known...) {
		if n.Type == "Coordinator" {
			coords = append(coords, dev{n.IEEE, n.Name, n.Type})
			continue
		}
		if _, ok := devs[n.IEEE]; !ok || n.Type != "" {
			devs[n.IEEE] = dev{n.IEEE, n.Name, n.Type}
		}
	}
	isCoord := map[string]bool{}
	for _, c := range coords {
		isCoord[c.ieee] = true
	}
	typeOf := func(ieee string) string {
		if isCoord[ieee] {
			return "Coordinator"
		}
		return devs[ieee].typ
	}
	nameOf := func(ieee string) string {
		if d, ok := devs[ieee]; ok {
			return d.name
		}
		for _, c := range coords {
			if c.ieee == ieee {
				return c.name
			}
		}
		return ieee
	}

	var out []hint
	routers := 0
	for _, d := range devs {
		if d.typ == "Router" {
			routers++
		}
	}
	if routers < fewRoutersMax && len(devs) > fewRoutersDevices {
		out = append(out, hint{Kind: hintFewRouters, Params: map[string]any{"routers": routers, "devices": len(devs)}})
	}

	linked := map[string]bool{}
	best := map[string]mapLink{} // end device -> its best link to a non-end device
	children := map[string]map[string]bool{}
	for _, l := range m.Links {
		linked[l.Source], linked[l.Target] = true, true
		for _, side := range [][2]string{{l.Source, l.Target}, {l.Target, l.Source}} {
			ed, other := side[0], side[1]
			if typeOf(ed) == "EndDevice" && typeOf(other) != "EndDevice" {
				if l.LinkQuality == nil {
					continue // unknown quality is no weak link
				}
				if cur, ok := best[ed]; !ok || *l.LinkQuality > *cur.LinkQuality {
					best[ed] = mapLink{Source: ed, Target: other, LinkQuality: l.LinkQuality}
				}
			}
		}
		if l.Relationship == relChild {
			for _, side := range [][2]string{{l.Source, l.Target}, {l.Target, l.Source}} {
				if isCoord[side[1]] && !isCoord[side[0]] {
					if children[side[1]] == nil {
						children[side[1]] = map[string]bool{}
					}
					children[side[1]][side[0]] = true
				}
			}
		}
	}
	for ieee, l := range best {
		if *l.LinkQuality < weakLinkLQI {
			out = append(out, hint{Kind: hintWeakLink, IEEE: ieee, name: nameOf(ieee),
				Params: map[string]any{"name": nameOf(ieee), "parent": nameOf(l.Target), "parent_ieee": l.Target, "lqi": *l.LinkQuality}})
		}
	}
	for _, c := range coords {
		if n := len(children[c.ieee]); n > coordinatorMaxChilds {
			out = append(out, hint{Kind: hintCoordOverloaded, IEEE: c.ieee, name: c.name, Params: map[string]any{"children": n}})
		}
	}
	for ieee, d := range devs {
		if !linked[ieee] {
			out = append(out, hint{Kind: hintMissingFromMap, IEEE: ieee, name: d.name, Params: map[string]any{"name": d.name}})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.IEEE < b.IEEE
	})
	return out
}
