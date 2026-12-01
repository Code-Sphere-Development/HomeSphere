package history

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"smarthome/internal/audit"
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

type env struct {
	db       *store.DB
	bus      *events.Bus
	reg      *devices.Registry
	settings *settings.Service
	ident    *identity.Service
	nextExt  int
}

func newEnv(t *testing.T) *env { return newEnvBusy(t, store.DefaultBusyTimeout) }

// newEnvBusy is newEnv with another SQLite busy timeout.
func newEnvBusy(t *testing.T, busy time.Duration) *env {
	t.Helper()
	db, err := store.OpenWithBusyTimeout(filepath.Join(t.TempDir(), "h.db"), busy)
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
	st := settings.New(db)
	RegisterSettings(st)
	return &env{db: db, bus: bus, reg: devices.NewRegistry(db, bus, eng, pst), settings: st, ident: ident}
}

// capability creates a device with one capability of type typ and returns
// its ID and the external ID the plugin "p" reports it under.
func (e *env) capability(t *testing.T, typ devices.CapType) (id, ext string) {
	t.Helper()
	e.nextExt++
	ext = fmt.Sprintf("cap-%d", e.nextExt)
	pd := devices.PluginDevice{ExternalID: "dev-" + ext, Name: "dev " + ext,
		Capabilities: []devices.PluginCapability{{ExternalID: ext, Key: "k", Name: "k", Type: typ}}}
	if err := e.reg.UpsertFromPlugin(context.Background(), "p", pd); err != nil {
		t.Fatal(err)
	}
	if err := e.db.QueryRow(`SELECT capability_id FROM capability_sources WHERE plugin_id='p' AND external_capability_id=?`,
		ext).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id, ext
}

func (e *env) publish(capID string, avail devices.Availability, reported string, at time.Time) {
	var rep json.RawMessage
	if reported != "" {
		rep = json.RawMessage(reported)
	}
	e.bus.Publish(events.Event{Kind: events.KindState, At: at, Payload: devices.StateEvent{
		CapabilityID: capID, State: devices.CapState{Availability: avail, Reported: rep}}})
}

func (e *env) rows(t *testing.T, capID string) []Point {
	t.Helper()
	pts, err := NewReader(e.db).Query(context.Background(), capID, time.Unix(0, 0), time.Now().Add(time.Hour), 100000)
	if err != nil {
		t.Fatal(err)
	}
	return pts.Points
}

