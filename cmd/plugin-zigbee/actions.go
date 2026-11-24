package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// Defaults and limits of the management actions.
const (
	defaultPermitSeconds = 120
	maxPermitSeconds     = 254
	maxNameRunes         = 128
	maxPairingEntries    = 50
)

// Pairing stages (pairing_status), from bridge/event.
const (
	stageJoined       = "joined"
	stageInterviewing = "interviewing"
	stageDone         = "done"
	stageFailed       = "failed"
)

// actionSpec describes a plugin action. readOnly actions run at every level;
// the others need level manage.
type actionSpec struct {
	readOnly bool
	run      func(h *handler, ctx context.Context, payload json.RawMessage) (any, error)
}

var actionTable = map[string]actionSpec{
	"list_devices":             {true, (*handler).actionListDevices},
	"coordinator":              {true, (*handler).actionCoordinator},
	"pairing_status":           {true, (*handler).actionPairingStatus},
	"get_settings":             {true, (*handler).actionGetSettings},
	"settings_backups":         {true, (*handler).actionSettingsBackups},
	"restore_settings":         {false, (*handler).actionRestoreSettings},
	"ota_status":               {true, (*handler).actionOTAStatus},
	"permit_join":              {false, (*handler).actionPermitJoin},
	"stop_join":                {false, (*handler).actionStopJoin},
	"rename":                   {false, (*handler).actionRename},
	"remove":                   {false, (*handler).actionRemove},
	"reconfigure":              {false, (*handler).actionReconfigure},
	"interview":                {false, (*handler).actionInterview},
	"set_settings":             {false, (*handler).actionSetSettings},
	"ota_check":                {false, (*handler).actionOTACheck},
	"ota_update":               {false, (*handler).actionOTAUpdate},
	"network_map":              {true, (*handler).actionNetworkMap},
	"network_map_refresh":      {false, (*handler).actionNetworkMapRefresh}, // sends a request into the mesh
	"coordinator_backup":       {false, (*handler).actionBackup},            // holds the network key: manage
	"coordinator_backup_start": {false, (*handler).actionBackupStart},
}

// Action runs a UI action. The core only lets admins call them (plugin.yaml,
// min: admin); every action except the read-only ones also needs the
// plugin's level manage, checked before anything is sent.
func (h *handler) Action(ctx context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	spec, ok := actionTable[action]
	if !ok {
		return nil, pluginsdk.Errorf("unknown_action", "the Zigbee plugin has no action %q", action)
	}
	if h.b == nil {
		return nil, pluginsdk.ErrUnavailable
	}
	if !spec.readOnly && h.b.currentLevel() != levelManage {
		return nil, pluginsdk.Errorf("level_too_low", "the action %s needs the Zigbee level manage", action)
	}
	res, err := spec.run(h, ctx, payload)
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(res)
	if err != nil {
		return nil, pluginsdk.Errorf("plugin_error", "encoding the answer: %v", err)
	}
	return out, nil
}

// decodeArgs decodes an action payload; no payload means no arguments.
func decodeArgs(raw json.RawMessage, v any) error {
	if len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return pluginsdk.Errorf("invalid_payload", "the action payload is not valid: %v", err)
	}
	return nil
}

// sortByName orders items by name (case-insensitive), then IEEE.
func sortByName[T any](items []T, key func(T) (name, ieee string)) {
	sort.SliceStable(items, func(i, j int) bool {
		ni, ii := key(items[i])
		nj, ij := key(items[j])
		if li, lj := strings.ToLower(ni), strings.ToLower(nj); li != lj {
			return li < lj
		}
		if ni != nj {
			return ni < nj
		}
		return ii < ij
	})
}

// --- what the bridge knows for the actions ---

// mgmtState is guarded by the bridge's mutex.
type mgmtState struct {
	meta    map[string]z2mDevice // every non-coordinator device of bridge/devices, by IEEE
	coord   z2mDevice
	info    bridgeInfo
	pair    []pairEntry
	joinEnd time.Time
}

type bridgeInfo struct {
	coordType, coordIEEE, firmware string
	channel, panID                 int
}

type pairEntry struct {
	ieee, name, stage, model string
}

// trackPairing follows a device through joining and its interview (events
// of bridge/event).
func (m *mgmtState) trackPairing(typ, ieee, name, status, model string) {
	if ieee == "" {
		return
	}
	idx := -1
	for i, p := range m.pair {
		if p.ieee == ieee {
			idx = i
		}
	}
	stage := ""
	switch typ {
	case "device_joined":
		stage = stageJoined
	case "device_interview":
		switch status {
		case "started":
			stage = stageInterviewing
		case "successful":
			stage = stageDone
		case "failed":
			stage = stageFailed
		}
	case "device_leave":
		if idx >= 0 {
			m.pair = append(m.pair[:idx], m.pair[idx+1:]...)
		}
		return
	}
	if stage == "" {
		return
	}
	if idx < 0 {
		if len(m.pair) >= maxPairingEntries {
			m.pair = m.pair[1:]
		}
		m.pair = append(m.pair, pairEntry{ieee: ieee})
		idx = len(m.pair) - 1
	}
	p := &m.pair[idx]
	p.stage = stage
	if name != "" {
		p.name = name
	}
	if model != "" {
		p.model = model
	}
}

