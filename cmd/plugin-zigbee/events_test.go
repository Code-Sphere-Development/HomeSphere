package main

import (
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginutil"
)

func TestMapAction(t *testing.T) {
	for _, c := range []struct{ in, suffix, event string }{
		{"single", "", "press"}, {"double", "", "double_press"}, {"triple", "", "triple_press"},
		{"hold", "", "long_press"}, {"long", "", "long_press"}, {"release", "", "long_release"},
		{"single_left", "left", "press"}, {"double_right", "right", "double_press"},
		{"hold_both", "both", "long_press"}, {"release_left", "left", "long_release"},
		{"1_single", "1", "press"}, {"button_2_double", "button_2", "double_press"},
		{"3_hold", "3", "long_press"}, {"button_1_release", "button_1", "long_release"},
		{"dots_1_long_release", "dots_1", "long_release"}, {"dots_2_short_release", "dots_2", "press"},
		{"dots_1_long_press", "dots_1", "long_press"}, {"dots_1_double_press", "dots_1", "double_press"},
		{"brightness_step_up", "", "brightness_step_up"}, {"dots_1_initial_press", "", "dots_1_initial_press"},
		{"on", "", "on"}, {"wakeup", "", "wakeup"}, {"", "", ""},
	} {
		if s, e := mapAction(c.in); s != c.suffix || e != c.event {
			t.Errorf("mapAction(%q) = (%q, %q), want (%q, %q)", c.in, s, e, c.suffix, c.event)
		}
	}
}

func TestActionDoubleBecomesDoublePress(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h1_double_rocker")
	b.feed("Flur Schalter", `{"action":"double_left","linkquality":80,"battery":90}`)
	st, ok := out.last("54ef44100123abcd/action_left")
	if !ok || st.Avail != pluginsdk.Available || st.Reported["event"] != "double_press" {
		t.Fatalf("state = %+v", st)
	}
	if !hasKeys(st.Reported, "event", "seq") {
		t.Errorf("an event reports only event and seq, got %v", st.Reported)
	}
	if other, ok := out.last("54ef44100123abcd/action_right"); ok && other.Reported != nil {
		t.Errorf("the other button must not report an event: %+v", other)
	}
	// The same payload carries battery and linkquality for the other capabilities.
	sw, _ := out.last("54ef44100123abcd/state_left")
	if sw.Reported["linkquality"] != 80.0 {
		// no switch state known yet: nothing reported for it, linkquality alone is not a state
		if sw.Reported != nil {
			t.Errorf("switch state = %v", sw.Reported)
		}
	}
	b.feed("Flur Schalter", `{"state_left":"ON","linkquality":70}`)
	sw, _ = out.last("54ef44100123abcd/state_left")
	if sw.Reported["on"] != true || sw.Reported["linkquality"] != 70.0 || sw.Reported["battery"] != 90.0 {
		t.Errorf("switch state = %v (battery and linkquality are merged in)", sw.Reported)
	}
	lq, _ := out.last("54ef44100123abcd/linkquality")
	if !hasKeys(lq.Reported, "value") || lq.Reported["value"] != 70.0 {
		t.Errorf("linkquality sensor = %v", lq.Reported)
	}
	ev, _ := out.last("54ef44100123abcd/action_left")
	if !hasKeys(ev.Reported, "event", "seq") {
		t.Errorf("event capability state changed shape: %v", ev.Reported)
	}
}

func TestActionSameTwiceIncrementsSeq(t *testing.T) {
	start := time.Now()
	b, out, _ := newTestBridge(t, "aqara_h2")
	for i := 0; i < 3; i++ {
		b.feed("Wohnzimmer Schalter", `{"action":"single"}`)
		b.feed("Wohnzimmer Schalter", `{"action":""}`)
	}
	var seqs []float64
	for _, s := range out.forCap("54ef4410004e5f6a/action") {
		if s.Reported != nil {
			if s.Reported["event"] != "press" {
				t.Errorf("event = %v", s.Reported["event"])
			}
			seqs = append(seqs, s.Reported["seq"].(float64))
		}
	}
	if len(seqs) != 3 {
		t.Fatalf("got %d event reports, want 3 (empty actions are no events)", len(seqs))
	}
	for i := 1; i < len(seqs); i++ {
		if seqs[i] <= seqs[i-1] {
			t.Errorf("seq not increasing: %v", seqs)
		}
	}
	if seqs[0] < float64(start.UnixMilli()) {
		t.Errorf("seq %v starts below the plugin start time %d", seqs[0], start.UnixMilli())
	}
	// A restart (a later start time) starts above everything before, as long
	// as fewer events happened than milliseconds passed.
	g1 := pluginutil.NewSeqGen(start)
	var last int64
	for i := 0; i < 5; i++ {
		last = g1.Next("c")
	}
	if g2 := pluginutil.NewSeqGen(start.Add(10 * time.Millisecond)); g2.Next("c") <= last {
		t.Errorf("seq after a restart must exceed %d", last)
	}
}

func TestRetainedActionIsNoPress(t *testing.T) {
	b, out, _ := newTestBridge(t, "aqara_h2")
	b.handleMessage(testBase+"/Wohnzimmer Schalter", []byte(`{"action":"double","state":"ON"}`), true)
	for _, s := range out.forCap("54ef4410004e5f6a/action") {
		if s.Reported != nil {
			t.Errorf("a retained action produced %v", s.Reported)
		}
	}
	if sw, _ := out.last("54ef4410004e5f6a/state"); sw.Reported["on"] != true {
		t.Errorf("the retained state is still used: %v", sw.Reported)
	}
}

func TestUndeclaredButtonFallsBackToPlainAction(t *testing.T) {
	b, out, _ := newTestBridge(t, "ikea_bilresa")
	b.feed("Sofa Drehrad", `{"action":"scroll_clockwise"}`)
	st, _ := out.last("943469fffe778899/action")
	if st.Reported["event"] != "scroll_clockwise" {
		t.Errorf("state = %+v", st)
	}
	b.feed("Sofa Drehrad", `{"action":"dots_9_single"}`) // button the definition does not list
	st, _ = out.last("943469fffe778899/action")
	if st.Reported["event"] != "dots_9_single" {
		t.Errorf("state = %+v", st)
	}
}
