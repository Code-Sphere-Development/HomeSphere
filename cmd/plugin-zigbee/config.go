package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// Modes (configuration "mode").
const (
	modeBuiltin  = "builtin"
	modeExternal = "external"
)

// Levels (configuration "level"): read_only sends no commands, control
// sends commands to devices, manage additionally allows the management
// actions.
const (
	levelReadOnly = "read_only"
	levelControl  = "control"
	levelManage   = "manage"
)

const defaultBaseTopic = "zigbee2mqtt"

// config is the plugin configuration (plugins/zigbee/schema.json).
type config struct {
	Mode      string `json:"mode"`
	Level     string `json:"level"`
	BaseTopic string `json:"base_topic"`

	// External mode.
	MQTTURL      string `json:"mqtt_url"`
	MQTTUsername string `json:"mqtt_username"`
	MQTTPassword string `json:"mqtt_password"`

	// Builtin mode (used by the Zigbee2MQTT child process).
	SerialPort      string `json:"serial_port"`
	Adapter         string `json:"adapter"`
	Channel         int    `json:"channel"`
	RestoreSettings string `json:"restore_settings"`
}

// parseConfig decodes and checks the configuration and fills in the
// defaults: mode builtin, level manage (builtin) or control (external),
// base topic zigbee2mqtt, channel 11, restore_settings auto. An empty
// configuration is valid. Errors never contain the password.
func parseConfig(raw json.RawMessage) (config, error) {
	var c config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c); err != nil {
			return config{}, errors.New("configuration is not a JSON object of the expected shape")
		}
	}
	switch c.Mode {
	case "":
		c.Mode = modeBuiltin
	case modeBuiltin, modeExternal:
	default:
		return config{}, fmt.Errorf("configuration: mode must be %s or %s", modeBuiltin, modeExternal)
	}
	switch c.Level {
	case "":
		c.Level = levelManage
		if c.Mode == modeExternal {
			c.Level = levelControl
		}
	case levelReadOnly, levelControl, levelManage:
	default:
		return config{}, fmt.Errorf("configuration: level must be %s, %s or %s", levelReadOnly, levelControl, levelManage)
	}
	if c.BaseTopic == "" {
		c.BaseTopic = defaultBaseTopic
	}
	if !validBaseTopic(c.BaseTopic) {
		return config{}, errors.New("configuration: base_topic must be a plain topic prefix without wildcards")
	}
	if c.Channel == 0 {
		c.Channel = 11
	}
	if c.Channel < 11 || c.Channel > 26 {
		return config{}, errors.New("configuration: channel must be between 11 and 26")
	}
	if c.Mode == modeBuiltin {
		if err := validateSerial(c.SerialPort, c.Adapter); err != nil {
			return config{}, err
		}
	}
	switch c.RestoreSettings {
	case "":
		c.RestoreSettings = "auto"
	case "auto", "ask", "off":
	default:
		return config{}, errors.New("configuration: restore_settings must be auto, ask or off")
	}
	if c.Mode == modeExternal {
		c.MQTTURL = strings.TrimSpace(c.MQTTURL)
		u, err := url.Parse(c.MQTTURL)
		if err != nil || u.Host == "" || !validScheme(u.Scheme) {
			return config{}, errors.New("configuration: mqtt_url must be an mqtt:// or mqtts:// URL")
		}
		if u.User != nil {
			return config{}, errors.New("configuration: mqtt_url must not contain credentials; use mqtt_username and mqtt_password")
		}
	}
	return c, nil
}

func validScheme(s string) bool {
	switch s {
	case "mqtt", "mqtts", "tcp", "ssl", "tls":
		return true
	}
	return false
}

// validBaseTopic reports whether t is a plain topic prefix.
func validBaseTopic(t string) bool {
	return t != "" && !strings.HasPrefix(t, "/") && !strings.HasSuffix(t, "/") && !strings.HasPrefix(t, "$") &&
		!strings.ContainsAny(t, "#+\x00") && !strings.Contains(t, "//")
}

// connection is what the MQTT client needs; it changes with the
// configuration (and in builtin mode with the core's session account).
type connection struct {
	URL, Username, Password, Base string
}

// connectionFor returns the MQTT connection for cfg; builtin mode uses the
// core's broker account (access), external mode the configured one.
func connectionFor(cfg config, access func() (url, user, pass string, ok bool)) (connection, error) {
	if cfg.Mode == modeExternal {
		return connection{URL: cfg.MQTTURL, Username: cfg.MQTTUsername, Password: cfg.MQTTPassword, Base: cfg.BaseTopic}, nil
	}
	u, user, pass, ok := access()
	if !ok {
		return connection{}, errors.New("the core gave no MQTT access (manifest needs: [mqtt])")
	}
	return connection{URL: u, Username: user, Password: pass, Base: cfg.BaseTopic}, nil
}

// validateSerial checks what ends up in Zigbee2MQTT's configuration.yaml:
// the adapter is one of the known types ("auto" and "" mean autodetect), the
// port empty, a plain absolute /dev/ path, or tcp://host:port (a network
// coordinator).
func validateSerial(port, adapter string) error {
	switch adapter {
	case "", "auto", "zstack", "ember", "deconz", "zigate":
	default:
		return errors.New("configuration: adapter must be auto, zstack, ember, deconz or zigate")
	}
	if port == "" {
		return nil
	}
	for _, r := range port {
		if r < 0x20 || r == 0x7f {
			return errors.New("configuration: serial_port contains control characters")
		}
	}
	if strings.HasPrefix(port, "tcp://") {
		host, p, err := net.SplitHostPort(strings.TrimPrefix(port, "tcp://"))
		n, perr := strconv.Atoi(p)
		if err != nil || perr != nil || n < 1 || n > 65535 || !validHost(host) {
			return errors.New("configuration: serial_port must be tcp://<host>:<port> with a port from 1 to 65535")
		}
		return nil
	}
	if !strings.HasPrefix(port, "/dev/") || path.Clean(port) != port || len(port) == len("/dev/") {
		return errors.New("configuration: serial_port must be empty, an absolute path below /dev/ (without .. or //) or tcp://<host>:<port>")
	}
	return nil
}

// validHost accepts an IP address or a DNS name (letters, digits, - and .).
func validHost(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	if h == "" || len(h) > 253 || strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
		return false
	}
	for _, r := range h {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}