// onBridgeInfo takes the coordinator, network and permit-join state from the
// retained bridge/info.
func (b *bridge) onBridgeInfo(payload []byte) {
	var v struct {
		PermitJoin    *bool    `json:"permit_join"`
		PermitJoinEnd *float64 `json:"permit_join_end"` // epoch milliseconds
		Coordinator   struct {
			Type string         `json:"type"`
			IEEE string         `json:"ieee_address"`
			Meta map[string]any `json:"meta"`
		} `json:"coordinator"`
		Network struct {
			Channel int `json:"channel"`
			PanID   int `json:"pan_id"`
		} `json:"network"`
	}
	if json.Unmarshal(payload, &v) != nil {
		return
	}
	in := &b.mgmt.info
	in.coordType, in.coordIEEE = v.Coordinator.Type, normalizeIEEE(v.Coordinator.IEEE)
	in.channel, in.panID = v.Network.Channel, v.Network.PanID
	in.firmware = ""
	switch r := v.Coordinator.Meta["revision"].(type) {
	case string:
		in.firmware = r
	case float64:
		in.firmware = versionString(r)
	}
	switch {
	case v.PermitJoin != nil && !*v.PermitJoin:
		b.mgmt.joinEnd = time.Time{}
	case v.PermitJoinEnd != nil && *v.PermitJoinEnd > 0:
		b.mgmt.joinEnd = time.UnixMilli(int64(*v.PermitJoinEnd))
	}
}

func (b *bridge) baseTopic() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.base
}

func (b *bridge) currentLevel() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.level
}

// deviceSnapshot is a device of bridge/devices with its last known state.
type deviceSnapshot struct {
	ieee string
	dev  z2mDevice
	raw  map[string]any
}

func (b *bridge) snapshot(ieee string) deviceSnapshot {
	s := deviceSnapshot{ieee: ieee, dev: b.mgmt.meta[ieee], raw: map[string]any{}}
	if ds := b.devs[ieee]; ds != nil {
		for k, v := range ds.raw {
			s.raw[k] = v
		}
	}
	return s
}

// snapshotDevices returns every device Zigbee2MQTT lists (the coordinator
// excluded) sorted by name.
func (b *bridge) snapshotDevices() []deviceSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]deviceSnapshot, 0, len(b.mgmt.meta))
	for ieee := range b.mgmt.meta {
		out = append(out, b.snapshot(ieee))
	}
	sortByName(out, func(s deviceSnapshot) (string, string) { return s.dev.FriendlyName, s.ieee })
	return out
}

// device finds a device by IEEE address (any usual notation).
func (h *handler) device(ieee string) (deviceSnapshot, error) {
	id := normalizeIEEE(ieee)
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	if _, ok := h.b.mgmt.meta[id]; id == "" || !ok {
		return deviceSnapshot{}, pluginsdk.Errorf("unknown_device", "no Zigbee device %q", ieee)
	}
	return h.b.snapshot(id), nil
}

// nameTaken reports whether another device (or the coordinator) already uses
// the friendly name; names are compared case-sensitively like Zigbee2MQTT.
func (b *bridge) nameTaken(name, exceptIEEE string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mgmt.coord.FriendlyName == name {
		return true
	}
	for ieee, d := range b.mgmt.meta {
		if ieee != exceptIEEE && d.FriendlyName == name {
			return true
		}
	}
	return false
}

// validFriendlyName rejects names that cannot be an MQTT topic segment or
// would be ambiguous: empty, leading or trailing space, / # + and control
// characters, "bridge" (a reserved topic), more than 128 characters.
func validFriendlyName(name string) error {
	switch {
	case name == "":
		return pluginsdk.Errorf("invalid_name", "the name is empty")
	case name != strings.TrimSpace(name):
		return pluginsdk.Errorf("invalid_name", "the name must not start or end with a space")
	case !utf8.ValidString(name):
		return pluginsdk.Errorf("invalid_name", "the name is not valid text")
	case utf8.RuneCountInString(name) > maxNameRunes:
		return pluginsdk.Errorf("invalid_name", "the name is longer than %d characters", maxNameRunes)
	case name == "bridge":
		return pluginsdk.Errorf("invalid_name", "the name %q is reserved", name)
	}
	for _, r := range name {
		if r == '/' || r == '#' || r == '+' || r < 0x20 || r == 0x7f {
			return pluginsdk.Errorf("invalid_name", "the name must not contain / # + or control characters")
		}
	}
	return nil
}

