package plugins

import (
	"context"
	"slices"
)

// ReservedMQTTTopics returns the MQTT topic prefixes the installed plugins
// use (running or not): their manifests' mqtt_topics and the ones in effect
// through their configuration (base_topic replaces the first), computed by
// the same logic as the plugins' broker accounts. Rules do not publish there.
func (h *Host) ReservedMQTTTopics(ctx context.Context) []string {
	h.mu.Lock()
	type entry struct {
		man    Manifest
		active []string
	}
	var list []entry
	for _, p := range h.plugins {
		list = append(list, entry{p.man, slices.Clone(p.topics)})
	}
	h.mu.Unlock()
	var out []string
	for _, e := range list {
		out = append(out, e.man.MQTTTopics...)
		out = append(out, e.active...)
		if len(e.man.MQTTTopics) == 0 {
			continue
		}
		cfg, err := h.pluginConfig(ctx, e.man.ID)
		if err != nil {
			continue
		}
		out = append(out, h.mqttTopics(e.man, cfg)...)
	}
	return out
}
