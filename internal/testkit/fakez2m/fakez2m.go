// Package fakez2m is a stand-in for Zigbee2MQTT 2.x on an MQTT broker, for
// plugin tests and for running the stack without Zigbee hardware (see
// cmd/fake-z2m). It publishes the retained bridge topics for its fixture
// devices, answers bridge/request/* like Zigbee2MQTT ({"data":…,"status":
// "ok"|"error","error":…,"transaction":…}) and echoes <name>/set as state.
package fakez2m

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"
)

// Request is a message the fake received for processing: a
// bridge/request/* or a <name>/set. Topic is relative to the base topic.
type Request struct {
	Topic   string
	Payload json.RawMessage
}

// Fake is a fake Zigbee2MQTT instance.
type Fake struct {
	url, user, pass, base string

	mu      sync.Mutex
	devices []map[string]any // bridge/devices entries (without the coordinator)
	names   map[string]bool
	state   map[string]map[string]any
	offline map[string]bool
	reqs    []Request
	fail    map[string]string        // topic suffix -> error for the next match
	delay   map[string]time.Duration // topic suffix -> answer delay
	c       paho.Client
}

// New returns a fake that connects to brokerURL with the given credentials
// and uses base as the base topic. Each fixture is a Zigbee2MQTT device
// object or a JSON list of them (entries of bridge/devices).
func New(brokerURL, user, pass, base string, fixtures ...[]byte) *Fake {
	f := &Fake{url: brokerURL, user: user, pass: pass, base: base, names: map[string]bool{},
		state: map[string]map[string]any{}, offline: map[string]bool{},
		fail: map[string]string{}, delay: map[string]time.Duration{}}
	for _, raw := range fixtures {
		var list []map[string]any
		if err := json.Unmarshal(raw, &list); err != nil {
			var one map[string]any
			if err := json.Unmarshal(raw, &one); err != nil {
				panic("fakez2m: fixture is neither a device nor a list of devices: " + err.Error())
			}
			list = []map[string]any{one}
		}
		for _, d := range list {
			if d["type"] == "Coordinator" {
				continue
			}
			f.devices = append(f.devices, d)
			if n, ok := d["friendly_name"].(string); ok {
				f.names[n] = true
				f.state[n] = map[string]any{}
			}
		}
	}
	return f
}

// Start connects, subscribes and publishes the retained bridge topics; it
// returns once connected (or fails after 10 s). The fake reconnects on its
// own, republishing everything like Zigbee2MQTT after a broker restart.
// It stops when ctx ends.
func (f *Fake) Start(ctx context.Context) error {
	up := make(chan struct{}, 1)
	o := paho.NewClientOptions().AddBroker(f.url).SetClientID(fmt.Sprintf("fake-z2m-%d", time.Now().UnixNano())).
		SetCleanSession(true).SetAutoReconnect(true).SetConnectRetry(true).
		SetConnectRetryInterval(time.Second).SetMaxReconnectInterval(2 * time.Second).
		SetKeepAlive(5 * time.Second).SetPingTimeout(3 * time.Second)
	if f.user != "" {
		o.SetUsername(f.user).SetPassword(f.pass)
	}
	o.SetBinaryWill(f.topic("bridge/state"), []byte(`{"state":"offline"}`), 1, true)
	o.SetOnConnectHandler(func(c paho.Client) {
		c.Subscribe(f.topic("#"), 1, f.onMessage)
		f.publishInitial(c)
		select {
		case up <- struct{}{}:
		default:
		}
	})
	c := paho.NewClient(o)
	f.mu.Lock()
	f.c = c
	f.mu.Unlock()
	c.Connect()
	select {
	case <-up:
	case <-time.After(10 * time.Second):
		return errors.New("fakez2m: could not connect to the broker")
	case <-ctx.Done():
		return ctx.Err()
	}
	go func() {
		<-ctx.Done()
		f.Stop()
	}()
	return nil
}

// Stop publishes the bridge as offline (like a clean Zigbee2MQTT
// shutdown) and disconnects.
func (f *Fake) Stop() {
	f.mu.Lock()
	c := f.c
	f.c = nil
	f.mu.Unlock()
	if c == nil {
		return
	}
	if c.IsConnectionOpen() {
		c.Publish(f.topic("bridge/state"), 1, true, `{"state":"offline"}`).WaitTimeout(2 * time.Second)
	}
	c.Disconnect(250)
}

func (f *Fake) topic(rest string) string { return f.base + "/" + rest }

func (f *Fake) client() paho.Client {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.c
}

// publish sends a message and returns its token (nil if it could not be
// sent).
func (f *Fake) publish(c paho.Client, rest string, retained bool, v any) paho.Token {
	if c == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return c.Publish(f.topic(rest), 1, retained, b)
}

func (f *Fake) publishInitial(c paho.Client) {
	f.mu.Lock()
	devices := []any{map[string]any{"ieee_address": "0x00124b0012345678", "type": "Coordinator", "network_address": 0,
		"supported": true, "disabled": false, "friendly_name": "Coordinator", "interview_state": "SUCCESSFUL",
		"definition": nil, "power_source": "Mains (single phase)"}}
	for _, d := range f.devices {
		devices = append(devices, d)
	}
	offline := map[string]bool{}
	for n, v := range f.offline {
		offline[n] = v
	}
	var names []string
	for n := range f.names {
		names = append(names, n)
	}
	f.mu.Unlock()
	sort.Strings(names)
	toks := []paho.Token{
		f.publish(c, "bridge/state", true, map[string]string{"state": "online"}),
		f.publish(c, "bridge/info", true, map[string]any{"version": "2.0.0", "commit": "fake", "permit_join": false,
			"coordinator": map[string]any{"type": "fake", "ieee_address": "0x00124b0012345678"}}),
		f.publish(c, "bridge/devices", true, devices),
	}
	for _, n := range names {
		toks = append(toks, f.publish(c, n+"/availability", true, map[string]string{"state": availWord(!offline[n])}))
	}
	// Wait for the broker's acknowledgement: the retained messages are in
	// place when Start returns (a client subscribing right after sees them).
	for _, t := range toks {
		if t != nil {
			t.WaitTimeout(5 * time.Second)
		}
	}
}

