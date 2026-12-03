package mobile

import (
	"math"
	"testing"
)

func TestHaversine(t *testing.T) {
	for _, c := range []struct {
		name                   string
		lat1, lon1, lat2, lon2 float64
		want, tol              float64
	}{
		{"same point", 52.5, 13.4, 52.5, 13.4, 0, 0.001},
		{"Berlin to Paris", 52.5200, 13.4050, 48.8566, 2.3522, 877_460, 2_000},
		{"one degree of latitude", 0, 0, 1, 0, 111_195, 100},
		{"across the antimeridian", 0, 179.5, 0, -179.5, 111_195, 100},
		{"pole to pole", 90, 0, -90, 0, math.Pi * 6_371_008.8, 1},
	} {
		got := Haversine(c.lat1, c.lon1, c.lat2, c.lon2)
		if math.Abs(got-c.want) > c.tol {
			t.Errorf("%s: %.1f m, want %.1f ± %.1f", c.name, got, c.want, c.tol)
		}
	}
}

// metresNorth is the latitude m metres north of lat 52.5 (111195 m a degree).
func metresNorth(m float64) float64 { return 52.5 + m/111_195 }

func TestResolveZone(t *testing.T) {
	home := Zone{ID: HomeZoneID, Name: "Zuhause", Latitude: 52.5, Longitude: 13.4, RadiusM: 100, Home: true}
	work := Zone{ID: "work", Name: "Arbeit", Latitude: 52.6, Longitude: 13.4, RadiusM: 200}
	garden := Zone{ID: "garden", Name: "Garten", Latitude: 52.5, Longitude: 13.4, RadiusM: 300}
	room := Zone{ID: "room", Name: "Zimmer", Latitude: 52.5, Longitude: 13.4, RadiusM: 20}
	twin := Zone{ID: "aaa", Name: "Zwilling", Latitude: 52.5, Longitude: 13.4, RadiusM: 100}

	for _, c := range []struct {
		name    string
		current string
		lat     float64
		acc     float64
		zones   []Zone
		want    string
	}{
		{"inside home", "", 52.5, 10, []Zone{home}, HomeZoneID},
		{"on the edge counts as inside", AwayZoneID, metresNorth(99), 10, []Zone{home}, HomeZoneID},
		{"outside every zone", "", metresNorth(500), 10, []Zone{home, work}, AwayZoneID},
		{"no zones at all", "", 52.5, 10, nil, AwayZoneID},
		{"entering needs the radius, hysteresis does not help", AwayZoneID, metresNorth(130), 50, []Zone{home}, AwayZoneID},
		{"leaving: inside radius+accuracy stays", HomeZoneID, metresNorth(130), 50, []Zone{home}, HomeZoneID},
		{"leaving: beyond radius+accuracy leaves", HomeZoneID, metresNorth(160), 50, []Zone{home}, AwayZoneID},
		{"hysteresis is capped at 100 m", HomeZoneID, metresNorth(250), 400, []Zone{home}, AwayZoneID},
		{"hysteresis capped: 190 m with accuracy 400 stays", HomeZoneID, metresNorth(190), 400, []Zone{home}, HomeZoneID},
		{"accuracy over 500 m changes nothing (inside)", AwayZoneID, 52.5, 501, []Zone{home}, AwayZoneID},
		{"accuracy over 500 m changes nothing (outside)", HomeZoneID, metresNorth(5000), 501, []Zone{home}, HomeZoneID},
		{"accuracy over 500 m keeps an unknown zone unknown", "", 52.5, 900, []Zone{home}, ""},
		{"accuracy of exactly 500 m counts", "", 52.5, 500, []Zone{home}, HomeZoneID},
		{"smallest overlapping zone wins", "", 52.5, 5, []Zone{garden, home, room}, "room"},
		{"larger one when outside the small one", "", metresNorth(50), 5, []Zone{garden, home, room}, HomeZoneID},
		{"garden outside home", "", metresNorth(250), 5, []Zone{garden, home, room}, "garden"},
		{"same radius: home first", "", 52.5, 5, []Zone{twin, home}, HomeZoneID},
		{"the other zone entered while at home", HomeZoneID, 52.6, 5, []Zone{home, work}, "work"},
		{"a smaller zone beats the one still held by hysteresis", HomeZoneID, metresNorth(110), 50, []Zone{home, {ID: "tiny", Latitude: metresNorth(110), Longitude: 13.4, RadiusM: 15}}, "tiny"},
		{"negative accuracy is treated as exact", "", 52.5, -1, []Zone{home}, HomeZoneID},
	} {
		got := ResolveZone(c.current, c.lat, 13.4, c.acc, c.zones)
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
