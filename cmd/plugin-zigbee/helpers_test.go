package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// The fixtures in testdata are hand-authored from knowledge of Zigbee2MQTT
// 2.x's bridge/devices format, not captured from real devices.

func fixtureBytes(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fixture(t testing.TB, name string) z2mDevice {
	t.Helper()
	var d z2mDevice
	if err := json.Unmarshal(fixtureBytes(t, name), &d); err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	return d
}

// devicesPayload is a bridge/devices payload of the named fixtures (and
// the coordinator).
func devicesPayload(t testing.TB, names ...string) []byte {
	t.Helper()
	list := []json.RawMessage{fixtureBytes(t, "coordinator")}
	for _, n := range names {
		list = append(list, fixtureBytes(t, n))
	}
	b, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func capByID(t testing.TB, d pluginsdk.Device, id string) pluginsdk.Capability {
	t.Helper()
	for _, c := range d.Capabilities {
		if c.ExternalID == id {
			return c
		}
	}
	var ids []string
	for _, c := range d.Capabilities {
		ids = append(ids, c.ExternalID)
	}
	t.Fatalf("no capability %s in %v", id, ids)
	return pluginsdk.Capability{}
}

func bindingByID(t testing.TB, bs []binding, id string) binding {
	t.Helper()
	for _, b := range bs {
		if b.CapID == id {
			return b
		}
	}
	t.Fatalf("no binding %s", id)
	return binding{}
}

func capIDs(d pluginsdk.Device) []string {
	var ids []string
	for _, c := range d.Capabilities {
		ids = append(ids, c.ExternalID)
	}
	slices.Sort(ids)
	return ids
}

// stateRec is one reported state; Reported is nil if none was given.
type stateRec struct {
	ID       string
	Avail    pluginsdk.Availability
	Reason   string
	Reported map[string]any
}

// recSink records what the bridge reports.
type recSink struct {
	mu      sync.Mutex
	devices []pluginsdk.Device
	states  []stateRec
	logs    []string
}

func (r *recSink) UpsertDevice(d pluginsdk.Device) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.devices = append(r.devices, d)
	return nil
}

func (r *recSink) StateWithReason(id string, a pluginsdk.Availability, reason string, reported any) error {
	var m map[string]any
	if reported != nil {
		b, err := json.Marshal(reported)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &m); err != nil {
			return err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, stateRec{id, a, reason, m})
	return nil
}

func (r *recSink) Logf(level, format string, args ...any) {}

func (r *recSink) upserts() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.devices)
}

// last returns the last state reported for a capability.
func (r *recSink) last(id string) (stateRec, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.states) - 1; i >= 0; i-- {
		if r.states[i].ID == id {
			return r.states[i], true
		}
	}
	return stateRec{}, false
}

// forCap returns all states reported for id.
func (r *recSink) forCap(id string) []stateRec {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []stateRec
	for _, s := range r.states {
		if s.ID == id {
			out = append(out, s)
		}
	}
	return out
}

func (r *recSink) mark() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.states)
}

func (r *recSink) after(n int) []stateRec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]stateRec(nil), r.states[n:]...)
}

// pubRec records published messages.
type pubRec struct {
	mu   sync.Mutex
	msgs []struct{ Topic, Payload string }
	err  error
}

func (p *pubRec) Publish(topic string, payload []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	p.msgs = append(p.msgs, struct{ Topic, Payload string }{topic, string(payload)})
	return nil
}

const testBase = "zigbee2mqtt"

// newTestBridge returns a connected bridge on which Zigbee2MQTT is online.
func newTestBridge(t testing.TB, fixtures ...string) (*bridge, *recSink, *pubRec) {
	t.Helper()
	out, pub := &recSink{}, &pubRec{}
	b := newBridge(out, pub, time.Now())
	b.configure(testBase, levelControl)
	b.setConnected(true)
	b.handleMessage(testBase+"/bridge/state", []byte(`{"state":"online"}`), true)
	if len(fixtures) > 0 {
		b.handleMessage(testBase+"/bridge/devices", devicesPayload(t, fixtures...), true)
	}
	return b, out, pub
}

func (b *bridge) feed(name string, payload string) {
	b.handleMessage(testBase+"/"+name, []byte(payload), false)
}

func hasKeys(m map[string]any, keys ...string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

func (b *bridge) isConnected() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.connected
}
