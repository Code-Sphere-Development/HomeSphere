package dashboards

import (
	"reflect"
	"sort"
	"testing"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
)

// A desk (a cover shown as desk) belongs to no template; a garage door or gate
// is security relevant and joins the Sicherheit dashboard; a shutter does not.
func TestGenerateCoverKinds(t *testing.T) {
	var caps []devices.CapabilityView
	for _, d := range []devices.DisplayType{"cover", "shade", "blind", "curtain", "awning", "window_cover", "desk", "garage", "gate"} {
		caps = append(caps, capView(string(d), string(d), devices.CapCover, d, policy.LevelControl))
	}
	vis := []devices.DeviceView{devView("d", "Dev", nil, caps...)}
	for _, tpl := range []string{"lighting", "media", "climate", "security"} {
		var got []string
		for _, ids := range widgetIDs(Generate(tpl, vis, nil, FFTablet)) {
			got = append(got, ids...)
		}
		sort.Strings(got)
		var want []string
		if tpl == "security" {
			want = []string{"garage", "gate"}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", tpl, got, want)
		}
	}
}