func (e *env) count(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM state_history`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// start runs a writer until the test ends; stop flushes and waits.
func (e *env) start(t *testing.T, cfg Config) (w *Writer, stop func()) {
	t.Helper()
	w = NewWriter(e.db, e.bus, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { w.Run(ctx) })
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); wg.Wait() }) }
	t.Cleanup(stop)
	return w, stop
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestWriterBatches(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	w, stop := e.start(t, Config{FlushInterval: time.Hour})
	base := time.Now().Add(-time.Minute)
	for i := 0; i < 1000; i++ {
		e.publish(id, devices.AvailAvailable, fmt.Sprintf(`{"v":%d}`, i), base.Add(time.Duration(i)*time.Millisecond))
	}
	eventually(t, "two full batches", func() bool { return e.count(t) >= 1000 })
	stop()
	if got := e.count(t); got != 1000 {
		t.Fatalf("rows = %d, want 1000", got)
	}
	if got := w.Flushes(); got > 3 {
		t.Fatalf("flushes = %d, want <= 3", got)
	}
}

func TestWriterFlushesOnInterval(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	e.start(t, Config{FlushInterval: 20 * time.Millisecond})
	e.publish(id, devices.AvailAvailable, `{"v":1}`, time.Now())
	eventually(t, "interval flush", func() bool { return e.count(t) == 1 })
}

func TestWriterSkipsUnchanged(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	_, stop := e.start(t, Config{FlushInterval: time.Hour})
	at := time.Now().Add(-time.Minute)
	for i, ev := range []struct {
		avail devices.Availability
		rep   string
	}{
		{devices.AvailAvailable, `{"v":1}`},
		{devices.AvailAvailable, `{"v": 1}`}, // same value, other formatting
		{devices.AvailAvailable, `{"v":1}`},
		{devices.AvailUnavailable, `{"v":1}`}, // availability changed
		{devices.AvailUnavailable, `{"v":1}`},
		{devices.AvailAvailable, `{"v":2}`},
		{devices.AvailAvailable, ``}, // no value
		{devices.AvailAvailable, ``},
	} {
		e.publish(id, ev.avail, ev.rep, at.Add(time.Duration(i)*time.Second))
	}
	stop()
	got := e.rows(t, id)
	if len(got) != 4 {
		t.Fatalf("rows = %+v, want 4", got)
	}
	if got[1].Availability != "unavailable" || string(got[2].Reported) != `{"v":2}` || got[3].Reported != nil {
		t.Fatalf("unexpected rows %+v", got)
	}
	if !sort.SliceIsSorted(got, func(i, j int) bool { return got[i].TS.Before(got[j].TS) }) {
		t.Fatal("rows not in ts order")
	}
}

func TestWriterStripsDiagAttributes(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	_, stop := e.start(t, Config{FlushInterval: time.Hour})
	at := time.Now().Add(-time.Minute)
	e.publish(id, devices.AvailAvailable, `{"temp":21.5,"diag_rssi":-60,"diag_lqi":3}`, at)
	// Only the noise value changed: nothing new to store.
	e.publish(id, devices.AvailAvailable, `{"diag_rssi":-72,"temp":21.5}`, at.Add(time.Second))
	e.publish(id, devices.AvailAvailable, `{"temp":22,"diag_rssi":-72}`, at.Add(2*time.Second))
	stop()
	got := e.rows(t, id)
	if len(got) != 2 {
		t.Fatalf("rows = %+v, want 2", got)
	}
	if string(got[0].Reported) != `{"temp":21.5}` || string(got[1].Reported) != `{"temp":22}` {
		t.Fatalf("diag_ attributes stored: %s / %s", got[0].Reported, got[1].Reported)
	}
}

func TestWriterIgnoresGroupsAndUnknownCapabilities(t *testing.T) {
	e := newEnv(t)
	member, ext := e.capability(t, devices.CapSwitch)
	group, err := e.reg.CreateGroup(context.Background(), "g", "", "switch", []string{member})
	if err != nil {
		t.Fatal(err)
	}
	var groupCap string
	if err := e.db.QueryRow(`SELECT id FROM capabilities WHERE device_id = ?`, group.ID).Scan(&groupCap); err != nil {
		t.Fatal(err)
	}
	_, stop := e.start(t, Config{FlushInterval: time.Hour})
	if err := e.reg.ApplyStateFromPlugin(context.Background(), "p", ext, devices.AvailAvailable, "", json.RawMessage(`{"on":true}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	e.publish("no-such-capability", devices.AvailAvailable, `{"on":true}`, time.Now())
	stop()
	if got := e.rows(t, member); len(got) != 1 {
		t.Fatalf("member rows = %d, want 1", len(got))
	}
	if got := e.rows(t, groupCap); len(got) != 0 {
		t.Fatalf("group rows = %d, want 0 (derived state is not stored)", len(got))
	}
	if n := e.count(t); n != 1 {
		t.Fatalf("total rows = %d, want 1", n)
	}
}

func TestWriterCountsDroppedEvents(t *testing.T) {
	e := newEnv(t)
	w := NewWriter(e.db, e.bus, Config{Buffer: 1})
	for i := 0; i < 10; i++ { // no Run: the buffer overflows
		e.publish("x", devices.AvailAvailable, fmt.Sprintf(`{"v":%d}`, i), time.Now())
	}
	if got := w.Dropped(); got != 9 {
		t.Fatalf("Dropped = %d, want 9", got)
	}
}

