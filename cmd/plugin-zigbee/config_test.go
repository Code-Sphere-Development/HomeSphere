package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseConfigDefaults(t *testing.T) {
	for _, raw := range []string{"", "{}", "null"} {
		c, err := parseConfig(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if c.Mode != modeBuiltin || c.Level != levelManage || c.BaseTopic != "zigbee2mqtt" || c.Channel != 11 || c.RestoreSettings != "auto" {
			t.Errorf("%q: defaults = %+v", raw, c)
		}
	}
	c, err := parseConfig(json.RawMessage(`{"mode":"external","mqtt_url":"mqtt://192.168.178.44:1883","mqtt_username":"u","mqtt_password":"p"}`))
	if err != nil || c.Level != levelControl || c.MQTTURL != "mqtt://192.168.178.44:1883" {
		t.Errorf("external = %+v, %v", c, err)
	}
	c, err = parseConfig(json.RawMessage(`{"mode":"external","level":"read_only","mqtt_url":"mqtts://h:8883","base_topic":"z2m/haus"}`))
	if err != nil || c.Level != levelReadOnly || c.BaseTopic != "z2m/haus" {
		t.Errorf("external = %+v, %v", c, err)
	}
}

func TestParseConfigRejects(t *testing.T) {
	for _, raw := range []string{
		`[]`, `{"mode":"cloud"}`, `{"level":"root"}`, `{"base_topic":"a/#"}`, `{"base_topic":"/a"}`, `{"base_topic":"a/"}`,
		`{"base_topic":"$SYS"}`, `{"channel":5}`, `{"channel":30}`, `{"restore_settings":"maybe"}`,
		`{"mode":"external"}`, `{"mode":"external","mqtt_url":"http://x"}`, `{"mode":"external","mqtt_url":"mqtt://"}`,
		`{"mode":"external","mqtt_url":"mqtt://user:secret-pw@host:1883"}`,
	} {
		_, err := parseConfig(json.RawMessage(raw))
		if err == nil {
			t.Errorf("%s accepted", raw)
		} else if strings.Contains(err.Error(), "secret-pw") {
			t.Errorf("%s: error leaks the password: %v", raw, err)
		}
	}
}

func TestConnectionFor(t *testing.T) {
	access := func() (string, string, string, bool) { return "mqtt://127.0.0.1:1883", "plugin-zigbee-x", "pw", true }
	c, _ := parseConfig(nil)
	conn, err := connectionFor(c, access)
	if err != nil || conn != (connection{URL: "mqtt://127.0.0.1:1883", Username: "plugin-zigbee-x", Password: "pw", Base: "zigbee2mqtt"}) {
		t.Errorf("builtin = %+v, %v", conn, err)
	}
	if _, err := connectionFor(c, func() (string, string, string, bool) { return "", "", "", false }); err == nil {
		t.Error("builtin without MQTT access")
	}
	c, _ = parseConfig(json.RawMessage(`{"mode":"external","mqtt_url":"mqtt://h:1","mqtt_username":"u","mqtt_password":"p","base_topic":"z"}`))
	if conn, err := connectionFor(c, access); err != nil || conn != (connection{URL: "mqtt://h:1", Username: "u", Password: "p", Base: "z"}) {
		t.Errorf("external = %+v, %v", conn, err)
	}
}

func TestParseConfigSerialValidation(t *testing.T) {
	ok := []string{"", "/dev/ttyUSB0", "/dev/serial/by-id/usb-Nabu_Casa-if00", "tcp://192.168.1.5:6638", "tcp://coordinator.local:6638", "tcp://[::1]:6638"}
	for _, p := range ok {
		raw, _ := json.Marshal(map[string]any{"serial_port": p})
		if _, err := parseConfig(raw); err != nil {
			t.Errorf("serial_port %q rejected: %v", p, err)
		}
	}
	bad := []string{"/dev/../etc/passwd", "/etc/passwd", "ttyUSB0", "/dev/", "/dev//tty", "/dev/tty/", "tcp://x", "tcp://:6638",
		"tcp://h:0", "tcp://h:65536", "tcp://h:abc", "tcp://h p:1", "tcp://h/x:1", "file:///x", "/dev/tty\x00", "/dev/tty\nUSB", "/dev/tty\x7f", "http://h:1"}
	for _, p := range bad {
		raw, _ := json.Marshal(map[string]any{"serial_port": p})
		if _, err := parseConfig(raw); err == nil {
			t.Errorf("serial_port %q accepted", p)
		}
	}
	for _, a := range []string{"", "auto", "zstack", "ember", "deconz", "zigate"} {
		raw, _ := json.Marshal(map[string]any{"adapter": a})
		if _, err := parseConfig(raw); err != nil {
			t.Errorf("adapter %q rejected: %v", a, err)
		}
	}
	for _, a := range []string{"ezsp", "x\ny", "ember\n", "../x", "EMBER"} {
		raw, _ := json.Marshal(map[string]any{"adapter": a})
		if _, err := parseConfig(raw); err == nil {
			t.Errorf("adapter %q accepted", a)
		}
	}
	// External mode does not use them.
	if _, err := parseConfig([]byte(`{"mode":"external","mqtt_url":"mqtt://h:1883","serial_port":"x","adapter":"y"}`)); err != nil {
		t.Errorf("external mode: %v", err)
	}
}
