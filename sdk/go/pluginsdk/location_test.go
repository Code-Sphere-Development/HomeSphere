package pluginsdk

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/fakecore"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

type locHandler struct {
	testHandler
	got chan [4]any
}

func (h *locHandler) LocationChanged(_ context.Context, lat, lon float64, tz string, ok bool) error {
	h.got <- [4]any{lat, lon, tz, ok}
	return nil
}

func startLocation(t *testing.T, h Handler, welcome *pluginpb.Welcome, started chan *Client) (*fakecore.Core, *Client) {
	t.Helper()
	core, sock := fakecore.ListenTemp(t)
	go func() { _ = run(context.Background(), "sun", sock, h) }()
	core.Next(t) // hello
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: welcome}}
	select {
	case c := <-started:
		return core, c
	case <-time.After(5 * time.Second):
		t.Fatal("Start not called")
		return nil, nil
	}
}

func TestLocationFromWelcomeAndChanges(t *testing.T) {
	h := &locHandler{testHandler: testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)},
		got: make(chan [4]any, 4)}
	core, c := startLocation(t, h, &pluginpb.Welcome{ConfigJson: `{}`, Locale: "de",
		Location: &pluginpb.HomeLocation{Latitude: 52.5, Longitude: 13.4, TimeZone: "Europe/Berlin"}}, h.started)

	lat, lon, tz, ok := c.Location()
	if !ok || lat != 52.5 || lon != 13.4 || tz != "Europe/Berlin" {
		t.Fatalf("Location = %v %v %q %v", lat, lon, tz, ok)
	}

	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_LocationChanged{LocationChanged: &pluginpb.LocationChanged{
		Location: &pluginpb.HomeLocation{Latitude: 69.6, Longitude: 18.9, TimeZone: "Europe/Oslo"}}}}
	select {
	case g := <-h.got:
		if g != [4]any{69.6, 18.9, "Europe/Oslo", true} {
			t.Fatalf("handler got %v", g)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("LocationChanged not called")
	}
	if lat, _, _, ok := c.Location(); !ok || lat != 69.6 {
		t.Fatalf("Location after change: %v %v", lat, ok)
	}

	// An empty location: the home has none any more.
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_LocationChanged{LocationChanged: &pluginpb.LocationChanged{}}}
	select {
	case g := <-h.got:
		if g[3] != false {
			t.Fatalf("handler got %v, want ok=false", g)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("LocationChanged not called")
	}
	if _, _, _, ok := c.Location(); ok {
		t.Fatal("Location ok after the location was removed")
	}
}

func TestLocationWithoutLocationHandler(t *testing.T) {
	// No location in Welcome: not ok. A plain Handler (no LocationHandler) still tracks changes.
	h := &testHandler{started: make(chan *Client, 1), changed: make(chan json.RawMessage, 1)}
	core, c := startLocation(t, h, &pluginpb.Welcome{ConfigJson: `{}`, Locale: "en"}, h.started)
	if _, _, _, ok := c.Location(); ok {
		t.Fatal("Location ok although the core sent none")
	}
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_LocationChanged{LocationChanged: &pluginpb.LocationChanged{
		Location: &pluginpb.HomeLocation{Latitude: 1, Longitude: 2}}}}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if lat, lon, tz, ok := c.Location(); ok {
			if lat != 1 || lon != 2 || tz != "" {
				t.Fatalf("Location = %v %v %q", lat, lon, tz)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("location change not applied")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
