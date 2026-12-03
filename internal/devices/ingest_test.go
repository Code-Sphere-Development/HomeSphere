package devices

import (
	"context"
	"errors"
	"testing"

	"smarthome/internal/events"
	"smarthome/internal/policy"
)

func (f *fixture) upsert(t *testing.T, pluginID string, d PluginDevice) {
	t.Helper()
	if err := f.reg.UpsertFromPlugin(context.Background(), pluginID, d); err != nil {
		t.Fatalf("upsert %s/%s: %v", pluginID, d.ExternalID, err)
	}
}

// deviceOf returns the device a plugin's external device belongs to.
func (f *fixture) deviceOf(t *testing.T, pluginID, extDev string) string {
	t.Helper()
	var id string
	if err := f.db.QueryRow(`SELECT device_id FROM plugin_devices WHERE plugin_id=? AND external_device_id=?`,
		pluginID, extDev).Scan(&id); err != nil {
		t.Fatalf("device of %s/%s: %v", pluginID, extDev, err)
	}
	return id
}

// capOf returns the capability a plugin's external capability belongs to.
func (f *fixture) capOf(t *testing.T, pluginID, extCap string) Capability {
	t.Helper()
	var id string
	if err := f.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id=? AND external_capability_id=?`,
		pluginID, extCap).Scan(&id); err != nil {
		t.Fatalf("capability of %s/%s: %v", pluginID, extCap, err)
	}
	c, err := f.reg.GetCapability(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *fixture) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func sw(ext string) PluginCapability {
	return PluginCapability{ExternalID: ext, Key: "power", Name: ext, Type: CapSwitch}
}

func TestFritzSwitchMergesIntoHueBridgeByMAC(t *testing.T) {
	f := newFixture(t)
	f.upsert(t, "hass", PluginDevice{ExternalID: "hue", Name: "Hue Bridge", Manufacturer: "Signify",
		Identifiers:  []Identifier{{Kind: "mac", Value: "AA:BB:CC:DD:EE:FF"}},
		Capabilities: []PluginCapability{sw("hue.light")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "fr1", Name: "Schalter",
		Identifiers:  []Identifier{{Kind: "mac", Value: "aa-bb-cc-dd-ee-ff"}},
		Capabilities: []PluginCapability{sw("fr1.sw")}})

	if n := f.count(t, `SELECT COUNT(*) FROM devices`); n != 1 {
		t.Fatalf("devices = %d, want 1", n)
	}
	dev := f.deviceOf(t, "hass", "hue")
	if got := f.deviceOf(t, "fritz", "fr1"); got != dev {
		t.Fatalf("fritz device %s, hass device %s", got, dev)
	}
	if n := f.count(t, `SELECT COUNT(DISTINCT cs.plugin_id) FROM capability_sources cs
		JOIN capabilities c ON c.id = cs.capability_id WHERE c.device_id = ?`, dev); n != 2 {
		t.Fatalf("sources = %d, want 2", n)
	}
	d, err := f.reg.GetDevice(context.Background(), dev)
	if err != nil || len(d.Capabilities) != 2 || d.Name != "Hue Bridge" {
		t.Fatalf("device %+v %v", d, err)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM device_identifiers WHERE kind='mac' AND value='aabbccddeeff'`); n != 2 {
		t.Fatalf("normalized mac rows = %d, want 2", n)
	}
}

