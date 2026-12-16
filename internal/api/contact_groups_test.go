package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// TestContactGroupLiveAndReadOnly: a group of windows shows as a window,
// reports "n of m open" over the members the viewer sees, pushes changes over
// the WebSocket, and accepts no commands.
func TestContactGroupLiveAndReadOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, uid := e.signedIn("anna", false)
	_, c1 := e.simDevice("w1", capOf("w1.c", "contact", devices.CapBinarySensor))
	_, c2 := e.simDevice("w2", capOf("w2.c", "contact", devices.CapBinarySensor))
	w1, w2 := c1["w1.c"], c2["w2.c"]
	window := "window"
	for _, id := range []string{w1, w2} {
		if err := e.devices.UpdateCapability(ctx, id, devices.CapabilityPatch{DisplayOverride: &window}); err != nil {
			t.Fatal(err)
		}
	}
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: w1, Level: policy.LevelView})
	g, err := e.devices.CreateGroup(ctx, "Fenster", "", "", []string{w1, w2})
	if err != nil {
		t.Fatal(err)
	}
	gd, _ := e.devices.GetDevice(ctx, g.ID)
	gcap := gd.Capabilities[0].ID

	r := b.do("GET", "/api/v1/devices/"+g.ID, nil)
	if r.status != 200 {
		t.Fatalf("group: %d %s", r.status, r.raw)
	}
	c := r.body["capabilities"].([]any)[0].(map[string]any)
	if c["type"] != "binary_sensor" || c["display_type"] != "window" {
		t.Fatalf("group capability %s", r.raw)
	}
	if cmds, ok := c["commands"].([]any); !ok || len(cmds) != 0 {
		t.Fatalf("commands %v", c["commands"])
	}

	ws := b.ws()
	ws.subscribe(1, gcap)
	// the member the user cannot see opens: nothing arrives
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "w2.c", devices.AvailAvailable, "", json.RawMessage(`{"on":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	if msgs := ws.collect(300 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("hidden member change visible: %v", msgs)
	}
	ws = b.ws()
	ws.subscribe(1, gcap)
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "w1.c", devices.AvailAvailable, "", json.RawMessage(`{"on":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	msgs := ws.collect(500 * time.Millisecond)
	if len(msgs) == 0 {
		t.Fatal("no group state")
	}
	last := msgs[len(msgs)-1]["reported"].(map[string]any)
	if msgs[len(msgs)-1]["capability_id"] != gcap || last["on"] != true || last["on_count"] != float64(1) || last["member_count"] != float64(1) {
		t.Fatalf("last group state %v", msgs[len(msgs)-1])
	}

	r = b.do("POST", "/api/v1/capabilities/"+gcap+"/command", map[string]any{"name": "turn_off"})
	if r.status == 200 {
		t.Fatalf("a contact group accepted a command: %s", r.raw)
	}
}