func TestRetentionPrune(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	light, _ := e.capability(t, devices.CapLight)
	sensor, _ := e.capability(t, devices.CapSensor)
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	insert := func(capID string, age time.Duration) {
		if _, err := e.db.ExecContext(ctx, `INSERT INTO state_history (capability_id, ts, availability, reported) VALUES (?,?,?,?)`,
			capID, store.FormatTime(now.Add(-age)), "available", `{"v":1}`); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	for _, c := range []string{light, sensor} {
		insert(c, 1*day)
		insert(c, 5*day)
		insert(c, 11*day)
	}
	w := NewWriter(e.db, e.bus, Config{Settings: e.settings, Now: func() time.Time { return now }})

	// Default: 10 days.
	n, err := w.Prune(ctx)
	if err != nil || n != 2 {
		t.Fatalf("Prune = %d, %v; want 2 (the 11 day old rows)", n, err)
	}
	// Override for lights: 2 days; sensors keep the default.
	if err := e.settings.SetJSON(ctx, SettingRetentionOverrides, json.RawMessage(`{"light":2}`)); err != nil {
		t.Fatal(err)
	}
	if n, err = w.Prune(ctx); err != nil || n != 1 {
		t.Fatalf("Prune = %d, %v; want 1 (light, 5 days)", n, err)
	}
	if got := len(e.rows(t, light)); got != 1 {
		t.Fatalf("light rows = %d, want 1", got)
	}
	if got := len(e.rows(t, sensor)); got != 2 {
		t.Fatalf("sensor rows = %d, want 2", got)
	}
	// Shorter default.
	if err := e.settings.SetJSON(ctx, SettingRetentionDays, json.RawMessage(`3`)); err != nil {
		t.Fatal(err)
	}
	if n, err = w.Prune(ctx); err != nil || n != 1 {
		t.Fatalf("Prune = %d, %v; want 1 (sensor, 5 days)", n, err)
	}
}

func TestRetentionSettingsValidation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, tc := range []struct {
		key, val string
		ok       bool
	}{
		{SettingRetentionDays, `10`, true},
		{SettingRetentionDays, `0`, false},
		{SettingRetentionOverrides, `{"light":30,"sensor":1}`, true},
		{SettingRetentionOverrides, `{"toaster":3}`, false},
		{SettingRetentionOverrides, `{"light":0}`, false},
		{SettingRetentionOverrides, `{}`, true},
	} {
		err := e.settings.SetJSON(ctx, tc.key, json.RawMessage(tc.val))
		if (err == nil) != tc.ok {
			t.Errorf("%s=%s: err = %v, want ok=%v", tc.key, tc.val, err, tc.ok)
		}
	}
}

func TestQueryDownsamples(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id, _ := e.capability(t, devices.CapSensor)
	from := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 1000; i++ {
		if _, err := e.db.ExecContext(ctx, `INSERT INTO state_history (capability_id, ts, availability, reported) VALUES (?,?,?,?)`,
			id, store.FormatTime(from.Add(time.Duration(i)*time.Minute)), "available", fmt.Sprintf(`{"v":%d}`, i)); err != nil {
			t.Fatal(err)
		}
	}
	to := from.Add(1000 * time.Minute)
	r := NewReader(e.db)
	res, err := r.Query(ctx, id, from, to, 2000)
	if err != nil || res.Downsampled || len(res.Points) != 1000 {
		t.Fatalf("raw query: %d points, downsampled=%v, %v", len(res.Points), res.Downsampled, err)
	}
	res, err = r.Query(ctx, id, from, to, 100)
	if err != nil || !res.Downsampled {
		t.Fatalf("downsampled query: %v downsampled=%v", err, res.Downsampled)
	}
	if len(res.Points) == 0 || len(res.Points) > 100 {
		t.Fatalf("points = %d, want 1..100", len(res.Points))
	}
	last := res.Points[len(res.Points)-1]
	if string(last.Reported) != `{"v":999}` {
		t.Fatalf("last bucket value %s, want the final value", last.Reported)
	}
	for i := 1; i < len(res.Points); i++ {
		if !res.Points[i].TS.After(res.Points[i-1].TS) {
			t.Fatal("points not ascending")
		}
	}
}

