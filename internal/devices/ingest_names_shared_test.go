package devices

import (
	"context"
	"testing"

	"smarthome/internal/events"
)

// A repeated report matches no row (no write) and publishes no device event,
// also for renamed rows.
func TestRepeatedReportCausesNoNameWrite(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	d := PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{sw("a.1")}}
	f.upsert(t, "hass", d)
	own, ownDev := "Eigener", "Eigenes Gerät"
	if err := f.reg.UpdateCapability(ctx, f.capOf(t, "hass", "a.1").ID, CapabilityPatch{Name: &own}); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.UpdateDevice(ctx, f.deviceOf(t, "hass", "a"), DevicePatch{Name: &ownDev}); err != nil {
		t.Fatal(err)
	}
	ch, cancel := f.bus.Subscribe(8, events.KindDeviceChanged)
	defer cancel()
	f.upsert(t, "hass", d)
	f.upsert(t, "hass", d)
	if len(ch) != 0 {
		t.Fatalf("%d device events for repeated reports", len(ch))
	}
}

// Several sources clear plugin_name; after a split the name does not jump to
// the old plugin's name.
func TestSharedDeviceClearsPluginNameAndDoesNotJumpAfterSplit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	ids := []Identifier{{Kind: IDMAC, Value: "aa-bb-cc-dd-ee-ff"}}
	hue := func(name string) {
		f.upsert(t, "hass", PluginDevice{ExternalID: "hue", Name: name, Identifiers: ids,
			Capabilities: []PluginCapability{sw("hue.1")}})
	}
	hue("Hue Bridge")
	f.upsert(t, "fritz", PluginDevice{ExternalID: "fb", Name: "FRITZ", Identifiers: ids,
		Capabilities: []PluginCapability{sw("fb.1")}})
	id := f.deviceOf(t, "hass", "hue")
	hue("Hue Bridge")
	if n := f.count(t, `SELECT COUNT(*) FROM devices WHERE id = ? AND plugin_name IS NULL`, id); n != 1 {
		t.Fatal("plugin_name of the shared device not cleared")
	}
	if err := f.reg.RemoveFromPlugin(ctx, "fritz", "fb"); err != nil {
		t.Fatal(err)
	}
	hue("Hue Bridge neu")
	d, err := f.reg.GetDevice(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "Hue Bridge" {
		t.Fatalf("name jumped to %q", d.Name)
	}
	// Once a report matches the name, it follows again.
	hue("Hue Bridge")
	hue("Hue Zentrale")
	if d, _ = f.reg.GetDevice(ctx, id); d.Name != "Hue Zentrale" {
		t.Fatalf("name = %q", d.Name)
	}
}

// A capability with several sources loses its plugin_name and keeps its name.
func TestCapabilityWithSeveralSourcesClearsPluginName(t *testing.T) {
	f := newFixture(t)
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{
		{ExternalID: "a.1", Key: "k", Name: "Eins", Type: CapSwitch}}})
	c := f.capOf(t, "hass", "a.1")
	if _, err := f.db.Exec(`INSERT INTO capability_sources (capability_id, plugin_id, external_device_id, external_capability_id)
		VALUES (?, 'other', 'x', 'x.1')`, c.ID); err != nil {
		t.Fatal(err)
	}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{
		{ExternalID: "a.1", Key: "k", Name: "Zwei", Type: CapSwitch}}})
	if n := f.count(t, `SELECT COUNT(*) FROM capabilities WHERE id = ? AND plugin_name IS NULL AND name = 'Eins'`, c.ID); n != 1 {
		t.Fatal("plugin_name not cleared or name changed")
	}
}
