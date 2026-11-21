package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
)

// checkHealth runs the health checks at the health clock.
func (e *env) checkHealth() {
	e.t.Helper()
	if err := e.health.Check(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

// unavailable reports the capability unavailable since the health clock's
// now and moves the clock past the 2 minute grace period.
func (e *env) unavailable(ext string) {
	e.t.Helper()
	if err := e.devices.ApplyStateFromPlugin(context.Background(), "sim", ext, devices.AvailUnavailable, "", nil, e.healthClock.now()); err != nil {
		e.t.Fatal(err)
	}
}

func problemsOf(r result) []map[string]any { return listOf(r, "problems") }

// TestGuestSeesNoPlatformData: a non-admin sees only problems of
// capabilities they may see, without plugin, platform or security data
// (Abnahme 7.12).
func TestGuestSeesNoPlatformData(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	guest, gid := e.signedIn("gast", false)
	admin, _ := e.signedIn("admin", true)
	_, c1 := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	_, c2 := e.simDevice("safe", capOf("safe.l", "light", devices.CapLight))
	e.grant(policy.Grant{UserID: gid, Target: policy.TargetCapability, TargetID: c1["lamp.l"], Level: policy.LevelView})
	if _, err := e.devices.CreateGroup(ctx, "Alle", "", "", []string{c1["lamp.l"], c2["safe.l"]}); err != nil {
		t.Fatal(err)
	}
	e.unavailable("lamp.l")
	e.unavailable("safe.l")
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Name: plugins.LocalizedText{"de": "Simulator", "en": "Simulator"},
		Enabled: true, Status: plugins.StatusBackoff, LastError: "secret-plugin-error: connection refused", Restarts24h: 2})
	e.healthClock.add(3 * time.Minute)
	e.checkHealth()

	r := admin.do("GET", "/api/v1/health", nil)
	if r.status != http.StatusOK {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	if r.body["status"] != "problem" || len(problemsOf(r)) < 3 || r.body["plugins"] == nil || r.body["resources"] == nil ||
		r.body["figures"] == nil || !strings.Contains(string(r.raw), "secret-plugin-error") {
		t.Fatalf("admin view %s", r.raw)
	}
	if ps := listOf(r, "plugins"); len(ps) != 1 || ps[0]["name"].(map[string]any)["de"] != "Simulator" {
		t.Fatalf("plugin name missing: %s", r.raw)
	}

	r = guest.do("GET", "/api/v1/health", nil)
	if r.status != http.StatusOK {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	ps := problemsOf(r)
	if len(ps) != 1 || ps[0]["kind"] != "unavailable" || ps[0]["capability_id"] != c1["lamp.l"] || r.body["status"] != "problem" {
		t.Fatalf("guest problems %s", r.raw)
	}
	for _, key := range []string{"plugins", "resources", "figures"} {
		if _, ok := r.body[key]; ok {
			t.Errorf("guest sees %s", key)
		}
	}
	if _, ok := ps[0]["plugin_id"]; ok {
		t.Error("guest sees plugin_id")
	}
	for _, leak := range []string{"secret-plugin-error", c2["safe.l"], "plugin_restarting", "admin_without_2fa", `"sim"`} {
		if strings.Contains(string(r.raw), leak) {
			t.Errorf("guest response contains %q: %s", leak, r.raw)
		}
	}
	// The plugin filter tells a guest nothing either.
	if r := guest.do("GET", "/api/v1/health?plugin_id=other", nil); len(problemsOf(r)) != 1 {
		t.Fatalf("plugin filter for guest: %s", r.raw)
	}
	// A user without any grant sees nothing at all.
	nobody, _ := e.signedIn("niemand", false)
	if r := nobody.do("GET", "/api/v1/health", nil); r.status != 200 || len(problemsOf(r)) != 0 || r.body["status"] != "ok" {
		t.Fatalf("%d %s", r.status, r.raw)
	}
	// Anonymous: 401.
	if r := e.browser().do("GET", "/api/v1/health", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous %d", r.status)
	}
}

func TestMetricsRequiresMetricsScope(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, adminID := e.signedIn("admin", true)
	e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	e.plugins.addPlugin(plugins.PluginStatus{ID: "sim", Enabled: true, Status: plugins.StatusReady})
	e.checkHealth()

	if r := e.browser().do("GET", "/metrics", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", r.status)
	}
	if r := admin.do("GET", "/metrics", nil); r.status != http.StatusForbidden {
		t.Fatalf("session: %d", r.status)
	}
	token := func(scope policy.TokenScope) string {
		raw, _ := json.Marshal(scope)
		tok, _, err := e.ids.CreateToken(ctx, adminID, "t", raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	b := e.browser()
	if r := b.do("GET", "/metrics", nil, "Authorization", "Bearer "+token(policy.TokenScope{})); r.status != http.StatusForbidden {
		t.Fatalf("token without metrics: %d", r.status)
	}
	if r := b.do("GET", "/metrics", nil, "Authorization", "Bearer invalid"); r.status != http.StatusUnauthorized {
		t.Fatalf("invalid token: %d", r.status)
	}
	r := b.do("GET", "/metrics", nil, "Authorization", "Bearer "+token(policy.TokenScope{Metrics: true}))
	if r.status != http.StatusOK || !strings.HasPrefix(r.header.Get("Content-Type"), "text/plain") {
		t.Fatalf("metrics token: %d %s", r.status, r.header.Get("Content-Type"))
	}
	body := string(r.raw)
	for _, want := range []string{
		`smarthome_capabilities{availability="available"} 1`,
		`smarthome_plugin_up{plugin="sim"} 1`,
		`smarthome_plugin_restarts_total{plugin="sim"} 0`,
		`smarthome_events_dropped_total`,
		`go_goroutines`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	// Commands and problems appear once there are some.
	if r := admin.do("POST", "/api/v1/capabilities/"+capIDOf(t, e, "lamp.l")+"/command", map[string]any{"name": "turn_on"}); r.status != 200 {
		t.Fatalf("command %d %s", r.status, r.raw)
	}
	e.unavailable("lamp.l")
	e.healthClock.add(3 * time.Minute)
	e.checkHealth()
	r = b.do("GET", "/metrics", nil, "Authorization", "Bearer "+token(policy.TokenScope{Metrics: true}))
	for _, want := range []string{`smarthome_commands_total{result="ok"} 1`, `smarthome_health_problems{kind="unavailable",severity="problem"} 1`} {
		if !strings.Contains(string(r.raw), want) {
			t.Errorf("missing %s in\n%s", want, r.raw)
		}
	}
}

func capIDOf(t *testing.T, e *env, ext string) string {
	t.Helper()
	var id string
	if err := e.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE external_capability_id = ?`, ext).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestProblemsSortOrder(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, _ := e.signedIn("admin", true)
	area, err := e.devices.CreateArea(ctx, "Keller")
	if err != nil {
		t.Fatal(err)
	}
	d1, _ := e.simDevice("old", capOf("old.l", "light", devices.CapLight))
	e.simDevice("new", capOf("new.l", "light", devices.CapLight))
	_, bat := e.simDevice("bat", devices.PluginCapability{ExternalID: "bat.b", Key: "battery", Name: "b", Type: devices.CapSensor,
		DisplayHint: "battery"})
	if err := e.devices.UpdateDevice(ctx, d1, devices.DevicePatch{AreaID: &area.ID}); err != nil {
		t.Fatal(err)
	}
	// Battery warning first (oldest), then the old device unavailable,
	// a minute later the new one.
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "bat.b", devices.AvailAvailable, "", json.RawMessage(`{"value":15}`), e.healthClock.now()); err != nil {
		t.Fatal(err)
	}
	e.checkHealth()
	e.healthClock.add(time.Minute)
	e.unavailable("old.l")
	e.healthClock.add(time.Minute)
	e.unavailable("new.l")
	e.healthClock.add(5 * time.Minute)
	e.checkHealth()

	r := admin.do("GET", "/api/v1/health", nil)
	var got []string
	for _, p := range problemsOf(r) {
		if p["capability_id"] == nil {
			continue // platform problems (admin without 2FA etc.)
		}
		got = append(got, p["kind"].(string)+":"+p["capability_id"].(string))
	}
	want := []string{"unavailable:" + capIDOf(t, e, "old.l"), "unavailable:" + capIDOf(t, e, "new.l"), "battery_low:" + bat["bat.b"]}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order %v, want %v", got, want)
	}
	// All problems: severity problem before warning, then since ascending.
	ps := problemsOf(r)
	for i := 1; i < len(ps); i++ {
		a, b := ps[i-1], ps[i]
		if a["severity"] == "warning" && b["severity"] == "problem" ||
			a["severity"] == b["severity"] && a["since"].(string) > b["since"].(string) {
			t.Fatalf("unsorted at %d: %v / %v", i, a, b)
		}
	}
	// Filters.
	if r := admin.do("GET", "/api/v1/health?area_id="+area.ID, nil); len(problemsOf(r)) != 1 || problemsOf(r)[0]["device_id"] != d1 {
		t.Fatalf("area filter %s", r.raw)
	}
	if r := admin.do("GET", "/api/v1/health?kind=battery_low", nil); len(problemsOf(r)) != 1 {
		t.Fatalf("kind filter %s", r.raw)
	}
	if r := admin.do("GET", "/api/v1/health?plugin_id=sim", nil); len(problemsOf(r)) != 3 {
		t.Fatalf("plugin filter %s", r.raw)
	}
	if r := admin.do("GET", "/api/v1/health?plugin_id=other", nil); len(problemsOf(r)) != 0 {
		t.Fatalf("plugin filter %s", r.raw)
	}
}

// TestInsecureExternalAccessRecorded: plain HTTP through a trusted proxy
// from a public address is reported; from a private one it is not.
func TestInsecureExternalAccessRecorded(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin, _ := e.signedIn("admin", true)
	if err := e.settings.Set(ctx, SettingTrustedProxies, []string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	insecure := func() bool {
		e.checkHealth()
		r := admin.do("GET", "/api/v1/health?kind=insecure_external_access", nil)
		return len(problemsOf(r)) == 1
	}
	b := e.browser()
	b.do("GET", "/api/v1/ping", nil, "X-Forwarded-For", "192.168.1.20", "X-Forwarded-Proto", "http")
	b.do("GET", "/api/v1/ping", nil, "X-Forwarded-For", "203.0.113.7", "X-Forwarded-Proto", "https")
	if insecure() {
		t.Fatal("private or HTTPS access reported")
	}
	b.do("GET", "/api/v1/ping", nil, "X-Forwarded-For", "203.0.113.7", "X-Forwarded-Proto", "http")
	if !insecure() {
		t.Fatal("public plain HTTP access not reported")
	}
}

// TestWSHealthSummary: a health change reaches the WebSocket as a summary,
// for a guest counted over what they can see.
func TestWSHealthSummary(t *testing.T) {
	e := newEnv(t)
	guest, gid := e.signedIn("gast", false)
	admin, _ := e.signedIn("admin", true)
	_, c1 := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	e.simDevice("safe", capOf("safe.l", "light", devices.CapLight))
	e.grant(policy.Grant{UserID: gid, Target: policy.TargetCapability, TargetID: c1["lamp.l"], Level: policy.LevelView})
	e.checkHealth()
	aws, gws := admin.ws(), guest.ws()
	aws.subscribe(1)
	gws.subscribe(1)

	e.unavailable("safe.l")
	e.healthClock.add(3 * time.Minute)
	e.checkHealth()
	m := aws.expect("health")
	if m["status"] != "problem" || m["problems"] != float64(1) {
		t.Fatalf("admin %v", m)
	}
	if msgs := gws.collect(1500 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("guest got %v for a hidden device", msgs)
	}
	gws = guest.ws()
	gws.subscribe(1)
	e.unavailable("lamp.l")
	e.healthClock.add(3 * time.Minute)
	e.checkHealth()
	if m := gws.expect("health"); m["status"] != "problem" || m["problems"] != float64(1) {
		t.Fatalf("guest %v", m)
	}
	if m := aws.expect("health"); m["problems"] != float64(2) {
		t.Fatalf("admin %v", m)
	}
}

// TestWSGroupSeedFailureRejected: a group that cannot be seeded (gone
// meanwhile) counts as rejected and is not subscribed (Ruling 31).
func TestWSGroupSeedFailureRejected(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, _ := e.signedIn("admin", true)
	_, c := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	g, err := e.devices.CreateGroup(ctx, "G", "", "", []string{c["lamp.l"]})
	if err != nil {
		t.Fatal(err)
	}
	gd, _ := e.devices.GetDevice(ctx, g.ID)
	gcap := gd.Capabilities[0].ID
	ws := b.ws()
	ws.subscribe(1)
	// Removed behind the registry's back: the connection still lists it.
	if _, err := e.db.Exec(`DELETE FROM devices WHERE id = ?`, g.ID); err != nil {
		t.Fatal(err)
	}
	if a := ws.subscribe(2, gcap, c["lamp.l"]); a["rejected"] != float64(1) {
		t.Fatalf("ack %v", a)
	}
	// Not subscribed: no state follows for the group.
	e.publishState(gcap, g.ID, `{"on":true}`)
	if msgs := ws.collect(300 * time.Millisecond); len(msgs) != 0 {
		t.Fatalf("state for rejected group: %v", msgs)
	}
}

// TestWSManyGroupsInOneFrame: a subscribe frame with many groups seeds them
// in one batch (devices.GroupStatesFor; equal to the one-by-one state, see
// its test), all accepted, and each sends its state on change.
func TestWSManyGroupsInOneFrame(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b, _ := e.signedIn("admin", true)
	_, c := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	var gcaps []string
	const n = 60
	for range n {
		g, err := e.devices.CreateGroup(ctx, "G", "", "", []string{c["lamp.l"]})
		if err != nil {
			t.Fatal(err)
		}
		gd, _ := e.devices.GetDevice(ctx, g.ID)
		gcaps = append(gcaps, gd.Capabilities[0].ID)
	}
	ws := b.ws()
	start := time.Now()
	if a := ws.subscribe(1, gcaps...); a["rejected"] != float64(0) {
		t.Fatalf("ack %v", a)
	}
	t.Logf("subscribing %d groups took %v", n, time.Since(start))
	if err := e.devices.ApplyStateFromPlugin(ctx, "sim", "lamp.l", devices.AvailAvailable, "", json.RawMessage(`{"on":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range ws.collect(5 * time.Second) {
		if id, _ := m["capability_id"].(string); m["type"] == "state" {
			seen[id] = true
		}
	}
	for _, g := range gcaps {
		if !seen[g] {
			t.Fatalf("no state for group %s (%d of %d)", g, len(seen), len(gcaps))
		}
	}
}

// TestWSHealthSummaryFollowsAccess: a grant that makes a problem visible
// updates the guest's summary without a new health event.
func TestWSHealthSummaryFollowsAccess(t *testing.T) {
	e := newEnv(t)
	guest, gid := e.signedIn("gast", false)
	_, c := e.simDevice("lamp", capOf("lamp.l", "light", devices.CapLight))
	e.simDevice("other", capOf("other.l", "light", devices.CapLight))
	e.unavailable("lamp.l")
	e.healthClock.add(3 * time.Minute)
	e.checkHealth()
	e.grant(policy.Grant{UserID: gid, Target: policy.TargetCapability, TargetID: capIDOf(t, e, "other.l"), Level: policy.LevelView})
	ws := guest.ws()
	ws.subscribe(1)
	e.grant(policy.Grant{UserID: gid, Target: policy.TargetCapability, TargetID: c["lamp.l"], Level: policy.LevelView})
	for {
		m := ws.expect2("access_changed", "health")
		if m["type"] == "health" {
			if m["status"] != "problem" || m["problems"] != float64(1) {
				t.Fatalf("%v", m)
			}
			return
		}
	}
}

// expect2 reads the next message, which must be of one of the two types.
func (w *wsClient) expect2(a, b string) map[string]any {
	w.t.Helper()
	m, err := w.read(5 * time.Second)
	if err != nil {
		w.t.Fatalf("waiting for %s/%s: %v", a, b, err)
	}
	if m["type"] != a && m["type"] != b {
		w.t.Fatalf("got %v, want %s or %s", m, a, b)
	}
	return m
}
