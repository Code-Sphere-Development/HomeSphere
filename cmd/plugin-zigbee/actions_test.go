package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"smarthome/internal/testkit/fakez2m"
)

const (
	h2IEEE      = "54ef4410004e5f6a" // Wohnzimmer Schalter, Router
	bulbIEEE    = "00178801089abcde" // Stehlampe, Router
	fp300IEEE   = "54ef44100aa11bb2" // Büro Präsenz, EndDevice, OTA
	unsuppIEEE  = "0123456789abcdef" // Unbekanntes Ding, no definition
	newDevIEEE  = "00158d0099887766"
	newDevName  = "0x00158d0099887766"
	fp300Name   = "Büro Präsenz"
	h2Name      = "Wohnzimmer Schalter"
	bulbName    = "Stehlampe"
	smallWait   = 10 * time.Second
	shortTimout = 300 * time.Millisecond
)

// startZigbee runs the plugin in external mode with the given data directory
// and waits until it knows n devices.
func startZigbee(t *testing.T, br *testBroker, level, dataDir string, n int) (*handler, *recSink) {
	t.Helper()
	h, out, _ := startZigbeeCancel(t, br, level, dataDir, n)
	return h, out
}

// startZigbeeCancel is startZigbee, also returning what ends the plugin's
// context (a shutdown).
func startZigbeeCancel(t *testing.T, br *testBroker, level, dataDir string, n int) (*handler, *recSink, context.CancelFunc) {
	t.Helper()
	cfg, _ := json.Marshal(map[string]any{"mode": "external", "level": level, "mqtt_url": br.url,
		"mqtt_username": br.user, "mqtt_password": br.pass})
	out := &recSink{}
	h := &handler{dataDir: dataDir}
	ctx, cancel := context.WithCancel(context.Background())
	if err := h.start(ctx, out, nil, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); h.stop() })
	waitFor(t, "devices", smallWait, func() bool { return len(h.b.snapshotDevices()) >= n })
	return h, out, cancel
}

// act runs an action and decodes the answer into out (if not nil).
func act(t *testing.T, h *handler, action string, payload any, out any) error {
	t.Helper()
	raw, _ := json.Marshal(payload)
	res, err := h.Action(context.Background(), action, raw)
	if err == nil && out != nil {
		if jerr := json.Unmarshal(res, out); jerr != nil {
			t.Fatalf("%s answer %s: %v", action, res, jerr)
		}
	}
	return err
}

func errCode(err error) string {
	var pe *pluginsdk.Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	if err == nil {
		return ""
	}
	return "other: " + err.Error()
}

func requestsOf(f *fakez2m.Fake, prefix string) []fakez2m.Request {
	var out []fakez2m.Request
	for _, r := range f.Requests() {
		if strings.HasPrefix(r.Topic, prefix) {
			out = append(out, r)
		}
	}
	return out
}

