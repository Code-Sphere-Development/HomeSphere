package haimport

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"smarthome/internal/automations"
)

// autoResolver adds the rules the HA automations were imported as.
type autoResolver struct {
	Resolver
	rules map[string]string
}

func (r autoResolver) ResolveAutomation(entityID string) (string, bool) {
	id, ok := r.rules[entityID]
	return id, ok
}

// ruleRefs knows the rules "rule-1" and "rule-2" and treats the owner as an administrator.
type ruleRefs struct{ testRefs }

func (ruleRefs) AutomationExists(_ context.Context, id string) (bool, error) {
	return id == "rule-1" || id == "rule-2", nil
}
func (ruleRefs) OwnerIsAdmin(context.Context, string) (bool, error) { return true, nil }

func validateRules(t *testing.T, a automations.Automation) error {
	t.Helper()
	a.OwnerUserID, a.OriginRef = "owner", "ha-id"
	return automations.Validate(a, ruleRefs{})
}

func withRules() Resolver {
	return autoResolver{testResolver(), map[string]string{"automation.praesenz": "rule-1", "automation.nacht": "rule-2"}}
}

func TestAutomationServicesBecomeSwitching(t *testing.T) {
	cfg := `{"alias":"Umschalten","triggers":[{"trigger":"time","at":"07:00:00"}],
	  "actions":[
	    {"action":"automation.turn_off","target":{"entity_id":["automation.praesenz","automation.nacht"]},"data":{"stop_actions":true}},
	    {"action":"automation.turn_on","entity_id":"automation.praesenz"},
	    {"action":"automation.toggle","target":{"entity_id":"automation.nacht"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), withRules())
	if got := Status(a, gaps); got != StatusTranslatable {
		t.Fatalf("status %s: %v", got, codes(gaps))
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[],"actions":[
	  {"type":"automation","automation_ids":["rule-1","rule-2"],"enabled":false},
	  {"type":"automation","automation_ids":["rule-1"],"enabled":true},
	  {"type":"automation","automation_ids":["rule-2"],"toggle":true}]}`)
	if err := validateRules(t, a); err != nil {
		t.Errorf("platform validation: %v", err)
	}
}

func TestAutomationServiceGaps(t *testing.T) {
	cfg := `{"alias":"G","triggers":[{"trigger":"time","at":"07:00:00"}],
	  "actions":[
	    {"action":"automation.turn_off","target":{"entity_id":"automation.praesenz"},"data":{"stop_actions":false}},
	    {"action":"automation.turn_on","target":{"entity_id":["automation.nacht","automation.fremd"]}},
	    {"action":"automation.trigger","target":{"entity_id":"automation.nacht"}},
	    {"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), withRules())
	want := []string{"omit:unsupported_option@actions[0].data.stop_actions", "omit:unknown_entity@actions[1]", "omit:unsupported_service@actions[2]"}
	if got := codes(gaps); !slices.Equal(got, want) {
		t.Errorf("gaps %v, want %v", got, want)
	}
	if Status(a, gaps) != StatusPartial {
		t.Fatalf("status %s", Status(a, gaps))
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[],"actions":[
	  {"type":"automation","automation_ids":["rule-2"],"enabled":true},
	  {"type":"command","capability_id":"cap:light.flur","name":"turn_on"}]}`)
	if err := validateRules(t, a); err != nil {
		t.Errorf("platform validation: %v", err)
	}

	// Without a resolver for automations, nothing can be named.
	_, gaps = Translate(json.RawMessage(cfg), testResolver())
	if !slices.Contains(codes(gaps), "omit:unknown_entity@actions[1]") {
		t.Errorf("gaps %v", codes(gaps))
	}
}

func TestStateConditionOnAutomationEntity(t *testing.T) {
	cfg := `{"alias":"C","triggers":[{"trigger":"time","at":"07:00:00"}],
	  "conditions":[{"condition":"state","entity_id":"automation.praesenz","state":"on"},
	                {"condition":"state","entity_id":["automation.nacht"],"state":"off"}],
	  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`
	a, gaps := Translate(json.RawMessage(cfg), withRules())
	if got := Status(a, gaps); got != StatusTranslatable {
		t.Fatalf("status %s: %v", got, codes(gaps))
	}
	jsonEqual(t, a.Definition, `{"version":1,"triggers":[{"type":"time","at":"07:00"}],"conditions":[
	  {"type":"automation_active","automation_ids":["rule-1"],"enabled":true},
	  {"type":"automation_active","automation_ids":["rule-2"],"enabled":false}],
	  "actions":[{"type":"command","capability_id":"cap:light.flur","name":"turn_on"}]}`)
	if err := validateRules(t, a); err != nil {
		t.Errorf("platform validation: %v", err)
	}

	// What cannot be read exactly makes the guard incomplete: no rule (never looser).
	for _, bad := range []string{
		`{"condition":"state","entity_id":"automation.praesenz","state":["on","off"]}`,
		`{"condition":"state","entity_id":"automation.praesenz","state":"on","for":"00:05:00"}`,
		`{"condition":"state","entity_id":"automation.fremd","state":"on"}`,
		`{"condition":"state","entity_id":"automation.praesenz","state":"on","attribute":"last_triggered"}`,
	} {
		cfg := `{"alias":"C","triggers":[{"trigger":"time","at":"07:00:00"}],"conditions":[` + bad + `],
		  "actions":[{"action":"light.turn_on","target":{"entity_id":"light.flur"}}]}`
		a, gaps := Translate(json.RawMessage(cfg), withRules())
		if Status(a, gaps) != StatusUntranslatable {
			t.Errorf("%s: status %s", bad, Status(a, gaps))
		}
	}
}
