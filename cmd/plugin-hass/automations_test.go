package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// withAutomations loads the synthetic automation fixtures (testdata/automations)
// into the fake HA: their states next to the existing ones, their configurations.
func withAutomations(t *testing.T, f *fakeHA) {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var base, extra []json.RawMessage
	if err := json.Unmarshal(read("states.json"), &base); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(read("states_automations.json"), &extra); err != nil {
		t.Fatal(err)
	}
	f.setResult("get_states", append(base, extra...))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.autoConfigs = map[string]json.RawMessage{}
	f.autoEntities = map[string]string{}
	files, _ := filepath.Glob(filepath.Join("testdata", "automations", "*.json"))
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), ".json")
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		f.autoConfigs[id] = b
	}
	var states []struct {
		EntityID   string         `json:"entity_id"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := json.Unmarshal(read("states_automations.json"), &states); err != nil {
		t.Fatal(err)
	}
	for _, s := range states {
		if id, _ := s.Attributes["id"].(string); id != "" {
			f.autoEntities[s.EntityID] = id
		}
	}
}

func listAutomations(t *testing.T, b *bridge, only string) []haAutomation {
	t.Helper()
	h := &handler{b: b}
	payload := json.RawMessage(nil)
	if only != "" {
		payload = json.RawMessage(`{"id":"` + only + `"}`)
	}
	raw, err := h.Action(context.Background(), actionListAutomations, payload)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Automations []haAutomation `json:"automations"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out.Automations
}

func TestListAutomationsReturnsConfigsAndState(t *testing.T) {
	f, b, _ := startedBridge(t, modeReadOnly) // read-only mode: the action only reads
	withAutomations(t, f)

	list := listAutomations(t, b, "")
	if len(list) != 8 {
		t.Fatalf("got %d automations: %+v", len(list), list)
	}
	if !slices.IsSortedFunc(list, func(a, c haAutomation) int { return strings.Compare(a.EntityID, c.EntityID) }) {
		t.Errorf("not sorted by entity id")
	}
	byID := map[string]haAutomation{}
	for _, a := range list {
		byID[a.ID] = a
	}
	a := byID["1700000000002"]
	if a.EntityID != "automation.flur_licht_bei_bewegung" || a.Alias != "Flur: Licht bei Bewegung" || !a.Enabled {
		t.Errorf("automation = %+v", a)
	}
	var cfg map[string]any
	if err := json.Unmarshal(a.Config, &cfg); err != nil || cfg["mode"] != "restart" {
		t.Errorf("config = %s (%v)", a.Config, err)
	}
	if byID["1700000000007"].Enabled {
		t.Error("automation 7 is off in the states")
	}
	if y := byID[""]; y.Error != autoErrNoID || y.Config != nil {
		t.Errorf("automation without id = %+v", y)
	}
	if one := listAutomations(t, b, "1700000000004"); len(one) != 1 || one[0].ID != "1700000000004" {
		t.Errorf("by id: %+v", one)
	}
}

// TestListAutomationsIsReadOnly: no service call and only read commands.
func TestListAutomationsIsReadOnly(t *testing.T) {
	f, b, _ := startedBridge(t, modeControl) // even in control mode
	withAutomations(t, f)
	f.mu.Lock()
	n := len(f.cmdTypes)
	f.mu.Unlock()
	listAutomations(t, b, "")
	f.mu.Lock()
	sent := append([]string(nil), f.cmdTypes[n:]...)
	f.mu.Unlock()
	allowed := map[string]bool{"get_states": true, cmdAutomationConfig: true, cmdAutomationConfigEntity: true}
	for _, typ := range sent {
		if !allowed[typ] {
			t.Errorf("list_automations sent %q", typ)
		}
	}
	if len(sent) < 8 {
		t.Errorf("sent %v", sent)
	}
	if calls := f.serviceCalls(); len(calls) != 0 {
		t.Errorf("service calls: %v", calls)
	}
}

func TestListAutomationsFallsBackToEntityCommand(t *testing.T) {
	f, b, _ := startedBridge(t, modeReadOnly)
	withAutomations(t, f)
	f.mu.Lock()
	f.autoByEntity = true
	f.mu.Unlock()
	list := listAutomations(t, b, "1700000000001")
	if len(list) != 1 || list[0].Error != "" {
		t.Fatalf("list = %+v", list)
	}
	var cfg map[string]any
	if err := json.Unmarshal(list[0].Config, &cfg); err != nil || cfg["alias"] != "Niemand zu Hause: Lichter aus" {
		t.Errorf("config (unwrapped) = %s", list[0].Config)
	}
}

func TestListAutomationsUnavailableWithoutConnection(t *testing.T) {
	h := &handler{newBridge: fastBridge}
	h.b = newBridge(newFakeSink())
	if _, err := h.Action(context.Background(), actionListAutomations, nil); errCode(err) != "unavailable" {
		t.Errorf("err = %v (%q)", err, errCode(err))
	}
	if _, err := h.Action(context.Background(), actionListAutomations, json.RawMessage(`[1]`)); errCode(err) != "invalid_args" {
		t.Errorf("bad payload: %v", err)
	}
}
