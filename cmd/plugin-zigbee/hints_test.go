package main

import (
	"fmt"
	"testing"
)

func kindsOf(hs []hint) []string {
	var out []string
	for _, h := range hs {
		out = append(out, h.Kind)
	}
	return out
}

func hasKind(hs []hint, kind string) bool {
	for _, h := range hs {
		if h.Kind == kind {
			return true
		}
	}
	return false
}

func lq(v float64) *float64 { return &v }

func ieeeN(i int) string { return fmt.Sprintf("ieee%03d", i) }

const coordIEEE = "coord"

func baseMap(routers, ends int) networkMap {
	m := networkMap{Nodes: []mapNode{{IEEE: coordIEEE, Name: "Coordinator", Type: "Coordinator"}}}
	for i := 0; i < routers; i++ {
		m.Nodes = append(m.Nodes, mapNode{IEEE: ieeeN(i), Name: fmt.Sprintf("R%02d", i), Type: "Router"})
		m.Links = append(m.Links, mapLink{Source: ieeeN(i), Target: coordIEEE, LinkQuality: lq(150), Relationship: "child"})
	}
	for i := 0; i < ends; i++ {
		id := ieeeN(100 + i)
		m.Nodes = append(m.Nodes, mapNode{IEEE: id, Name: fmt.Sprintf("E%02d", i), Type: "EndDevice"})
		parent := coordIEEE
		if routers > 0 {
			parent = ieeeN(0)
		}
		m.Links = append(m.Links, mapLink{Source: id, Target: parent, LinkQuality: lq(100), Relationship: "child"})
	}
	return m
}

func TestMeshHintsFewRouters(t *testing.T) {
	hs := meshHints(baseMap(1, 14))
	if len(hs) != 1 || hs[0].Kind != hintFewRouters || hs[0].Params["routers"] != 1 || hs[0].Params["devices"] != 15 {
		t.Errorf("hints = %+v", hs)
	}
	if hasKind(meshHints(baseMap(3, 14)), hintFewRouters) {
		t.Error("3 routers are enough")
	}
	if hasKind(meshHints(baseMap(1, 9)), hintFewRouters) {
		t.Error("10 devices are few")
	}
}

func TestMeshHintsWeakLink(t *testing.T) {
	m := baseMap(3, 2)
	m.Links[3].LinkQuality = lq(29) // E00 -> R00
	m.Links[4].LinkQuality = lq(30) // E01: at the limit is fine
	hs := meshHints(m)
	if len(hs) != 1 || hs[0].Kind != hintWeakLink || hs[0].IEEE != ieeeN(100) || hs[0].Params["parent"] != "R00" || hs[0].Params["name"] != "E00" {
		t.Fatalf("hints = %+v", hs)
	}
	// A second, better link rescues the device.
	m.Links = append(m.Links, mapLink{Source: ieeeN(100), Target: ieeeN(1), LinkQuality: lq(90), Relationship: "sibling"})
	if hasKind(meshHints(m), hintWeakLink) {
		t.Error("the better link counts")
	}
	// Weak router links are not hinted.
	m2 := baseMap(3, 0)
	m2.Links[0].LinkQuality = lq(5)
	if hasKind(meshHints(m2), hintWeakLink) {
		t.Error("only end devices")
	}
}

func TestMeshHintsOverloaded(t *testing.T) {
	m := baseMap(0, 21)
	hs := meshHints(m)
	if !hasKind(hs, hintCoordOverloaded) {
		t.Fatalf("21 children: %v", kindsOf(hs))
	}
	if !hasKind(hs, hintFewRouters) {
		t.Errorf("no routers: %v", kindsOf(hs))
	}
	if hasKind(meshHints(baseMap(0, 20)), hintCoordOverloaded) {
		t.Error("20 children are fine")
	}
}

func TestMeshHintsMissingAndOrder(t *testing.T) {
	m := baseMap(3, 2)
	m.Nodes = append(m.Nodes, mapNode{IEEE: "zzz", Name: "Zeta", Type: "EndDevice"})
	m.Known = []mapNode{{IEEE: "aaa", Name: "Alpha", Type: "EndDevice"}, {IEEE: ieeeN(0), Name: "R00", Type: "Router"}}
	m.Links[3].LinkQuality = lq(1)
	hs := meshHints(m)
	var got []string
	for _, h := range hs {
		got = append(got, h.Kind+"/"+h.name)
	}
	want := []string{"missing_from_map/Alpha", "missing_from_map/Zeta", "weak_link/E00"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("hints = %v, want %v", got, want)
	}
}

func TestMeshHintsUnknownLQIIsNotWeak(t *testing.T) {
	m := baseMap(3, 2)
	m.Links[3].LinkQuality = nil
	if hasKind(meshHints(m), hintWeakLink) {
		t.Error("a link without quality is not weak")
	}
	nm, err := parseNetworkMap([]byte(`{"value":{"nodes":[],"links":[{"sourceIeeeAddr":"0xa","targetIeeeAddr":"0xb"},{"sourceIeeeAddr":"0xa","targetIeeeAddr":"0xc","linkquality":0}]}}`))
	if err != nil || nm.Links[0].LinkQuality != nil || nm.Links[1].LinkQuality == nil || *nm.Links[1].LinkQuality != 0 {
		t.Errorf("parsed %+v %v", nm.Links, err)
	}
}