func TestIdentifierNormalization(t *testing.T) {
	cases := []struct{ in, want Identifier }{
		{Identifier{"MAC", "AA:BB.CC-DD:EE:FF"}, Identifier{"mac", "aabbccddeeff"}},
		{Identifier{"ieee", "0x00:17:88:01:AB"}, Identifier{"ieee", "0017880" + "1ab"}},
		{Identifier{"name", "  Wohnzimmer \t  LAMPE "}, Identifier{"name", "wohnzimmer lampe"}},
		{Identifier{"ip", "192.168.1.10"}, Identifier{"ip", "192.168.1.10"}},
		{Identifier{"serial", "SN-123"}, Identifier{"serial", "sn-123"}},
	}
	for _, c := range cases {
		if got := normalizeIdentifier(c.in); got != c.want {
			t.Errorf("normalize(%+v) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestSamePluginStrongIdentifierDoesNotAutoMerge(t *testing.T) {
	f := newFixture(t)
	mac := []Identifier{{Kind: "mac", Value: "aa:bb:cc:dd:ee:ff"}}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Identifiers: mac, Capabilities: []PluginCapability{sw("a.1")}})
	f.upsert(t, "hass", PluginDevice{ExternalID: "b", Name: "B", Identifiers: mac, Capabilities: []PluginCapability{sw("b.1")}})
	if f.deviceOf(t, "hass", "a") == f.deviceOf(t, "hass", "b") {
		t.Fatal("same plugin devices were merged")
	}
	if n := f.count(t, `SELECT COUNT(*) FROM devices`); n != 2 {
		t.Fatalf("devices = %d", n)
	}
}

func TestWeakIdentifierCreatesSuggestionOnly(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "Lampe",
		Identifiers:  []Identifier{{Kind: "name", Value: "Wohnzimmer Lampe"}, {Kind: "ip", Value: "10.0.0.5"}},
		Capabilities: []PluginCapability{sw("a.1")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "b", Name: "Lampe",
		Identifiers:  []Identifier{{Kind: "name", Value: "  wohnzimmer   LAMPE "}, {Kind: "ip", Value: "10.0.0.5"}},
		Capabilities: []PluginCapability{sw("b.1")}})
	da, db := f.deviceOf(t, "hass", "a"), f.deviceOf(t, "fritz", "b")
	if da == db {
		t.Fatal("weak identifier merged automatically")
	}
	sugs, err := f.reg.ListSuggestions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sugs) != 1 {
		t.Fatalf("suggestions = %+v", sugs)
	}
	s := sugs[0]
	if s.Status != SuggestionOpen || s.Reason != "ip,name" ||
		!((s.DeviceA == da && s.DeviceB == db) || (s.DeviceA == db && s.DeviceB == da)) {
		t.Fatalf("suggestion %+v", s)
	}
	// Re-import does not duplicate.
	f.upsert(t, "fritz", PluginDevice{ExternalID: "b", Name: "Lampe",
		Identifiers: []Identifier{{Kind: "ip", Value: "10.0.0.5"}}, Capabilities: []PluginCapability{sw("b.1")}})
	if sugs, _ := f.reg.ListSuggestions(ctx); len(sugs) != 1 {
		t.Fatalf("suggestions after re-import = %+v", sugs)
	}
}

