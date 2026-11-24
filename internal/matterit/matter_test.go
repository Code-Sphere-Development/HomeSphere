//go:build matterit

package matterit

import (
	"slices"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

func capTypes(d *pluginpb.Device) map[string]string {
	out := map[string]string{}
	for _, c := range d.GetCapabilities() {
		out[c.GetExternalId()] = c.GetType()
	}
	return out
}

func hasIdentifier(d *pluginpb.Device, kind, value string) bool {
	return slices.ContainsFunc(d.GetIdentifiers(), func(i *pluginpb.Identifier) bool { return i.GetKind() == kind && i.GetValue() == value })
}

func available(a pluginpb.Availability) bool {
	return a == pluginpb.Availability_AVAILABILITY_AVAILABLE
}

// TestMatterPlugin: virtual devices (light, lock, switch with MultiPress,
// temperature sensor) are commissioned by code through the real plugin,
// controlled, report events (also across a restart of the switch), are
// shared with a second controller and decommissioned from ours only.
func TestMatterPlugin(t *testing.T) {
	top := t // processes that outlive a subtest are bound to the whole test
	light := startDevice(t, "light", 5541, 20202021, 3841)
	lock := startDevice(t, "lock", 5542, 20202022, 3842)
	sw := startDevice(t, "switch", 5543, 20202023, 3843)
	sensor := startDevice(t, "sensor", 5544, 20202024, 3844)

	p := startPlugin(t, "plugin")

	if res := p.action("commission", map[string]any{"code": "1234"}, nil); res.GetOk() || res.GetErrorCode() != "invalid_code" {
		t.Fatalf("short code: %v", res)
	}

	lightID, lightName := p.commission(light.code())
	lockID, _ := p.commission(lock.code())
	swID, _ := p.commission(sw.code())
	sensorID, _ := p.commission(sensor.code())
	if lightName != "Virtual light" {
		t.Errorf("light name = %q", lightName)
	}

	t.Run("devices", func(t *testing.T) {
		want := map[string]map[string]string{
			lightID:  {lightID + "/1/light": "light"},
			lockID:   {lockID + "/1/lock": "lock"},
			swID:     {swID + "/1/button": "event"},
			sensorID: {sensorID + "/1/temperature": "sensor"},
		}
		for id, caps := range want {
			waitFor(t, "device "+id, 20*time.Second, func() bool { return p.device(id) != nil })
			d := p.device(id)
			got := capTypes(d)
			for c, typ := range caps {
				if got[c] != typ {
					t.Errorf("device %s: capability %s = %q, want %q (all: %v)", id, c, got[c], typ, got)
				}
			}
		}
		if d := p.device(lightID); !hasIdentifier(d, "serial", "SN-light-0001") || !hasIdentifier(d, "matter", "65521:32769:uid-light-0001") {
			t.Errorf("light identifiers = %v", d.GetIdentifiers())
		}
	})

	t.Run("light turn_on", func(t *testing.T) {
		from, devFrom := p.mark(), light.mark()
		if r := p.command(lightID+"/1/light", "turn_on", nil); !r.GetOk() {
			t.Fatalf("turn_on: %s %s", r.GetErrorCode(), r.GetMessage())
		}
		light.waitLine("on", devFrom, 10*time.Second, func(m map[string]any) bool { return m["onOff"] == true })
		p.waitState("light on", from, lightID+"/1/light", 10*time.Second, func(a pluginpb.Availability, _ string, r map[string]any) bool {
			return available(a) && r["on"] == true
		})
	})

	t.Run("lock", func(t *testing.T) {
		from, devFrom := p.mark(), lock.mark()
		if r := p.command(lockID+"/1/lock", "unlock", nil); !r.GetOk() {
			t.Fatalf("unlock: %s %s", r.GetErrorCode(), r.GetMessage())
		}
		lock.waitLine("unlocked", devFrom, 10*time.Second, func(m map[string]any) bool { return m["locked"] == false })
		p.waitState("unlocked", from, lockID+"/1/lock", 10*time.Second, func(a pluginpb.Availability, _ string, r map[string]any) bool {
			return available(a) && r["locked"] == false
		})
		from, devFrom = p.mark(), lock.mark()
		if r := p.command(lockID+"/1/lock", "lock", nil); !r.GetOk() {
			t.Fatalf("lock: %s %s", r.GetErrorCode(), r.GetMessage())
		}
		lock.waitLine("locked", devFrom, 10*time.Second, func(m map[string]any) bool { return m["locked"] == true })
		p.waitState("locked", from, lockID+"/1/lock", 10*time.Second, func(a pluginpb.Availability, _ string, r map[string]any) bool {
			return available(a) && r["locked"] == true
		})
	})

	t.Run("sensor", func(t *testing.T) {
		from := p.mark()
		sensor.send(map[string]any{"temperature": 2150})
		p.waitState("21.5 °C", from, sensorID+"/1/temperature", 10*time.Second, func(a pluginpb.Availability, _ string, r map[string]any) bool {
			return available(a) && r["value"] == 21.5
		})
	})

	btn := swID + "/1/button"
	eventAfter := func(t *testing.T, what string, from int, timeout time.Duration, name string, minSeq float64) float64 {
		t.Helper()
		r := p.waitState(what, from, btn, timeout, func(a pluginpb.Availability, _ string, r map[string]any) bool {
			seq, _ := r["seq"].(float64)
			return available(a) && r["event"] == name && seq > minSeq
		})
		if len(r) != 2 {
			t.Errorf("event state %v: want only event and seq", r)
		}
		return r["seq"].(float64)
	}

	var lastSeq float64
	t.Run("double press", func(t *testing.T) {
		from := p.mark()
		sw.send(map[string]any{"press": 2})
		lastSeq = eventAfter(t, "double_press", from, 15*time.Second, "double_press", 0)
		// the same event twice: a second update with a higher seq
		from = p.mark()
		sw.send(map[string]any{"press": 2})
		lastSeq = eventAfter(t, "second double_press", from, 15*time.Second, "double_press", lastSeq)
		// no stray press from the InitialPress events
		for _, ev := range p.events(btn, from) {
			if ev != "double_press" {
				t.Errorf("unexpected event %q", ev)
			}
		}
	})

	countEvents := func(from int, name string) int {
		n := 0
		for _, ev := range p.events(btn, from) {
			if ev == name {
				n++
			}
		}
		return n
	}

	t.Run("presses during a device restart arrive after reconnect", func(t *testing.T) {
		from := p.mark()
		sw.send(map[string]any{"press": 1})
		lastSeq = eventAfter(t, "press before restart", from, 15*time.Second, "press", lastSeq)
		from = p.mark()
		sw.stop()
		// the plugin notices: the subscription is gone
		p.waitState("no_response", from, btn, 3*time.Minute, func(a pluginpb.Availability, reason string, _ map[string]any) bool {
			return a == pluginpb.Availability_AVAILABILITY_UNAVAILABLE && reason == "no_response"
		})
		// The switch is pressed twice before it is back online: the events
		// exist before the plugin can resubscribe, so only the resubscription
		// from the last event number on can deliver them.
		from = p.mark()
		sw.startWith(2)
		lastSeq = eventAfter(t, "double_press after reconnect", from, 2*time.Minute, "double_press", lastSeq)
		time.Sleep(2 * time.Second)
		if n := countEvents(from, "double_press"); n != 1 {
			t.Errorf("double_press reported %d times, want once (%v)", n, p.events(btn, from))
		}
	})

	t.Run("presses while the plugin is down arrive after its restart; no stale lock state", func(t *testing.T) {
		p.shutdown()
		devFrom := sw.mark()
		sw.send(map[string]any{"press": 2})
		sw.waitLine("pressed", devFrom, 10*time.Second, func(m map[string]any) bool { return m["done"] != nil })
		// the lock is opened locally while nobody watches (it was locked before)
		devFrom = lock.mark()
		lock.send(map[string]any{"locked": false})
		lock.waitLine("unlocked locally", devFrom, 10*time.Second, func(m map[string]any) bool { return m["locked"] == false })
		time.Sleep(time.Second) // the multi-press sequence completes on the device

		p = startPluginIn(top, "plugin", p.dataDir)
		from := 0 // everything the restarted plugin sent
		lastSeq = eventAfter(t, "double_press after the plugin restart", from, 2*time.Minute, "double_press", lastSeq)
		p.waitState("lock unlocked after the restart", from, lockID+"/1/lock", time.Minute, func(a pluginpb.Availability, _ string, r map[string]any) bool {
			return available(a) && r["locked"] == false
		})
		time.Sleep(2 * time.Second)
		if n := countEvents(from, "double_press"); n != 1 {
			t.Errorf("double_press reported %d times after the restart, want once (%v)", n, p.events(btn, from))
		}
		for _, r := range p.states(lockID+"/1/lock", from, pluginpb.Availability_AVAILABILITY_AVAILABLE) {
			if r["locked"] != false {
				t.Errorf("lock reported available with %v after the restart: stale state from before", r)
			}
		}
	})

	t.Run("share and decommission only our fabric", func(t *testing.T) {
		var w struct {
			ManualCode string `json:"manual_code"`
			QRCode     string `json:"qr_code"`
			ExpiresAt  string `json:"expires_at"`
		}
		if r := p.action("open_commissioning_window", map[string]any{"node_id": lightID}, &w); !r.GetOk() {
			t.Fatalf("open_commissioning_window: %s", r.GetErrorCode())
		}
		if len(w.ManualCode) != 11 || w.QRCode[:3] != "MT:" || w.ExpiresAt == "" {
			t.Fatalf("window = %+v", w)
		}
		other := startPlugin(t, "other")
		devFrom := light.mark()
		otherID, _ := other.commission(w.QRCode)
		light.waitLine("two fabrics", devFrom, 20*time.Second, func(m map[string]any) bool { return m["fabrics"] == float64(2) })

		var nodes []struct {
			NodeID    string `json:"node_id"`
			Name      string `json:"name"`
			Serial    string `json:"serial"`
			Reachable bool   `json:"reachable"`
			Fabrics   []struct {
				Label    string `json:"label"`
				VendorID int    `json:"vendor_id"`
			} `json:"fabrics"`
		}
		if r := p.action("list_nodes", map[string]any{}, &nodes); !r.GetOk() {
			t.Fatalf("list_nodes: %s", r.GetErrorCode())
		}
		var names []string
		for _, n := range nodes {
			names = append(names, n.Name)
			if n.NodeID == lightID && len(n.Fabrics) != 2 {
				t.Errorf("light fabrics = %+v, want 2", n.Fabrics)
			}
		}
		if !slices.IsSorted(names) || len(nodes) != 4 {
			t.Errorf("list_nodes names = %v", names)
		}

		from := p.mark()
		devFrom = light.mark()
		if r := p.action("decommission", map[string]any{"node_id": lightID}, nil); !r.GetOk() {
			t.Fatalf("decommission: %s", r.GetErrorCode())
		}
		light.waitLine("one fabric left", devFrom, 20*time.Second, func(m map[string]any) bool { return m["fabrics"] == float64(1) })
		p.waitMsg("device removed", from, 10*time.Second, func(m *pluginpb.PluginMessage) bool { return m.GetRemoveDevice().GetExternalDeviceId() == lightID })
		// the other controller still controls the light
		devFrom = light.mark()
		if r := other.command(otherID+"/1/light", "turn_off", nil); !r.GetOk() {
			t.Fatalf("other turn_off: %s %s", r.GetErrorCode(), r.GetMessage())
		}
		light.waitLine("off via the other fabric", devFrom, 10*time.Second, func(m map[string]any) bool { return m["onOff"] == false })
	})
}
