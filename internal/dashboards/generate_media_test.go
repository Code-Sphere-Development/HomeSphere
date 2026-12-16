package dashboards

import (
	"encoding/json"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

func mediaCap(attrs string) devices.CapabilityView {
	c := capView("c-media", "Player", devices.CapMediaPlayer, "media_player", policy.LevelControl)
	if attrs != "" {
		c.Attributes = json.RawMessage(attrs)
	}
	return c
}

// The card of a media player is one large card whose height follows what the
// device offers (pickers, remote control); the width is four columns.
func TestMediaSizeFollowsTheDevice(t *testing.T) {
	cases := []struct {
		name  string
		attrs string
		wantH int
	}{
		{"basic player: now playing, transport, volume", ``, 4},
		{"shuffle and repeat get a row of their own", `{"supported_commands":["shuffle","repeat"]}`, 4},
		{"with source and app pickers", `{"supported_commands":["select_source","play_media"],"source_list":["TV"],"media_list":[{"id":"a","name":"A"}]}`, 5},
		{"pickers without entries add nothing", `{"supported_commands":["select_source","play_media"]}`, 4},
		{"remote with all common keys", `{"supported_commands":["send_key"]}`, 9},
		{"Apple TV: apps, d-pad, back/home/menu, volume/play", `{"supported_commands":["play_media","send_key"],"media_list":[{"id":"a"}],"keys":["up","down","left","right","select","back","home","menu","play_pause","volume_up","volume_down"]}`, 10},
		{"only a d-pad", `{"supported_commands":["send_key"],"keys":["up","down","select"]}`, 6},
		{"further keys wrap in rows of four", `{"supported_commands":["send_key"],"keys":["up","netflix","red","green","blue","yellow"]}`, 8},
		{"keys declared but send_key not offered: no remote", `{"keys":["up","down"]}`, 4},
	}
	for _, c := range cases {
		for _, ff := range []FormFactor{FFPhone, FFTablet, FFDesktop} {
			g := generatedFor("media", devView("d1", "TV", nil, mediaCap(c.attrs)), mediaCap(c.attrs))
			if g.typ != "media" {
				t.Fatalf("%s: type %q", c.name, g.typ)
			}
			wantW := 4
			if ff == FFTablet {
				wantW = 8 // the whole grid: a tablet column is too narrow for four
			}
			if sz := g.size.of(ff); sz.W != wantW || sz.H != c.wantH {
				t.Errorf("%s (%s): got %dx%d want %dx%d", c.name, ff, sz.W, sz.H, wantW, c.wantH)
			}
		}
	}
}

func TestMediaSizeIsCapped(t *testing.T) {
	keys := `"keys":["up","down","left","right","select","back","home","menu","play_pause","volume_up","volume_down","channel_up","channel_down"`
	for i := 0; i < 40; i++ {
		keys += `,"k` + string(rune('a'+i%26)) + string(rune('a'+i/26)) + `"`
	}
	sz := mediaSize(mediaCap(`{"supported_commands":["send_key","select_source","play_media"],"source_list":["a"],"media_list":[{"id":"x"}],` + keys + `]}`))
	if sz.H != maxMediaRows {
		t.Errorf("height %d, want cap %d", sz.H, maxMediaRows)
	}
}

// The height comes from what the device can do, never from what it reports now:
// off, on and playing (cover, title, position) give the same card.
func TestMediaSizeIgnoresTheReportedState(t *testing.T) {
	for _, attrs := range []string{``, `{"supported_commands":["shuffle","mute","send_key"]}`} {
		want := mediaSize(mediaCap(attrs))
		for _, reported := range []string{``, `{"on":false}`, `{"on":true}`,
			`{"on":true,"playing":true,"media_title":"T","media_artist":"A","media_album":"L","media_image_url":"https://x/y.jpg","position":1,"duration":9}`} {
			c := mediaCap(attrs)
			c.State.Reported = json.RawMessage(reported)
			if got := mediaSize(c); got != want {
				t.Errorf("%s with state %s: %v, want %v", attrs, reported, got, want)
			}
		}
	}
}

// The Medien dashboard puts a device with keys in a taller card than one without.
func TestGenerateMediaDashboardUsesLargeCards(t *testing.T) {
	room := &devices.Area{ID: "a1", Name: "Wohnzimmer"}
	vis := []devices.DeviceView{
		devView("d1", "Apple TV", room, mediaCap(`{"supported_commands":["send_key"]}`)),
		devView("d2", "Radio", room, capView("c-radio", "Radio", devices.CapMediaPlayer, "media_player", policy.LevelControl)),
	}
	l := Generate("media", vis, nil, FFDesktop)
	var hs []int
	for _, s := range l.Tabs[0].Sections {
		for _, w := range s.Widgets {
			if w.Type != "media" || w.W != 4 {
				t.Errorf("widget %+v", w)
			}
			hs = append(hs, w.H)
		}
	}
	if len(hs) != 2 || hs[0] == hs[1] {
		t.Errorf("heights %v: the device with keys must be taller", hs)
	}
}

// The specs allow the card's size and carry the option "show_remote" (on by default).
func TestMediaSpecAllowsLargeCardAndRemoteOption(t *testing.T) {
	var spec *BuiltinSpec
	for _, s := range BuiltinSpecs() {
		if s.Type == "media" {
			spec = &s
		}
	}
	if spec == nil {
		t.Fatal("no media spec")
	}
	if spec.Sizes.Max.H < maxMediaRows {
		t.Errorf("max %+v: too small for %d rows", spec.Sizes.Max, maxMediaRows)
	}
	var schema struct {
		Properties map[string]struct {
			Type    string `json:"type"`
			Default *bool  `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(spec.ConfigSchema, &schema); err != nil {
		t.Fatal(err)
	}
	p, ok := schema.Properties["show_remote"]
	if !ok || p.Type != "boolean" || p.Default == nil || !*p.Default {
		t.Errorf("show_remote: %+v", p)
	}
}