func TestRejectedSuggestionNeverReturns(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := PluginDevice{ExternalID: "a", Name: "X", Identifiers: []Identifier{{Kind: "ip", Value: "10.0.0.5"}},
		Capabilities: []PluginCapability{sw("a.1")}}
	b := PluginDevice{ExternalID: "b", Name: "Y", Identifiers: []Identifier{{Kind: "ip", Value: "10.0.0.5"}},
		Capabilities: []PluginCapability{sw("b.1")}}
	f.upsert(t, "hass", a)
	f.upsert(t, "fritz", b)
	sugs, _ := f.reg.ListSuggestions(ctx)
	if len(sugs) != 1 {
		t.Fatalf("suggestions = %+v", sugs)
	}
	if err := f.reg.RejectSuggestion(ctx, sugs[0].ID); err != nil {
		t.Fatal(err)
	}
	f.upsert(t, "fritz", b)
	f.upsert(t, "hass", a)
	if sugs, _ := f.reg.ListSuggestions(ctx); len(sugs) != 0 {
		t.Fatalf("rejected suggestion returned: %+v", sugs)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM merge_suggestions WHERE status='rejected'`); n != 1 {
		t.Fatalf("rejected rows = %d", n)
	}
	if _, err := f.reg.AcceptSuggestion(ctx, sugs[0].ID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accept rejected: %v", err)
	}
	if err := f.reg.RejectSuggestion(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reject unknown: %v", err)
	}
}

func TestManualAssignmentSurvivesReimport(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	full := PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{sw("a.1"), sw("a.2")}}
	f.upsert(t, "hass", full)
	f.upsert(t, "hass", PluginDevice{ExternalID: "b", Name: "B", Capabilities: []PluginCapability{sw("b.1")}})
	devA, devB := f.deviceOf(t, "hass", "a"), f.deviceOf(t, "hass", "b")
	c2 := f.capOf(t, "hass", "a.2")
	if err := f.reg.AssignCapability(ctx, c2.ID, devB); err != nil {
		t.Fatal(err)
	}
	f.upsert(t, "hass", full)
	if got := f.capOf(t, "hass", "a.2"); got.ID != c2.ID || got.DeviceID != devB {
		t.Fatalf("after re-import: %+v (want device %s)", got, devB)
	}
	if got := f.capOf(t, "hass", "a.1"); got.DeviceID != devA {
		t.Fatalf("unassigned capability moved: %+v", got)
	}
	// Dropped and reported again: lands on the assigned device (rule 1).
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{sw("a.1")}})
	f.upsert(t, "hass", full)
	if got := f.capOf(t, "hass", "a.2"); got.DeviceID != devB {
		t.Fatalf("re-added capability on %s, want %s", got.DeviceID, devB)
	}
	if err := f.reg.AssignCapability(ctx, c2.ID, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("assign to unknown device: %v", err)
	}
}

func TestSuggestedAreaOnlyOnCreate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	wohn := f.area(t, "Wohnzimmer")
	kueche := f.area(t, "Küche")
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", SuggestedArea: "wohnzimmer", Capabilities: []PluginCapability{sw("a.1")}})
	dev := f.deviceOf(t, "hass", "a")
	d, _ := f.reg.GetDevice(ctx, dev)
	if d.AreaID != wohn.ID || !d.AreaFromImport {
		t.Fatalf("device %+v, want area %s from import", d.Device, wohn.ID)
	}
	if err := f.reg.UpdateDevice(ctx, dev, DevicePatch{AreaID: &kueche.ID}); err != nil {
		t.Fatal(err)
	}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", SuggestedArea: "Bad", Capabilities: []PluginCapability{sw("a.1")}})
	if d, _ := f.reg.GetDevice(ctx, dev); d.AreaID != kueche.ID {
		t.Fatalf("area changed by re-import: %+v", d.Device)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM areas`); n != 2 {
		t.Fatalf("areas = %d, re-import created an area", n)
	}
	// Unknown suggested area on create: new area at the end.
	f.upsert(t, "hass", PluginDevice{ExternalID: "g", Name: "G", SuggestedArea: " Garage ", Capabilities: []PluginCapability{sw("g.1")}})
	g, _ := f.reg.GetDevice(ctx, f.deviceOf(t, "hass", "g"))
	areas, _ := f.reg.ListAreas(ctx) // by name: Garage, Küche, Wohnzimmer
	if len(areas) != 3 || areas[0].Name != "Garage" || areas[0].ID != g.AreaID || areas[0].Position != 2 || !g.AreaFromImport {
		t.Fatalf("areas %+v device %+v", areas, g.Device)
	}
}

func TestRemoveFromPluginKeepsDeviceWithOtherSources(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "anna", false)
	mac := []Identifier{{Kind: "mac", Value: "aa:bb:cc:dd:ee:ff"}}
	f.upsert(t, "hass", PluginDevice{ExternalID: "hue", Name: "Hue", Identifiers: mac, Capabilities: []PluginCapability{sw("hue.1")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "fr", Name: "Fritz", Identifiers: mac, Capabilities: []PluginCapability{sw("fr.1")}})
	dev := f.deviceOf(t, "hass", "hue")
	frCap := f.capOf(t, "fritz", "fr.1")
	f.grant(t, u, policy.TargetCapability, frCap.ID, policy.LevelControl)
	f.grant(t, u, policy.TargetDevice, dev, policy.LevelView)

	if err := f.reg.RemoveFromPlugin(ctx, "fritz", "fr"); err != nil {
		t.Fatal(err)
	}
	d, err := f.reg.GetDevice(ctx, dev)
	if err != nil || len(d.Capabilities) != 1 || d.Capabilities[0].ID != f.capOf(t, "hass", "hue.1").ID {
		t.Fatalf("device %+v %v", d, err)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM grants WHERE target_id = ?`, frCap.ID); n != 0 {
		t.Fatal("grant on removed capability survived")
	}
	if n := f.count(t, `SELECT COUNT(*) FROM plugin_devices WHERE plugin_id='fritz'`) +
		f.count(t, `SELECT COUNT(*) FROM device_identifiers WHERE plugin_id='fritz'`); n != 0 {
		t.Fatal("fritz rows survived")
	}
	ch, cancel := f.bus.Subscribe(8, events.KindDeviceChanged)
	defer cancel()
	if err := f.reg.RemoveFromPlugin(ctx, "hass", "hue"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.GetDevice(ctx, dev); !errors.Is(err, ErrNotFound) {
		t.Fatalf("device without sources survived: %v", err)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM grants`); n != 0 {
		t.Fatal("grant on deleted device survived")
	}
	if len(ch) == 0 {
		t.Fatal("no device_changed event")
	}
	if err := f.reg.RemoveFromPlugin(ctx, "hass", "hue"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second remove: %v", err)
	}
}

