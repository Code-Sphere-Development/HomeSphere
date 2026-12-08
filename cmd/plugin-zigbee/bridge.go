package main

import (
	"encoding/json"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginutil"
)

// sink is what the bridge reports to (the SDK client).
type sink interface {
	UpsertDevice(pluginsdk.Device) error
	StateWithReason(extCapID string, avail pluginsdk.Availability, reason string, reported any) error
	Logf(level, format string, args ...any)
}

// publisher sends MQTT messages.
type publisher interface {
	Publish(topic string, payload []byte) error
}

// maxPending bounds the messages kept for names not (yet) in bridge/devices.
const maxPending = 1024

// devState is what the bridge knows about one device.
type devState struct {
	ieee, name string
	dev        pluginsdk.Device
	bindings   []binding
	sig        string // of dev and bindings: what was last upserted

	raw             map[string]any // accumulated payload of <base>/<name>
	avail           string         // availability topic: "", online, offline
	left            bool           // left the network or gone from bridge/devices
	interviewFailed bool
}

type capRef struct {
	ds *devState
	bd binding
}

// cmdMemo remembers the last commanded color values: Zigbee2MQTT reports
// them in other units (mired, x/y) and rounding would stop the core from
// confirming the command, so an unchanged reported value maps back to what
// was commanded.
type cmdMemo struct {
	kelvin, mired float64
	hex           string
	x, y          float64
	// Fan: the commanded percentage, the mode it was sent as ("" if
	// switched off via the state property).
	percent  float64
	fanMode  string
	fanValid bool
	fanSeen  bool // a report matched the commanded mode
}

// bridge translates between Zigbee2MQTT's MQTT topics and the SDK. All its
// methods are safe for concurrent use.
type bridge struct {
	out    sink
	pub    publisher
	seq    *pluginutil.SeqGen
	logOut func(level, format string, args ...any)

	mu           sync.Mutex
	base, level  string
	locale       string // system language for capability names ("" = de)
	connected    bool   // MQTT connection up and subscribed
	bridgeState  string // "", online, offline (bridge/state)
	coordOffline bool   // builtin Zigbee2MQTT is not installed
	devs         map[string]*devState
	byName       map[string]string // friendly name -> ieee
	caps         map[string]capRef
	memo         map[string]*cmdMemo
	mgmt         mgmtState // what the management actions know (actions.go)
	// Hooks called with mu held; they must not block or call back in.
	pairHook  func(typ, ieee, status string) // bridge/event of a device
	stateHook func(ieee string)              // a state report arrived

	// Messages for names that bridge/devices does not list (yet): retained
	// messages arrive in any order.
	pendingAvail   map[string]string
	pendingPayload map[string]map[string]any
	// groups are the friendly names of Zigbee2MQTT's groups (bridge/groups):
	// their state topics look like a device's but never belong to one.
	groups map[string]bool

	// async, in, outq: queued processing (async.go); sent: dedup of reports.
	async  bool
	in     *inbox
	outq   *outbox
	sentMu sync.Mutex
	sent   map[string]sentState
	now    func() time.Time       // test clock for the heartbeat (nil: time.Now)
	baseT  atomic.Pointer[string] // base, readable without mu (MQTT callback)
}

func newBridge(out sink, pub publisher, start time.Time) *bridge {
	b := &bridge{out: out, pub: pub, seq: pluginutil.NewSeqGen(start), base: defaultBaseTopic, level: levelControl,
		devs: map[string]*devState{}, byName: map[string]string{}, caps: map[string]capRef{},
		memo: map[string]*cmdMemo{}, pendingAvail: map[string]string{}, pendingPayload: map[string]map[string]any{}, sent: map[string]sentState{}}
	newAsync(b)
	d := defaultBaseTopic
	b.baseT.Store(&d)
	return b
}

