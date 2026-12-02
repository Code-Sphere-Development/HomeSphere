package solar

import (
	"math"
	"testing"
	"time"
)

const (
	berlinLat, berlinLon = 52.52, 13.405
	tromsoLat, tromsoLon = 69.6492, 18.9553
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("no tzdata for %s: %v", name, err)
	}
	return loc
}

func within(t *testing.T, what string, got time.Time, wantLocal string, tol time.Duration) {
	t.Helper()
	want, err := time.ParseInLocation("2006-01-02 15:04", wantLocal, got.Location())
	if err != nil {
		t.Fatal(err)
	}
	if d := got.Sub(want); d < -tol || d > tol {
		t.Errorf("%s = %s, want %s (+-%s)", what, got.Format("2006-01-02 15:04:05"), wantLocal, tol)
	}
}

// Reference values: published sunrise and sunset tables for Berlin
// (timeanddate.com, NOAA/Meeus agrees), local time.
func TestSunTimesBerlinReference(t *testing.T) {
	loc := zone(t, "Europe/Berlin")
	for _, c := range []struct {
		date, rise, set, noon string
		tol                   time.Duration
	}{
		{"2026-06-21", "2026-06-21 04:43", "2026-06-21 21:33", "2026-06-21 13:08", time.Minute},
		// The published winter values are rounded to the minute and shift
		// by a minute from year to year: two minutes of slack.
		{"2026-12-21", "2026-12-21 08:16", "2026-12-21 15:54", "2026-12-21 12:05", 2 * time.Minute},
	} {
		day, _ := time.ParseInLocation("2006-01-02", c.date, loc)
		rise, set, ok := SunTimes(day.Add(5*time.Hour), berlinLat, berlinLon, loc)
		if !ok {
			t.Fatalf("%s: no sunrise", c.date)
		}
		within(t, c.date+" sunrise", rise, c.rise, c.tol)
		within(t, c.date+" sunset", set, c.set, c.tol)
		within(t, c.date+" noon", Noon(day, berlinLat, berlinLon, loc), c.noon, c.tol)
	}
}

func TestTwilightOrderBerlinAutumn(t *testing.T) {
	loc := zone(t, "Europe/Berlin")
	day := time.Date(2026, 10, 15, 12, 0, 0, 0, loc)
	var prev time.Time
	for _, z := range []float64{ZenithAstronomical, ZenithNautical, ZenithCivil, ZenithSunrise} {
		r, ok := Rise(day, berlinLat, berlinLon, loc, z)
		if !ok {
			t.Fatalf("zenith %v: no dawn", z)
		}
		if !prev.IsZero() && !r.After(prev) {
			t.Errorf("dawn at zenith %v (%s) is not after %s", z, r, prev)
		}
		prev = r
	}
	noon := Noon(day, berlinLat, berlinLon, loc)
	if !prev.Before(noon) {
		t.Errorf("sunrise %s after noon %s", prev, noon)
	}
	// Civil dawn is about 40 minutes before sunrise in autumn at 52 degrees.
	rise, _ := Rise(day, berlinLat, berlinLon, loc, ZenithSunrise)
	civil, _ := Rise(day, berlinLat, berlinLon, loc, ZenithCivil)
	if d := rise.Sub(civil); d < 30*time.Minute || d > 50*time.Minute {
		t.Errorf("civil dawn %s before sunrise, want 30-50 minutes", d)
	}
}

func TestPolarNightAndDayTromso(t *testing.T) {
	loc := zone(t, "Europe/Oslo")
	night := time.Date(2026, 12, 21, 12, 0, 0, 0, loc)
	if _, ok := Rise(night, tromsoLat, tromsoLon, loc, ZenithSunrise); ok {
		t.Error("polar night: sunrise reported")
	}
	if _, ok := Set(night, tromsoLat, tromsoLon, loc, ZenithSunrise); ok {
		t.Error("polar night: sunset reported")
	}
	if _, _, ok := SunTimes(night, tromsoLat, tromsoLon, loc); ok {
		t.Error("polar night: SunTimes ok")
	}
	if el, _ := Position(Noon(night, tromsoLat, tromsoLon, loc), tromsoLat, tromsoLon); el >= HorizonElevation {
		t.Errorf("polar night noon elevation %.2f is above the horizon", el)
	}
	day := time.Date(2026, 6, 21, 12, 0, 0, 0, loc)
	if _, _, ok := SunTimes(day, tromsoLat, tromsoLon, loc); ok {
		t.Error("polar day: SunTimes ok")
	}
	if el, _ := Position(day.Add(0), tromsoLat, tromsoLon); el < HorizonElevation {
		t.Errorf("polar day noon elevation %.2f is below the horizon", el)
	}
	if mid := time.Date(2026, 6, 21, 0, 30, 0, 0, loc); true {
		if el, _ := Position(mid, tromsoLat, tromsoLon); el < HorizonElevation {
			t.Errorf("midnight sun elevation %.2f", el)
		}
	}
}

func TestPositionKnownValues(t *testing.T) {
	loc := zone(t, "Europe/Berlin")
	// Summer solstice noon: elevation 90 - lat + 23.44.
	noon := Noon(time.Date(2026, 6, 21, 12, 0, 0, 0, loc), berlinLat, berlinLon, loc)
	el, az := Position(noon, berlinLat, berlinLon)
	if math.Abs(el-(90-berlinLat+23.44)) > 0.3 {
		t.Errorf("solstice noon elevation %.2f", el)
	}
	if math.Abs(az-180) > 1 {
		t.Errorf("noon azimuth %.2f, want about 180", az)
	}
	// Winter solstice noon: 90 - lat - 23.44.
	noon = Noon(time.Date(2026, 12, 21, 12, 0, 0, 0, loc), berlinLat, berlinLon, loc)
	if el, _ := Position(noon, berlinLat, berlinLon); math.Abs(el-(90-berlinLat-23.44)) > 0.3 {
		t.Errorf("winter noon elevation %.2f", el)
	}
	// The sun is in the east in the morning and in the west in the evening.
	rise, set, _ := SunTimes(time.Date(2026, 3, 20, 12, 0, 0, 0, loc), berlinLat, berlinLon, loc)
	if _, az := Position(rise.Add(time.Minute), berlinLat, berlinLon); az < 80 || az > 100 {
		t.Errorf("equinox sunrise azimuth %.1f, want about 90", az)
	}
	if _, az := Position(set.Add(-time.Minute), berlinLat, berlinLon); az < 260 || az > 280 {
		t.Errorf("equinox sunset azimuth %.1f, want about 270", az)
	}
	// Elevation at the sunrise instant is the horizon elevation.
	if el, _ := Position(rise, berlinLat, berlinLon); math.Abs(el-HorizonElevation) > 0.1 {
		t.Errorf("elevation at sunrise %.3f, want %.3f", el, HorizonElevation)
	}
	// Equator, equinox noon at the prime meridian: straight overhead.
	if el, _ := Position(time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC), 0, 0); el < 88 {
		t.Errorf("equatorial equinox noon elevation %.2f", el)
	}
}

func TestZoneIndependence(t *testing.T) {
	// The same instant, asked in far away zones, for the local day.
	loc := zone(t, "Pacific/Auckland")
	day := time.Date(2026, 6, 21, 12, 0, 0, 0, loc)
	rise, set, ok := SunTimes(day, -36.85, 174.76, loc)
	if !ok || rise.Day() != 21 || set.Day() != 21 || !rise.Before(set) {
		t.Fatalf("Auckland: %v %v %v", rise, set, ok)
	}
}
