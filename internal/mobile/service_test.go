package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"smarthome/internal/automations"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/identity"
	"smarthome/internal/policy"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

type fixture struct {
	db    *store.DB
	ident *identity.Service
	pst   *policy.Store
	eng   *policy.Engine
	reg   *devices.Registry
	st    *settings.Service
	bus   *events.Bus
	svc   *Service
	now   time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	bus := events.New()
	ident := identity.NewService(db, bus)
	pst := policy.NewStore(db, bus)
	eng := policy.NewEngine(pst, policy.NewIdentityLookup(ident), nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { eng.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	reg := devices.NewRegistry(db, bus, eng, pst)
	st := settings.New(db)
	devices.RegisterSettings(st)
	automations.RegisterSettings(st)
	RegisterSettings(st)
	f := &fixture{db: db, ident: ident, pst: pst, eng: eng, reg: reg, st: st, bus: bus,
		now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	f.svc = New(db, reg, pst, st)
	f.svc.now = func() time.Time { return f.now }
	return f
}

func (f *fixture) user(t *testing.T, name string) string {
	t.Helper()
	u, err := f.ident.CreateUser(context.Background(), identity.NewUser{Username: name, DisplayName: name, Kind: identity.KindPerson})
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

// setHome makes a Bereich around the point the primary one (radius 100 m):
// the home of the phones.
func (f *fixture) setHome(t *testing.T, lat, lon float64) devices.Zone {
	t.Helper()
	r := 100
	z, err := f.reg.CreateZone(context.Background(), devices.ZoneInput{Name: "Wohnung", Latitude: &lat, Longitude: &lon, RadiusM: &r, IsPrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	return z
}

const appID = "0b3a6f0e-1d2c-4b5a-9c7d-8e9f0a1b2c3d"

func reg1(name, app string) RegisterInput {
	return RegisterInput{Name: name, Model: "iPhone17,1", OSVersion: "26.1", AppVersion: "0.1.0", AppID: app}
}

func (f *fixture) register(t *testing.T, userID string) Registered {
	t.Helper()
	r, err := f.svc.Register(context.Background(), userID, reg1("Collins iPhone", appID))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func fp(v float64) *float64 { return &v }

func loc(lat, lon, acc float64, at time.Time) *Location {
	return &Location{Latitude: fp(lat), Longitude: fp(lon), AccuracyM: fp(acc), Timestamp: &at}
}

// state returns the reported JSON and availability of a capability key.
func (f *fixture) state(t *testing.T, deviceID, key string) (map[string]any, devices.CapState) {
	t.Helper()
	capID, err := f.reg.CapabilityBySource(context.Background(), devices.MobileAppPluginID, extID(deviceID, key))
	if err != nil {
		t.Fatalf("capability %s: %v", key, err)
	}
	st, err := f.reg.State(context.Background(), capID)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if len(st.Reported) > 0 {
		if err := json.Unmarshal(st.Reported, &m); err != nil {
			t.Fatal(err)
		}
	}
	return m, st
}

func TestRegisterCreatesDeviceWithCapabilities(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := f.user(t, "collin")
	r := f.register(t, uid)
	if !strings.HasPrefix(r.Token, TokenPrefix) || len(r.Token) != tokenLen || r.Rotated {
		t.Fatalf("token %q rotated=%v", r.Token, r.Rotated)
	}
	presence, err := f.reg.CapabilityBySource(ctx, devices.MobileAppPluginID, extID(r.Device.ID, KeyPresence))
	if err != nil {
		t.Fatal(err)
	}
	pc, _ := f.reg.GetCapability(ctx, presence)
	dev, err := f.reg.GetDevice(ctx, pc.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	if dev.Name != "Collins iPhone" || dev.Category != "phone" || dev.Manufacturer != "Apple" || dev.Model != "iPhone17,1" {
		t.Fatalf("device %+v", dev.Device)
	}
	types := map[string]devices.CapType{}
	hints := map[string]devices.DisplayType{}
	for _, c := range dev.Capabilities {
		types[c.Key] = c.Type
		hints[c.Key] = devices.EffectiveDisplayType(c, dev.Category)
		if c.Disabled {
			t.Errorf("capability %s is disabled", c.Key)
		}
	}
	want := map[string]devices.CapType{
		KeyPresence: devices.CapBinarySensor, KeyZone: devices.CapSensor, KeyLocation: devices.CapSensor,
		KeyBattery: devices.CapSensor, KeyBatteryState: devices.CapSensor, KeyLastReport: devices.CapSensor,
		KeyConnectivity: devices.CapBinarySensor,
	}
	if len(types) != len(want) {
		t.Fatalf("capabilities %v", types)
	}
	for k, ty := range want {
		if types[k] != ty {
			t.Errorf("%s is %q, want %q", k, types[k], ty)
		}
	}
	for k, h := range map[string]devices.DisplayType{KeyPresence: "presence", KeyBattery: "battery", KeyLastReport: "timestamp", KeyConnectivity: "connectivity"} {
		if hints[k] != h {
			t.Errorf("%s shown as %q, want %q", k, hints[k], h)
		}
	}
	// The location stays out of the history; the zone is labelled.
	for _, c := range dev.Capabilities {
		var a map[string]any
		_ = json.Unmarshal(c.Attributes, &a)
		switch c.Key {
		case KeyLocation:
			if a["history"] != false {
				t.Errorf("location attributes %v", a)
			}
		case KeyZone:
			labels := a["value_labels"].(map[string]any)
			if labels[HomeZoneID] != "Zuhause" || labels[AwayZoneID] != "Unterwegs" {
				t.Errorf("zone labels %v", labels)
			}
		}
	}
	// The owner sees the device, another user does not.
	other := f.user(t, "other")
	if lv, _ := f.reg.CapabilityLevel(ctx, policy.Actor{Kind: policy.ActorUser, UserID: uid, Subject: policy.Subject{UserID: uid}}, presence); lv != policy.LevelView {
		t.Errorf("owner level %v", lv)
	}
	if lv, _ := f.reg.CapabilityLevel(ctx, policy.Actor{Kind: policy.ActorUser, UserID: other, Subject: policy.Subject{UserID: other}}, presence); lv != policy.LevelNone {
		t.Errorf("other user level %v", lv)
	}
	// The core knows the device by its token, and only by the token's hash.
	d, err := f.svc.Authenticate(ctx, r.Token)
	if err != nil || d.ID != r.Device.ID || d.UserID != uid {
		t.Fatalf("authenticate: %+v %v", d, err)
	}
	rows, err := f.db.QueryContext(ctx, `SELECT token_hash FROM mobile_devices`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var h string
		_ = rows.Scan(&h)
		if h == r.Token || strings.Contains(h, r.Token) || h != hashToken(r.Token) {
			t.Errorf("stored token column %q", h)
		}
	}
}

func TestTokensAreRandomAndLong(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		tok, err := newToken()
		if err != nil {
			t.Fatal(err)
		}
		if len(tok) != tokenLen || seen[tok] {
			t.Fatalf("token %q", tok)
		}
		seen[tok] = true
	}
	// 43 base64url characters carry 32 random bytes (256 bit).
	if tokenLen-len(TokenPrefix) != 43 {
		t.Fatal("token length")
	}
}

func TestReregisterRotatesToken(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := f.user(t, "collin")
	first := f.register(t, uid)
	in := reg1("Neuer Name", strings.ToUpper(appID)) // case does not matter
	in.AppVersion = "0.2.0"
	second, err := f.svc.Register(ctx, uid, in)
	if err != nil {
		t.Fatal(err)
	}
	if second.Device.ID != first.Device.ID || !second.Rotated || second.Token == first.Token {
		t.Fatalf("second registration: %+v", second)
	}
	if _, err := f.svc.Authenticate(ctx, first.Token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("old token still works: %v", err)
	}
	if _, err := f.svc.Authenticate(ctx, second.Token); err != nil {
		t.Fatalf("new token: %v", err)
	}
	d, _ := f.svc.Get(ctx, first.Device.ID)
	if d.Name != "Neuer Name" || d.AppVersion != "0.2.0" {
		t.Fatalf("data follows the app: %+v", d)
	}
	if list, _ := f.svc.ListForUser(ctx, uid); len(list) != 1 {
		t.Fatalf("devices: %d", len(list))
	}
	// The same app_id of another user is another device.
	other := f.user(t, "other")
	third, err := f.svc.Register(ctx, other, reg1("Anderes", appID))
	if err != nil || third.Device.ID == first.Device.ID || third.Rotated {
		t.Fatalf("other user: %+v %v", third, err)
	}
	if _, err := f.svc.Authenticate(ctx, second.Token); err != nil {
		t.Fatalf("first user's token must stay valid: %v", err)
	}
}

func TestRegisterValidation(t *testing.T) {
	f := newFixture(t)
	uid := f.user(t, "collin")
	for name, in := range map[string]RegisterInput{
		"no name":         reg1("  ", appID),
		"name too long":   reg1(strings.Repeat("ä", 65), appID),
		"control chars":   reg1("a\u0000b", appID),
		"bidi override":   reg1("a‮b", appID),
		"no app id":       reg1("x", ""),
		"app id not uuid": reg1("x", "not-a-uuid"),
		"app id with sql": reg1("x", appID+"'; DROP"),
		"model too long":  {Name: "x", AppID: appID, Model: strings.Repeat("m", 65)},
		"os too long":     {Name: "x", AppID: appID, OSVersion: strings.Repeat("1", 33)},
		"app too long":    {Name: "x", AppID: appID, AppVersion: strings.Repeat("1", 33)},
	} {
		if _, err := f.svc.Register(context.Background(), uid, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// 64 characters (not bytes) are fine.
	if _, err := f.svc.Register(context.Background(), uid, reg1(strings.Repeat("ä", 64), appID)); err != nil {
		t.Errorf("64 characters: %v", err)
	}
}

func TestRegisterLimit(t *testing.T) {
	f := newFixture(t)
	uid := f.user(t, "collin")
	for i := range MaxDevicesPerUser {
		id := fmt.Sprintf("0b3a6f0e-1d2c-4b5a-9c7d-8e9f0a1b%04x", i)
		if _, err := f.svc.Register(context.Background(), uid, reg1("d", id)); err != nil {
			t.Fatalf("device %d: %v", i, err)
		}
	}
	if _, err := f.svc.Register(context.Background(), uid, reg1("d", appID)); !errors.Is(err, ErrLimit) {
		t.Fatalf("over the limit: %v", err)
	}
}

func TestAuthenticateRejectsGarbage(t *testing.T) {
	f := newFixture(t)
	for _, tok := range []string{"", "x", TokenPrefix, "sh_" + strings.Repeat("a", 43), TokenPrefix + strings.Repeat("a", 43), TokenPrefix + strings.Repeat("a", 44)} {
		if _, err := f.svc.Authenticate(context.Background(), tok); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%q: %v", tok, err)
		}
	}
}

func TestReportZoneAndPresence(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	home := f.setHome(t, 52.5, 13.4)
	uid := f.user(t, "collin")
	r := f.register(t, uid)
	id := r.Device.ID

	// At home: zone "home", presence on, location as reported.
	f.now = f.now.Add(time.Minute)
	res, err := f.svc.Report(ctx, id, ReportInput{Location: loc(52.5, 13.4, 35, f.now.Add(-10*time.Second))})
	if err != nil {
		t.Fatal(err)
	}
	if res.ReportIntervalS != 900 || len(res.Zones) != 1 || !res.Zones[0].Home || res.Zones[0].RadiusM != 100 || res.Zones[0].ID != home.ID || !res.Zones[0].Primary {
		t.Fatalf("result %+v", res)
	}
	if m, _ := f.state(t, id, KeyZone); m["value"] != HomeZoneID {
		t.Fatalf("zone %v", m)
	}
	if m, _ := f.state(t, id, KeyPresence); m["on"] != true {
		t.Fatalf("presence %v", m)
	}
	m, _ := f.state(t, id, KeyLocation)
	if m["latitude"] != 52.5 || m["longitude"] != 13.4 || m["accuracy_m"] != float64(35) || m["timestamp"] == nil {
		t.Fatalf("location %v", m)
	}

	// A poor fix far away changes nothing.
	f.now = f.now.Add(time.Minute)
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(53.5, 13.4, 800, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyZone); m["value"] != HomeZoneID {
		t.Fatalf("zone after a poor fix: %v", m)
	}
	if m, _ := f.state(t, id, KeyLocation); m["latitude"] != 53.5 {
		t.Fatalf("the location itself is shown: %v", m)
	}

	// Left: away, presence off.
	f.now = f.now.Add(time.Minute)
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(53.5, 13.4, 20, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyZone); m["value"] != AwayZoneID {
		t.Fatalf("zone %v", m)
	}
	if m, _ := f.state(t, id, KeyPresence); m["on"] != false {
		t.Fatalf("presence %v", m)
	}

	// A position older than the last one used is ignored.
	f.now = f.now.Add(time.Minute)
	stale := loc(52.5, 13.4, 10, f.now.Add(-time.Hour))
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: stale, Battery: &Battery{Level: fp(50), State: "full"}}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyZone); m["value"] != AwayZoneID {
		t.Fatalf("stale position moved the zone: %v", m)
	}
	if m, _ := f.state(t, id, KeyBattery); m["value"] != float64(50) {
		t.Fatalf("the rest of a report with a stale position still counts: %v", m)
	}
	// Back home (newer).
	f.now = f.now.Add(time.Minute)
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(52.5, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyPresence); m["on"] != true {
		t.Fatalf("presence %v", m)
	}
	d, _ := f.svc.Get(ctx, id)
	if d.ZoneID != home.ID || d.LocationAt == nil || !d.LocationAt.Equal(f.now) {
		t.Fatalf("stored %+v", d)
	}
}

func TestReportUsesZonesOfTheBereiche(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	home := f.setHome(t, 52.5, 13.4)
	r250 := 250
	if err := f.reg.UpdateZone(ctx, home.ID, devices.ZonePatch{RadiusM: &r250}); err != nil {
		t.Fatal(err)
	}
	office, err := f.reg.CreateZone(ctx, devices.ZoneInput{Name: "Büro", Latitude: fp(52.6), Longitude: fp(13.4), RadiusM: new(int)})
	if err == nil {
		_ = office
		t.Fatal("radius 0 must be refused")
	}
	r200 := 200
	office, err = f.reg.CreateZone(ctx, devices.ZoneInput{Name: "Büro", Latitude: fp(52.6), Longitude: fp(13.4), RadiusM: &r200})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.CreateZone(ctx, devices.ZoneInput{Name: "Ohne Ort"}); err != nil {
		t.Fatal(err)
	}
	uid := f.user(t, "collin")
	r := f.register(t, uid)
	zones, err := f.svc.Zones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(zones) != 2 || zones[0].ID != home.ID || !zones[0].Primary || !zones[0].Home || zones[0].RadiusM != 250 || zones[1].ID != office.ID || zones[1].Home || zones[1].RadiusM != 200 {
		t.Fatalf("zones %+v", zones)
	}
	if _, err := f.svc.Report(ctx, r.Device.ID, ReportInput{Location: loc(52.6, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, r.Device.ID, KeyZone); m["value"] != office.ID {
		t.Fatalf("zone %v", m)
	}
	if m, _ := f.state(t, r.Device.ID, KeyPresence); m["on"] != false {
		t.Fatalf("at the office is not at home: %v", m)
	}
	// The zone capability is labelled with the Bereich's name.
	capID, _ := f.reg.CapabilityBySource(ctx, devices.MobileAppPluginID, extID(r.Device.ID, KeyZone))
	c, _ := f.reg.GetCapability(ctx, capID)
	var a map[string]any
	_ = json.Unmarshal(c.Attributes, &a)
	if a["value_labels"].(map[string]any)[office.ID] != "Büro" {
		t.Fatalf("labels %v", a)
	}
}

func TestReportWithoutHome(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := f.register(t, f.user(t, "collin"))
	res, err := f.svc.Report(ctx, r.Device.ID, ReportInput{Location: loc(52.5, 13.4, 10, f.now)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Zones == nil || len(res.Zones) != 0 {
		t.Fatalf("zones %+v", res.Zones)
	}
	if m, _ := f.state(t, r.Device.ID, KeyZone); m["value"] != AwayZoneID {
		t.Fatalf("zone %v", m)
	}
	if _, st := f.state(t, r.Device.ID, KeyPresence); st.Availability != devices.AvailUnavailable {
		t.Fatalf("presence without a home must say so: %+v", st)
	}
}

func TestReportBatteryAndLastReport(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := f.register(t, f.user(t, "collin"))
	id := r.Device.ID
	f.now = f.now.Add(time.Minute)
	if _, err := f.svc.Report(ctx, id, ReportInput{Battery: &Battery{Level: fp(82.4), State: "charging"}, AppVersion: "0.3.0", OSVersion: "26.2"}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyBattery); m["value"] != float64(82) {
		t.Fatalf("battery %v", m)
	}
	if m, _ := f.state(t, id, KeyBatteryState); m["value"] != "charging" {
		t.Fatalf("battery state %v", m)
	}
	if m, _ := f.state(t, id, KeyLastReport); m["value"] != f.now.Format(time.RFC3339) {
		t.Fatalf("last report %v", m)
	}
	if m, _ := f.state(t, id, KeyConnectivity); m["on"] != true {
		t.Fatalf("connectivity %v", m)
	}
	d, _ := f.svc.Get(ctx, id)
	if d.AppVersion != "0.3.0" || d.OSVersion != "26.2" || d.ReportedAt == nil || !d.ReportedAt.Equal(f.now) {
		t.Fatalf("stored %+v", d)
	}
	// An empty report is a heartbeat.
	f.now = f.now.Add(time.Minute)
	if _, err := f.svc.Report(ctx, id, ReportInput{}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyLastReport); m["value"] != f.now.Format(time.RFC3339) {
		t.Fatalf("last report %v", m)
	}
	// Only the state, only the level.
	if _, err := f.svc.Report(ctx, id, ReportInput{Battery: &Battery{State: "full"}}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyBattery); m["value"] != float64(82) {
		t.Fatalf("level kept: %v", m)
	}
	if m, _ := f.state(t, id, KeyBatteryState); m["value"] != "full" {
		t.Fatalf("battery state %v", m)
	}
}

func TestReportValidation(t *testing.T) {
	f := newFixture(t)
	r := f.register(t, f.user(t, "collin"))
	now := f.now
	for name, in := range map[string]ReportInput{
		"latitude 91":       {Location: loc(91, 0, 1, now)},
		"latitude -91":      {Location: loc(-91, 0, 1, now)},
		"longitude 181":     {Location: loc(0, 181, 1, now)},
		"negative accuracy": {Location: loc(0, 0, -1, now)},
		"no timestamp":      {Location: &Location{Latitude: fp(1), Longitude: fp(1)}},
		"no latitude":       {Location: &Location{Longitude: fp(1), Timestamp: &now}},
		"future":            {Location: loc(0, 0, 1, now.Add(6*time.Minute))},
		"level 101":         {Battery: &Battery{Level: fp(101)}},
		"level -1":          {Battery: &Battery{Level: fp(-1)}},
		"state unknown":     {Battery: &Battery{State: "exploding"}},
		"empty battery":     {Battery: &Battery{}},
		"version control":   {AppVersion: "1\u0000"},
		"version long":      {OSVersion: strings.Repeat("9", 33)},
	} {
		if _, err := f.svc.Report(context.Background(), r.Device.ID, in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Four minutes ahead is clock skew, not an error.
	if _, err := f.svc.Report(context.Background(), r.Device.ID, ReportInput{Location: loc(0, 0, 1, now.Add(4*time.Minute))}); err != nil {
		t.Errorf("4 minutes ahead: %v", err)
	}
	if _, err := f.svc.Report(context.Background(), "nope", ReportInput{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown device: %v", err)
	}
}

func TestConnectivityTimeout(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.setHome(t, 52.5, 13.4)
	r := f.register(t, f.user(t, "collin"))
	id := r.Device.ID
	if _, err := f.svc.Report(ctx, id, ReportInput{Location: loc(52.5, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	// 3 × 900 s: exactly at the limit is still online.
	f.now = f.now.Add(45 * time.Minute)
	if err := f.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyConnectivity); m["on"] != true {
		t.Fatalf("online at the limit: %v", m)
	}
	f.now = f.now.Add(time.Second)
	if err := f.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	m, st := f.state(t, id, KeyConnectivity)
	if m["on"] != false || st.Availability != devices.AvailAvailable {
		t.Fatalf("offline: %v %+v", m, st)
	}
	// The phone is not "away" for it.
	if m, _ := f.state(t, id, KeyPresence); m["on"] != true {
		t.Fatalf("presence must keep its value: %v", m)
	}
	// A report brings it back, and it times out again later.
	if _, err := f.svc.Report(ctx, id, ReportInput{}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyConnectivity); m["on"] != true {
		t.Fatalf("online again: %v", m)
	}
	f.now = f.now.Add(46 * time.Minute)
	if err := f.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyConnectivity); m["on"] != false {
		t.Fatalf("offline again: %v", m)
	}
	// The interval is a setting: with a short one the limit moves.
	if err := f.st.Set(ctx, SettingReportInterval, 60); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Report(ctx, id, ReportInput{}); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(4 * time.Minute)
	if err := f.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.state(t, id, KeyConnectivity); m["on"] != false {
		t.Fatalf("offline after 3 short intervals: %v", m)
	}
}

func TestNeverReportedDeviceTimesOut(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	r := f.register(t, f.user(t, "collin"))
	f.now = f.now.Add(46 * time.Minute)
	if err := f.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	// A device that never reported is unreachable too.
	if m, _ := f.state(t, r.Device.ID, KeyConnectivity); m["on"] != false {
		t.Fatalf("connectivity of a never reported device: %v", m)
	}
}

func TestRemoveRevokesTokenAndDevice(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := f.user(t, "collin")
	r := f.register(t, uid)
	presence, _ := f.reg.CapabilityBySource(ctx, devices.MobileAppPluginID, extID(r.Device.ID, KeyPresence))
	pc, _ := f.reg.GetCapability(ctx, presence)
	if err := f.svc.Remove(ctx, r.Device.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(ctx, r.Token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("token after removal: %v", err)
	}
	if _, err := f.svc.Report(ctx, r.Device.ID, ReportInput{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("report after removal: %v", err)
	}
	if _, err := f.reg.GetDevice(ctx, pc.DeviceID); !errors.Is(err, devices.ErrNotFound) {
		t.Fatalf("registry device after removal: %v", err)
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM grants WHERE target_id = ?`, pc.DeviceID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("grants left: %d %v", n, err)
	}
	if err := f.svc.Remove(ctx, r.Device.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
	// Registering again makes a new device.
	again := f.register(t, uid)
	if again.Device.ID == r.Device.ID || again.Rotated {
		t.Fatalf("again: %+v", again)
	}
}

func TestRemoveByCoreDeviceAndReconcile(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	uid := f.user(t, "collin")
	r := f.register(t, uid)
	capID, _ := f.reg.CapabilityBySource(ctx, devices.MobileAppPluginID, extID(r.Device.ID, KeyZone))
	c, _ := f.reg.GetCapability(ctx, capID)
	names, err := f.svc.RemoveByCoreDevice(ctx, c.DeviceID)
	if err != nil || len(names) != 1 || names[0] != "Collins iPhone" {
		t.Fatalf("by core device: %v %v", names, err)
	}
	if _, err := f.svc.Authenticate(ctx, r.Token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("token: %v", err)
	}
	if names, err := f.svc.RemoveByCoreDevice(ctx, "unrelated"); err != nil || len(names) != 0 {
		t.Fatalf("unrelated device: %v %v", names, err)
	}

	// A user is deleted: the foreign key takes the row, Reconcile the device.
	u2 := f.user(t, "leaver")
	r2, err := f.svc.Register(ctx, u2, reg1("Weg", "11111111-1111-4111-8111-111111111111"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ident.DeleteUser(ctx, u2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(ctx, r2.Token); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("token of a deleted user: %v", err)
	}
	if _, err := f.reg.CapabilityBySource(ctx, devices.MobileAppPluginID, extID(r2.Device.ID, KeyZone)); err != nil {
		t.Fatalf("device is still there until reconciled: %v", err)
	}
	if err := f.svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reg.CapabilityBySource(ctx, devices.MobileAppPluginID, extID(r2.Device.ID, KeyZone)); !errors.Is(err, devices.ErrNotFound) {
		t.Fatalf("device after reconcile: %v", err)
	}
}

func TestStartKeepsStatesAndFollowsLanguage(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.setHome(t, 52.5, 13.4)
	r := f.register(t, f.user(t, "collin"))
	if _, err := f.svc.Report(ctx, r.Device.ID, ReportInput{Location: loc(52.5, 13.4, 10, f.now)}); err != nil {
		t.Fatal(err)
	}
	// A new service (core restart) with the system in English.
	svc := New(f.db, f.reg, f.pst, f.st)
	svc.now = func() time.Time { return f.now }
	svc.Locale = func(context.Context) string { return "en" }
	if err := svc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	if m, _ := f.state(t, r.Device.ID, KeyPresence); m["on"] != true {
		t.Fatalf("state after start: %v", m)
	}
	capID, _ := f.reg.CapabilityBySource(ctx, devices.MobileAppPluginID, extID(r.Device.ID, KeyZone))
	c, _ := f.reg.GetCapability(ctx, capID)
	var a map[string]any
	_ = json.Unmarshal(c.Attributes, &a)
	if a["value_labels"].(map[string]any)[AwayZoneID] != "Away" {
		t.Fatalf("labels %v", a)
	}
}

func TestDeviceTokenIsNeverInSpecOrStates(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.setHome(t, 52.5, 13.4)
	r := f.register(t, f.user(t, "collin"))
	if _, err := f.svc.Report(ctx, r.Device.ID, ReportInput{Location: loc(52.5, 13.4, 10, f.now), Battery: &Battery{Level: fp(5), State: "unknown"}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT group_concat(name || key || attributes) FROM capabilities`,
		`SELECT group_concat(COALESCE(reported,'')) FROM capability_state`,
		`SELECT group_concat(name || manufacturer || model) FROM devices`,
	} {
		var all string
		if err := f.db.QueryRow(q).Scan(&all); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(all, r.Token) || strings.Contains(all, hashToken(r.Token)) {
			t.Fatalf("token in registry data (%s)", q)
		}
	}
}