// configure sets the base topic and level; the topic only matters for
// messages that arrive afterwards.
func (b *bridge) configure(base, level string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.base, b.level = base, level
	b.baseT.Store(&base)
}

func (b *bridge) logf(level, format string, args ...any) { b.out.Logf(level, format, args...) }

// setCoordinatorOffline marks the coordinator as unusable (the builtin
// Zigbee2MQTT is missing): every device reports coordinator_offline.
func (b *bridge) setCoordinatorOffline(off bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.coordOffline == off {
		return
	}
	b.coordOffline = off
	b.resetSent()
	b.emitAll()
}

// setConnected is called when the MQTT connection (with its subscription)
// comes up or goes down. Down: every device is unavailable (bridge_offline)
// until the retained bridge/state says online again.
func (b *bridge) setConnected(up bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.connected = up
	b.resetSent() // the core gets the full picture again
	if !up {
		b.bridgeState = ""
		for _, ds := range b.devs {
			b.forgetLockState(ds)
		}
		b.emitAll()
		return
	}
	if b.bridgeState != "" {
		b.emitAll() // the retained bridge/state came in before the subscription completed
	}
}

// handleMessage processes one message below the base topic.
func (b *bridge) handleMessage(topic string, payload []byte, retained bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rest, ok := strings.CutPrefix(topic, b.base+"/")
	if !ok || len(payload) == 0 {
		return
	}
	switch {
	case rest == "bridge/state":
		b.onBridgeState(stateWord(payload))
	case rest == "bridge/devices":
		b.onDevices(payload)
	case rest == "bridge/event":
		b.onBridgeEvent(payload)
	case rest == "bridge/info":
		b.onBridgeInfo(payload)
	case rest == "bridge/groups":
		b.onGroups(payload)
	case strings.HasPrefix(rest, "bridge/"):
	case strings.HasSuffix(rest, "/availability"):
		b.onAvailability(strings.TrimSuffix(rest, "/availability"), stateWord(payload))
	case strings.HasSuffix(rest, "/set"), strings.HasSuffix(rest, "/get"):
	default:
		var m map[string]any
		if err := json.Unmarshal(payload, &m); err != nil {
			return // not a state payload (plain text, group topics, …)
		}
		b.onDeviceState(rest, m, retained)
	}
}

// stateWord returns the state of an availability or bridge/state payload:
// {"state":"online"} (2.x) or the plain word.
func stateWord(payload []byte) string {
	s := strings.TrimSpace(string(payload))
	if strings.HasPrefix(s, "{") {
		var v struct {
			State string `json:"state"`
		}
		if json.Unmarshal(payload, &v) != nil {
			return ""
		}
		s = v.State
	}
	return strings.ToLower(strings.Trim(s, `"`))
}

func (b *bridge) onBridgeState(word string) {
	if word != "online" && word != "offline" {
		return
	}
	if b.bridgeState == word {
		return
	}
	b.bridgeState = word
	b.resetSent()
	b.emitAll()
}

