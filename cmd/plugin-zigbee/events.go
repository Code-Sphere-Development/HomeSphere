package main

import (
	"strings"
	"sync"
	"time"

	"smarthome/pkg/pluginsdk"
)

// actionVerbs maps the action words of Zigbee2MQTT to the unified event
// names. An action is "<verb>", "<button>_<verb>" or "<verb>_<button>".
// short_release is the completed short press of IKEA's Matter-style
// remotes (their initial_press is passed through).
var actionVerbs = map[string]string{
	"single": pluginsdk.EventPress, "short_release": pluginsdk.EventPress,
	"double": pluginsdk.EventDoublePress, "double_press": pluginsdk.EventDoublePress,
	"triple": pluginsdk.EventTriplePress, "triple_press": pluginsdk.EventTriplePress,
	"hold": pluginsdk.EventLongPress, "long": pluginsdk.EventLongPress, "long_press": pluginsdk.EventLongPress,
	"release": pluginsdk.EventLongRelease, "hold_release": pluginsdk.EventLongRelease,
	"long_release": pluginsdk.EventLongRelease,
}

// verbsLongestFirst makes "long_release" win over "release".
var verbsLongestFirst = func() []string {
	var v []string
	for k := range actionVerbs {
		v = append(v, k)
	}
	// insertion sort by length, then name, for a deterministic order
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && (len(v[j]) > len(v[j-1]) || (len(v[j]) == len(v[j-1]) && v[j] < v[j-1])); j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
	return v
}()

// mapAction splits a Zigbee2MQTT action into the event capability's button
// suffix ("" if the action names no button) and the event name. Actions
// that are not button gestures are passed through unchanged with suffix "".
func mapAction(action string) (capSuffix, event string) {
	for _, verb := range verbsLongestFirst {
		switch {
		case action == verb:
			return "", actionVerbs[verb]
		case strings.HasSuffix(action, "_"+verb) && len(action) > len(verb)+1:
			return strings.TrimSuffix(action, "_"+verb), actionVerbs[verb]
		case strings.HasPrefix(action, verb+"_") && len(action) > len(verb)+1:
			return strings.TrimPrefix(action, verb+"_"), actionVerbs[verb]
		}
	}
	return "", action
}

// eventRank orders event names: the unified ones in their natural order,
// vendor names after them.
func eventRank(ev string) int {
	for i, n := range []string{pluginsdk.EventPress, pluginsdk.EventDoublePress, pluginsdk.EventTriplePress,
		pluginsdk.EventLongPress, pluginsdk.EventLongRelease} {
		if n == ev {
			return i
		}
	}
	return 100
}

// seqGen hands out the seq of event reports: strictly increasing per
// capability, and across plugin restarts because the first number is the
// start time in Unix milliseconds.
type seqGen struct {
	mu   sync.Mutex
	base int64
	seqs map[string]int64
}

func newSeqGen(start time.Time) *seqGen {
	return &seqGen{base: start.UnixMilli(), seqs: map[string]int64{}}
}

func (g *seqGen) next(capID string) int64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	n, ok := g.seqs[capID]
	if !ok {
		n = g.base
	}
	n++
	g.seqs[capID] = n
	return n
}
