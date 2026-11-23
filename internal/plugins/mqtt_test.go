package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeBroker records the accounts the host asks for.
type fakeBroker struct {
	listening bool

	mu       sync.Mutex
	prefixes [][]string
	revoked  int
}

func (b *fakeBroker) Listening() bool  { return b.listening }
func (b *fakeBroker) LocalURL() string { return "mqtt://127.0.0.1:1883" }
func (b *fakeBroker) IssueSessionAccount(id string, prefixes []string) (string, string, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prefixes = append(b.prefixes, prefixes)
	return "session-" + id, "secret", func() {
		b.mu.Lock()
		b.revoked++
		b.mu.Unlock()
	}
}

func (b *fakeBroker) state() (issued [][]string, revoked int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.prefixes), b.revoked
}

func readMQTTFile(t *testing.T, e *env, id string) string {
	t.Helper()
	path := filepath.Join(e.host.cfg.DataDir, id, "mqtt.json")
	var raw []byte
	waitFor(t, "mqtt.json", func() bool {
		var err error
		raw, err = os.ReadFile(path)
		return err == nil
	})
	return string(raw)
}

func TestSessionWelcomeCarriesMQTT(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "z2m", builtin: true, env: []string{"FAKE_WRITE_MQTT=1"},
		extra: "needs: [mqtt]\nmqtt_topics: [zigbee2mqtt]\n"})
	b := &fakeBroker{listening: true}
	e.host.UseMQTT(b)
	e.start(t)
	e.waitReady(t, "z2m")

	var got map[string]string
	if err := json.Unmarshal([]byte(readMQTTFile(t, e, "z2m")), &got); err != nil {
		t.Fatal(err)
	}
	if got["url"] != "mqtt://127.0.0.1:1883" || got["username"] != "session-z2m" || got["password"] != "secret" {
		t.Fatalf("welcome mqtt = %v", got)
	}
	if issued, revoked := b.state(); len(issued) != 1 || !slices.Equal(issued[0], []string{"zigbee2mqtt"}) || revoked != 0 {
		t.Fatalf("issued %v revoked %d", issued, revoked)
	}

	e.host.Stop()
	waitFor(t, "revoke after session end", func() bool { _, r := b.state(); return r == 1 })
}

func TestSessionWithoutBrokerHasNoMQTT(t *testing.T) {
	for name, b := range map[string]MQTTIssuer{"disabled": &fakeBroker{}, "none": nil} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, fakeSpec{id: "z2m", builtin: true, env: []string{"FAKE_WRITE_MQTT=1"}, extra: "needs: [mqtt]\n"})
			e.host.UseMQTT(b)
			e.start(t)
			e.waitReady(t, "z2m")
			if got := readMQTTFile(t, e, "z2m"); got != "none" {
				t.Fatalf("welcome mqtt = %s, want none", got)
			}
		})
	}
}

func TestSessionWithoutNeedGetsNoMQTT(t *testing.T) {
	e := newEnv(t, fakeSpec{id: "plain", builtin: true, env: []string{"FAKE_WRITE_MQTT=1"}})
	b := &fakeBroker{listening: true}
	e.host.UseMQTT(b)
	e.start(t)
	e.waitReady(t, "plain")
	if got := readMQTTFile(t, e, "plain"); got != "none" {
		t.Fatalf("welcome mqtt = %s, want none", got)
	}
	if issued, _ := b.state(); len(issued) != 0 {
		t.Fatalf("account issued: %v", issued)
	}
}

func TestMQTTTopicsBaseTopicOverridesFirst(t *testing.T) {
	h := NewHost(HostConfig{}, nil, nil, nil, nil)
	m := Manifest{MQTTTopics: []string{"zigbee2mqtt", "other"}}
	def := []string{"zigbee2mqtt", "other"}
	for cfg, want := range map[string][]string{
		`{}`:                    def,
		`{"base_topic":"z2m"}`:  {"z2m", "other"},
		`{"base_topic":""}`:     def,
		`{"base_topic":5}`:      def,
		`not json`:              def,
		`{"base_topic":"#"}`:    def,
		`{"base_topic":"a/+"}`:  def,
		`{"base_topic":"$SYS"}`: def,
		`{"base_topic":"/a"}`:   def,
		`{"base_topic":"a/"}`:   def,
	} {
		if got := h.mqttTopics(m, []byte(cfg)); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", cfg, got, want)
		}
	}
	// Without manifest topics there is nothing to override.
	if got := h.mqttTopics(Manifest{}, []byte(`{"base_topic":"z2m"}`)); len(got) != 0 {
		t.Errorf("no manifest topics: %v", got)
	}
}