func TestUpsertRemovesCapabilitiesNoLongerReported(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "anna", false)
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{sw("a.1"), sw("a.2")}})
	c2 := f.capOf(t, "hass", "a.2")
	f.grant(t, u, policy.TargetCapability, c2.ID, policy.LevelControl)
	pc, cancel := f.bus.Subscribe(8, events.KindPolicyChanged)
	defer cancel()
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{sw("a.1")}})
	if _, err := f.reg.GetCapability(ctx, c2.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("dropped capability survived: %v", err)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM grants`); n != 0 {
		t.Fatal("grant on dropped capability survived")
	}
	if len(pc) == 0 {
		t.Fatal("no policy_changed event")
	}
}

func TestUpsertUpdatesPluginFieldsKeepsAdminFields(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{
		{ExternalID: "a.1", Key: "power", Name: "Strom", Type: CapSwitch, DisplayHint: "outlet"}}})
	c := f.capOf(t, "hass", "a.1")
	if EffectiveDisplayType(c, "") != "outlet" || c.SecurityRelevant {
		t.Fatalf("created %+v", c)
	}
	name := "Steckdose"
	if err := f.reg.UpdateCapability(ctx, c.ID, CapabilityPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	ch, cancel := f.bus.Subscribe(8, events.KindDeviceChanged)
	defer cancel()
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A2", Capabilities: []PluginCapability{
		{ExternalID: "a.1", Key: "relay", Name: "Strom", Type: CapSwitch, ConfirmsState: true, Attributes: map[string]any{"x": 1.0}}}})
	got := f.capOf(t, "hass", "a.1")
	if got.ID != c.ID || got.Name != name || got.Type != CapSwitch || got.Key != "relay" || !got.ConfirmsState ||
		string(got.Attributes) != `{"x":1}` {
		t.Fatalf("updated %+v attrs %s", got, got.Attributes)
	}
	if len(ch) == 0 {
		t.Fatal("no device_changed event on change")
	}
}

func TestUpsertValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	bad := []PluginDevice{
		{ExternalID: "", Name: "x"},
		{ExternalID: "a", Capabilities: []PluginCapability{{ExternalID: "", Type: CapSwitch}}},
		{ExternalID: "a", Capabilities: []PluginCapability{{ExternalID: "c", Type: "warp_drive"}}},
		{ExternalID: "a", Capabilities: []PluginCapability{sw("c"), sw("c")}},
	}
	for i, d := range bad {
		if err := f.reg.UpsertFromPlugin(ctx, "hass", d); !errors.Is(err, ErrInvalid) {
			t.Errorf("case %d: want ErrInvalid, got %v", i, err)
		}
	}
	if err := f.reg.UpsertFromPlugin(ctx, "", PluginDevice{ExternalID: "a"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty plugin: %v", err)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM devices`); n != 0 {
		t.Fatalf("invalid input created %d devices", n)
	}
}

// TestTypeChangeReplacesCapability: "ein Schloss ist ein Schloss". A plugin
// cannot turn a switch into a lock that keeps the switch's settings.
func TestTypeChangeReplacesCapability(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "anna", false)
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{sw("a.1")}})
	old := f.capOf(t, "hass", "a.1")
	f.grant(t, u, policy.TargetCapability, old.ID, policy.LevelControl)
	if old.SecurityRelevant {
		t.Fatal("switch must not be security relevant")
	}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{
		{ExternalID: "a.1", Key: "lock", Name: "Tür", Type: CapLock}}})
	got := f.capOf(t, "hass", "a.1")
	if got.ID == old.ID || got.Type != CapLock || !got.SecurityRelevant || got.DeviceID != old.DeviceID {
		t.Fatalf("after type change %+v (old %s)", got, old.ID)
	}
	if _, err := f.reg.GetCapability(ctx, old.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old capability survived: %v", err)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM grants`); n != 0 {
		t.Fatal("grant of the old capability survived")
	}
	// The database refuses to change a type in place.
	if _, err := f.db.Exec(`UPDATE capabilities SET type = 'switch' WHERE id = ?`, got.ID); err == nil {
		t.Fatal("type changed in place")
	}
}

