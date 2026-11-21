// Command fakeplugin is the test plugin of the plugin host tests. It reports
// one device "dev1" with a switch capability "cap1" and answers commands by
// reporting the new state. Environment variables change its behaviour:
//
//	FAKE_WRITE_MQTT=1    Start writes the Welcome's MQTT access (JSON, or "none") to <data>/mqtt.json
//	FAKE_HANG_START=1    Start blocks until shutdown; never Ready
//	FAKE_HANG_COMMAND=1  Command blocks until shutdown
//	FAKE_CRASH=once      exit(3) shortly after Ready, on the first run only
//	                     (a marker file in the data directory remembers it)
//	FAKE_CRASH=always    exit(3) shortly after Ready, on every run
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"smarthome/pkg/pluginsdk"
)

type handler struct {
	c *pluginsdk.Client
}

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, config json.RawMessage) error {
	h.c = c
	if os.Getenv("FAKE_WRITE_MQTT") == "1" {
		out := []byte("none")
		if url, user, pass, ok := c.MQTT(); ok {
			out, _ = json.Marshal(map[string]string{"url": url, "username": user, "password": pass})
		}
		if err := os.WriteFile(filepath.Join(os.Getenv("SMARTHOME_PLUGIN_DATA"), "mqtt.json"), out, 0o600); err != nil {
			return err
		}
	}
	if os.Getenv("FAKE_HANG_START") == "1" {
		<-ctx.Done()
		return ctx.Err()
	}
	err := c.UpsertDevice(pluginsdk.Device{
		ExternalID: "dev1",
		Name:       "Fake Switch",
		Capabilities: []pluginsdk.Capability{
			{ExternalID: "cap1", Key: "power", Name: "Power", Type: pluginsdk.TypeSwitch, ConfirmsState: true},
		},
	})
	if err != nil {
		return err
	}
	if err := c.State("cap1", pluginsdk.Available, map[string]any{"on": false}); err != nil {
		return err
	}
	if err := c.Ready(); err != nil {
		return err
	}
	switch os.Getenv("FAKE_CRASH") {
	case "always":
		go crashSoon()
	case "once":
		marker := filepath.Join(os.Getenv("SMARTHOME_PLUGIN_DATA"), "crashed")
		if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
			if err := os.WriteFile(marker, nil, 0o600); err != nil {
				return err
			}
			go crashSoon()
		}
	}
	return nil
}

func crashSoon() {
	time.Sleep(100 * time.Millisecond)
	os.Exit(3)
}

func (h *handler) Command(ctx context.Context, extCapID, name string, args map[string]any) error {
	if os.Getenv("FAKE_HANG_COMMAND") == "1" {
		<-ctx.Done()
		return ctx.Err()
	}
	if extCapID != "cap1" {
		return pluginsdk.Errorf("unknown_capability", "no capability %q", extCapID)
	}
	switch name {
	case "turn_on", "turn_off":
		return h.c.State("cap1", pluginsdk.Available, map[string]any{"on": name == "turn_on"})
	}
	return pluginsdk.Errorf("unknown_command", "no command %q", name)
}

func (h *handler) Action(_ context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	if action == "echo" {
		return payload, nil
	}
	return nil, pluginsdk.Errorf("unknown_action", "no action %q", action)
}

func (h *handler) Snapshot(_ context.Context, extCapID string) ([]byte, string, error) {
	return []byte("snapshot:" + extCapID), "image/png", nil
}

func (h *handler) ConfigChanged(_ context.Context, config json.RawMessage) error {
	h.c.Logf("info", "config changed")
	return nil
}

func main() {
	pluginsdk.Run(os.Getenv("SMARTHOME_PLUGIN_ID"), &handler{})
}
