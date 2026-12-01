package backup

import (
	"bytes"
	"context"
	"testing"
)

// plugin_name (the last name a plugin reported) survives export and import;
// NULL stays NULL.
func TestPluginNamesRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	b := export(t, f)
	if !bytes.Contains(b["devices.yaml"], []byte("plugin_name: Stehlampe")) ||
		!bytes.Contains(b["devices.yaml"], []byte("plugin_name: Licht")) {
		t.Fatalf("devices.yaml lacks plugin names:\n%s", b["devices.yaml"])
	}
	g := freshInstall(t)
	if _, err := g.svc.Import(context.Background(), b, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	var dev, capName, lock *string
	if err := g.db.QueryRow(`SELECT plugin_name FROM devices WHERE id = ?`, devLamp).Scan(&dev); err != nil {
		t.Fatal(err)
	}
	if err := g.db.QueryRow(`SELECT plugin_name FROM capabilities WHERE id = ?`, capLamp).Scan(&capName); err != nil {
		t.Fatal(err)
	}
	if err := g.db.QueryRow(`SELECT plugin_name FROM devices WHERE id = ?`, devLock).Scan(&lock); err != nil {
		t.Fatal(err)
	}
	if dev == nil || *dev != "Stehlampe" || capName == nil || *capName != "Licht" || lock != nil {
		t.Fatalf("plugin names after import: %v %v %v", dev, capName, lock)
	}
}
