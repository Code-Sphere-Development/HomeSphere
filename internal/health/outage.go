package health

import (
	"slices"
	"sync"
	"time"
)

// Mass outage thresholds (spec: ≥ 30 % of a plugin's devices, at least 5,
// unavailable within 5 minutes; resolved at ≥ 90 % available again).
const (
	outageWindow       = 5 * time.Minute
	outageMinDevices   = 5
	outageOpenPercent  = 30
	outageClosePercent = 90
)

// MassOutage is the payload of events.KindHealth published when a mass
// outage opens.
type MassOutage struct {
	PluginID           string
	Unavailable, Total int
}

// outageDevice is a device currently unavailable.
type outageDevice struct{ since time.Time }

type outagePlugin struct {
	down  map[string]outageDevice // unavailable devices by ID
	open  bool
	since time.Time
}

// OutageDetector finds mass outages per plugin: many devices becoming
// unavailable within a short time point to the plugin, its bridge or the
// radio network, not to the devices. It is safe for concurrent use.
type OutageDetector struct {
	now func() time.Time

	mu      sync.Mutex
	totals  map[string]int
	plugins map[string]*outagePlugin
}

// NewOutageDetector creates a detector; now is the clock.
func NewOutageDetector(now func() time.Time) *OutageDetector {
	return &OutageDetector{now: now, totals: map[string]int{}, plugins: map[string]*outagePlugin{}}
}

// SetTotals sets the number of devices per plugin.
func (d *OutageDetector) SetTotals(totals map[string]int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.totals = make(map[string]int, len(totals))
	for k, v := range totals {
		d.totals[k] = v
	}
	for id := range d.plugins {
		d.evaluate(id)
	}
}

// Observe reports the availability of a device as of at (for an
// unavailable device: since when). An already unavailable device keeps
// its first time.
func (d *OutageDetector) Observe(pluginID, deviceID string, available bool, at time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := d.plugins[pluginID]
	if p == nil {
		if available {
			return
		}
		p = &outagePlugin{down: map[string]outageDevice{}}
		d.plugins[pluginID] = p
	}
	if available {
		delete(p.down, deviceID)
	} else if _, ok := p.down[deviceID]; !ok {
		p.down[deviceID] = outageDevice{since: at}
	}
	d.evaluate(pluginID)
}

// retain forgets unavailable devices that are not in keep (removed
// devices), per plugin, and re-evaluates.
func (d *OutageDetector) retain(keep map[string]map[string]bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, p := range d.plugins {
		for dev := range p.down {
			if !keep[id][dev] {
				delete(p.down, dev)
			}
		}
		d.evaluate(id)
	}
}

// evaluate opens or resolves the plugin's mass outage. Caller holds mu.
func (d *OutageDetector) evaluate(pluginID string) {
	p := d.plugins[pluginID]
	if p == nil {
		return
	}
	total := d.totals[pluginID]
	now := d.now()
	if total < outageMinDevices {
		p.open = false
	} else if p.open {
		if (total-len(p.down))*100 >= outageClosePercent*total {
			p.open = false
		}
	} else {
		recent, first := 0, now
		for _, dev := range p.down {
			if now.Sub(dev.since) <= outageWindow {
				recent++
				if dev.since.Before(first) {
					first = dev.since
				}
			}
		}
		if recent*100 >= outageOpenPercent*total {
			p.open, p.since = true, first
		}
	}
	if !p.open && len(p.down) == 0 {
		delete(d.plugins, pluginID)
	}
}

// Problems returns the open mass outages, sorted by plugin.
func (d *OutageDetector) Problems() []Problem {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []Problem
	for id, p := range d.plugins {
		d.evaluate(id)
		if p.open {
			out = append(out, Problem{Kind: KindMassOutage, Severity: SeverityProblem, PluginID: id, Since: p.since,
				Detail: map[string]any{"unavailable": len(p.down), "total": d.totals[id]}})
		}
	}
	slices.SortFunc(out, func(a, b Problem) int {
		if a.PluginID < b.PluginID {
			return -1
		}
		if a.PluginID > b.PluginID {
			return 1
		}
		return 0
	})
	return out
}
