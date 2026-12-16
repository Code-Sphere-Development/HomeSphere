package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/history"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
)

func namedMeter(id, key, name string) devices.CapabilityView {
	c := meterCap(id, "kWh")
	c.Key, c.Name = key, name
	return c
}

// A device with "Energie", "Energie heute" and "Energie (Monat)" counts once.
func TestDeviceMetersDoNotCountTwice(t *testing.T) {
	total := namedMeter("total", "energy", "Energie")
	today := namedMeter("today", "energy_today", "Energie heute")
	month := namedMeter("month", "energy_month", "Energie (Monat)")
	pick := func(caps ...devices.CapabilityView) []string {
		var ids []string
		for _, c := range deviceMeters(devices.DeviceView{Capabilities: caps}) {
			ids = append(ids, c.ID)
		}
		return ids
	}
	if got := pick(total, today, month); len(got) != 1 || got[0] != "total" {
		t.Errorf("with a total: %v", got)
	}
	if got := pick(month, today); len(got) != 1 || got[0] != "today" {
		t.Errorf("only periodic: %v", got)
	}
	if got := pick(month); len(got) != 1 || got[0] != "month" {
		t.Errorf("only month: %v", got)
	}
	if got := pick(); len(got) != 0 {
		t.Errorf("none: %v", got)
	}
	noView := namedMeter("secret", "energy", "Energie")
	noView.Level = policy.LevelNone
	if got := pick(noView, today); len(got) != 1 || got[0] != "today" {
		t.Errorf("below view level is left out: %v", got)
	}
}

func TestEnergyCompareAndTop(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	now := time.Date(2030, 6, 12, 15, 30, 0, 0, loc)
	today := time.Date(2030, 6, 12, 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1)
	stats := fakeHours{
		"a": {hour(yesterday.Add(2*time.Hour), 1), hour(yesterday.Add(20*time.Hour), 5), hour(today.Add(2*time.Hour), 2), hour(today.Add(3*time.Hour), 1)},
		"b": {hour(yesterday.Add(3*time.Hour), 1), hour(today.Add(3*time.Hour), 4)},
		"c": {hour(today.Add(3*time.Hour), 3)},
		"d": {hour(today.Add(3*time.Hour), 2)},
	}
	vis := []devices.DeviceView{}
	for _, id := range []string{"a", "b", "c", "d"} {
		vis = append(vis, devices.DeviceView{Device: devices.Device{ID: id, Name: "Gerät " + id}, Capabilities: []devices.CapabilityView{meterCap(id, "kWh")}})
	}
	v, _, err := energyConsumption(context.Background(), stats, vis, "day", now, loc)
	if err != nil {
		t.Fatal(err)
	}
	// Today up to the finished hours: 2 + 1 + 4 + 3 + 2 = 12; yesterday up to the same hour: 1 + 1 = 2 (the 20:00 hour is later).
	if v.Compare == nil || !near(v.Compare.KWh, 12) || !near(v.Compare.PrevKWh, 2) || !v.Compare.HasPrev {
		t.Fatalf("compare %+v", v.Compare)
	}
	if len(v.PrevTotal) != len(v.Total) || !near(v.PrevTotal[2].KWh, 1) || !near(v.PrevTotal[3].KWh, 1) || !near(v.PrevTotal[15].KWh, 0) {
		t.Errorf("prev %+v", v.PrevTotal)
	}
	// Hour 3: b 4, c 3, d 2, a 1: the three biggest.
	top := v.Total[3].Top
	if len(top) != 3 || top[0].DeviceID != "b" || top[1].DeviceID != "c" || top[2].DeviceID != "d" {
		t.Errorf("top %+v", top)
	}
	if len(v.Total[0].Top) != 0 {
		t.Errorf("empty hour has no top: %+v", v.Total[0].Top)
	}
	// No data a day earlier: nothing to compare with.
	none, _, _ := energyConsumption(context.Background(), fakeHours{"a": {hour(today.Add(2*time.Hour), 2)}}, vis[:1], "day", now, loc)
	if none.Compare == nil || none.Compare.HasPrev || !near(none.Compare.KWh, 2) {
		t.Errorf("no previous: %+v", none.Compare)
	}
	// Month to date has no predecessor and counts from the 1st.
	m, ok, _ := energyConsumption(context.Background(), stats, vis, "mtd", now, loc)
	if !ok || m.Compare != nil || len(m.PrevTotal) != 0 || len(m.Total) != 12 {
		t.Errorf("mtd %+v", m)
	}
}

func TestEnergyPriceSetting(t *testing.T) {
	for _, tc := range []struct {
		v  float64
		ok bool
	}{{0, true}, {33.5, true}, {10000, true}, {-1, false}, {10001, false}} {
		if err := validEnergyPrice(tc.v); (err == nil) != tc.ok {
			t.Errorf("%v: %v", tc.v, err)
		}
	}
	if validEnergyPrice("33") == nil {
		t.Error("a string is no price")
	}
	s := settings.New(nil)
	RegisterSettings(s)
	if err := s.Check(SettingEnergyPrice, json.RawMessage(`33.5`)); err != nil {
		t.Error(err)
	}
	if err := s.Check(SettingEnergyPrice, json.RawMessage(`-3`)); err == nil {
		t.Error("negative price accepted")
	}
	if err := s.Check(SettingEnergyPrice, json.RawMessage(`null`)); err == nil {
		t.Error("null accepted")
	}
}

type fakeHistory map[string][]history.Point

func (f fakeHistory) Query(_ context.Context, id string, from, to time.Time, _ int) (history.Result, error) {
	var out []history.Point
	for _, p := range f[id] {
		if !p.TS.Before(from) && !p.TS.After(to) {
			out = append(out, p)
		}
	}
	return history.Result{Points: out}, nil
}

func TestPowerTrendSumsSteps(t *testing.T) {
	now := time.Date(2030, 6, 12, 15, 32, 0, 0, time.UTC)
	pt := func(ago time.Duration, v string, avail string) history.Point {
		return history.Point{TS: now.Add(-ago), Availability: avail, Reported: json.RawMessage(`{"value":` + v + `}`)}
	}
	h := fakeHistory{
		"p1": {pt(5*time.Hour, "100", "available"), pt(20*time.Minute, "300", "available")},
		"p2": {pt(50*time.Minute, "1", "available"), pt(10*time.Minute, "0", "unavailable")},
	}
	vis := []devices.DeviceView{
		{Device: devices.Device{ID: "d1"}, Capabilities: []devices.CapabilityView{meterCap("p1", "W")}},
		{Device: devices.Device{ID: "d2"}, Capabilities: []devices.CapabilityView{meterCap("p2", "kW"), meterCap("e", "kWh")}},
	}
	v, err := powerTrend(context.Background(), h, vis, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Points) != 12 {
		t.Fatalf("%d points", len(v.Points))
	}
	last := v.Points[len(v.Points)-1]
	// Now: p1 300 W, p2 unavailable (counts nothing).
	if !near(last.Watts, 300) || !last.TS.Equal(now) {
		t.Errorf("last %+v", last)
	}
	// While p2 reported 1 kW and p1 had risen to 300 W.
	if !near(v.Peak, 1300) {
		t.Errorf("peak %v", v.Peak)
	}
}
