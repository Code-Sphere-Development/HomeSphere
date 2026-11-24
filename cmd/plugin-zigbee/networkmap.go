package main

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// networkMapTimeout is how long Zigbee2MQTT may take for the map (it asks
// every router for its neighbours).
const networkMapTimeout = 120 * time.Second

// Relationship names of a link (Zigbee neighbour table: how the link's
// source relates to its target).
const (
	relParent = "parent"
	relChild  = "child"
)

var relationNames = map[int]string{0: relParent, 1: relChild, 2: "sibling", 3: "none", 4: "previous_child"}

type mapNode struct {
	IEEE        string   `json:"ieee"`
	Name        string   `json:"name"`
	Type        string   `json:"type"` // Coordinator, Router, EndDevice
	LinkQuality *float64 `json:"linkquality,omitempty"`
}

// mapLink: Zigbee2MQTT lists a node's neighbour table entries as links from
// the neighbour (source) to the table's owner (target).
type mapLink struct {
	Source       string   `json:"source"`                // IEEE
	Target       string   `json:"target"`                // IEEE
	LinkQuality  *float64 `json:"linkquality,omitempty"` // nil: unknown
	Relationship string   `json:"relationship"`
}

type networkMap struct {
	Nodes []mapNode `json:"nodes"`
	Links []mapLink `json:"links"`
	Hints []hint    `json:"hints"`
	// Known are the devices Zigbee2MQTT lists (for hints about devices the
	// map lacks); not part of the answer.
	Known []mapNode `json:"-"`
}

// parseNetworkMap reads the data of a networkmap response (type raw).
func parseNetworkMap(data json.RawMessage) (networkMap, error) {
	var d struct {
		Value *struct {
			Nodes []struct {
				IEEE string `json:"ieeeAddr"`
				Name string `json:"friendlyName"`
				Type string `json:"type"`
			} `json:"nodes"`
			Links []struct {
				Source struct {
					IEEE string `json:"ieeeAddr"`
				} `json:"source"`
				Target struct {
					IEEE string `json:"ieeeAddr"`
				} `json:"target"`
				SourceIEEE   string   `json:"sourceIeeeAddr"`
				TargetIEEE   string   `json:"targetIeeeAddr"`
				LinkQuality  *float64 `json:"linkquality"`
				LQI          *float64 `json:"lqi"`
				Relationship *int     `json:"relationship"`
			} `json:"links"`
		} `json:"value"`
	}
	if err := json.Unmarshal(data, &d); err != nil || d.Value == nil {
		return networkMap{}, pluginsdk.Errorf("bad_response", "Zigbee2MQTT sent no raw network map")
	}
	m := networkMap{Nodes: []mapNode{}, Links: []mapLink{}}
	for _, n := range d.Value.Nodes {
		if ieee := normalizeIEEE(n.IEEE); ieee != "" {
			m.Nodes = append(m.Nodes, mapNode{IEEE: ieee, Name: n.Name, Type: n.Type})
		}
	}
	for _, l := range d.Value.Links {
		src, dst := normalizeIEEE(l.Source.IEEE), normalizeIEEE(l.Target.IEEE)
		if src == "" {
			src = normalizeIEEE(l.SourceIEEE)
		}
		if dst == "" {
			dst = normalizeIEEE(l.TargetIEEE)
		}
		if src == "" || dst == "" {
			continue
		}
		lq := l.LinkQuality
		if lq == nil {
			lq = l.LQI
		}
		rel := "unknown"
		if l.Relationship != nil {
			if n, ok := relationNames[*l.Relationship]; ok {
				rel = n
			}
		}
		m.Links = append(m.Links, mapLink{Source: src, Target: dst, LinkQuality: lq, Relationship: rel})
	}
	return m, nil
}

// Network map states.
const (
	mapIdle    = "idle"
	mapRunning = "running"
	mapFailed  = "failed"
)

