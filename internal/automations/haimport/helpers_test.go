package haimport

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"smarthome/internal/automations"
)

// fixtureDir holds the synthetic HA automation configurations of the HA
// bridge plugin (see its README: not recorded from a real installation).
var fixtureDir = filepath.Join("..", "..", "..", "cmd", "plugin-hass", "testdata", "automations")

func fixture(t *testing.T, id string) json.RawMessage {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtureDir, id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// testCaps are the capabilities the HA bridge would have created for the
// fixtures' entities (ID "cap:<entity>").
var testCaps = map[string]string{
	"binary_sensor.iphone_zuhause": "binary_sensor", "input_boolean.gast_modus": "switch",
	"light.wohnzimmer": "light", "light.flur": "light", "light.leselampe": "light",
	"switch.steckdose_tv": "switch", "switch.wasserventil": "switch",
	"binary_sensor.bewegung_flur": "binary_sensor", "sensor.helligkeit_flur": "sensor",
	"event.taster_wohnzimmer": "event", "cover.rollo_wohnzimmer": "cover", "cover.rollo_schlafzimmer": "cover",
	"binary_sensor.wassersensor_kueche": "binary_sensor",
	"lock.haustuer":                     "lock", "script.gute_nacht": "button", "climate.wohnzimmer": "climate",
	"fan.bad": "fan", "media_player.tv": "media_player", "number.helligkeit": "number",
}

func testResolver() Resolver {
	return ResolverFunc(func(id string) (Cap, bool) {
		typ, ok := testCaps[id]
		if !ok {
			return Cap{}, false
		}
		return Cap{ID: "cap:" + id, Type: typ, SecurityRelevant: typ == "lock"}, true
	})
}

// testRefs accepts every capability of testCaps, no modes, no persons.
type testRefs struct{}

func (testRefs) Capability(_ context.Context, id string) (automations.CapInfo, bool, error) {
	ent := strings.TrimPrefix(id, "cap:")
	typ, ok := testCaps[ent]
	return automations.CapInfo{SecurityRelevant: typ == "lock"}, ok && strings.HasPrefix(id, "cap:"), nil
}
func (testRefs) DeviceExists(context.Context, string) (bool, error) { return false, nil }
func (testRefs) ModeExists(context.Context, string) (bool, error)   { return false, nil }
func (testRefs) PersonExists(context.Context, string) (bool, error) { return false, nil }

// validate runs the platform's validation on a translation, as the API does.
func validate(t *testing.T, a automations.Automation) error {
	t.Helper()
	a.OwnerUserID, a.OriginRef = "owner", "ha-id"
	return automations.Validate(a, testRefs{})
}

func def(t *testing.T, a automations.Automation) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(a.Definition, &m); err != nil {
		t.Fatalf("definition %q: %v", a.Definition, err)
	}
	return m
}

func codes(gaps []Gap) []string {
	out := make([]string, len(gaps))
	for i, g := range gaps {
		out[i] = g.Severity + ":" + g.Code + "@" + g.Path
	}
	return out
}
