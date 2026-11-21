package health

import (
	"net/http"
	"slices"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
)

var (
	descCapabilities = prometheus.NewDesc("smarthome_capabilities",
		"Capabilities (groups excluded) by availability.", []string{"availability"}, nil)
	descPluginUp = prometheus.NewDesc("smarthome_plugin_up",
		"1 if the plugin is enabled and ready, else 0.", []string{"plugin"}, nil)
	descPluginRestarts = prometheus.NewDesc("smarthome_plugin_restarts_total",
		"Plugin restarts after a failure since the core started.", []string{"plugin"}, nil)
	descCommands = prometheus.NewDesc("smarthome_commands_total",
		"Device command attempts by result; unconfirmed counts commands the device did not confirm in time.",
		[]string{"result"}, nil)
	descProblems = prometheus.NewDesc("smarthome_health_problems",
		"Open health problems by kind and severity.", []string{"kind", "severity"}, nil)
	descDropped = prometheus.NewDesc("smarthome_events_dropped_total",
		"Events dropped on the internal event bus because a subscriber was too slow.", nil, nil)
)

var (
	descMQTTConnections = prometheus.NewDesc("smarthome_mqtt_connections",
		"Clients connected to the embedded MQTT broker.", nil, nil)
	descMQTTReceived = prometheus.NewDesc("smarthome_mqtt_messages_received_total",
		"Messages clients published to the embedded MQTT broker.", nil, nil)
)

// MQTTStats is what the metrics use of the MQTT broker (*mqtt.Broker).
type MQTTStats interface {
	Connections() int
	MessagesReceived() uint64
}

// mqttCollector exposes the broker's counters on every scrape.
type mqttCollector struct{ b MQTTStats }

func (c mqttCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- descMQTTConnections
	ch <- descMQTTReceived
}

func (c mqttCollector) Collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.MustNewConstMetric(descMQTTConnections, prometheus.GaugeValue, float64(c.b.Connections()))
	ch <- prometheus.MustNewConstMetric(descMQTTReceived, prometheus.CounterValue, float64(c.b.MessagesReceived()))
}

// collector exposes the service's state on every scrape.
type collector struct {
	s       *Service
	dropped func() uint64
}

func (c collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{descCapabilities, descPluginUp, descPluginRestarts, descCommands, descProblems, descDropped} {
		ch <- d
	}
}

func (c collector) Collect(ch chan<- prometheus.Metric) {
	snap := c.s.Snapshot()
	for _, a := range []devices.Availability{devices.AvailAvailable, devices.AvailUnavailable, devices.AvailUnknown} {
		ch <- prometheus.MustNewConstMetric(descCapabilities, prometheus.GaugeValue, float64(snap.Capabilities[a]), string(a))
	}
	c.s.counterMu.Lock()
	restarts := make(map[string]uint64, len(c.s.restarts))
	for k, v := range c.s.restarts {
		restarts[k] = v
	}
	commands := make(map[string]uint64, len(c.s.commands))
	for k, v := range c.s.commands {
		commands[k] = v
	}
	c.s.counterMu.Unlock()
	listed := map[string]bool{}
	for _, p := range snap.Plugins {
		listed[p.ID] = true
		up := 0.0
		if p.Enabled && p.Status == plugins.StatusReady {
			up = 1
		}
		ch <- prometheus.MustNewConstMetric(descPluginUp, prometheus.GaugeValue, up, p.ID)
		ch <- prometheus.MustNewConstMetric(descPluginRestarts, prometheus.CounterValue, float64(restarts[p.ID]), p.ID)
	}
	for id, n := range restarts { // plugins no longer listed keep their counter
		if !listed[id] {
			ch <- prometheus.MustNewConstMetric(descPluginRestarts, prometheus.CounterValue, float64(n), id)
		}
	}
	for r, n := range commands {
		ch <- prometheus.MustNewConstMetric(descCommands, prometheus.CounterValue, float64(n), r)
	}
	type ks struct{ kind, severity string }
	problems := map[ks]int{}
	for _, p := range snap.Problems {
		problems[ks{p.Kind, p.Severity}]++
	}
	keys := make([]ks, 0, len(problems))
	for k := range problems {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b ks) int {
		if a.kind != b.kind {
			if a.kind < b.kind {
				return -1
			}
			return 1
		}
		if a.severity < b.severity {
			return -1
		}
		if a.severity > b.severity {
			return 1
		}
		return 0
	})
	for _, k := range keys {
		ch <- prometheus.MustNewConstMetric(descProblems, prometheus.GaugeValue, float64(problems[k]), k.kind, k.severity)
	}
	var dropped uint64
	if c.dropped != nil {
		dropped = c.dropped()
	}
	ch <- prometheus.MustNewConstMetric(descDropped, prometheus.CounterValue, float64(dropped))
}

// MetricsHandler serves the Prometheus metrics of s in the text format,
// from a private registry (never the global default): the smarthome_*
// metrics plus the Go runtime's. dropped is the bus's dropped event
// counter. Access control is the caller's (API: tokens with scope.metrics).
// With a non-nil mqtt the broker's metrics are exposed too.
func MetricsHandler(s *Service, dropped func() uint64, mqtt ...MQTTStats) http.Handler {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collector{s: s, dropped: dropped}, collectors.NewGoCollector())
	for _, b := range mqtt {
		if b != nil {
			reg.MustRegister(mqttCollector{b: b})
		}
	}
	return promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg})
}