// mapJob is the background network map request and its last results. The
// core waits only 10 s for an action, the map takes up to two minutes, so
// network_map_refresh starts it and network_map reads the outcome.
type mapJob struct {
	mu      sync.Mutex
	running bool
	failed  bool
	at, err string
	last    networkMap // last successful map
}

// actionNetworkMapRefresh starts the request unless one is running.
func (h *handler) actionNetworkMapRefresh(context.Context, json.RawMessage) (any, error) {
	h.mapJob.mu.Lock()
	start := !h.mapJob.running
	h.mapJob.running = true
	h.mapJob.mu.Unlock()
	if start {
		go h.runNetworkMap()
	}
	return map[string]any{"state": mapRunning}, nil
}

func (h *handler) runNetworkMap() {
	m, err := h.fetchNetworkMap(h.ctx)
	j := &h.mapJob
	j.mu.Lock()
	defer j.mu.Unlock()
	j.running = false
	switch {
	case err == nil:
		j.last, j.failed, j.err, j.at = m, false, "", nowStamp()
	case h.ctx.Err() != nil:
		// shutting down: not a failure of the map
	default:
		j.failed, j.err, j.at = true, err.Error(), nowStamp()
		var pe *pluginsdk.Error
		if errors.As(err, &pe) {
			j.err = pe.Message
		}
	}
}

// actionNetworkMap answers with the last successful map and the state of the
// current or last refresh.
func (h *handler) actionNetworkMap(context.Context, json.RawMessage) (any, error) {
	j := &h.mapJob
	j.mu.Lock()
	defer j.mu.Unlock()
	state := mapIdle
	switch {
	case j.running:
		state = mapRunning
	case j.failed:
		state = mapFailed
	}
	m := j.last
	if m.Nodes == nil {
		m = networkMap{Nodes: []mapNode{}, Links: []mapLink{}, Hints: []hint{}}
	}
	return map[string]any{"state": state, "at": j.at, "error": j.err, "nodes": m.Nodes, "links": m.Links, "hints": m.Hints}, nil
}

// fetchNetworkMap asks Zigbee2MQTT for the raw network map and adds the
// names and signal strengths the plugin knows and the hints.
func (h *handler) fetchNetworkMap(ctx context.Context) (networkMap, error) {
	data, err := h.request(ctx, "networkmap", map[string]any{"type": "raw", "routes": false}, h.networkMapTimeout())
	if err != nil {
		return networkMap{}, err
	}
	m, err := parseNetworkMap(data)
	if err != nil {
		return networkMap{}, err
	}
	devs := h.b.snapshotDevices()
	byIEEE := map[string]deviceSnapshot{}
	for _, d := range devs {
		byIEEE[d.ieee] = d
	}
	for i, n := range m.Nodes {
		if d, ok := byIEEE[n.IEEE]; ok {
			m.Nodes[i].Name = d.dev.FriendlyName
			if lq, ok := toFloat(d.raw["linkquality"]); ok {
				m.Nodes[i].LinkQuality = &lq
			}
		}
		if m.Nodes[i].Name == "" {
			m.Nodes[i].Name = n.IEEE
		}
	}
	for _, d := range devs {
		if d.dev.Disabled {
			continue
		}
		m.Known = append(m.Known, mapNode{IEEE: d.ieee, Name: d.dev.FriendlyName, Type: d.dev.Type})
	}
	m.Hints = meshHints(m)
	if m.Hints == nil {
		m.Hints = []hint{}
	}
	sort.Slice(m.Nodes, func(i, j int) bool {
		a, b := m.Nodes[i], m.Nodes[j]
		if la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name); la != lb {
			return la < lb
		}
		return a.IEEE < b.IEEE
	})
	sort.Slice(m.Links, func(i, j int) bool {
		a, b := m.Links[i], m.Links[j]
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.Target < b.Target
	})
	return m, nil
}

func (h *handler) networkMapTimeout() time.Duration {
	if h.mapTimeout > 0 {
		return h.mapTimeout
	}
	return networkMapTimeout
}
