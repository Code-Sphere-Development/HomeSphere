package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// errZ2MConfigCorrupt: configuration.yaml exists but cannot be parsed; it is
// left untouched.
var errZ2MConfigCorrupt = errors.New("configuration.yaml ist beschädigt")

// z2mDirName is the Zigbee2MQTT data directory below the plugin's data
// directory (ZIGBEE2MQTT_DATA).
const z2mDirName = "z2m"

// z2mDataDir returns <dataDir>/z2m.
func z2mDataDir(dataDir string) string { return filepath.Join(dataDir, z2mDirName) }

// writeZ2MConfig writes <dataDir>/z2m/configuration.yaml for the builtin
// Zigbee2MQTT and returns its path. It runs before every start because the
// broker credentials change with every plugin session.
//
// The file is merged, not replaced: Zigbee2MQTT keeps what it learns in
// the same file (the generated pan_id and ext_pan_id, device names,
// groups, settings version), and dropping that would create a new Zigbee
// network on every start. Only the keys the plugin owns are overwritten.
// The network key lives in secret.yaml, is generated once and kept.
func writeZ2MConfig(dataDir string, c config, mqttURL, user, pass string) (string, error) {
	dir := z2mDataDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	if err := ensureNetworkKey(filepath.Join(dir, "secret.yaml")); err != nil {
		return "", err
	}
	server, err := z2mServerURL(mqttURL)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "configuration.yaml")
	conf := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := yaml.Unmarshal(raw, &conf); err != nil || conf == nil {
			// Never replace it: a fresh file would make Zigbee2MQTT form a new
			// network and every paired device would be lost.
			return "", fmt.Errorf("%w: %s", errZ2MConfigCorrupt, path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	sub := func(key string) map[string]any {
		m, ok := conf[key].(map[string]any)
		if !ok {
			m = map[string]any{}
			conf[key] = m
		}
		return m
	}
	mqtt := sub("mqtt")
	mqtt["server"], mqtt["user"], mqtt["password"], mqtt["base_topic"] = server, user, pass, c.BaseTopic

	serial := sub("serial")
	setOrDelete(serial, "port", c.SerialPort)
	adapter := c.Adapter
	if adapter == "auto" {
		adapter = "" // not a Zigbee2MQTT value: autodetect
	}
	setOrDelete(serial, "adapter", adapter)

	adv := sub("advanced")
	// The channel is the network's: changing it in an existing network
	// takes every device offline until it is re-paired (and a migrated
	// stick brings its own). It is only set when the file is new or has
	// none; a different configured value is reported (z2mChannel).
	if _, ok := adv["channel"]; !ok {
		adv["channel"] = c.Channel
	}
	adv["network_key"] = "!secret.yaml network_key"
	if _, ok := adv["pan_id"]; !ok {
		adv["pan_id"] = "GENERATE"
	}
	if _, ok := adv["ext_pan_id"]; !ok {
		adv["ext_pan_id"] = "GENERATE"
	}
	adv["log_output"] = []any{"console"}

	sub("availability")["enabled"] = true
	sub("frontend")["enabled"] = false
	sub("homeassistant")["enabled"] = false

	out, err := yaml.Marshal(conf)
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(path, out); err != nil {
		return "", err
	}
	return path, nil
}

// z2mChannel returns the channel of an existing configuration.yaml
// (false if there is none or it has no readable channel).
func z2mChannel(dataDir string) (int, bool) {
	raw, err := os.ReadFile(filepath.Join(z2mDataDir(dataDir), "configuration.yaml"))
	if err != nil {
		return 0, false
	}
	var conf struct {
		Advanced struct {
			Channel *int `yaml:"channel"`
		} `yaml:"advanced"`
	}
	if yaml.Unmarshal(raw, &conf) != nil || conf.Advanced.Channel == nil {
		return 0, false
	}
	return *conf.Advanced.Channel, true
}

func setOrDelete(m map[string]any, key, value string) {
	if value == "" {
		delete(m, key) // Zigbee2MQTT autodetects
		return
	}
	m[key] = value
}

// z2mServerURL turns the broker URL of the SDK (paho schemes such as tcp://)
// into the scheme Zigbee2MQTT's MQTT client wants.
func z2mServerURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("invalid MQTT URL for Zigbee2MQTT")
	}
	switch u.Scheme {
	case "tcp", "mqtt":
		u.Scheme = "mqtt"
	case "ssl", "tls", "mqtts":
		u.Scheme = "mqtts"
	default:
		return "", fmt.Errorf("unsupported MQTT URL scheme %q", u.Scheme)
	}
	return u.String(), nil
}

// ensureNetworkKey creates secret.yaml with a random 16-byte network_key
// unless it already holds one.
func ensureNetworkKey(path string) error {
	if raw, err := os.ReadFile(path); err == nil {
		var s struct {
			Key []int `yaml:"network_key"`
		}
		if yaml.Unmarshal(raw, &s) == nil && len(s.Key) == 16 {
			return nil
		}
		return fmt.Errorf("%s exists but holds no valid network_key; not overwriting it (back it up and remove it to create a new network)", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	ints := make([]int, len(key))
	for i, b := range key {
		ints[i] = int(b)
	}
	out, err := yaml.Marshal(map[string]any{"network_key": ints})
	if err != nil {
		return err
	}
	return writeFileAtomic(path, out)
}

// writeFileAtomic writes via a temporary file so a crash never leaves a
// half-written file; the mode is 0600 (broker password, network key).
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
