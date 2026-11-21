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