func availWord(online bool) string {
	if online {
		return "online"
	}
	return "offline"
}

// SetAvailability publishes the retained availability of a device.
func (f *Fake) SetAvailability(name string, online bool) {
	f.mu.Lock()
	f.offline[name] = !online
	f.mu.Unlock()
	f.publish(f.client(), name+"/availability", true, map[string]string{"state": availWord(online)})
}

// Press publishes an action of a device (and, like Zigbee2MQTT, the empty
// action right after it).
func (f *Fake) Press(name, action string) {
	st := f.merged(name, nil)
	c := f.client()
	st["action"] = action
	f.publish(c, name, false, st)
	st2 := f.merged(name, nil)
	st2["action"] = ""
	f.publish(c, name, false, st2)
}

// Report merges state into the device's state and publishes it.
func (f *Fake) Report(name string, state map[string]any) {
	f.publish(f.client(), name, false, f.merged(name, state))
}

// merged applies update to the device state and returns a copy.
func (f *Fake) merged(name string, update map[string]any) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur := f.state[name]
	if cur == nil {
		cur = map[string]any{}
		f.state[name] = cur
	}
	for k, v := range update {
		cur[k] = v
	}
	out := make(map[string]any, len(cur)+1)
	for k, v := range cur {
		out[k] = v
	}
	return out
}

// Requests returns the bridge/request/* and <name>/set messages received so
// far, in order.
func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.reqs...)
}

// FailNext makes the next request or set whose topic ends with topicSuffix
// fail: a request is answered with status "error" and the message err, a
// set is not echoed.
func (f *Fake) FailNext(topicSuffix, err string) {
	f.mu.Lock()
	f.fail[topicSuffix] = err
	f.mu.Unlock()
}

// Delay delays the answer (or echo) to every request or set whose topic
// ends with topicSuffix.
func (f *Fake) Delay(topicSuffix string, d time.Duration) {
	f.mu.Lock()
	f.delay[topicSuffix] = d
	f.mu.Unlock()
}

// takeRules records the request and returns the failure (if any) and the
// delay configured for its topic.
func (f *Fake) takeRules(rest string, payload []byte) (failMsg string, failed bool, delay time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, Request{Topic: rest, Payload: append(json.RawMessage(nil), payload...)})
	for suffix, msg := range f.fail {
		if strings.HasSuffix(rest, suffix) {
			delete(f.fail, suffix)
			failMsg, failed = msg, true
		}
	}
	for suffix, d := range f.delay {
		if strings.HasSuffix(rest, suffix) {
			delay = d
		}
	}
	return
}

func (f *Fake) onMessage(c paho.Client, m paho.Message) {
	rest, ok := strings.CutPrefix(m.Topic(), f.base+"/")
	if !ok || m.Retained() {
		return
	}
	payload := append([]byte(nil), m.Payload()...)
	switch {
	case strings.HasPrefix(rest, "bridge/request/"):
		failMsg, failed, delay := f.takeRules(rest, payload)
		time.AfterFunc(delay, func() { f.respond(c, rest, payload, failMsg, failed) })
	case strings.HasSuffix(rest, "/set"):
		name := strings.TrimSuffix(rest, "/set")
		f.mu.Lock()
		known := f.names[name]
		f.mu.Unlock()
		if !known {
			return
		}
		failMsg, failed, delay := f.takeRules(rest, payload)
		_ = failMsg
		if failed {
			return
		}
		var update map[string]any
		if json.Unmarshal(payload, &update) != nil {
			return
		}
		time.AfterFunc(delay, func() { f.echo(c, name, update) })
	}
}

// echo applies a set to the device state and publishes it (a TOGGLE flips
// the state).
func (f *Fake) echo(c paho.Client, name string, update map[string]any) {
	f.mu.Lock()
	cur := f.state[name]
	for k, v := range update {
		if s, ok := v.(string); ok && strings.EqualFold(s, "TOGGLE") {
			if old, _ := cur[k].(string); strings.EqualFold(old, "ON") {
				update[k] = "OFF"
			} else {
				update[k] = "ON"
			}
		}
	}
	f.mu.Unlock()
	f.publish(c, name, false, f.merged(name, update))
}

func (f *Fake) respond(c paho.Client, rest string, payload []byte, failMsg string, failed bool) {
	var req map[string]any
	_ = json.Unmarshal(payload, &req) // not an object: no data, no transaction
	resp := map[string]any{"data": map[string]any{}, "status": "ok"}
	if data := cloneWithout(req, "transaction"); len(data) > 0 {
		resp["data"] = data
	}
	if failed {
		resp["status"], resp["error"] = "error", failMsg
		resp["data"] = map[string]any{}
	}
	if tx, ok := req["transaction"]; ok {
		resp["transaction"] = tx
	}
	f.publish(c, "bridge/response/"+strings.TrimPrefix(rest, "bridge/request/"), false, resp)
}

func cloneWithout(m map[string]any, key string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if k != key {
			out[k] = v
		}
	}
	return out
}
