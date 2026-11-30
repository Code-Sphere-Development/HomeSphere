package statistics

import (
	"context"
	"io"
	"log/slog"
	"math"
	"path/filepath"
	"testing"
	"time"

	"smarthome/internal/store"
)

type fixture struct {
	db  *store.DB
	s   *Service
	now time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: db, now: time.Date(2026, 11, 27, 12, 30, 0, 0, time.UTC)}
	f.s = New(db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	f.s.now = func() time.Time { return f.now }
	f.exec(t, `INSERT INTO devices(id, name, created_at) VALUES ('d', 'D', '2026-01-01T00:00:00.000Z')`)
	for _, c := range []string{"temp", "lamp"} {
		f.exec(t, `INSERT INTO capabilities(id, device_id, key, name, type) VALUES (?, 'd', ?, ?, 'sensor')`, c, c, c)
	}
	return f
}

func (f *fixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := f.db.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

// at is 2026-11-27 hh:mm UTC.
func at(hh, mm int) time.Time { return time.Date(2026, 11, 27, hh, mm, 0, 0, time.UTC) }

func (f *fixture) state(t *testing.T, cap string, ts time.Time, avail, reported string) {
	t.Helper()
	var rep any = reported
	if reported == "" {
		rep = nil
	}
	f.exec(t, `INSERT INTO state_history(capability_id, ts, availability, reported) VALUES (?,?,?,?)`, cap, store.FormatTime(ts), avail, rep)
}

func near(a *float64, b float64) bool { return a != nil && math.Abs(*a-b) < 1e-9 }

func TestCompileNumericAndOnOff(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// Temperature: 20 from 09:00, 26 at 10:15, unavailable 10:45–11:00, 22 at 11:00.
	f.state(t, "temp", at(9, 0), "available", `{"value":20}`)
	f.state(t, "temp", at(10, 15), "available", `{"value":26}`)
	f.state(t, "temp", at(10, 45), "unavailable", `{"value":26}`)
	f.state(t, "temp", at(11, 0), "available", `{"value":22}`)
	// Lamp: on 10:00–10:30, on again 10:50 (stays on).
	f.state(t, "lamp", at(10, 0), "available", `{"on":true}`)
	f.state(t, "lamp", at(10, 30), "available", `{"on":false}`)
	f.state(t, "lamp", at(10, 50), "available", `{"on":true}`)

	if err := f.s.Compile(ctx); err != nil {
		t.Fatal(err)
	}
	hours, err := f.s.Hours(ctx, "temp", at(0, 0), at(23, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(hours) != 3 { // 09, 10, 11 (12 is not finished)
		t.Fatalf("hours: %+v", hours)
	}
	h10 := hours[1]
	// 10:00–10:15 at 20, 10:15–10:45 at 26, then unavailable: 45 min covered.
	if !near(h10.Min, 20) || !near(h10.Max, 26) || h10.CoveredSeconds != 45*60 || !near(h10.Mean, (20*15+26*30)/45.0) {
		t.Fatalf("10:00 %+v mean %v", h10, *h10.Mean)
	}
	if !near(hours[2].Mean, 22) || hours[2].CoveredSeconds != 3600 {
		t.Fatalf("11:00 %+v", hours[2])
	}
	lamp, _ := f.s.Hours(ctx, "lamp", at(0, 0), at(23, 0))
	if len(lamp) != 2 || !near(lamp[0].OnSeconds, 40*60) || *lamp[0].OnCount != 2 || !near(lamp[1].OnSeconds, 3600) || *lamp[1].OnCount != 0 {
		t.Fatalf("lamp %+v %+v", lamp, lamp[0])
	}
	if lamp[0].Min != nil {
		t.Fatal("on/off value has numeric statistics")
	}

	// The next run continues where it stopped: 12:00 once finished.
	f.now = at(13, 5)
	if err := f.s.Compile(ctx); err != nil {
		t.Fatal(err)
	}
	if hours, _ := f.s.Hours(ctx, "temp", at(12, 0), at(13, 0)); len(hours) != 1 || !near(hours[0].Mean, 22) {
		t.Fatalf("12:00 carried forward: %+v", hours)
	}
	// Nothing to do again: no error, nothing changes.
	if err := f.s.Compile(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAggregateDaysAndMonths(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	i := func(v int) *int { return &v }
	hours := []Hour{
		{Start: at(9, 0), Min: f(18), Max: f(20), Mean: f(19), CoveredSeconds: 3600, OnSeconds: f(600), OnCount: i(1)},
		{Start: at(10, 0), Min: f(20), Max: f(26), Mean: f(24), CoveredSeconds: 1800},
		{Start: at(9, 0).AddDate(0, 0, 1), Min: f(15), Max: f(16), Mean: f(15.5), CoveredSeconds: 3600, OnSeconds: f(60), OnCount: i(2)},
	}
	days := Aggregate(hours, PeriodDay, time.UTC)
	if len(days) != 2 || !near(days[0].Min, 18) || !near(days[0].Max, 26) || !near(days[0].Mean, (19*3600+24*1800)/5400.0) ||
		!near(days[0].OnSeconds, 600) || *days[0].OnCount != 1 {
		t.Fatalf("days %+v", days)
	}
	months := Aggregate(hours, PeriodMonth, time.UTC)
	if len(months) != 1 || !near(months[0].Min, 15) || !near(months[0].OnSeconds, 660) || *months[0].OnCount != 3 {
		t.Fatalf("months %+v", months)
	}
	if got := Aggregate(hours, PeriodHour, time.UTC); len(got) != 3 {
		t.Fatal("hours changed")
	}
	// Without a platform time zone (nil) the local one is used, no panic.
	if got := Aggregate(hours, PeriodDay, nil); len(got) == 0 {
		t.Fatal("nil location")
	}
}

func TestPrune(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.state(t, "temp", at(9, 0), "available", `{"value":20}`)
	if err := f.s.Compile(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	f.now = f.now.AddDate(0, 0, RetentionDays+1)
	if err := f.s.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	_ = f.db.QueryRow(`SELECT COUNT(*) FROM statistics_hourly`).Scan(&n)
	if n != 0 {
		t.Fatalf("old hours kept: %d", n)
	}
}

func TestIncreaseAcrossCounterReset(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// A meter: 100 at 09:00, 104 at 09:30, replaced (reset) to 1 at 09:45, 3 at 10:15.
	f.state(t, "temp", at(9, 0), "available", `{"value":100}`)
	f.state(t, "temp", at(9, 30), "available", `{"value":104}`)
	f.state(t, "temp", at(9, 45), "available", `{"value":1}`)
	f.state(t, "temp", at(10, 15), "available", `{"value":3}`)
	if err := f.s.Compile(ctx); err != nil {
		t.Fatal(err)
	}
	hours, _ := f.s.Hours(ctx, "temp", at(0, 0), at(23, 0))
	if len(hours) < 2 || !near(hours[0].Increase, 5) || !near(hours[1].Increase, 2) {
		t.Fatalf("increase: %+v / %+v", hours[0], hours[1])
	}
	// Max − min of 09:00 would say 103; the increase says what was used.
	if day := Aggregate(hours, PeriodDay, time.UTC); !near(day[0].Increase, 7) {
		t.Fatalf("day increase: %+v", day[0])
	}
}
