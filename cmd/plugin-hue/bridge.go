package main

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginutil"
)

// sink is what the bridge reports to (the SDK client).
type sink interface {
	UpsertDevice(pluginsdk.Device) error
	RemoveDevice(extID string) error
	StateWithReason(extCapID string, avail pluginsdk.Availability, reason string, reported any) error
	Logf(level, format string, args ...any)
}

// putter sends a PUT to the bridge's CLIP v2 API (path below /clip/v2).
type putter interface {
	Put(ctx context.Context, path string, body []byte) error
}

// cmdMemo remembers the last commanded values of a light: Hue reports other
// units (mirek, xy clamped to the gamut) and rounding would stop the core
// from confirming the command, so a report that matches the commanded value
// maps back to it. A value is dropped as soon as a report disagrees (changed
// elsewhere), and color and color temperature exclude each other.
type cmdMemo struct {
	brightness *float64
	kelvin     *float64
	mirek      float64
	hex        string
	x, y       float64
}

// devState is what the bridge knows about one reported device.
type devState struct {
	dev      pluginsdk.Device
	bindings []binding
	sig      string // of dev and bindings: what was last upserted
}

// bridge translates between the Hue CLIP v2 resources and the SDK. All its
// methods are safe for concurrent use.
type bridge struct {
	out sink
	put putter
	seq *pluginutil.SeqGen

	// grace is how long a lost connection may stay unnoticed: devices are
	// only reported bridge_offline when the reconnect has not worked by then
	// (a quiet reconnect must not look like an outage; zero: the default).
	grace time.Duration

	mu        sync.Mutex
	connected bool // eventstream open and resources loaded
	offline   bool // the devices were reported unavailable (bridge_offline)
	timer     *time.Timer
	res       resources
	owner     map[string]string // service id -> device id
	devs      map[string]*devState
	caps      map[string]capRef
	memo      map[string]*cmdMemo
}

type capRef struct {
	devID string
	bd    binding
}

func newBridge(out sink, p putter, start time.Time) *bridge {
	return &bridge{out: out, put: p, seq: pluginutil.NewSeqGen(start), res: resources{}, owner: map[string]string{},
		devs: map[string]*devState{}, caps: map[string]capRef{}, memo: map[string]*cmdMemo{}}
}

func (b *bridge) logf(level, format string, args ...any) { b.out.Logf(level, format, args...) }

func (b *bridge) isConnected() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.connected
}

// defaultGrace is the default of bridge.grace.
const defaultGrace = 15 * time.Second

// sync replaces all resources with a fresh snapshot (the stream is open) and
// reports every device and state.
func (b *bridge) sync(res resources) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.res = res
	b.connected, b.offline = true, false
	if b.timer != nil {
		b.timer.Stop()
	}
	b.reindex()
	b.refresh(b.allDeviceIDs())
}

// setConnected(false): the stream is down. Commands fail at once, but the
// devices are only reported unavailable (bridge_offline) when the next sync
// does not come within the grace period.
func (b *bridge) setConnected(up bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if up || !b.connected {
		return // up is only ever set by sync
	}
	b.connected = false
	grace := b.grace
	if grace <= 0 {
		grace = defaultGrace
	}
	var t *time.Timer
	t = time.AfterFunc(grace, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.timer != t || b.connected || b.offline {
			return
		}
		b.offline = true
		for _, id := range b.sortedDevs() {
			b.emit(b.devs[id])
		}
	})
	b.timer = t
}

// clear forgets everything (unpaired or another bridge): all devices are
// removed from the core.
func (b *bridge) clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range b.sortedDevs() {
		if err := b.out.RemoveDevice(id); err != nil {
			b.logf("error", "removing device %s failed: %v", id, err)
		}
	}
	b.res, b.owner = resources{}, map[string]string{}
	b.devs, b.caps, b.memo = map[string]*devState{}, map[string]capRef{}, map[string]*cmdMemo{}
	b.connected, b.offline = false, false
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
}