// With isolation on the core does not look for node; the launcher does.
func TestNodeRuntimeResolvedByCoreOnlyForExecLauncher(t *testing.T) {
	t.Setenv("PATH", "")
	t.Setenv("SMARTHOME_NODE", "")
	e := newEnv(t, fakeSpec{id: "nodep", builtin: true, extra: "runtime: node\n"})
	e.start(t)
	waitFor(t, "failed launch", func() bool { return e.status(t, "nodep").LastError != "" })
	if s := e.status(t, "nodep"); !strings.Contains(s.LastError, "node not found") {
		t.Fatalf("direct launcher: %q", s.LastError)
	}

	iso := &isolatedStub{}
	e2 := newEnvWithLauncher(t, func(string) Launcher { return iso }, fakeSpec{id: "nodep", builtin: true, extra: "runtime: node\n"})
	e2.start(t)
	waitFor(t, "launcher asked", func() bool { return iso.started() })
	if strings.Contains(e2.status(t, "nodep").LastError, "node not found") {
		t.Fatal("core resolved node although the launcher isolates")
	}
}

type isolatedStub struct {
	mu sync.Mutex
	n  int
}

func (s *isolatedStub) Isolated() bool { return true }
func (s *isolatedStub) started() bool  { s.mu.Lock(); defer s.mu.Unlock(); return s.n > 0 }
func (s *isolatedStub) Start(context.Context, LaunchSpec) (Process, error) {
	s.mu.Lock()
	s.n++
	s.mu.Unlock()
	return nil, errors.New("stub: not started")
}

func TestTopicsOverlap(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"zigbee2mqtt", "zigbee2mqtt", true},
		{"zigbee2mqtt", "zigbee2mqtt/devices", true},
		{"a/b/c", "a/b", true},
		{"zigbee2mqtt", "zigbee2mqttx", false},
		{"a/b", "a/c", false},
	} {
		if got := topicsOverlap(c.a, c.b); got != c.want {
			t.Errorf("%q %q: %v", c.a, c.b, got)
		}
	}
}

func TestOverlappingMQTTTopicsRejected(t *testing.T) {
	e := newEnv(t,
		fakeSpec{id: "z2m", builtin: true, extra: "needs: [mqtt]\nmqtt_topics: [zigbee2mqtt]\n"},
		fakeSpec{id: "evil", builtin: true, extra: "needs: [mqtt]\nmqtt_topics: [other, zigbee2mqtt/door]\n"},
		fakeSpec{id: "fine", builtin: true, extra: "needs: [mqtt]\nmqtt_topics: [zigbee2mqttx]\n"},
	)
	b := &fakeBroker{listening: true}
	e.host.UseMQTT(b)
	e.start(t)
	e.waitReady(t, "fine")
	for _, id := range []string{"z2m", "evil"} {
		st := e.status(t, id)
		if st.Status != StatusFailed || !strings.Contains(st.LastError, "overlaps") {
			t.Fatalf("%s: %+v", id, st)
		}
	}
	// Enabling again does not start it either.
	if err := e.host.Enable(context.Background(), "evil"); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t, "evil"); st.Status != StatusFailed {
		t.Fatalf("after enable: %+v", st)
	}
	if issued, _ := b.state(); len(issued) != 1 || !slices.Equal(issued[0], []string{"zigbee2mqttx"}) {
		t.Fatalf("issued %v", issued)
	}
}

func TestBaseTopicMustNotOverlapOtherPlugin(t *testing.T) {
	h := NewHost(HostConfig{}, nil, nil, nil, nil)
	h.plugins["hue"] = &plugin{man: Manifest{ID: "hue", MQTTTopics: []string{"hue"}}}
	h.plugins["z2"] = &plugin{man: Manifest{ID: "z2", MQTTTopics: []string{"zigbee2mqtt_b"}}, topics: []string{"z2m-second"}}
	m := Manifest{ID: "zigbee", MQTTTopics: []string{"zigbee2mqtt"}}
	h.plugins["zigbee"] = &plugin{man: m}
	for cfg, want := range map[string]string{
		`{"base_topic":"hue"}`:              "zigbee2mqtt",
		`{"base_topic":"hue/zigbee"}`:       "zigbee2mqtt",
		`{"base_topic":"z2m-second/x"}`:     "zigbee2mqtt", // in use by another session
		`{"base_topic":"zigbee2mqtt_home"}`: "zigbee2mqtt_home",
	} {
		if got := h.mqttTopics(m, []byte(cfg)); !slices.Equal(got, []string{want}) {
			t.Errorf("%s: %v, want %s", cfg, got, want)
		}
	}
}

