// Command plugin-zigbee connects to Zigbee2MQTT over MQTT and mirrors its
// devices, states and events (see plugins/zigbee/plugin.yaml). In mode
// builtin Zigbee2MQTT runs next to the plugin on the core's broker, in mode
// external the plugin uses an existing Zigbee2MQTT instance.
package main

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"smarthome/pkg/pluginsdk"
)

type handler struct {
	mu     sync.Mutex
	b      *bridge
	conn   *mqttConn
	cur    connection // of conn
	access func() (url, user, pass string, ok bool)
	out    sink
}

func main() { pluginsdk.Run("zigbee", &handler{}) }

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, config json.RawMessage) error {
	return h.start(ctx, c, c.MQTT, config)
}

// start sets the bridge up and returns at once, so the plugin reports Ready
// while the broker is still unreachable; the MQTT client keeps trying in
// the background. Without a valid configuration it waits for ConfigChanged.
func (h *handler) start(ctx context.Context, out sink, access func() (string, string, string, bool), raw json.RawMessage) error {
	h.mu.Lock()
	h.out, h.access = out, access
	h.b = newBridge(out, h, time.Now())
	h.mu.Unlock()
	go func() {
		<-ctx.Done()
		h.stop()
	}()
	if err := h.apply(raw); err != nil {
		out.Logf("error", "Zigbee plugin not started: %v", err)
	}
	return nil
}

// apply (re)configures the bridge; the MQTT connection is only replaced if
// its parameters changed (the level takes effect at once).
func (h *handler) apply(raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	conn, err := connectionFor(cfg, h.access)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.b.configure(cfg.BaseTopic, cfg.Level)
	if h.conn != nil && h.cur == conn {
		return nil
	}
	if h.conn != nil {
		h.conn.Close()
		h.b.setConnected(false)
	}
	h.cur = conn
	h.conn = dialMQTT(conn, mqttHandlers{
		OnMessage: h.b.handleMessage,
		OnUp:      func() { h.b.setConnected(true) },
		OnDown:    func() { h.b.setConnected(false) },
		Logf:      h.out.Logf,
	})
	return nil
}

func (h *handler) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conn != nil {
		h.conn.Close()
		h.conn = nil
	}
}

// Publish sends through the current MQTT connection.
func (h *handler) Publish(topic string, payload []byte) error {
	h.mu.Lock()
	c := h.conn
	h.mu.Unlock()
	if c == nil {
		return pluginsdk.ErrUnavailable
	}
	return c.Publish(topic, payload)
}

func (h *handler) Command(_ context.Context, extCapID, name string, args map[string]any) error {
	return h.b.command(extCapID, name, args)
}

func (h *handler) Action(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	return nil, pluginsdk.Errorf("unknown_action", "the Zigbee plugin has no actions yet")
}

func (h *handler) Snapshot(context.Context, string) ([]byte, string, error) {
	return nil, "", pluginsdk.Errorf("unsupported", "the Zigbee plugin has no snapshots")
}

func (h *handler) ConfigChanged(_ context.Context, config json.RawMessage) error {
	return h.apply(config)
}
