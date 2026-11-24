// Command plugin-simulator is the simulator plugin: fake devices for
// development and automated tests. See plugins/simulator/plugin.yaml.
package main

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

type handler struct {
	sim *simulator
}

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, config json.RawMessage) error {
	h.sim = newSimulator(c)
	// Handed on by the core only when set to 1 (launcher.EnvTestHooks).
	h.sim.testHooks = os.Getenv("SMARTHOME_TEST_HOOKS") == "1"
	// The config (failure mode) applies before the first report.
	if err := h.sim.applyConfig(config); err != nil {
		return err
	}
	for _, d := range h.sim.devices() {
		if err := c.UpsertDevice(d); err != nil {
			return err
		}
	}
	if err := h.sim.reportAll(); err != nil {
		return err
	}
	go h.sim.runEvents(ctx)
	return nil
}

func (h *handler) Command(ctx context.Context, extCapID, name string, args map[string]any) error {
	return h.sim.command(ctx, extCapID, name, args)
}

func (h *handler) Action(ctx context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	return h.sim.action(ctx, action, payload)
}

func (h *handler) Snapshot(ctx context.Context, extCapID string) ([]byte, string, error) {
	return h.sim.snapshot(ctx, extCapID)
}

// Stream makes the handler a pluginsdk.Streamer.
func (h *handler) Stream(ctx context.Context, extCapID string) (pluginsdk.StreamSource, error) {
	return h.sim.stream(ctx, extCapID)
}

func (h *handler) ConfigChanged(_ context.Context, config json.RawMessage) error {
	return h.sim.applyConfig(config)
}

// runEvents calls tick every event_interval_seconds (0 = never) until ctx
// ends; a changed interval takes effect at once.
func (s *simulator) runEvents(ctx context.Context) {
	for {
		var fire <-chan time.Time
		timer := time.NewTimer(time.Hour)
		timer.Stop()
		if iv := s.interval(); iv > 0 {
			timer.Reset(time.Duration(iv) * time.Second)
			fire = timer.C
		}
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.wake:
			timer.Stop()
		case <-fire:
			s.tick()
		}
	}
}

func main() { pluginsdk.Run("simulator", &handler{}) }
