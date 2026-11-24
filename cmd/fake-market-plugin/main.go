// Command fake-market-plugin is the program of the marketplace plugin of
// the end-to-end tests (e2e/market.spec.ts; manifest and page in
// e2e/fixtures/market/plugin). It has no devices and one action, hello,
// which its sandboxed page calls.
package main

import (
	"context"
	"encoding/json"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

type handler struct{}

func (handler) Start(context.Context, *pluginsdk.Client, json.RawMessage) error { return nil }

func (handler) Command(context.Context, string, string, map[string]any) error {
	return pluginsdk.Errorf("unknown_capability", "no devices")
}

func (handler) Action(_ context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	if action != "hello" {
		return nil, pluginsdk.Errorf("unknown_action", "no action %q", action)
	}
	var in struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(payload, &in)
	return json.Marshal(map[string]string{"greeting": "Hallo " + in.Name + " vom Marktplatz-Plugin"})
}

func (handler) Snapshot(context.Context, string) ([]byte, string, error) {
	return nil, "", pluginsdk.Errorf("unknown_capability", "no cameras")
}

func (handler) ConfigChanged(context.Context, json.RawMessage) error { return nil }

func main() { pluginsdk.Run("e2e-markt", handler{}) }