func (b *bridge) onDevices(payload []byte) {
	var raws []json.RawMessage
	if err := json.Unmarshal(payload, &raws); err != nil {
		b.logf("warn", "bridge/devices is not a list: %v", err)
		return
	}
	if len(raws) == 0 {
		b.logf("warn", "bridge/devices is empty (Zigbee2MQTT always lists the coordinator); ignoring it")
		return
	}
	seen := map[string]bool{}
	var dirty []*devState
	unreadable := false
	meta := map[string]z2mDevice{}
	var coord z2mDevice
	for _, raw := range raws {
		var d z2mDevice
		if err := json.Unmarshal(raw, &d); err != nil {
			b.logf("warn", "skipping an unreadable bridge/devices entry: %v", err)
			unreadable = true
			continue
		}
		ieee := normalizeIEEE(d.IEEEAddress)
		if d.Type == "Coordinator" {
			coord = d
		} else if ieee != "" {
			meta[ieee] = d // every device Zigbee2MQTT lists, for the management actions
		}
		if ieee == "" || d.Type == "Coordinator" || d.Disabled {
			continue
		}
		state := d.interview()
		ds := b.devs[ieee]
		if d.Definition == nil && (state == "PENDING" || state == "IN_PROGRESS") {
			// Still interviewing: reported once the definition arrives.
			if ds != nil {
				seen[ieee] = true
			}
			continue
		}
		seen[ieee] = true
		dev, binds := mapDevice(d, b.locale)
		sigBytes, _ := json.Marshal(struct {
			D pluginsdk.Device
			B []binding
		}{dev, binds})
		changed := false
		if ds == nil {
			ds = &devState{ieee: ieee, raw: map[string]any{}}
			b.devs[ieee] = ds
			changed = true
		}
		if ds.sig != string(sigBytes) {
			for _, old := range ds.bindings {
				delete(b.memo, old.CapID) // remembered commands belong to the old definition
				b.forgetSent(old.CapID)
			}
			for _, nb := range binds {
				b.forgetSent(nb.CapID)
			}
			ds.sig, ds.dev, ds.bindings = string(sigBytes), dev, binds
			changed = true
			if err := b.out.UpsertDevice(dev); err != nil {
				b.logf("error", "reporting device %s failed: %v", dev.Name, err)
			}
		}
		ds.name = dev.Name
		if ds.left {
			ds.left, changed = false, true
		}
		if failed := state == interviewFailed; ds.interviewFailed != failed {
			ds.interviewFailed, changed = failed, true
		}
		if changed {
			dirty = append(dirty, ds)
		}
	}
	for ieee, ds := range b.devs {
		// With an unreadable entry the list is incomplete: do not conclude
		// that the missing devices are gone.
		if !seen[ieee] && !ds.left && !unreadable {
			ds.left = true // removed from Zigbee2MQTT (or left the network)
			dirty = append(dirty, ds)
		}
	}
	if unreadable {
		for ieee, d := range b.mgmt.meta {
			if _, ok := meta[ieee]; !ok {
				meta[ieee] = d
			}
		}
	}
	b.mgmt.meta, b.mgmt.coord = meta, coord
	b.reindex()
	for _, ds := range dirty {
		if w, ok := b.pendingAvail[ds.name]; ok && ds.avail == "" {
			ds.avail = w
			delete(b.pendingAvail, ds.name)
		}
		if m, ok := b.pendingPayload[ds.name]; ok {
			for k, v := range m {
				ds.raw[k] = v
			}
			delete(b.pendingPayload, ds.name)
		}
		b.emit(ds)
	}
}

// reindex rebuilds the name and capability lookups.
func (b *bridge) reindex() {
	b.byName = make(map[string]string, len(b.devs))
	b.caps = make(map[string]capRef, len(b.caps))
	for ieee, ds := range b.devs {
		b.byName[ds.name] = ieee
		for _, bd := range ds.bindings {
			b.caps[bd.CapID] = capRef{ds, bd}
		}
	}
}

func (b *bridge) onBridgeEvent(payload []byte) {
	var ev struct {
		Type string `json:"type"`
		Data struct {
			IEEEAddress  string `json:"ieee_address"`
			FriendlyName string `json:"friendly_name"`
			Status       string `json:"status"`
			Definition   *struct {
				Model string `json:"model"`
			} `json:"definition"`
		} `json:"data"`
	}
	if json.Unmarshal(payload, &ev) != nil {
		return
	}
	model := ""
	if ev.Data.Definition != nil {
		model = ev.Data.Definition.Model
	}
	b.mgmt.trackPairing(ev.Type, normalizeIEEE(ev.Data.IEEEAddress), ev.Data.FriendlyName, ev.Data.Status, model)
	if ieee := normalizeIEEE(ev.Data.IEEEAddress); ieee != "" && b.pairHook != nil {
		b.pairHook(ev.Type, ieee, ev.Data.Status)
	}
	ds := b.devs[normalizeIEEE(ev.Data.IEEEAddress)]
	if ds == nil {
		ds = b.devs[b.byName[ev.Data.FriendlyName]]
	}
	if ds == nil {
		return
	}
	switch ev.Type {
	case "device_leave":
		ds.left = true
	case "device_joined":
		ds.left = false
	case "device_interview":
		switch ev.Data.Status {
		case "failed":
			ds.interviewFailed = true
		case "successful":
			ds.interviewFailed = false
		default:
			return
		}
	default:
		return
	}
	b.emit(ds)
}