func TestLockIsAlwaysSecurityRelevant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{
		{ExternalID: "a.1", Key: "lock", Type: CapLock}, {ExternalID: "a.2", Key: "cam", Type: CapCamera},
		{ExternalID: "a.3", Key: "alarm", Type: CapAlarm}, sw("a.4")}})
	no := false
	for _, ext := range []string{"a.1", "a.2", "a.3"} {
		c := f.capOf(t, "hass", ext)
		if !c.SecurityRelevant {
			t.Fatalf("%s not security relevant", c.Type)
		}
		if err := f.reg.UpdateCapability(ctx, c.ID, CapabilityPatch{SecurityRelevant: &no}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: want ErrInvalid, got %v", c.Type, err)
		}
		if _, err := f.db.Exec(`UPDATE capabilities SET security_relevant = 0 WHERE id = ?`, c.ID); err == nil {
			t.Fatalf("%s: database allowed security_relevant = 0", c.Type)
		}
	}
	s := f.capOf(t, "hass", "a.4")
	if err := f.reg.UpdateCapability(ctx, s.ID, CapabilityPatch{SecurityRelevant: &no}); err != nil {
		t.Fatalf("switch: %v", err)
	}
}

func TestWellFormedIdentifiers(t *testing.T) {
	cases := []struct {
		id   Identifier
		want bool
	}{
		{Identifier{IDMAC, "aabbccddeeff"}, true},
		{Identifier{IDMAC, "aabbccddee"}, false},
		{Identifier{IDMAC, "zzbbccddeeff"}, false},
		{Identifier{IDIEEE, "00178801ab12cd34"}, true},
		{Identifier{IDIEEE, "00178801ab"}, false},
		{Identifier{IDSerial, "1234"}, true},
		{Identifier{IDSerial, "123"}, false},
		{Identifier{IDMatter, "x"}, true},
		{Identifier{IDName, "lampe"}, true},
		// placeholders
		{Identifier{IDMAC, "000000000000"}, false},
		{Identifier{IDMAC, "ffffffffffff"}, false},
		{Identifier{IDSerial, "unknown"}, false},
		{Identifier{IDSerial, "none"}, false},
		{Identifier{IDSerial, "n/a"}, false},
		{Identifier{IDSerial, "na"}, false},
		{Identifier{IDSerial, "default"}, false},
		{Identifier{IDSerial, "0"}, false},
		{Identifier{IDSerial, "00000000"}, false},
		{Identifier{IDSerial, "xxxx"}, false},
		{Identifier{IDSerial, "1111"}, false},
		{Identifier{IDSerial, "1112"}, true},
	}
	for _, c := range cases {
		if got := wellFormed(c.id); got != c.want {
			t.Errorf("wellFormed(%+v) = %v", c.id, got)
		}
	}
}

// TestMalformedIdentifiersAreDroppedNotMerged: a plugin reporting junk
// identifiers gets its device, but nothing is matched on them.
func TestMalformedIdentifiersAreDroppedNotMerged(t *testing.T) {
	f := newFixture(t)
	junk := []Identifier{{Kind: "mac", Value: "00:00:00"}, {Kind: "serial", Value: "0"}, {Kind: "ieee", Value: "unknown"}}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Identifiers: junk, Capabilities: []PluginCapability{sw("a.1")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "b", Name: "B", Identifiers: junk, Capabilities: []PluginCapability{sw("b.1")}})
	if f.deviceOf(t, "hass", "a") == f.deviceOf(t, "fritz", "b") {
		t.Fatal("merged on malformed identifiers")
	}
	if n := f.count(t, `SELECT COUNT(*) FROM device_identifiers`); n != 0 {
		t.Fatalf("%d malformed identifiers stored", n)
	}
}

// TestAmbiguousStrongIdentifierOnlySuggests: two devices of another plugin
// share the MAC, so a third report must not pick one of them by itself.
func TestAmbiguousStrongIdentifierOnlySuggests(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	mac := []Identifier{{Kind: "mac", Value: "aa:bb:cc:dd:ee:ff"}}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Identifiers: mac, Capabilities: []PluginCapability{sw("a.1")}})
	f.upsert(t, "hass", PluginDevice{ExternalID: "b", Name: "B", Identifiers: mac, Capabilities: []PluginCapability{sw("b.1")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "c", Name: "C", Identifiers: mac, Capabilities: []PluginCapability{sw("c.1")}})
	da, db, dc := f.deviceOf(t, "hass", "a"), f.deviceOf(t, "hass", "b"), f.deviceOf(t, "fritz", "c")
	if dc == da || dc == db {
		t.Fatal("ambiguous strong identifier merged automatically")
	}
	sugs, err := f.reg.ListSuggestions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pairs := map[[2]string]string{}
	for _, s := range sugs {
		pairs[[2]string{s.DeviceA, s.DeviceB}] = s.Reason
	}
	for _, other := range []string{da, db} {
		k := [2]string{min(dc, other), max(dc, other)}
		if pairs[k] != "mac" {
			t.Fatalf("no mac suggestion for %v: %+v", k, sugs)
		}
	}
	if len(sugs) != 2 {
		t.Fatalf("suggestions %+v", sugs)
	}
}

