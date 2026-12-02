package api

import (
	"context"
	"io"
	"log/slog"
	"math"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
	"smarthome/internal/statistics"
	"smarthome/internal/store"
)

// fakeHours serves canned hours per capability.
type fakeHours map[string][]statistics.Hour

func (f fakeHours) Hours(_ context.Context, id string, from, to time.Time) ([]statistics.Hour, error) {
	var out []statistics.Hour
	for _, h := range f[id] {
		if !h.Start.Before(from) && h.Start.Before(to) {
			out = append(out, h)
		}
	}
	return out, nil
}

func inc(v float64) *float64 { return &v }

// hour is a compiled hour with a counter that rose by v (real hours always have min and max).
func hour(start time.Time, v float64) statistics.Hour {
	return statistics.Hour{Start: start, Min: inc(0), Max: inc(v), Increase: inc(v), CoveredSeconds: 3600}
}

func meterCap(id, unit string) devices.CapabilityView {
	return devices.CapabilityView{
		Capability: devices.Capability{ID: id, Type: devices.CapSensor, Attributes: []byte(`{"unit":"` + unit + `"}`)},
		Level:      policy.LevelView,
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestEnergyWindow(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2030, 6, 12, 15, 30, 0, 0, loc)
	cases := []struct {
		rng, period string
		from        time.Time
		buckets     int
	}{
		{"day", "hour", time.Date(2030, 6, 12, 0, 0, 0, 0, loc), 16},
		{"week", "day", time.Date(2030, 6, 6, 0, 0, 0, 0, loc), 7},
		{"month", "day", time.Date(2030, 5, 14, 0, 0, 0, 0, loc), 30},
		{"year", "month", time.Date(2029, 7, 1, 0, 0, 0, 0, loc), 12},
	}
	for _, c := range cases {
		p, from, to, ok := energyWindow(c.rng, now, loc)
		if !ok || p != c.period || !from.Equal(c.from) || !to.Equal(now) {
			t.Errorf("%s: %v %v %v %v", c.rng, p, from, to, ok)
		}
		if n := len(energyBuckets(p, from, to)); n != c.buckets {
			t.Errorf("%s: %d buckets, want %d", c.rng, n, c.buckets)
		}
	}
	if _, _, _, ok := energyWindow("decade", now, loc); ok {
		t.Error("unknown range accepted")
	}
}

func TestEnergyConsumptionSumsPerPeriodAndDevice(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2030, 6, 12, 15, 30, 0, 0, loc)
	today := time.Date(2030, 6, 12, 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1)
	stats := fakeHours{
		"fridge":  {hour(yesterday.Add(10*time.Hour), 0.5), hour(today.Add(2*time.Hour), 0.25)},
		"tv-wh":   {hour(yesterday.Add(20*time.Hour), 500), hour(yesterday.Add(21*time.Hour), 500)},
		"tv-kwh2": {hour(today.Add(3*time.Hour), 0.1)},
		"old":     {{Start: today.AddDate(0, 0, -40), Increase: inc(9)}},
		"nodata":  {{Start: today.Add(time.Hour), Min: inc(1), Max: inc(1), CoveredSeconds: 3600}}, // an hour without an increase (hours before it existed)
	}
	group := devices.DeviceView{Device: devices.Device{ID: "g", Name: "Gruppe", IsGroup: true}, Capabilities: []devices.CapabilityView{meterCap("fridge", "kWh")}}
	noView := meterCap("secret", "kWh")
	noView.Level = policy.LevelNone
	vis := []devices.DeviceView{
		{Device: devices.Device{ID: "d1", Name: "Kühlschrank"}, Capabilities: []devices.CapabilityView{meterCap("fridge", "kWh")}},
		{Device: devices.Device{ID: "d2", Name: "Fernseher"}, Capabilities: []devices.CapabilityView{
			meterCap("tv-wh", "Wh"), meterCap("tv-kwh2", "kWh"), meterCap("power", "W"), noView}},
		{Device: devices.Device{ID: "d3", Name: "Alt"}, Capabilities: []devices.CapabilityView{meterCap("old", "kWh")}},
		{Device: devices.Device{ID: "d4", Name: "Leer"}, Capabilities: []devices.CapabilityView{meterCap("nodata", "kWh")}},
		group,
	}
	v, ok, err := energyConsumption(context.Background(), stats, vis, "week", now, loc)
	if err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if len(v.Total) != 7 || !v.Total[0].Start.Equal(today.AddDate(0, 0, -6)) {
		t.Fatalf("buckets: %+v", v.Total)
	}
	// Yesterday: 0.5 (fridge) + 1.0 (TV in Wh); today: 0.25 + 0.1; the rest 0 (also the group's repeat of the fridge).
	if got := v.Total[5].KWh; !near(got, 1.5) {
		t.Errorf("yesterday %v", got)
	}
	if got := v.Total[6].KWh; !near(got, 0.35) {
		t.Errorf("today %v", got)
	}
	if !near(v.KWh, 1.85) || v.Unit != "kWh" || v.Period != "day" {
		t.Errorf("total %+v", v)
	}
	// Highest first; devices without data in the range are left out; the group repeats its members.
	if len(v.Devices) != 2 || v.Devices[0].DeviceID != "d2" || !near(v.Devices[0].KWh, 1.1) || v.Devices[1].DeviceID != "d1" || !near(v.Devices[1].KWh, 0.75) {
		t.Errorf("devices %+v", v.Devices)
	}
	// Meters: fridge, tv-wh, tv-kwh2, old, nodata (power and the capability below view do not count).
	if v.Meters != 5 {
		t.Errorf("meters %d", v.Meters)
	}
	// "day" is hourly over today only.
	d, _, _ := energyConsumption(context.Background(), stats, vis, "day", now, loc)
	if d.Period != "hour" || len(d.Total) != 16 || !near(d.KWh, 0.35) || !near(d.Total[2].KWh, 0.25) {
		t.Errorf("day %+v", d)
	}
	// Nothing visible: empty arrays, not null.
	e, _, _ := energyConsumption(context.Background(), stats, nil, "day", now, loc)
	if e.Devices == nil || e.Total == nil || e.KWh != 0 || len(e.Total) != 16 {
		t.Errorf("empty %+v", e)
	}
}