// TestCommandLatencyUnderFlood: a flood of state changes (HA peaks at more
// than 100 per second) must not slow commands down: states are written in
// batches off the publishing path. The flood is published on the bus, as the
// registry does after committing a report, so that the load on the database
// is the history's alone (the cost of the reports themselves is not under
// test here).
func TestCommandLatencyUnderFlood(t *testing.T) {
	if testing.Short() {
		t.Skip("5 s flood")
	}
	e := newEnv(t)
	ctx := context.Background()
	const nCaps = 20
	type target struct{ id, ext string }
	var caps []target
	for i := 0; i < nCaps; i++ {
		id, ext := e.capability(t, devices.CapSwitch)
		caps = append(caps, target{id, ext})
	}
	disp := &fakeDispatcher{}
	e.reg.ConfigureCommands(devices.CommandConfig{Dispatcher: disp, Audit: audit.New(e.db), PINs: e.ident,
		AfterFunc: func(time.Duration, func()) {}})
	w, stop := e.start(t, Config{})

	const (
		rate     = 200 // states per second, over all producers
		duration = 5 * time.Second
		workers  = 4
	)
	floodCtx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	var wg sync.WaitGroup
	for k := 0; k < workers; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(time.Second * workers / rate)
			defer tick.Stop()
			for i := 0; ; i++ {
				select {
				case <-floodCtx.Done():
					return
				case <-tick.C:
				}
				c := caps[(k*7+i)%nCaps]
				// What the registry publishes after committing a state report.
				e.publish(c.id, devices.AvailAvailable, fmt.Sprintf(`{"on":%t,"n":%d}`, i%2 == 0, i), time.Now())
			}
		}()
	}
	var lat []time.Duration
	sys := policy.Actor{Kind: policy.ActorSystem}
	for floodCtx.Err() == nil {
		c := caps[len(lat)%nCaps]
		start := time.Now()
		if _, err := e.reg.Execute(ctx, sys, c.id, devices.Command{Name: "toggle"}, devices.ExecOptions{}); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		lat = append(lat, time.Since(start))
		time.Sleep(10 * time.Millisecond)
	}
	wg.Wait()
	stop()

	if len(lat) < 100 {
		t.Fatalf("only %d commands measured", len(lat))
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	p99 := lat[len(lat)*99/100]
	t.Logf("%d commands, p50 %v, p99 %v, max %v; %d rows written in %d flushes, %d dropped",
		len(lat), lat[len(lat)/2], p99, lat[len(lat)-1], countRows(t, e), w.Flushes(), w.Dropped())
	if p99 >= 200*time.Millisecond {
		t.Fatalf("command p99 = %v, want < 200ms", p99)
	}
	if w.Dropped() != 0 {
		t.Fatalf("writer dropped %d events", w.Dropped())
	}
	if countRows(t, e) == 0 {
		t.Fatal("no history written")
	}
}

func countRows(t *testing.T, e *env) int { return e.count(t) }

type fakeDispatcher struct{}

func (fakeDispatcher) Dispatch(context.Context, string, string, devices.Command) error { return nil }

// A capability deleted between the event and the flush must not block the
// rows of the others.
func TestWriterSurvivesCapabilityDeletedBeforeFlush(t *testing.T) {
	e := newEnv(t)
	gone, _ := e.capability(t, devices.CapSensor)
	kept, _ := e.capability(t, devices.CapSensor)
	w, stop := e.start(t, Config{FlushInterval: time.Hour})
	at := time.Now().Add(-time.Minute)
	e.publish(gone, devices.AvailAvailable, `{"v":1}`, at)
	e.publish(kept, devices.AvailAvailable, `{"v":1}`, at)
	// Wait until the writer has looked both up (it caches group flags).
	eventually(t, "events consumed", func() bool { return w.sub.Dropped() == 0 && len(w.sub.C) == 0 })
	time.Sleep(50 * time.Millisecond)
	if _, err := e.db.Exec(`DELETE FROM devices WHERE id = (SELECT device_id FROM capabilities WHERE id = ?)`, gone); err != nil {
		t.Fatal(err)
	}
	e.publish(kept, devices.AvailAvailable, `{"v":2}`, at.Add(time.Second))
	stop()
	if got := len(e.rows(t, kept)); got != 2 {
		t.Fatalf("kept rows = %d, want 2", got)
	}
	if n := e.count(t); n != 2 {
		t.Fatalf("total rows = %d, want 2 (none for the deleted capability)", n)
	}
}

// TestWriterRecordsRepeatedEvents: the same event name twice in a row is
// two history rows, because seq differs; a repeated report is not.
func TestWriterRecordsRepeatedEvents(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapEvent)
	_, stop := e.start(t, Config{FlushInterval: time.Hour})
	at := time.Now().Add(-time.Minute)
	for i, rep := range []string{`{"event":"press","seq":1}`, `{"event":"press","seq":2}`, `{"event":"press","seq":2}`} {
		e.publish(id, devices.AvailAvailable, rep, at.Add(time.Duration(i)*time.Second))
	}
	stop()
	if got := e.rows(t, id); len(got) != 2 {
		t.Fatalf("rows = %+v, want 2", got)
	}
}