func (b *bridge) onAvailability(name, word string) {
	if word != "online" && word != "offline" {
		return
	}
	ds := b.devs[b.byName[name]]
	if ds == nil && b.groups[name] {
		return
	}
	if ds == nil {
		if len(b.pendingAvail) < maxPending {
			b.pendingAvail[name] = word
		}
		return
	}
	if ds.avail == word {
		return
	}
	ds.avail = word
	if word == "offline" {
		b.forgetLockState(ds)
	}
	b.emit(ds)
}

// forgetLockState drops the cached lock state of the device. Zigbee2MQTT
// does not retain device states, so after a lost connection or while the
// device was offline the cached value is stale: a lock must not come back
// claiming "locked" from before the outage. It reports an empty state
// until the device sends a fresh one.
func (b *bridge) forgetLockState(ds *devState) {
	for _, bd := range ds.bindings {
		if bd.Type != pluginsdk.TypeLock {
			continue
		}
		delete(ds.raw, bd.Prop)
		if bd.LockStateProp != "" {
			delete(ds.raw, bd.LockStateProp)
		}
	}
}

// onGroups records the group names and drops what was kept for them.
func (b *bridge) onGroups(payload []byte) {
	var gs []struct {
		FriendlyName string `json:"friendly_name"`
	}
	if err := json.Unmarshal(payload, &gs); err != nil {
		b.logf("warn", "bridge/groups is not a list: %v", err)
		return
	}
	b.groups = make(map[string]bool, len(gs))
	for _, g := range gs {
		if g.FriendlyName == "" {
			continue
		}
		b.groups[g.FriendlyName] = true
		delete(b.pendingPayload, g.FriendlyName)
		delete(b.pendingAvail, g.FriendlyName)
	}
}

func (b *bridge) onDeviceState(name string, m map[string]any, retained bool) {
	ds := b.devs[b.byName[name]]
	if ds == nil && b.groups[name] {
		return // a group's state: not kept for a device that never comes
	}
	if ds == nil {
		if _, ok := b.pendingPayload[name]; ok || len(b.pendingPayload) < maxPending {
			delete(m, "action")
			cur := b.pendingPayload[name]
			if cur == nil {
				cur = map[string]any{}
				b.pendingPayload[name] = cur
			}
			for k, v := range m {
				cur[k] = v
			}
		}
		return
	}
	// Actions are events: a retained one is an old message (the broker
	// replays it after a reconnect), not a new press.
	if a, ok := m["action"].(string); ok && a != "" && !retained {
		b.emitEvent(ds, a)
	}
	delete(m, "action")
	for k, v := range m {
		ds.raw[k] = v
	}
	if b.stateHook != nil {
		b.stateHook(ds.ieee)
	}
	if avail, _ := b.availability(ds); avail != pluginsdk.Available {
		return // cached; reported when the device is available again
	}
	extras := false
	for _, k := range extraStateKeys {
		if _, ok := m[k]; ok {
			extras = true
		}
	}
	for _, bd := range ds.bindings {
		if bd.Type == pluginsdk.TypeEvent || !(bd.touches(m) || (extras && bd.carriesExtras())) {
			continue
		}
		st, ok := b.capState(ds, bd)
		if !ok && !bd.touches(ds.raw) {
			continue // nothing known about this capability yet
		}
		if !ok {
			// The device sent the property without a usable value (null):
			// report an empty state, never skip it, or the core would keep
			// the previous value (a lock would stay "locked").
			st = map[string]any{}
		}
		b.report(bd.CapID, pluginsdk.Available, "", st)
	}
}

