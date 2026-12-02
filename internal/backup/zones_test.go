package backup

import (
	"context"
	"database/sql"
	"strings"
	"testing"
)

// TestZonesRoundTrip: zones with and without a location and the zone of a
// room survive export and import; an export without zones.yaml (older
// version) imports with rooms without zone; a broken location is refused.
func TestZonesRoundTrip(t *testing.T) {
	f, _ := seededFixture(t)
	const zHome, zWork = "01ZONEHOME00000000000000A", "01ZONEWORK00000000000000B"
	for _, q := range []string{
		`INSERT INTO zones (id, name, icon, address, latitude, longitude, radius_m, created_at) VALUES ('` + zHome + `', 'Wohnung', 'mdi:home', 'Weg 1, Berlin', 52.5, 13.4, 250, 'x')`,
		`INSERT INTO zones (id, name, icon, address, latitude, longitude, radius_m, created_at) VALUES ('` + zWork + `', 'Arbeit', '', '', NULL, NULL, NULL, 'x')`,
		`UPDATE areas SET zone_id = '` + zHome + `' WHERE id = '` + areaKitch + `'`,
	} {
		if _, err := f.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	b := export(t, f)
	if !strings.Contains(string(b["zones.yaml"]), "Wohnung") || !strings.Contains(string(b["areas.yaml"]), "zone_id: "+zHome) {
		t.Fatalf("export: %s / %s", b["zones.yaml"], b["areas.yaml"])
	}
	g, _ := importInto(t, b, ImportOptions{})
	var name, addr string
	var lat, lon float64
	var radius int
	if err := g.db.QueryRow(`SELECT name, address, latitude, longitude, radius_m FROM zones WHERE id = ?`, zHome).Scan(&name, &addr, &lat, &lon, &radius); err != nil {
		t.Fatal(err)
	}
	if name != "Wohnung" || addr != "Weg 1, Berlin" || lat != 52.5 || lon != 13.4 || radius != 250 {
		t.Fatalf("zone after import: %s %s %v %v %d", name, addr, lat, lon, radius)
	}
	var nulls int
	if err := g.db.QueryRow(`SELECT COUNT(*) FROM zones WHERE id = ? AND latitude IS NULL AND radius_m IS NULL`, zWork).Scan(&nulls); err != nil || nulls != 1 {
		t.Fatalf("zone without location: %d %v", nulls, err)
	}
	var zone string
	if err := g.db.QueryRow(`SELECT zone_id FROM areas WHERE id = ?`, areaKitch).Scan(&zone); err != nil || zone != zHome {
		t.Fatalf("zone of the room: %q %v", zone, err)
	}

	old := Bundle{"areas.yaml": []byte("- id: " + areaKitch + "\n  name: Küche\n  position: 0\n  floor_id: null\n")}
	h, _ := importInto(t, old, ImportOptions{})
	var z sql.NullString
	if err := h.db.QueryRow(`SELECT zone_id FROM areas WHERE id = ?`, areaKitch).Scan(&z); err != nil || z.Valid {
		t.Fatalf("old export: %v %v", z, err)
	}

	for name, y := range map[string]string{
		"half location": "- id: Z1\n  name: A\n  latitude: 1\n  longitude: null\n  radius_m: null\n",
		"radius only":   "- id: Z1\n  name: A\n  radius_m: 100\n",
		"out of range":  "- id: Z1\n  name: A\n  latitude: 95\n  longitude: 0\n  radius_m: 100\n",
		"no name":       "- id: Z1\n  name: ' '\n",
	} {
		if _, err := newFixture(t).svc.Import(context.Background(), Bundle{"zones.yaml": []byte(y)}, ImportOptions{}); err == nil {
			t.Errorf("%s imported", name)
		}
	}
	bad := Bundle{"areas.yaml": []byte("- id: A1\n  name: A\n  zone_id: unknown\n")}
	if _, err := newFixture(t).svc.Import(context.Background(), bad, ImportOptions{}); err == nil {
		t.Error("room in unknown zone imported")
	}
}