// --- read-only actions ---

type deviceInfo struct {
	IEEE        string   `json:"ieee"`
	Name        string   `json:"name"`
	Model       string   `json:"model"`
	Vendor      string   `json:"vendor"`
	Type        string   `json:"type"`
	PowerSource string   `json:"power_source"`
	LinkQuality *float64 `json:"linkquality"`
	Battery     *float64 `json:"battery"`
	LastSeen    any      `json:"last_seen"`
	OTA         bool     `json:"ota"` // the definition reports OTA support
	Interview   string   `json:"interview"`
}

func (h *handler) actionListDevices(context.Context, json.RawMessage) (any, error) {
	out := []deviceInfo{}
	for _, s := range h.b.snapshotDevices() {
		d := s.dev
		info := deviceInfo{IEEE: s.ieee, Name: d.FriendlyName, Model: d.ModelID, Vendor: d.Manufacturer, Type: d.Type,
			PowerSource: d.PowerSource, LastSeen: s.raw["last_seen"], OTA: d.supportsOTA(), Interview: d.interview()}
		if d.Definition != nil {
			info.Model, info.Vendor = d.Definition.Model, d.Definition.Vendor
		}
		if f, ok := toFloat(s.raw["linkquality"]); ok {
			info.LinkQuality = &f
		}
		if f, ok := toFloat(s.raw["battery"]); ok {
			info.Battery = &f
		}
		out = append(out, info)
	}
	return out, nil
}

func (h *handler) actionCoordinator(context.Context, json.RawMessage) (any, error) {
	level := h.b.currentLevel() // the pages show a notice instead of buttons below manage
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	in := h.b.mgmt.info
	ieee := in.coordIEEE
	if ieee == "" {
		ieee = normalizeIEEE(h.b.mgmt.coord.IEEEAddress)
	}
	return map[string]any{"type": in.coordType, "ieee": ieee, "firmware": in.firmware, "channel": in.channel, "pan_id": in.panID, "level": level}, nil
}

func (h *handler) actionPairingStatus(context.Context, json.RawMessage) (any, error) {
	h.b.mu.Lock()
	remaining := int(math.Ceil(time.Until(h.b.mgmt.joinEnd).Seconds()))
	if h.b.mgmt.joinEnd.IsZero() || remaining < 0 {
		remaining = 0
	}
	type joined struct {
		IEEE  string `json:"ieee"`
		Name  string `json:"name"`
		Stage string `json:"stage"`
		Known bool   `json:"known"`
		// PendingRestore: restore_settings is "ask" and waits for the user.
		PendingRestore bool   `json:"pending_restore"`
		Model          string `json:"model,omitempty"`
	}
	list := []joined{}
	for _, p := range h.b.mgmt.pair {
		name := p.name
		if d, ok := h.b.mgmt.meta[p.ieee]; ok {
			name = d.FriendlyName
		}
		list = append(list, joined{IEEE: p.ieee, Name: name, Stage: p.stage, Model: p.model})
	}
	h.b.mu.Unlock()
	for i := range list {
		list[i].Known = h.known != nil && h.known(list[i].IEEE)
		list[i].PendingRestore = h.backups.pending(list[i].IEEE)
	}
	return map[string]any{"open": remaining > 0, "remaining": remaining, "joined": list}, nil
}

// --- pairing ---