// emitEvent reports an action as an event of its button capability; an
// action of an undeclared button falls back to the plain action capability.
func (b *bridge) emitEvent(ds *devState, action string) {
	if !b.connected || b.bridgeState == "offline" || ds.left {
		return
	}
	suffix, ev := mapAction(action)
	id := eventCapID(ds.ieee, suffix)
	if _, ok := b.caps[id]; !ok {
		id, ev = eventCapID(ds.ieee, ""), action
		if _, ok := b.caps[id]; !ok {
			b.logf("debug", "ignoring action %q of %s: no event capability", action, ds.name)
			return
		}
	}
	// Only event and seq: a later report must not drop seq.
	// Events are never deduplicated or coalesced.
	b.dispatch(outItem{capID: id, avail: pluginsdk.Available, state: map[string]any{"event": ev, "seq": b.seq.Next(id)}, event: true})
}

func (b *bridge) report(capID string, avail pluginsdk.Availability, reason string, state any) {
	if !b.changed(capID, avail, reason, state) {
		return
	}
	b.dispatch(outItem{capID: capID, avail: avail, reason: reason, state: state})
}

// availability of a device: bridge_offline while the MQTT connection or
// Zigbee2MQTT is down, Unknown until bridge/state was seen.
func (b *bridge) availability(ds *devState) (pluginsdk.Availability, string) {
	switch {
	case b.coordOffline:
		return pluginsdk.Unavailable, pluginsdk.ReasonCoordinatorOffline
	case !b.connected || b.bridgeState == "offline":
		return pluginsdk.Unavailable, pluginsdk.ReasonBridgeOffline
	case b.bridgeState == "":
		return pluginsdk.Unknown, ""
	case ds.left:
		return pluginsdk.Unavailable, pluginsdk.ReasonLeftNetwork
	case ds.interviewFailed:
		return pluginsdk.Unavailable, pluginsdk.ReasonInterviewFailed
	case ds.avail == "offline":
		return pluginsdk.Unavailable, pluginsdk.ReasonNoResponse
	}
	return pluginsdk.Available, ""
}

func (b *bridge) emitAll() {
	for _, ds := range b.devs {
		b.emit(ds)
	}
}

// emit reports availability and, if available, the last known state of
// every capability of the device.
func (b *bridge) emit(ds *devState) {
	avail, reason := b.availability(ds)
	if avail == pluginsdk.Unknown {
		return
	}
	for _, bd := range ds.bindings {
		if avail != pluginsdk.Available {
			b.report(bd.CapID, avail, reason, nil)
			continue
		}
		var st any // nil keeps the last value (events always)
		if bd.Type != pluginsdk.TypeEvent {
			if s, ok := b.capState(ds, bd); ok {
				st = s
			} else if bd.touches(ds.raw) || bd.Type == pluginsdk.TypeLock {
				// Known property without a usable value, or a lock whose
				// state was forgotten (forgetLockState): replace, do not
				// keep the last value.
				st = map[string]any{}
			}
		}
		b.report(bd.CapID, pluginsdk.Available, "", st)
	}
}