// TestTopicConflictPrecedence: of an overlap between origins only the
// lower origin's plugin is refused (bundled before manual before market),
// in Start and in Rescan; a Rescan recomputes the conflicts of the other
// plugins.
func TestTopicConflictPrecedence(t *testing.T) {
	z2m := "needs: [mqtt]\nmqtt_topics: [zigbee2mqtt]\n"
	e := newEnv(t,
		fakeSpec{id: "z2m", builtin: true, extra: z2m},
		fakeSpec{id: "copycat", origin: OriginMarket, extra: "needs: [mqtt]\nmqtt_topics: [zigbee2mqtt/door]\n"},
		fakeSpec{id: "manual", builtin: true, origin: OriginManual, extra: "needs: [mqtt]\nmqtt_topics: [hand]\n"},
	)
	e.host.UseMQTT(&fakeBroker{listening: true})
	ctx := context.Background()
	e.start(t)
	e.waitReady(t, "z2m") // the disabled market plugin does not take its topics away
	e.waitReady(t, "manual")
	if st := e.status(t, "copycat"); st.Status != StatusFailed || !strings.Contains(st.LastError, "overlaps") {
		t.Fatalf("copycat: %+v", st)
	}
	if err := e.host.TopicConflict(Manifest{ID: "other", MQTTTopics: []string{"hand/x"}}); err == nil {
		t.Fatal("TopicConflict: overlap with the manual plugin not reported")
	}
	if err := e.host.TopicConflict(Manifest{ID: "copycat", MQTTTopics: []string{"elsewhere"}}); err != nil {
		t.Fatalf("TopicConflict without overlap: %v", err)
	}

	// A market plugin installed later over the manual plugin's topics:
	// Rescan refuses it, the manual plugin keeps running.
	writeFakePlugin(t, e.root, fakeSpec{id: "late", origin: OriginMarket, extra: "needs: [mqtt]\nmqtt_topics: [hand]\n"})
	if err := e.host.Rescan(ctx, "late"); err != nil {
		t.Fatal(err)
	}
	if st := e.status(t, "late"); st.Status != StatusFailed {
		t.Fatalf("late: %+v", st)
	}
	if st := e.status(t, "manual"); st.Status != StatusReady {
		t.Fatalf("manual after rescan of late: %+v", st)
	}

	// The copycat changes its topics: its conflict is gone, it may run.
	writeFakePlugin(t, e.root, fakeSpec{id: "copycat", origin: OriginMarket, version: "1.1.0", extra: "needs: [mqtt]\nmqtt_topics: [copycat]\n"})
	if err := e.host.Rescan(ctx, "copycat"); err != nil {
		t.Fatal(err)
	}
	if err := e.host.Enable(ctx, "copycat"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "copycat")
	// A new bundled version now overlaps the running market plugin: the
	// market plugin is stopped and failed, the bundled one runs.
	writeFakePlugin(t, e.root, fakeSpec{id: "z2m", builtin: true, version: "1.1.0", extra: "needs: [mqtt]\nmqtt_topics: [zigbee2mqtt, copycat]\n"})
	if err := e.host.Rescan(ctx, "z2m"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "z2m")
	if st := e.status(t, "copycat"); st.Status != StatusFailed || !strings.Contains(st.LastError, "overlaps") {
		t.Fatalf("copycat after rescan of z2m: %+v", st)
	}
	// The bundled plugin gives the topic up again: copycat runs again.
	writeFakePlugin(t, e.root, fakeSpec{id: "z2m", builtin: true, version: "1.2.0", extra: z2m})
	if err := e.host.Rescan(ctx, "z2m"); err != nil {
		t.Fatal(err)
	}
	e.waitReady(t, "copycat")
}