func (h *handler) actionPermitJoin(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Seconds int    `json:"seconds"`
		ViaIEEE string `json:"via_ieee"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if a.Seconds == 0 {
		a.Seconds = defaultPermitSeconds
	}
	if a.Seconds < 1 || a.Seconds > maxPermitSeconds {
		return nil, pluginsdk.Errorf("invalid_payload", "seconds must be between 1 and %d", maxPermitSeconds)
	}
	req := map[string]any{"time": a.Seconds}
	if a.ViaIEEE != "" {
		d, err := h.device(a.ViaIEEE)
		if err != nil {
			return nil, err
		}
		if d.dev.Type != "Router" {
			return nil, pluginsdk.Errorf("invalid_device", "%s is not a router", d.dev.FriendlyName)
		}
		req["device"] = d.dev.FriendlyName
	}
	if _, err := h.request(ctx, "permit_join", req, h.requestTimeout); err != nil {
		return nil, err
	}
	h.b.mu.Lock()
	h.b.mgmt.joinEnd = time.Now().Add(time.Duration(a.Seconds) * time.Second)
	h.b.mgmt.pair = nil // a new pairing session
	h.b.mu.Unlock()
	return map[string]any{"ok": true, "seconds": a.Seconds}, nil
}

func (h *handler) actionStopJoin(ctx context.Context, _ json.RawMessage) (any, error) {
	if _, err := h.request(ctx, "permit_join", map[string]any{"time": 0}, h.requestTimeout); err != nil {
		return nil, err
	}
	h.b.mu.Lock()
	h.b.mgmt.joinEnd = time.Time{}
	h.b.mu.Unlock()
	return map[string]any{"ok": true}, nil
}

// --- device management ---

func (h *handler) actionRename(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		IEEE string `json:"ieee"`
		Name string `json:"name"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if err := validFriendlyName(a.Name); err != nil {
		return nil, err
	}
	d, err := h.device(a.IEEE)
	if err != nil {
		return nil, err
	}
	res := map[string]any{"ok": true}
	if a.Name == d.dev.FriendlyName {
		return res, nil
	}
	if h.b.nameTaken(a.Name, d.ieee) {
		return nil, pluginsdk.Errorf("name_taken", "the name %q is already used by another device", a.Name)
	}
	if _, err := h.request(ctx, "device/rename", map[string]any{"from": "0x" + d.ieee, "to": a.Name, "homeassistant_rename": false}, h.requestTimeout); err != nil {
		return nil, err
	}
	if h.mode() == modeExternal {
		res["warning"] = "ha_affected" // Home Assistant renames its entities with Zigbee2MQTT
	}
	return res, nil
}

func (h *handler) actionRemove(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		IEEE  string `json:"ieee"`
		Force bool   `json:"force"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	d, err := h.device(a.IEEE)
	if err != nil {
		return nil, err
	}
	if _, err := h.request(ctx, "device/remove", map[string]any{"id": "0x" + d.ieee, "force": a.Force}, h.requestTimeout); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (h *handler) simpleDeviceRequest(ctx context.Context, raw json.RawMessage, topic string) (any, error) {
	var a ieeeArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	d, err := h.device(a.IEEE)
	if err != nil {
		return nil, err
	}
	if _, err := h.request(ctx, topic, map[string]any{"id": "0x" + d.ieee}, h.requestTimeout); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (h *handler) actionReconfigure(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.simpleDeviceRequest(ctx, raw, "device/configure")
}

func (h *handler) actionInterview(ctx context.Context, raw json.RawMessage) (any, error) {
	return h.simpleDeviceRequest(ctx, raw, "device/interview")
}

// backupJob is the background coordinator backup and its last outcome.
// Zigbee2MQTT may take longer than the core waits for an action (10 s), so
// coordinator_backup_start starts it and coordinator_backup reads it.
type backupJob struct {
	mu       sync.Mutex
	running  bool
	err      string
	filename string
	zip      string // base64
}

// Coordinator backup states.
const (
	backupIdle    = "idle"
	backupRunning = "running"
	backupDone    = "done"
	backupFailed  = "failed"
)

// backupTimeout bounds the wait for Zigbee2MQTT's backup answer.
const backupTimeout = 60 * time.Second

// actionBackupStart starts a backup unless one is running.
func (h *handler) actionBackupStart(context.Context, json.RawMessage) (any, error) {
	j := &h.backupJob
	j.mu.Lock()
	start := !j.running
	if start {
		j.running, j.err, j.filename, j.zip = true, "", "", ""
	}
	j.mu.Unlock()
	if start {
		go h.runBackup()
	}
	return map[string]any{"state": backupRunning}, nil
}

func (h *handler) runBackup() {
	ctx := h.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	data, err := h.request(ctx, "backup", nil, backupTimeout)
	var d struct {
		Zip string `json:"zip"`
	}
	if err == nil && (json.Unmarshal(data, &d) != nil || d.Zip == "") {
		err = pluginsdk.Errorf("bad_response", "Zigbee2MQTT sent no backup")
	}
	j := &h.backupJob
	j.mu.Lock()
	defer j.mu.Unlock()
	j.running = false
	if err != nil {
		j.err = err.Error()
		var pe *pluginsdk.Error
		if errors.As(err, &pe) {
			j.err = pe.Message
		}
		return
	}
	j.filename = fmt.Sprintf("coordinator-backup-%s.zip", time.Now().UTC().Format("20060102-150405"))
	j.zip = d.Zip
}

// actionBackup reports the current or last backup: state, error and, once
// done, filename and base64 (the zip).
func (h *handler) actionBackup(context.Context, json.RawMessage) (any, error) {
	j := &h.backupJob
	j.mu.Lock()
	defer j.mu.Unlock()
	state := backupIdle
	switch {
	case j.running:
		state = backupRunning
	case j.err != "":
		state = backupFailed
	case j.zip != "":
		state = backupDone
	}
	return map[string]any{"state": state, "error": j.err, "filename": j.filename, "base64": j.zip}, nil
}

func (h *handler) mode() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfgMode
}