// capState is the state of a capability from the device's accumulated
// payload, with battery and linkquality merged in. false: nothing known.
func (b *bridge) capState(ds *devState, bd binding) (map[string]any, bool) {
	st, ok := bd.state(ds.raw)
	if !ok {
		return nil, false
	}
	if bd.carriesExtras() {
		for _, k := range extraStateKeys {
			if f, ok := toFloat(ds.raw[k]); ok {
				st[k] = f
			}
		}
	}
	if m := b.memo[bd.CapID]; m != nil && bd.Type == pluginsdk.TypeFan && m.fanValid {
		mode, _ := ds.raw[bd.ModeProp].(string)
		match := (m.fanMode != "" && strings.EqualFold(mode, m.fanMode)) || (m.fanMode == "" && st["on"] == false)
		switch {
		case match:
			st["percentage"] = m.percent
			m.fanSeen = true
		case m.fanSeen:
			m.fanValid = false // changed elsewhere since: the memo is spent
		}
	}
	if m := b.memo[bd.CapID]; m != nil && bd.Type == pluginsdk.TypeLight {
		if mired, ok := toFloat(ds.raw[bd.ColorTempProp]); ok && m.kelvin > 0 && mired == m.mired {
			st["color_temp"] = m.kelvin
		}
		if c, ok := ds.raw[bd.ColorProp].(map[string]any); ok && m.hex != "" {
			x, okx := toFloat(c["x"])
			y, oky := toFloat(c["y"])
			if okx && oky && math.Abs(x-m.x) < 0.005 && math.Abs(y-m.y) < 0.005 {
				st["color"] = m.hex
			}
		}
	}
	return st, true
}

// command sends a command for a capability as <base>/<name>/set. The core
// confirms it by the state Zigbee2MQTT reports afterwards.
func (b *bridge) command(extCapID, name string, args map[string]any) error {
	b.mu.Lock()
	ref, ok := b.caps[extCapID]
	if !ok {
		b.mu.Unlock()
		return pluginsdk.Errorf("unknown_capability", "unknown capability %s", extCapID)
	}
	if b.level == levelReadOnly {
		b.mu.Unlock()
		return pluginsdk.Errorf("read_only", "the Zigbee plugin is configured read-only")
	}
	payload, err := commandPayload(ref.bd, name, args)
	if err != nil {
		b.mu.Unlock()
		return err
	}
	if !b.connected || b.bridgeState == "offline" || ref.ds.left {
		b.mu.Unlock()
		return pluginsdk.ErrUnavailable
	}
	b.rememberCommand(ref.bd, name, args, payload)
	topic := b.base + "/" + ref.ds.name + "/set"
	b.mu.Unlock()

	body, err := json.Marshal(payload)
	if err != nil {
		return pluginsdk.Errorf("plugin_error", "encoding the command: %v", err)
	}
	if err := b.pub.Publish(topic, body); err != nil {
		return pluginsdk.Errorf("mqtt_error", "%v", err)
	}
	return nil
}

func (b *bridge) rememberCommand(bd binding, name string, args, payload map[string]any) {
	if bd.Type != pluginsdk.TypeLight && bd.Type != pluginsdk.TypeFan {
		return
	}
	if bd.Type == pluginsdk.TypeFan {
		delete(b.memo, bd.CapID) // command-scoped: any fan command replaces or ends it
		if name != "set_percentage" {
			return
		}
	}
	m := b.memo[bd.CapID]
	if m == nil {
		m = &cmdMemo{}
		b.memo[bd.CapID] = m
	}
	switch name {
	case "set_percentage":
		v, err := numArg(args, "value") // validated by commandPayload already
		if err != nil {
			delete(b.memo, bd.CapID)
			return
		}
		mode, _ := payload[bd.ModeProp].(string)
		m.percent, m.fanMode, m.fanValid, m.fanSeen = v, mode, true, false
	case "set_color_temp":
		k, err := numArg(args, "kelvin")
		mired, ok := toFloat(payload[bd.ColorTempProp])
		if err != nil || !ok {
			m.kelvin, m.mired = 0, 0
			return
		}
		m.kelvin, m.mired = k, mired
	case "set_color":
		m.hex = payload[bd.ColorProp].(map[string]any)["hex"].(string)
		var ok bool
		if m.x, m.y, ok = pluginutil.HexToXY(m.hex); !ok {
			m.hex = ""
		}
	}
}