func (b *bridge) sortedDevs() []string {
	ids := make([]string, 0, len(b.devs))
	for id := range b.devs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// reindex rebuilds the service -> device lookup.
func (b *bridge) reindex() {
	b.owner = map[string]string{}
	for id, d := range b.res["device"] {
		list, _ := d["services"].([]any)
		for _, s := range list {
			if sid, _ := rid(s); sid != "" {
				b.owner[sid] = id
			}
		}
	}
}

// allDeviceIDs lists every device the resources can produce, plus the ones
// reported before (so vanished devices are removed).
func (b *bridge) allDeviceIDs() map[string]bool {
	ids := map[string]bool{}
	for id := range b.res["device"] {
		ids[id] = true
	}
	for id := range b.res["room"] {
		ids[roomDeviceID(id)] = true
	}
	for id := range b.devs {
		ids[id] = true
	}
	return ids
}

// ownerOf returns the device a resource of the given type belongs to.
func (b *bridge) ownerOf(typ, id string) string {
	switch typ {
	case "device":
		return id
	case "room":
		return roomDeviceID(id)
	case "scene":
		if gid, gt := rid(b.res["scene"][id]["group"]); gt == "room" {
			return roomDeviceID(gid)
		}
		return ""
	}
	if d := b.owner[id]; d != "" {
		return d
	}
	d, _ := rid(b.res[typ][id]["owner"])
	return d
}

// refresh maps the given devices again, reports changed definitions
// (removing vanished devices) and the states of all of them.
func (b *bridge) refresh(ids map[string]bool) {
	order := make([]string, 0, len(ids))
	for id := range ids {
		order = append(order, id)
	}
	sort.Strings(order)
	for _, id := range order {
		var (
			dev   pluginsdk.Device
			binds []binding
			ok    bool
		)
		if roomID, isRoom := strings.CutPrefix(id, "room:"); isRoom {
			dev, binds, ok = mapRoom(b.res, roomID)
		} else {
			dev, binds, ok = mapDevice(b.res, id)
		}
		ds := b.devs[id]
		if !ok {
			if ds != nil {
				b.forget(ds)
				if err := b.out.RemoveDevice(id); err != nil {
					b.logf("error", "removing device %s failed: %v", id, err)
				}
			}
			continue
		}
		sigBytes, _ := json.Marshal(struct {
			D pluginsdk.Device
			B []binding
		}{dev, binds})
		if ds == nil {
			ds = &devState{}
			b.devs[id] = ds
		}
		if ds.sig != string(sigBytes) {
			for _, old := range ds.bindings {
				delete(b.caps, old.CapID)
				delete(b.memo, old.CapID)
			}
			ds.dev, ds.bindings, ds.sig = dev, binds, string(sigBytes)
			for _, bd := range binds {
				b.caps[bd.CapID] = capRef{id, bd}
			}
			if err := b.out.UpsertDevice(dev); err != nil {
				b.logf("error", "reporting device %s failed: %v", dev.Name, err)
			}
		}
		b.emit(ds)
	}
}

func (b *bridge) forget(ds *devState) {
	for _, bd := range ds.bindings {
		delete(b.caps, bd.CapID)
		delete(b.memo, bd.CapID)
	}
	delete(b.devs, ds.dev.ExternalID)
}

// hueEvent is one entry of an eventstream message.
type hueEvent struct {
	Type string           `json:"type"` // update, add, delete, error
	Data []map[string]any `json:"data"`
}

// applyEvents applies eventstream events: resources are merged, the affected
// devices reported again, and button presses reported as events.
func (b *bridge) applyEvents(evs []hueEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.connected {
		return
	}
	dirty := map[string]bool{}
	type press struct{ capID, event string }
	var presses []press
	for _, ev := range evs {
		if ev.Type != "update" && ev.Type != "add" && ev.Type != "delete" {
			continue
		}
		for _, obj := range ev.Data {
			id, _ := obj["id"].(string)
			typ, _ := obj["type"].(string)
			if id == "" || typ == "" {
				continue
			}
			before := b.ownerOf(typ, id)
			if before != "" {
				dirty[before] = true
			}
			if typ == "room" {
				// children may change: the old and the new members
				b.markRoomChildren(dirty, id)
			}
			if ev.Type == "delete" {
				delete(b.res[typ], id)
				if typ == "device" || typ == "room" {
					b.reindex()
				}
			} else {
				if b.res[typ] == nil {
					b.res[typ] = map[string]map[string]any{}
				}
				cur := b.res[typ][id]
				if cur == nil || ev.Type == "add" {
					b.res[typ][id] = obj
				} else {
					mergeResource(cur, obj)
				}
				if typ == "device" {
					b.reindex()
				}
				if typ == "button" && ev.Type == "update" && obj["button"] != nil {
					if name, ok := mapButtonEvent(buttonEvent(obj)); ok {
						if c := b.buttonCap(id); c != "" {
							presses = append(presses, press{c, name})
						}
					}
				}
			}
			if o := b.ownerOf(typ, id); o != "" {
				dirty[o] = true
			}
			if typ == "room" {
				b.markRoomChildren(dirty, id)
			}
		}
	}
	b.refresh(dirty)
	for _, p := range presses {
		b.report(p.capID, pluginsdk.Available, "", map[string]any{"event": p.event, "seq": b.seq.Next(p.capID)})
	}
}

func (b *bridge) markRoomChildren(dirty map[string]bool, roomID string) {
	children, _ := b.res["room"][roomID]["children"].([]any)
	for _, c := range children {
		if id, t := rid(c); t == "device" && id != "" {
			dirty[id] = true
		}
	}
	// devices that were in the room before show its name as their area
	for id, ds := range b.devs {
		if ds.dev.SuggestedArea != "" && ds.dev.SuggestedArea == digStr(b.res["room"][roomID], "metadata", "name") {
			dirty[id] = true
		}
	}
}

// buttonCap returns the capability of a button resource.
func (b *bridge) buttonCap(resID string) string {
	for _, ref := range b.caps {
		if ref.bd.Kind == kindButton && ref.bd.ResID == resID {
			return ref.bd.CapID
		}
	}
	return ""
}

func (b *bridge) report(capID string, avail pluginsdk.Availability, reason string, state any) {
	if err := b.out.StateWithReason(capID, avail, reason, state); err != nil {
		b.logf("error", "reporting state of %s failed: %v", capID, err)
	}
}

// availability of a device: bridge_offline while the eventstream is down,
// no_response if the bridge sees the device as not connected.
func (b *bridge) availability(ds *devState) (pluginsdk.Availability, string) {
	if b.offline {
		return pluginsdk.Unavailable, pluginsdk.ReasonBridgeOffline
	}
	if d := b.res["device"][ds.dev.ExternalID]; d != nil {
		for _, zid := range b.res.services(d, "zigbee_connectivity") {
			if st := digStr(b.res["zigbee_connectivity"][zid], "status"); st != "" && st != "connected" {
				return pluginsdk.Unavailable, pluginsdk.ReasonNoResponse
			}
		}
	}
	return pluginsdk.Available, ""
}

// emit reports availability and, if available, the state of every
// capability (events keep their last value).
func (b *bridge) emit(ds *devState) {
	avail, reason := b.availability(ds)
	battery, hasBattery := b.batteryOf(ds)
	for _, bd := range ds.bindings {
		if avail != pluginsdk.Available {
			b.report(bd.CapID, avail, reason, nil)
			continue
		}
		if bd.Type == pluginsdk.TypeEvent {
			b.report(bd.CapID, avail, "", nil)
			continue
		}
		st := bd.state(b.res, b.memo[bd.CapID])
		if hasBattery && bd.Kind != kindBattery {
			st["battery"] = battery
		}
		b.report(bd.CapID, avail, "", st)
	}
}

// batteryOf is the device's battery level, which is merged into the state
// of its other capabilities.
func (b *bridge) batteryOf(ds *devState) (float64, bool) {
	for _, bd := range ds.bindings {
		if bd.Kind == kindBattery {
			return digNum(b.res["device_power"][bd.ResID], "power_state", "battery_level")
		}
	}
	return 0, false
}

// --- commands -----------------------------------------------------------------

func invalid(format string, args ...any) error {
	return pluginsdk.Errorf("invalid_args", format, args...)
}

func numArg(args map[string]any, name string) (float64, error) {
	var f float64
	switch n := args[name].(type) {
	case float64:
		f = n
	case int:
		f = float64(n)
	case json.Number:
		var err error
		if f, err = n.Float64(); err != nil {
			return 0, invalid("argument %q must be a number", name)
		}
	default:
		return 0, invalid("argument %q must be a number", name)
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, invalid("argument %q must be a finite number", name)
	}
	return f, nil
}

func unsupported(bd binding, name string) error {
	return pluginsdk.Errorf("unsupported", "command %s is not supported for %s", name, bd.CapID)
}

// request is a PUT to the bridge.
type request struct {
	path string
	body map[string]any
}

// command builds the PUT of a command, remembers the commanded values and
// sends it. The core confirms the command by the state the eventstream
// reports afterwards.
func (b *bridge) command(ctx context.Context, extCapID, name string, args map[string]any) error {
	b.mu.Lock()
	ref, ok := b.caps[extCapID]
	if !ok {
		b.mu.Unlock()
		return pluginsdk.Errorf("unknown_capability", "unknown capability %s", extCapID)
	}
	ds := b.devs[ref.devID]
	if avail, _ := b.availability(ds); avail != pluginsdk.Available || !b.connected {
		b.mu.Unlock()
		return pluginsdk.ErrUnavailable
	}
	req, remember, err := b.buildRequest(ref.bd, name, args)
	if err != nil {
		b.mu.Unlock()
		return err
	}
	if remember != nil {
		m := b.memo[ref.bd.CapID]
		if m == nil {
			m = &cmdMemo{}
			b.memo[ref.bd.CapID] = m
		}
		remember(m)
	}
	b.mu.Unlock()

	body, err := json.Marshal(req.body)
	if err != nil {
		return pluginsdk.Errorf("plugin_error", "encoding the command: %v", err)
	}
	if err := b.put.Put(ctx, req.path, body); err != nil {
		return pluginsdk.Errorf("bridge_error", "%v", err)
	}
	return nil
}

func (b *bridge) buildRequest(bd binding, name string, args map[string]any) (request, func(*cmdMemo), error) {
	switch bd.Kind {
	case kindPlug, kindLight:
		return b.lightRequest(bd, name, args)
	case kindScene:
		if name != "select_option" {
			return request{}, nil, unsupported(bd, name)
		}
		opt, _ := args["option"].(string)
		_, byName := b.res.sceneNames(bd.Room)
		id, ok := byName[opt]
		if !ok {
			return request{}, nil, invalid("unknown scene %q", opt)
		}
		return request{"/resource/scene/" + id, map[string]any{"recall": map[string]any{"action": "active"}}}, nil, nil
	}
	return request{}, nil, unsupported(bd, name)
}

func (b *bridge) lightRequest(bd binding, name string, args map[string]any) (request, func(*cmdMemo), error) {
	path := "/resource/light/" + bd.ResID
	on := func(v bool) request { return request{path, map[string]any{"on": map[string]any{"on": v}}} }
	switch name {
	case "turn_on":
		return on(true), nil, nil
	case "turn_off":
		return on(false), nil, nil
	case "toggle":
		cur, ok := digBool(b.res["light"][bd.ResID], "on", "on")
		if !ok {
			return request{}, nil, pluginsdk.ErrUnavailable
		}
		return on(!cur), nil, nil
	}
	if bd.Kind == kindPlug {
		return request{}, nil, unsupported(bd, name)
	}
	switch name {
	case "set_brightness":
		if !bd.HasDim {
			return request{}, nil, unsupported(bd, name)
		}
		v, err := numArg(args, "value")
		if err != nil {
			return request{}, nil, err
		}
		if v < 0 || v > 100 {
			return request{}, nil, invalid("argument %q must be between 0 and 100", "value")
		}
		return request{path, map[string]any{"dimming": map[string]any{"brightness": v}}},
			func(m *cmdMemo) { m.brightness = &v }, nil
	case "set_color_temp":
		if !bd.HasCT {
			return request{}, nil, unsupported(bd, name)
		}
		k, err := numArg(args, "kelvin")
		if err != nil {
			return request{}, nil, err
		}
		if k < 1000 || k > 20000 {
			return request{}, nil, invalid("argument %q must be between 1000 and 20000", "kelvin")
		}
		mirek := math.Round(1e6 / k)
		if bd.MirekLo > 0 && (mirek < bd.MirekLo || mirek > bd.MirekHi) {
			// Not clamped: a clamped value could not be confirmed against
			// the kelvin the user asked for.
			return request{}, nil, invalid("argument \"kelvin\" must be between %v and %v for this light",
				math.Round(1e6/bd.MirekHi), math.Round(1e6/bd.MirekLo))
		}
		return request{path, map[string]any{"color_temperature": map[string]any{"mirek": mirek}}},
			func(m *cmdMemo) { m.kelvin, m.mirek, m.hex = &k, mirek, "" }, nil
	case "set_color":
		if !bd.HasXY {
			return request{}, nil, unsupported(bd, name)
		}
		hex, _ := args["rgb"].(string)
		x, y, ok := pluginutil.HexToXY(hex)
		if !ok {
			return request{}, nil, invalid(`argument "rgb" must be "#rrggbb"`)
		}
		hex = strings.ToLower(hex)
		return request{path, map[string]any{"color": map[string]any{"xy": map[string]any{"x": round4(x), "y": round4(y)}}}},
			func(m *cmdMemo) { m.hex, m.x, m.y, m.kelvin = hex, x, y, nil }, nil
	}
	return request{}, nil, unsupported(bd, name)
}

func round4(v float64) float64 { return math.Round(v*1e4) / 1e4 }
