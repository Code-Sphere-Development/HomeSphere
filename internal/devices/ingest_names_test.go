package devices

import (
	"context"
	"testing"
)

// Names follow the plugin until an administrator renames them.
func TestNamesFollowPluginUntilRenamed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	report := func(devName, capName string) {
		f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: devName, Capabilities: []PluginCapability{
			{ExternalID: "a.1", Key: "pump_reset", Name: capName, Type: CapSwitch},
			{ExternalID: "a.2", Key: "uv", Name: capName + " 2", Type: CapSwitch}}})
	}
	devName := func() string {
		d, err := f.reg.GetDevice(ctx, f.deviceOf(t, "hass", "a"))
		if err != nil {
			t.Fatal(err)
		}
		return d.Name
	}
	report("Fountain", "Pump reset")
	if devName() != "Fountain" || f.capOf(t, "hass", "a.1").Name != "Pump reset" {
		t.Fatal("created names differ from the report")
	}

	// Not renamed: a new report (system language changed) replaces the names.
	report("Trinkbrunnen", "Pumpe zurücksetzen")
	if devName() != "Trinkbrunnen" || f.capOf(t, "hass", "a.1").Name != "Pumpe zurücksetzen" {
		t.Fatalf("names did not follow: %q %q", devName(), f.capOf(t, "hass", "a.1").Name)
	}

	// Renamed by hand: the own names stay, the other capability still follows.
	own, ownDev := "Meine Pumpe", "Küchenbrunnen"
	if err := f.reg.UpdateCapability(ctx, f.capOf(t, "hass", "a.1").ID, CapabilityPatch{Name: &own}); err != nil {
		t.Fatal(err)
	}
	if err := f.reg.UpdateDevice(ctx, f.deviceOf(t, "hass", "a"), DevicePatch{Name: &ownDev}); err != nil {
		t.Fatal(err)
	}
	report("Fountain", "Pump reset")
	if devName() != ownDev || f.capOf(t, "hass", "a.1").Name != own {
		t.Fatalf("own names lost: %q %q", devName(), f.capOf(t, "hass", "a.1").Name)
	}
	if got := f.capOf(t, "hass", "a.2").Name; got != "Pump reset 2" {
		t.Fatalf("other capability = %q", got)
	}

	// Renamed back to the plugin's name: follows again.
	back := "Pump reset"
	if err := f.reg.UpdateCapability(ctx, f.capOf(t, "hass", "a.1").ID, CapabilityPatch{Name: &back}); err != nil {
		t.Fatal(err)
	}
	report("Fountain", "Pumpe zurücksetzen")
	if got := f.capOf(t, "hass", "a.1").Name; got != "Pumpe zurücksetzen" {
		t.Fatalf("name did not follow after reset: %q", got)
	}
}

// A row without a recorded plugin name (existing data, import) keeps its name
// and starts following once the name matches the report.
func TestNamesWithoutPluginNameStayUntilInSync(t *testing.T) {
	f := newFixture(t)
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{
		{ExternalID: "a.1", Key: "k", Name: "Power", Type: CapSwitch}}})
	devID, capID := f.deviceOf(t, "hass", "a"), f.capOf(t, "hass", "a.1").ID
	if _, err := f.db.Exec(`UPDATE devices SET plugin_name = NULL WHERE id = ?`, devID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE capabilities SET plugin_name = NULL, name = 'Eigener' WHERE id = ?`, capID); err != nil {
		t.Fatal(err)
	}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "A", Capabilities: []PluginCapability{
		{ExternalID: "a.1", Key: "k", Name: "Power", Type: CapSwitch}}})
	if got := f.capOf(t, "hass", "a.1").Name; got != "Eigener" {
		t.Fatalf("name = %q", got)
	}
	f.upsert(t, "hass", PluginDevice{ExternalID: "a", Name: "B", Capabilities: []PluginCapability{
		{ExternalID: "a.1", Key: "k", Name: "Strom", Type: CapSwitch}}})
	d, err := f.reg.GetDevice(context.Background(), devID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "B" || f.capOf(t, "hass", "a.1").Name != "Eigener" {
		t.Fatalf("device %q cap %q", d.Name, f.capOf(t, "hass", "a.1").Name)
	}
}

// A device shared by several plugins keeps its name.
func TestSharedDeviceKeepsName(t *testing.T) {
	f := newFixture(t)
	ids := []Identifier{{Kind: IDMAC, Value: "aa-bb-cc-dd-ee-ff"}}
	f.upsert(t, "hass", PluginDevice{ExternalID: "hue", Name: "Hue Bridge", Identifiers: ids,
		Capabilities: []PluginCapability{sw("hue.1")}})
	f.upsert(t, "fritz", PluginDevice{ExternalID: "fb", Name: "FRITZ", Identifiers: ids,
		Capabilities: []PluginCapability{sw("fb.1")}})
	id := f.deviceOf(t, "hass", "hue")
	f.upsert(t, "fritz", PluginDevice{ExternalID: "fb", Name: "FRITZ neu", Identifiers: ids,
		Capabilities: []PluginCapability{sw("fb.1")}})
	d, err := f.reg.GetDevice(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "Hue Bridge" {
		t.Fatalf("name = %q", d.Name)
	}
}

// Manufacturer and model follow the plugin: it may learn the model only
// after the device exists. Empty values keep what is stored.
func TestModelFollowsPlugin(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	report := func(man, model string) DeviceDetail {
		f.upsert(t, "bambu", PluginDevice{ExternalID: "a", Name: "Drucker", Manufacturer: man, Model: model,
			Capabilities: []PluginCapability{{ExternalID: "a.1", Key: "light", Name: "Licht", Type: CapSwitch}}})
		d, err := f.reg.GetDevice(ctx, f.deviceOf(t, "bambu", "a"))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := report("Bambu Lab", "Bambu-Lab-Drucker"); d.Model != "Bambu-Lab-Drucker" {
		t.Fatalf("created %+v", d)
	}
	if d := report("Bambu Lab", "P3C"); d.Model != "P3C" || d.Manufacturer != "Bambu Lab" {
		t.Fatalf("model did not follow: %+v", d)
	}
	if d := report("", ""); d.Model != "P3C" || d.Manufacturer != "Bambu Lab" {
		t.Fatalf("empty report changed the model: %+v", d)
	}
}
