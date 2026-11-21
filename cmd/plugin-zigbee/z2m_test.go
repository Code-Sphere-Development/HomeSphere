package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func readYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func testZ2MConfig() config {
	return config{Mode: modeBuiltin, BaseTopic: "zigbee2mqtt", SerialPort: "/dev/ttyUSB0", Adapter: "ember", Channel: 15}
}

func TestZ2MConfigContents(t *testing.T) {
	dir := t.TempDir()
	path, err := writeZ2MConfig(dir, testZ2MConfig(), "tcp://127.0.0.1:1883", "plugin-zigbee", "s3cret")
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "z2m", "configuration.yaml") {
		t.Errorf("path = %s", path)
	}
	m := readYAML(t, path)
	mqtt := m["mqtt"].(map[string]any)
	if mqtt["server"] != "mqtt://127.0.0.1:1883" || mqtt["user"] != "plugin-zigbee" || mqtt["password"] != "s3cret" || mqtt["base_topic"] != "zigbee2mqtt" {
		t.Errorf("mqtt = %v", mqtt)
	}
	serial := m["serial"].(map[string]any)
	if serial["port"] != "/dev/ttyUSB0" || serial["adapter"] != "ember" {
		t.Errorf("serial = %v", serial)
	}
	adv := m["advanced"].(map[string]any)
	if adv["channel"] != 15 || adv["network_key"] != "!secret.yaml network_key" || adv["pan_id"] != "GENERATE" || adv["ext_pan_id"] != "GENERATE" {
		t.Errorf("advanced = %v", adv)
	}
	if out := adv["log_output"].([]any); len(out) != 1 || out[0] != "console" {
		t.Errorf("log_output = %v", out)
	}
	if m["availability"].(map[string]any)["enabled"] != true || m["frontend"].(map[string]any)["enabled"] != false ||
		m["homeassistant"].(map[string]any)["enabled"] != false {
		t.Errorf("availability/frontend/homeassistant = %v %v %v", m["availability"], m["frontend"], m["homeassistant"])
	}
	if key := readYAML(t, filepath.Join(dir, "z2m", "secret.yaml"))["network_key"].([]any); len(key) != 16 {
		t.Errorf("network_key = %v", key)
	}
	for _, f := range []string{"configuration.yaml", "secret.yaml"} {
		if fi, _ := os.Stat(filepath.Join(dir, "z2m", f)); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v", f, fi.Mode().Perm())
		}
	}
	// Autodetect: no port, no adapter.
	c := testZ2MConfig()
	c.SerialPort, c.Adapter = "", ""
	if _, err := writeZ2MConfig(dir, c, "tcp://127.0.0.1:1883", "u", "p"); err != nil {
		t.Fatal(err)
	}
	if s := readYAML(t, path)["serial"].(map[string]any); len(s) != 0 {
		t.Errorf("serial = %v, want empty", s)
	}
}

func TestZ2MConfigKeepsNetworkKey(t *testing.T) {
	dir := t.TempDir()
	for range 2 {
		if _, err := writeZ2MConfig(dir, testZ2MConfig(), "tcp://127.0.0.1:1883", "u", "p"); err != nil {
			t.Fatal(err)
		}
	}
	first, _ := os.ReadFile(filepath.Join(dir, "z2m", "secret.yaml"))
	if _, err := writeZ2MConfig(dir, testZ2MConfig(), "tcp://127.0.0.1:1883", "u2", "p2"); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(filepath.Join(dir, "z2m", "secret.yaml"))
	if string(first) != string(second) {
		t.Errorf("network key changed: %q -> %q", first, second)
	}
}

// Zigbee2MQTT writes the generated pan_id, ext_pan_id and the devices into
// configuration.yaml; a rewrite must keep them (else: a new network).
func TestZ2MConfigKeepsLearnedSettings(t *testing.T) {
	dir := t.TempDir()
	path, err := writeZ2MConfig(dir, testZ2MConfig(), "tcp://127.0.0.1:1883", "u", "p")
	if err != nil {
		t.Fatal(err)
	}
	m := readYAML(t, path)
	m["advanced"].(map[string]any)["pan_id"] = 6754
	m["devices"] = map[string]any{"0x00124b0001": map[string]any{"friendly_name": "lamp"}}
	m["version"] = 5
	raw, _ := yaml.Marshal(m)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeZ2MConfig(dir, testZ2MConfig(), "tcp://127.0.0.1:1883", "new", "pw"); err != nil {
		t.Fatal(err)
	}
	m = readYAML(t, path)
	if m["advanced"].(map[string]any)["pan_id"] != 6754 || m["version"] != 5 || m["devices"] == nil ||
		m["mqtt"].(map[string]any)["user"] != "new" {
		t.Errorf("config after rewrite = %v", m)
	}
}

func TestZ2MConfigRejectsBadURL(t *testing.T) {
	if _, err := writeZ2MConfig(t.TempDir(), testZ2MConfig(), "http://x:1", "u", "p"); err == nil {
		t.Error("http URL accepted")
	}
}

type logRec struct {
	mu    sync.Mutex
	lines []string
}

func (l *logRec) logf(level, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, level+" "+msg)
}

func (l *logRec) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func shortBackoff(t *testing.T) {
	t.Helper()
	oMin, oMax, oGrace := z2mMinBackoff, z2mMaxBackoff, z2mStopGrace
	z2mMinBackoff, z2mMaxBackoff, z2mStopGrace = 10*time.Millisecond, 40*time.Millisecond, 500*time.Millisecond
	t.Cleanup(func() { z2mMinBackoff, z2mMaxBackoff, z2mStopGrace = oMin, oMax, oGrace })
}