// TestPlaceholderIdentifiersNeverMerge: vendors report placeholder values
// (zero MAC, serial "Unknown") for many unrelated devices.
func TestPlaceholderIdentifiersNeverMerge(t *testing.T) {
	f := newFixture(t)
	junk := []Identifier{{Kind: "mac", Value: "00:00:00:00:00:00"}, {Kind: "mac", Value: "FF:FF:FF:FF:FF:FF"},
		{Kind: "serial", Value: " Unknown "}, {Kind: "serial", Value: "N/A"}, {Kind: "serial", Value: "DEFAULT"},
		{Kind: "serial", Value: "AAAAAAAA"}}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Identifiers: junk, Capabilities: []PluginCapability{sw("a.1")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "b", Name: "B", Identifiers: junk, Capabilities: []PluginCapability{sw("b.1")}})
	if f.deviceOf(t, "hass", "a") == f.deviceOf(t, "fritz", "b") {
		t.Fatal("merged on placeholder identifiers")
	}
	if n := f.count(t, `SELECT COUNT(*) FROM device_identifiers`); n != 0 {
		t.Fatalf("%d placeholder identifiers stored", n)
	}
}

// TestUnknownIdentifierKindIsDropped: a new identifier kind from a plugin
// must not make the whole report fail.
func TestUnknownIdentifierKindIsDropped(t *testing.T) {
	f := newFixture(t)
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{sw("a.1")},
		Identifiers: []Identifier{{Kind: "zigbee", Value: "1"}, {Kind: "mac", Value: "aa:bb:cc:dd:ee:ff"}}})
	f.deviceOf(t, "hass", "a")
	if n := f.count(t, `SELECT COUNT(*) FROM device_identifiers`); n != 1 {
		t.Fatalf("%d identifiers stored, want only the mac", n)
	}
}

func TestDiagnosticCapabilitiesStartDisabled(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	raw := PluginCapability{ExternalID: "a.raw", Key: "raw", Name: "Raw", Type: CapSensor, Diagnostic: true}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{sw("a.1"), raw}})
	if c := f.capOf(t, "hass", "a.raw"); !c.Disabled {
		t.Fatalf("diagnostic capability enabled: %+v", c)
	}
	if c := f.capOf(t, "hass", "a.1"); c.Disabled {
		t.Fatal("normal capability disabled")
	}
	// The administrator enables it; the next report keeps that.
	on := false
	c := f.capOf(t, "hass", "a.raw")
	if err := f.reg.UpdateCapability(ctx, c.ID, CapabilityPatch{Disabled: &on}); err != nil {
		t.Fatal(err)
	}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{sw("a.1"), raw}})
	if c := f.capOf(t, "hass", "a.raw"); c.Disabled {
		t.Fatal("report disabled it again")
	}
}

// TestPluginRequestsSecurityRelevance: a plugin can mark a new capability of
// a non-security type (a door release button) security relevant; without the
// attribute a button stays ordinary.
func TestPluginRequestsSecurityRelevance(t *testing.T) {
	f := newFixture(t)
	door := PluginCapability{ExternalID: "ic.unlock", Key: "unlock", Type: CapButton, Attributes: map[string]any{"security_relevant": true}}
	plain := PluginCapability{ExternalID: "ic.other", Key: "other", Type: CapButton}
	f.upsert(t, "ring", PluginDevice{ExternalID: "ic", Name: "Intercom", Capabilities: []PluginCapability{door, plain}})
	if !f.capOf(t, "ring", "ic.unlock").SecurityRelevant {
		t.Error("door release not security relevant")
	}
	if f.capOf(t, "ring", "ic.other").SecurityRelevant {
		t.Error("plain button security relevant")
	}
}