func TestEnergyConsumptionEndpoint(t *testing.T) {
	stats := &statsHolder{}
	e := newEnv(t, func(d *Deps) { d.Statistics = stats; d.CalendarLocation = func() *time.Location { return time.UTC } })
	stats.Service = statistics.New(e.db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	b, uid := e.signedIn("anna", false)
	meter := func(ext string) devices.PluginCapability {
		return devices.PluginCapability{ExternalID: ext, Key: "energy", Name: ext, Type: devices.CapSensor, Attributes: map[string]any{"unit": "kWh"}}
	}
	seen, seenCaps := e.simDevice("seen", meter("seen.e"))
	hidden, hiddenCaps := e.simDevice("hidden", meter("hidden.e"))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: seen, Level: policy.LevelView})
	_ = hidden
	today := time.Now().UTC().Truncate(24 * time.Hour)
	for capID, kwh := range map[string]float64{seenCaps["seen.e"]: 2, hiddenCaps["hidden.e"]: 40} {
		if _, err := e.db.Exec(`INSERT INTO statistics_hourly (capability_id, hour, min, max, increase, covered_seconds) VALUES (?,?,0,?,?,3600)`,
			capID, store.FormatTime(today.Add(-24*time.Hour+3*time.Hour)), kwh, kwh); err != nil {
			t.Fatal(err)
		}
	}
	r := b.do("GET", "/api/v1/energy/consumption?range=week", nil)
	if r.status != 200 || r.body["kwh"] != 2.0 || r.body["meters"] != 1.0 {
		t.Fatalf("week: %d %s", r.status, r.raw)
	}
	if devs := listOf(r, "devices"); len(devs) != 1 || devs[0]["device_id"] != seen {
		t.Fatalf("devices: %s", r.raw)
	}
	if r := b.do("GET", "/api/v1/energy/consumption", nil); r.status != 200 || r.body["range"] != "week" {
		t.Errorf("default range: %d %s", r.status, r.raw)
	}
	if r := b.do("GET", "/api/v1/energy/consumption?range=decade", nil); r.status != 400 {
		t.Errorf("bad range: %d %s", r.status, r.raw)
	}
	if r := e.browser().do("GET", "/api/v1/energy/consumption", nil); r.status != 401 {
		t.Errorf("anonymous: %d", r.status)
	}
}