// fakeNode installs a "node" script and an empty Zigbee2MQTT directory.
func fakeNode(t *testing.T, script string) (counter string) {
	t.Helper()
	d := t.TempDir()
	counter = filepath.Join(d, "starts")
	node := filepath.Join(d, "node")
	body := "#!/bin/sh\necho start >> '" + counter + "'\necho \"data=$ZIGBEE2MQTT_DATA script=$1\"\n" + script
	if err := os.WriteFile(node, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	z2m := filepath.Join(d, "z2m-install")
	if err := os.MkdirAll(z2m, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(z2m, "index.js"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envNode, node)
	t.Setenv(envZ2MDir, z2m)
	return counter
}

func starts(counter string) int {
	raw, _ := os.ReadFile(counter)
	return strings.Count(string(raw), "start")
}

func TestZ2MProcessRestarts(t *testing.T) {
	shortBackoff(t)
	counter := fakeNode(t, "printf '[2026-01-01 00:00:00] \\033[31merror\\033[39m: \\tboom\\n'\nexit 3\n")
	rec := &logRec{}
	data := t.TempDir()
	p := startZ2M(context.Background(), data, rec.logf)
	deadline := time.Now().Add(5 * time.Second)
	for starts(counter) < 3 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	p.Stop()
	if n := starts(counter); n < 3 {
		t.Fatalf("started %d times, want >= 3", n)
	}
	if p.Missing() {
		t.Error("Missing() = true")
	}
	out := rec.all()
	if !strings.Contains(out, "data="+filepath.Join(data, "z2m")) || !strings.Contains(out, "script="+os.Getenv(envZ2MDir)+"/index.js") {
		t.Errorf("env/args not as expected, log:\n%s", out)
	}
	if !strings.Contains(out, "error z2m: [2026-01-01 00:00:00] error: \tboom") || !strings.Contains(out, "Neustart") {
		t.Errorf("log:\n%s", out)
	}
	after := starts(counter)
	time.Sleep(100 * time.Millisecond)
	if starts(counter) != after {
		t.Error("restarted after Stop")
	}
}

func TestZ2MProcessStopsGracefully(t *testing.T) {
	shortBackoff(t)
	counter := fakeNode(t, "trap 'echo got-term; exit 0' TERM\nwhile :; do sleep 0.05; done\n")
	rec := &logRec{}
	p := startZ2M(context.Background(), t.TempDir(), rec.logf)
	for starts(counter) < 1 {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	done := make(chan struct{})
	go func() { p.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return")
	}
	if !strings.Contains(rec.all(), "got-term") {
		t.Errorf("child did not see SIGTERM, log:\n%s", rec.all())
	}
}

func TestZ2MProcessStopsWithContext(t *testing.T) {
	shortBackoff(t)
	fakeNode(t, "sleep 30\n")
	ctx, cancel := context.WithCancel(context.Background())
	p := startZ2M(ctx, t.TempDir(), (&logRec{}).logf)
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("supervisor did not end with the context")
	}
}

func TestZ2MMissingDir(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope")
	t.Setenv(envZ2MDir, missing)
	rec := &logRec{}
	p := startZ2M(context.Background(), t.TempDir(), rec.logf)
	p.Stop()
	if !p.Missing() {
		t.Error("Missing() = false")
	}
	if want := "error Zigbee2MQTT nicht gefunden: " + missing; !strings.Contains(rec.all(), want) {
		t.Errorf("log %q does not contain %q", rec.all(), want)
	}
}

// Builtin mode writes the configuration with the session credentials and
// starts the child; a new session's credentials restart it; external mode
// stops it.
func TestHandlerBuiltinRunsZ2M(t *testing.T) {
	shortBackoff(t)
	counter := fakeNode(t, "sleep 30\n")
	data := t.TempDir()
	t.Setenv("SMARTHOME_PLUGIN_DATA", data)
	pass := "one"
	access := func() (string, string, string, bool) { return "tcp://127.0.0.1:1", "plugin-zigbee", pass, true }
	h := &handler{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := h.start(ctx, &recSink{}, access, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.stop)
	wait := func(n int) {
		t.Helper()
		for d := time.Now().Add(5 * time.Second); starts(counter) < n; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(d) {
				t.Fatalf("child started %d times, want %d", starts(counter), n)
			}
		}
	}
	wait(1)
	cfgPath := filepath.Join(data, "z2m", "configuration.yaml")
	if p := readYAML(t, cfgPath)["mqtt"].(map[string]any)["password"]; p != "one" {
		t.Errorf("password = %v", p)
	}
	if err := h.apply(nil); err != nil || starts(counter) != 1 {
		t.Errorf("unchanged apply: err %v, starts %d", err, starts(counter))
	}
	pass = "two"
	if err := h.apply(nil); err != nil {
		t.Fatal(err)
	}
	wait(2)
	if p := readYAML(t, cfgPath)["mqtt"].(map[string]any)["password"]; p != "two" {
		t.Errorf("password after change = %v", p)
	}
	if err := h.apply([]byte(`{"mode":"external","mqtt_url":"mqtt://127.0.0.1:1"}`)); err != nil {
		t.Fatal(err)
	}
	if h.z2m != nil {
		t.Error("child still supervised in external mode")
	}
}
