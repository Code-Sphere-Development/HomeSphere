package history

import (
	"context"
	"testing"
	"time"

	"smarthome/internal/devices"
)

func TestNoHistoryAttribute(t *testing.T) {
	for attrs, want := range map[string]bool{
		`{"history":false}`:            true,
		`{"history":true}`:             false,
		`{}`:                           false,
		``:                             false,
		`not json`:                     false,
		`{"history":"false"}`:          false,
		`{"unit":"%","history":false}`: true,
	} {
		if got := noHistory(attrs); got != want {
			t.Errorf("noHistory(%q) = %v, want %v", attrs, got, want)
		}
	}
}

// A capability whose attributes say "history": false (the location of a
// phone) is shown live but never stored; its neighbour on the same device
// is.
func TestWriterSkipsCapabilitiesWithoutHistory(t *testing.T) {
	e := newEnv(t)
	pd := devices.PluginDevice{ExternalID: "phone", Name: "phone", Capabilities: []devices.PluginCapability{
		{ExternalID: "loc", Key: "loc", Name: "loc", Type: devices.CapSensor, Attributes: map[string]any{"history": false}},
		{ExternalID: "bat", Key: "bat", Name: "bat", Type: devices.CapSensor},
	}}
	if err := e.reg.UpsertFromPlugin(context.Background(), "p", pd); err != nil {
		t.Fatal(err)
	}
	capOf := func(ext string) string {
		var id string
		if err := e.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id='p' AND external_capability_id=?`, ext).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	loc, bat := capOf("loc"), capOf("bat")
	_, stop := e.start(t, Config{FlushInterval: time.Hour})
	at := time.Now().Add(-time.Minute)
	e.publish(loc, devices.AvailAvailable, `{"latitude":52.5,"longitude":13.4}`, at)
	e.publish(bat, devices.AvailAvailable, `{"value":80}`, at)
	e.publish(loc, devices.AvailAvailable, `{"latitude":53.5,"longitude":13.4}`, at.Add(time.Second))
	stop()
	if got := e.rows(t, loc); len(got) != 0 {
		t.Fatalf("location rows = %+v, want none", got)
	}
	if got := e.rows(t, bat); len(got) != 1 {
		t.Fatalf("battery rows = %d, want 1", len(got))
	}
}