func TestRenameRejectsTopicChars(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2", "hue_color_bulb")
	h, _ := startZigbee(t, br, levelManage, "", 2)
	bad := []string{"", " ", " lead", "trail ", "a/b", "/", "a#", "a+b", "a\x00b", "a\nb", "a\x7fb", "bridge", strings.Repeat("x", 129)}
	for _, name := range bad {
		err := act(t, h, "rename", map[string]any{"ieee": bulbIEEE, "name": name}, nil)
		if errCode(err) != "invalid_name" {
			t.Errorf("rename to %q: %v, want invalid_name", name, err)
		}
	}
	if err := act(t, h, "rename", map[string]any{"ieee": "ffff", "name": "ok"}, nil); errCode(err) != "unknown_device" {
		t.Errorf("unknown device: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if rs := requestsOf(fake, "bridge/request/device/rename"); len(rs) != 0 {
		t.Errorf("a rename was sent: %v", rs)
	}
	// The longest allowed name and umlauts pass.
	if err := act(t, h, "rename", map[string]any{"ieee": bulbIEEE, "name": strings.Repeat("ä", 128)}, nil); err != nil {
		t.Errorf("128 characters: %v", err)
	}
}

func TestRenameDuplicate(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2", "hue_color_bulb", "interviewing_device")
	h, _ := startZigbee(t, br, levelManage, "", 2)
	for _, name := range []string{h2Name, "Coordinator", "0x00ff00ff00ff00ff"} { // another device, the coordinator, a device still interviewing
		if err := act(t, h, "rename", map[string]any{"ieee": bulbIEEE, "name": name}, nil); errCode(err) != "name_taken" {
			t.Errorf("rename to %q: %v, want name_taken", name, err)
		}
	}
	if rs := requestsOf(fake, "bridge/request/device/rename"); len(rs) != 0 {
		t.Fatalf("a rename was sent: %v", rs)
	}
	// Names are case-sensitive, like Zigbee2MQTT's.
	if err := act(t, h, "rename", map[string]any{"ieee": bulbIEEE, "name": strings.ToUpper(h2Name)}, nil); err != nil {
		t.Errorf("case-different name: %v", err)
	}
	// Renaming to the own name sends nothing.
	n := len(requestsOf(fake, "bridge/request/device/rename"))
	if err := act(t, h, "rename", map[string]any{"ieee": h2IEEE, "name": h2Name}, nil); err != nil {
		t.Errorf("own name: %v", err)
	}
	if len(requestsOf(fake, "bridge/request/device/rename")) != n {
		t.Error("renaming to the own name sent a request")
	}
}

func TestRenameExternalWarns(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2", "hue_color_bulb")
	h, _ := startZigbee(t, br, levelManage, "", 2)
	var res map[string]any
	if err := act(t, h, "rename", map[string]any{"ieee": "0x" + strings.ToUpper(bulbIEEE[:4]) + bulbIEEE[4:], "name": "Leselampe"}, &res); err != nil {
		t.Fatal(err)
	}
	if res["ok"] != true || res["warning"] != "ha_affected" {
		t.Errorf("answer = %v", res)
	}
	rs := requestsOf(fake, "bridge/request/device/rename")
	if len(rs) != 1 {
		t.Fatalf("requests = %v", rs)
	}
	var sent map[string]any
	_ = json.Unmarshal(rs[0].Payload, &sent)
	if sent["to"] != "Leselampe" || sent["from"] != "0x"+bulbIEEE || sent["homeassistant_rename"] != false || sent["transaction"] == "" {
		t.Errorf("sent = %v", sent)
	}
	// The plugin follows the new name.
	waitFor(t, "the new name", smallWait, func() bool {
		var devs []deviceInfo
		_ = act(t, h, "list_devices", nil, &devs)
		for _, d := range devs {
			if d.IEEE == bulbIEEE && d.Name == "Leselampe" {
				return true
			}
		}
		return false
	})
	// In builtin mode nothing else is affected: no warning.
	h.mu.Lock()
	h.cfgMode = modeBuiltin
	h.mu.Unlock()
	res = nil
	if err := act(t, h, "rename", map[string]any{"ieee": bulbIEEE, "name": "Lampe"}, &res); err != nil || res["warning"] != nil {
		t.Errorf("builtin: %v %v", res, err)
	}
}

func TestManageActionsNeedManageLevel(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2", "aqara_fp300")
	manage := map[string]any{
		"permit_join": map[string]any{"seconds": 60}, "stop_join": nil,
		"rename": map[string]any{"ieee": h2IEEE, "name": "x"}, "remove": map[string]any{"ieee": h2IEEE},
		"reconfigure": map[string]any{"ieee": h2IEEE}, "interview": map[string]any{"ieee": h2IEEE},
		"set_settings": map[string]any{"ieee": fp300IEEE, "values": map[string]any{"presence_sensitivity": "high"}},
		"ota_check":    map[string]any{"ieee": fp300IEEE}, "ota_update": map[string]any{"ieee": fp300IEEE},
		"coordinator_backup": nil, "coordinator_backup_start": nil, "network_map_refresh": nil,
	}
	for _, level := range []string{levelControl, levelReadOnly} {
		h, _ := startZigbee(t, br, level, "", 2)
		for action, payload := range manage {
			if err := act(t, h, action, payload, nil); errCode(err) != "level_too_low" {
				t.Errorf("%s at level %s: %v, want level_too_low", action, level, err)
			}
		}
		for _, action := range []string{"list_devices", "coordinator", "pairing_status", "ota_status", "network_map"} {
			if err := act(t, h, action, nil, nil); err != nil {
				t.Errorf("read-only action %s at level %s: %v", action, level, err)
			}
		}
		if err := act(t, h, "get_settings", map[string]any{"ieee": fp300IEEE}, nil); err != nil {
			t.Errorf("get_settings at level %s: %v", level, err)
		}
	}
	time.Sleep(200 * time.Millisecond)
	if rs := fake.Requests(); len(rs) != 0 {
		t.Errorf("the fake received %v", rs)
	}
	h, _ := startZigbee(t, br, levelManage, "", 2)
	if err := act(t, h, "nope", nil, nil); errCode(err) != "unknown_action" {
		t.Errorf("unknown action: %v", err)
	}
}

func TestPairingStatusStages(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2")
	h, _ := startZigbee(t, br, levelManage, "", 1)
	h.known = func(ieee string) bool { return ieee == newDevIEEE }
	type joined struct {
		IEEE, Name, Stage, Model string
		Known                    bool
	}
	type status struct {
		Open      bool
		Remaining int
		Joined    []joined
	}
	get := func() status {
		var s status
		if err := act(t, h, "pairing_status", nil, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := get(); s.Open || s.Remaining != 0 || s.Joined == nil || len(s.Joined) != 0 {
		t.Errorf("before: %+v", s)
	}
	for _, bad := range []int{-1, 255} {
		if err := act(t, h, "permit_join", map[string]any{"seconds": bad}, nil); errCode(err) != "invalid_payload" {
			t.Errorf("seconds %d: %v", bad, err)
		}
	}
	if err := act(t, h, "permit_join", map[string]any{"via_ieee": unsuppIEEE}, nil); errCode(err) != "unknown_device" {
		t.Errorf("unknown router: %v", err)
	}
	var res map[string]any
	if err := act(t, h, "permit_join", map[string]any{}, &res); err != nil || res["seconds"] != 120.0 {
		t.Fatalf("permit_join default: %v %v", res, err)
	}
	if s := get(); !s.Open || s.Remaining < 118 || s.Remaining > 120 {
		t.Errorf("open: %+v", s)
	}
	rs := requestsOf(fake, "bridge/request/permit_join")
	var sent map[string]any
	_ = json.Unmarshal(rs[0].Payload, &sent)
	if sent["time"] != 120.0 {
		t.Errorf("sent %v", sent)
	}

	stage := func(want string) {
		t.Helper()
		waitFor(t, "stage "+want, smallWait, func() bool {
			s := get()
			return len(s.Joined) == 1 && s.Joined[0].Stage == want
		})
	}
	fake.Event("device_joined", map[string]any{"friendly_name": newDevName, "ieee_address": "0x" + newDevIEEE})
	stage("joined")
	fake.Event("device_interview", map[string]any{"friendly_name": newDevName, "ieee_address": "0x" + newDevIEEE, "status": "started"})
	stage("interviewing")
	fake.Event("device_interview", map[string]any{"friendly_name": newDevName, "ieee_address": "0x" + newDevIEEE, "status": "successful",
		"supported": true, "definition": map[string]any{"model": "E2001"}})
	stage("done")
	if j := get().Joined[0]; j.IEEE != newDevIEEE || j.Model != "E2001" || !j.Known || j.Name != newDevName {
		t.Errorf("joined = %+v", j)
	}
	fake.Event("device_interview", map[string]any{"friendly_name": newDevName, "ieee_address": "0x" + newDevIEEE, "status": "failed"})
	stage("failed")

	if err := act(t, h, "stop_join", nil, nil); err != nil {
		t.Fatal(err)
	}
	if s := get(); s.Open || s.Remaining != 0 {
		t.Errorf("after stop_join: %+v", s)
	}
	// Joining through a router names it.
	if err := act(t, h, "permit_join", map[string]any{"seconds": 30, "via_ieee": h2IEEE}, nil); err != nil {
		t.Fatal(err)
	}
	rs = requestsOf(fake, "bridge/request/permit_join")
	_ = json.Unmarshal(rs[len(rs)-1].Payload, &sent)
	if sent["device"] != h2Name || sent["time"] != 30.0 {
		t.Errorf("via router: %v", sent)
	}
	if s := get(); len(s.Joined) != 0 {
		t.Errorf("a new session keeps old entries: %+v", s)
	}
}

func TestRequestErrorsAndTimeout(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2")
	h, _ := startZigbee(t, br, levelManage, "", 1)
	fake.FailNext("device/interview", "Device is asleep")
	err := act(t, h, "interview", map[string]any{"ieee": h2IEEE}, nil)
	var pe *pluginsdk.Error
	if !errors.As(err, &pe) || pe.Code != "z2m_error" || pe.Message != "Device is asleep" {
		t.Errorf("error = %v", err)
	}
	h.requestTimeout = shortTimout
	fake.Delay("device/configure", 3*time.Second)
	if err := act(t, h, "reconfigure", map[string]any{"ieee": h2IEEE}, nil); errCode(err) != "timeout" {
		t.Errorf("timeout: %v", err)
	}
	h.requestTimeout = 0
	var res map[string]any
	if err := act(t, h, "interview", map[string]any{"ieee": h2IEEE}, &res); err != nil || res["ok"] != true {
		t.Errorf("interview: %v %v", res, err)
	}
	if err := act(t, h, "remove", map[string]any{"ieee": h2IEEE, "force": true}, nil); err != nil {
		t.Fatal(err)
	}
	rs := requestsOf(fake, "bridge/request/device/remove")
	var sent map[string]any
	_ = json.Unmarshal(rs[0].Payload, &sent)
	if sent["id"] != "0x"+h2IEEE || sent["force"] != true {
		t.Errorf("remove sent %v", sent)
	}
	waitFor(t, "device gone", smallWait, func() bool { return len(h.b.snapshotDevices()) == 0 })
}

func TestListDevicesCoordinatorBackup(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300", "aqara_h2", "unsupported_device")
	h, _ := startZigbee(t, br, levelManage, "", 3)
	fake.Report(fp300Name, map[string]any{"linkquality": 87, "battery": 64})
	var devs []deviceInfo
	waitFor(t, "state", smallWait, func() bool {
		devs = nil
		_ = act(t, h, "list_devices", nil, &devs)
		return len(devs) == 3 && devs[0].LinkQuality != nil
	})
	// Sorted by name: Büro Präsenz, Unbekanntes Ding, Wohnzimmer Schalter.
	if devs[0].Name != fp300Name || devs[1].Name != "Unbekanntes Ding" || devs[2].Name != h2Name {
		t.Errorf("order = %v %v %v", devs[0].Name, devs[1].Name, devs[2].Name)
	}
	d := devs[0]
	if d.IEEE != fp300IEEE || d.Model != "PS-S04D" || d.Vendor != "Aqara" || d.Type != "EndDevice" || d.PowerSource != "Battery" ||
		*d.LinkQuality != 87 || *d.Battery != 64 || !d.OTA || d.Interview != "SUCCESSFUL" {
		t.Errorf("device = %+v", d)
	}
	if devs[1].OTA || devs[1].Model != "TS9999" || devs[1].LinkQuality != nil {
		t.Errorf("unsupported = %+v", devs[1])
	}
	var c map[string]any
	if err := act(t, h, "coordinator", nil, &c); err != nil {
		t.Fatal(err)
	}
	if c["type"] != "fake" || c["ieee"] != "00124b0012345678" || c["firmware"] != "20240101" || c["channel"] != 11.0 || c["pan_id"] != 6754.0 || c["level"] != levelManage {
		t.Errorf("coordinator = %v", c)
	}
	var bk struct{ State, Filename, Base64 string }
	if err := act(t, h, "coordinator_backup_start", nil, &bk); err != nil || bk.State != "running" {
		t.Fatalf("backup start: %+v %v", bk, err)
	}
	waitFor(t, "backup", smallWait, func() bool {
		bk = struct{ State, Filename, Base64 string }{}
		return act(t, h, "coordinator_backup", nil, &bk) == nil && bk.State == "done"
	})
	if !strings.HasPrefix(bk.Filename, "coordinator-backup-") || !strings.HasSuffix(bk.Filename, ".zip") || bk.Base64 != "ZmFrZSBiYWNrdXA=" {
		t.Errorf("backup = %+v", bk)
	}
}

func TestSettingsFieldsFromExposes(t *testing.T) {
	d := fixture(t, "aqara_fp300")
	fields := settingFields(d.Definition.Exposes, map[string]any{"presence_sensitivity": "medium", "temperature": 21.5})
	if len(fields) != 1 {
		t.Fatalf("fields = %+v", fields)
	}
	f := fields[0]
	if f.Property != "presence_sensitivity" || f.Type != "enum" || f.Value != "medium" || len(f.Values) != 3 || f.Label == "" {
		t.Errorf("field = %+v", f)
	}
	for _, f := range fields {
		for _, banned := range []string{"temperature", "battery", "voltage", "linkquality", "presence"} {
			if f.Property == banned {
				t.Errorf("non-config expose %s listed", banned)
			}
		}
	}
	// Nested config exposes, numeric limits and binary values.
	one, ten, step := 1.0, 10.0, 1.0
	fs := settingFields([]z2mExpose{
		{Type: "composite", Property: "x", Features: []z2mExpose{
			{Type: "numeric", Property: "delay", Name: "delay", Category: "config", Access: 7, Unit: "s", ValueMin: &one, ValueMax: &ten, ValueStep: &step},
			{Type: "binary", Property: "led", Category: "config", Access: 7, ValueOn: "ON", ValueOff: "OFF"},
			{Type: "binary", Property: "readonly", Category: "config", Access: 1},
			{Type: "list", Property: "weird", Category: "config", Access: 7},
		}},
	}, nil)
	if len(fs) != 2 || fs[0].Property != "delay" || *fs[0].Min != 1 || *fs[0].Max != 10 || fs[0].Unit != "s" || fs[0].Label != "delay" ||
		fs[1].Property != "led" || len(fs[1].Values) != 2 || fs[1].Value != nil {
		t.Errorf("nested = %+v", fs)
	}
}

func TestGetAndSetSettings(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	h, _ := startZigbee(t, br, levelManage, "", 1)
	fake.Report(fp300Name, map[string]any{"presence_sensitivity": "low"})
	waitFor(t, "the value", smallWait, func() bool {
		var res struct{ Fields []settingField }
		_ = act(t, h, "get_settings", map[string]any{"ieee": fp300IEEE}, &res)
		return len(res.Fields) == 1 && res.Fields[0].Value == "low"
	})
	for name, vals := range map[string]map[string]any{
		"invalid_value":   {"presence_sensitivity": "extreme"},
		"unknown_setting": {"temperature": 3},
		"invalid_payload": {},
	} {
		if err := act(t, h, "set_settings", map[string]any{"ieee": fp300IEEE, "values": vals}, nil); errCode(err) != name {
			t.Errorf("%v: %v, want %s", vals, err, name)
		}
	}
	if rs := requestsOf(fake, fp300Name+"/set"); len(rs) != 0 {
		t.Fatalf("invalid settings were sent: %v", rs)
	}
	if err := act(t, h, "set_settings", map[string]any{"ieee": fp300IEEE, "values": map[string]any{"presence_sensitivity": "high"}}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the set", smallWait, func() bool { return len(requestsOf(fake, fp300Name+"/set")) == 1 })
	if p := string(requestsOf(fake, fp300Name+"/set")[0].Payload); p != `{"presence_sensitivity":"high"}` {
		t.Errorf("sent %s", p)
	}
}

func TestOTANotSupported(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "unsupported_device", "interviewing_device")
	h, _ := startZigbee(t, br, levelManage, "", 2)
	for _, action := range []string{"ota_status", "ota_check"} {
		var st otaStatus
		if err := act(t, h, action, map[string]any{"ieee": unsuppIEEE}, &st); err != nil || st.State != otaNotSupported {
			t.Errorf("%s: %+v %v", action, st, err)
		}
	}
	if err := act(t, h, "ota_update", map[string]any{"ieee": unsuppIEEE}, nil); errCode(err) != "ota_not_supported" {
		t.Errorf("ota_update: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if rs := requestsOf(fake, "bridge/request/device/ota_update"); len(rs) != 0 {
		t.Errorf("sent %v", rs)
	}
	// Definition-level variants.
	for raw, want := range map[string]bool{`{"supports_ota":true}`: true, `{"supports_ota":false,"ota":true}`: false,
		`{"ota":true}`: true, `{"ota":{"x":1}}`: true, `{"ota":false}`: false, `{}`: false} {
		var def z2mDefinition
		_ = json.Unmarshal([]byte(raw), &def)
		if got := (z2mDevice{Definition: &def}).supportsOTA(); got != want {
			t.Errorf("%s: supportsOTA = %v", raw, got)
		}
	}
}

func TestOTAAvailable(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	h, _ := startZigbee(t, br, levelManage, t.TempDir(), 1)
	status := func() otaStatus {
		var st otaStatus
		if err := act(t, h, "ota_status", map[string]any{"ieee": fp300IEEE}, &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := status(); st.State != otaUnknown {
		t.Fatalf("before a check: %+v", st)
	}
	if err := act(t, h, "ota_update", map[string]any{"ieee": fp300IEEE}, nil); errCode(err) != "no_update_available" {
		t.Errorf("update without check: %v", err)
	}
	// Up to date first.
	var st otaStatus
	if err := act(t, h, "ota_check", map[string]any{"ieee": fp300IEEE}, &st); err != nil || st.State != otaUpToDate || st.At == "" {
		t.Fatalf("check: %+v %v", st, err)
	}
	fake.SetUpdateAvailable(fp300Name, true)
	fake.Report(fp300Name, map[string]any{"update": map[string]any{"state": "available", "installed_version": 1, "latest_version": 2}})
	if err := act(t, h, "ota_check", map[string]any{"ieee": fp300IEEE}, &st); err != nil || st.State != otaAvailable {
		t.Fatalf("check: %+v %v", st, err)
	}
	waitFor(t, "version", smallWait, func() bool { s := status(); return s.State == otaAvailable && s.Version == "2" })

	fake.Delay("ota_update/update", 400*time.Millisecond)
	if err := act(t, h, "ota_update", map[string]any{"ieee": fp300IEEE}, &st); err != nil || st.State != otaUpdating {
		t.Fatalf("update: %+v %v", st, err)
	}
	if err := act(t, h, "ota_update", map[string]any{"ieee": fp300IEEE}, nil); errCode(err) != "ota_busy" {
		t.Errorf("second update: %v", err)
	}
	fake.Report(fp300Name, map[string]any{"update": map[string]any{"state": "updating", "progress": 42.5, "remaining": 100, "latest_version": 2}})
	waitFor(t, "progress", smallWait, func() bool {
		s := status()
		return s.State == otaUpdating && s.Progress != nil && *s.Progress == 42.5
	})
	waitFor(t, "end of the update", smallWait, func() bool { return !h.ota.isUpdating(fp300IEEE) })
	fake.Report(fp300Name, map[string]any{"update": map[string]any{"state": "idle", "installed_version": 2, "latest_version": 2}})
	waitFor(t, "up to date", smallWait, func() bool { s := status(); return s.State == otaUpToDate && s.Version == "2" })
}

func TestOTATimeoutStaysFailed(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	dir := t.TempDir()
	h, _ := startZigbee(t, br, levelManage, dir, 1)
	h.otaCheckTimeout = shortTimout
	fake.Delay("ota_update/check", 3*time.Second)
	var st otaStatus
	if err := act(t, h, "ota_check", map[string]any{"ieee": fp300IEEE}, &st); err != nil {
		t.Fatal(err)
	}
	if st.State != otaFailed || st.Reason != "no_response" || st.At == "" {
		t.Fatalf("check = %+v", st)
	}
	at := st.At

	// The failure survives a restart of the plugin, and a live "available"
	// state does not hide it.
	h2, _ := startZigbee(t, br, levelManage, dir, 1)
	fake.Report(fp300Name, map[string]any{"update": map[string]any{"state": "available", "latest_version": 2}})
	waitFor(t, "state", smallWait, func() bool { _, r, _ := h2.deviceRaw(fp300IEEE); return r["update"] != nil })
	var st2 otaStatus
	if err := act(t, h2, "ota_status", map[string]any{"ieee": fp300IEEE}, &st2); err != nil {
		t.Fatal(err)
	}
	if st2.State != otaFailed || st2.Reason != "no_response" || st2.At != at {
		t.Errorf("after restart = %+v", st2)
	}
	var all []otaStatus
	if err := act(t, h2, "ota_status", nil, &all); err != nil || len(all) != 1 || all[0].State != otaFailed {
		t.Errorf("all = %+v %v", all, err)
	}
	// The next successful check clears it.
	fake.Delay("ota_update/check", 0)
	fake.SetUpdateAvailable(fp300Name, true)
	st2 = otaStatus{}
	if err := act(t, h2, "ota_check", map[string]any{"ieee": fp300IEEE}, &st2); err != nil || st2.State != otaAvailable {
		t.Fatalf("recheck = %+v %v", st2, err)
	}
	var st3 otaStatus
	if err := act(t, h2, "ota_status", map[string]any{"ieee": fp300IEEE}, &st3); err != nil || st3.State != otaAvailable || st3.Reason != "" {
		t.Errorf("status = %+v %v", st3, err)
	}
	// A corrupt ota.json is ignored, not fatal.
	s, err := loadOTA(t.TempDir())
	if err != nil || len(s.recs) != 0 {
		t.Errorf("empty dir: %v", err)
	}
}

func (h *handler) deviceRaw(ieee string) (z2mDevice, map[string]any, error) {
	d, err := h.device(ieee)
	return d.dev, d.raw, err
}

func mapState(t *testing.T, h *handler) (state, errText string, nodes, links, hints int, raw map[string]any) {
	t.Helper()
	var m map[string]any
	if err := act(t, h, "network_map", nil, &m); err != nil {
		t.Fatal(err)
	}
	n := func(k string) int { l, _ := m[k].([]any); return len(l) }
	st, _ := m["state"].(string)
	e, _ := m["error"].(string)
	return st, e, n("nodes"), n("links"), n("hints"), m
}

const testMapJSON = `{"nodes":[
	  {"ieeeAddr":"0x00124b0012345678","friendlyName":"Coordinator","type":"Coordinator","networkAddress":0},
	  {"ieeeAddr":"0x54ef4410004e5f6a","friendlyName":"Wohnzimmer Schalter","type":"Router","networkAddress":1},
	  {"ieeeAddr":"0x54ef44100aa11bb2","friendlyName":"Büro Präsenz","type":"EndDevice","networkAddress":2}],
	 "links":[
	  {"source":{"ieeeAddr":"0x54ef4410004e5f6a"},"target":{"ieeeAddr":"0x00124b0012345678"},"linkquality":120,"relationship":1},
	  {"sourceIeeeAddr":"0x54ef44100aa11bb2","targetIeeeAddr":"0x54ef4410004e5f6a","lqi":12,"relationship":1}]}`

func TestNetworkMapRefreshInBackground(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2", "aqara_fp300", "aqara_wsdcgq11lm")
	h, _ := startZigbee(t, br, levelManage, "", 3) // refreshing sends a request into the mesh: manage
	fake.Report(fp300Name, map[string]any{"linkquality": 12})
	fake.SetNetworkMap(json.RawMessage(testMapJSON))
	waitFor(t, "linkquality", smallWait, func() bool {
		d, _ := h.device(fp300IEEE)
		return d.raw["linkquality"] != nil
	})
	if st, _, n, l, hn, _ := mapState(t, h); st != "idle" || n != 0 || l != 0 || hn != 0 {
		t.Fatalf("before the first refresh: %s %d %d %d", st, n, l, hn)
	}
	fake.Delay("bridge/request/networkmap", 800*time.Millisecond)
	start := time.Now()
	var res map[string]any
	if err := act(t, h, "network_map_refresh", nil, &res); err != nil || res["state"] != "running" {
		t.Fatalf("refresh: %v %v", res, err)
	}
	if err := act(t, h, "network_map_refresh", nil, &res); err != nil || res["state"] != "running" {
		t.Fatalf("second refresh: %v %v", res, err)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Errorf("refresh took %s", time.Since(start))
	}
	if st, _, _, _, _, _ := mapState(t, h); st != "running" {
		t.Errorf("state = %s", st)
	}
	waitFor(t, "the map", smallWait, func() bool { st, _, _, _, _, _ := mapState(t, h); return st == "idle" })
	if rs := requestsOf(fake, "bridge/request/networkmap"); len(rs) != 1 || !strings.Contains(string(rs[0].Payload), `"type":"raw"`) || !strings.Contains(string(rs[0].Payload), `"routes":false`) {
		t.Errorf("requests = %v", rs)
	}
	var m struct {
		State, At string
		Nodes     []mapNode
		Links     []mapLink
		Hints     []struct {
			Kind   string
			Params map[string]any
		}
	}
	if err := act(t, h, "network_map", nil, &m); err != nil {
		t.Fatal(err)
	}
	if m.At == "" || len(m.Nodes) != 3 || m.Nodes[0].Name != fp300Name || m.Nodes[1].Name != "Coordinator" || m.Nodes[2].Name != h2Name {
		t.Fatalf("map = %+v", m)
	}
	if m.Nodes[0].LinkQuality == nil || *m.Nodes[0].LinkQuality != 12 || m.Nodes[1].LinkQuality != nil || m.Nodes[0].Type != "EndDevice" {
		t.Errorf("nodes = %+v", m.Nodes)
	}
	if len(m.Links) != 2 || m.Links[0].Source != h2IEEE || m.Links[0].Target != "00124b0012345678" || m.Links[1].Source != fp300IEEE ||
		m.Links[1].Target != h2IEEE || *m.Links[1].LinkQuality != 12 || m.Links[1].Relationship != "child" {
		t.Errorf("links = %+v", m.Links)
	}
	var kinds []string
	for _, hn := range m.Hints {
		kinds = append(kinds, hn.Kind+":"+hn.Params["name"].(string))
	}
	if len(kinds) != 2 || kinds[0] != "missing_from_map:Bad Klima" || kinds[1] != "weak_link:"+fp300Name {
		t.Errorf("hints = %v", kinds)
	}

	// A failing refresh reports the error and keeps the previous map.
	fake.Delay("bridge/request/networkmap", 0)
	fake.FailNext("networkmap", "coordinator busy")
	if err := act(t, h, "network_map_refresh", nil, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "failure", smallWait, func() bool { st, _, _, _, _, _ := mapState(t, h); return st == "failed" })
	if st, e, n, l, _, _ := mapState(t, h); st != "failed" || e != "coordinator busy" || n != 3 || l != 2 {
		t.Errorf("after failure: %s %q %d %d", st, e, n, l)
	}
	// And the next success clears it.
	if err := act(t, h, "network_map_refresh", nil, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "recovery", smallWait, func() bool { st, e, _, _, _, _ := mapState(t, h); return st == "idle" && e == "" })
	// Not a raw map.
	if _, err := parseNetworkMap(json.RawMessage(`{"value":"digraph"}`)); errCode(err) != "bad_response" {
		t.Errorf("graphviz value: %v", err)
	}
}

func TestOTAUpdateFlow(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300", "unsupported_device")
	h, _ := startZigbee(t, br, levelManage, t.TempDir(), 2)
	fake.SetUpdateAvailable(fp300Name, true)
	if err := act(t, h, "ota_update", map[string]any{"ieee": fp300IEEE}, nil); errCode(err) != "no_update_available" {
		t.Errorf("before a check: %v", err)
	}
	if err := act(t, h, "ota_update", map[string]any{"ieee": unsuppIEEE}, nil); errCode(err) != "ota_not_supported" {
		t.Errorf("unsupported: %v", err)
	}
	if err := act(t, h, "ota_check", map[string]any{"ieee": fp300IEEE}, nil); err != nil {
		t.Fatal(err)
	}
	fake.Delay("ota_update/update", 500*time.Millisecond)
	var st otaStatus
	start := time.Now()
	if err := act(t, h, "ota_update", map[string]any{"ieee": fp300IEEE}, &st); err != nil || st.State != otaUpdating {
		t.Fatalf("update: %+v %v", st, err)
	}
	if time.Since(start) > 400*time.Millisecond {
		t.Errorf("ota_update waited for the transfer: %s", time.Since(start))
	}
	if err := act(t, h, "ota_update", map[string]any{"ieee": fp300IEEE}, nil); errCode(err) != "ota_busy" {
		t.Errorf("repeat: %v", err)
	}
	waitFor(t, "the request", smallWait, func() bool { return len(requestsOf(fake, "bridge/request/device/ota_update/update")) == 1 })
	rs := requestsOf(fake, "bridge/request/device/ota_update/update")
	var sent map[string]any
	if len(rs) != 1 {
		t.Fatalf("requests = %v", rs)
	}
	_ = json.Unmarshal(rs[0].Payload, &sent)
	if sent["id"] != "0x"+fp300IEEE {
		t.Errorf("sent %v", sent)
	}
	waitFor(t, "settled", smallWait, func() bool {
		var s otaStatus
		_ = act(t, h, "ota_status", map[string]any{"ieee": fp300IEEE}, &s)
		return s.State == otaUpToDate
	})

	// Zigbee2MQTT refuses: failed with its message, kept until a good check.
	fake.Delay("ota_update/update", 0)
	if err := act(t, h, "ota_check", map[string]any{"ieee": fp300IEEE}, &st); err != nil || st.State != otaAvailable {
		t.Fatalf("recheck: %+v %v", st, err)
	}
	fake.FailNext("ota_update/update", "Update of 'x' failed (battery too low)")
	if err := act(t, h, "ota_update", map[string]any{"ieee": fp300IEEE}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "failure", smallWait, func() bool {
		var s otaStatus
		_ = act(t, h, "ota_status", map[string]any{"ieee": fp300IEEE}, &s)
		return s.State == otaFailed && s.Reason == "Update of 'x' failed (battery too low)" && s.At != ""
	})
}

func TestOTAUpdateShutdownIsNotAFailure(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	dir := t.TempDir()
	h, _, cancel := startZigbeeCancel(t, br, levelManage, dir, 1)
	fake.SetUpdateAvailable(fp300Name, true)
	if err := act(t, h, "ota_check", map[string]any{"ieee": fp300IEEE}, nil); err != nil {
		t.Fatal(err)
	}
	fake.Delay("ota_update/update", 5*time.Second)
	if err := act(t, h, "ota_update", map[string]any{"ieee": fp300IEEE}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the request", smallWait, func() bool { return len(requestsOf(fake, "bridge/request/device/ota_update/update")) == 1 })
	cancel()
	waitFor(t, "the update to end", smallWait, func() bool { return !h.ota.isUpdating(fp300IEEE) })
	if r, _ := h.ota.get(fp300IEEE); r.State == otaFailed {
		t.Errorf("shutdown recorded %+v", r)
	}
	s, err := loadOTA(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r := s.recs[fp300IEEE]; r.State == otaFailed || strings.Contains(r.Reason, "canceled") {
		t.Errorf("persisted %+v", r)
	}
}

func TestDeviceActionsSendTheRequest(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_h2", "aqara_fp300")
	h, _ := startZigbee(t, br, levelManage, "", 2)
	cases := []struct {
		action, topic string
		payload       map[string]any
		want          map[string]any
	}{
		{"reconfigure", "bridge/request/device/configure", map[string]any{"ieee": h2IEEE}, map[string]any{"id": "0x" + h2IEEE}},
		{"interview", "bridge/request/device/interview", map[string]any{"ieee": fp300IEEE}, map[string]any{"id": "0x" + fp300IEEE}},
		{"remove", "bridge/request/device/remove", map[string]any{"ieee": h2IEEE}, map[string]any{"id": "0x" + h2IEEE, "force": false}},
	}
	for _, c := range cases {
		var res map[string]any
		if err := act(t, h, c.action, c.payload, &res); err != nil || res["ok"] != true {
			t.Errorf("%s: %v %v", c.action, res, err)
		}
		rs := requestsOf(fake, c.topic)
		if len(rs) != 1 {
			t.Errorf("%s: requests = %v", c.action, rs)
			continue
		}
		var sent map[string]any
		_ = json.Unmarshal(rs[0].Payload, &sent)
		tx, _ := sent["transaction"].(string)
		delete(sent, "transaction")
		if tx == "" || len(sent) != len(c.want) {
			t.Errorf("%s: sent %v", c.action, sent)
		}
		for k, v := range c.want {
			if sent[k] != v {
				t.Errorf("%s: %s = %v, want %v", c.action, k, sent[k], v)
			}
		}
	}
}
