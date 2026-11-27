package api

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
	"smarthome/internal/statistics"
)

func TestCapabilityStatistics(t *testing.T) {
	stats := &statsHolder{}
	// No platform time zone set (nil) must work as well.
	e := newEnv(t, func(d *Deps) { d.Statistics = stats; d.CalendarLocation = func() *time.Location { return nil } })
	stats.Service = statistics.New(e.db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	b, uid := e.signedIn("anna", false)
	dev, caps := e.simDevice("th", capOf("th.temp", "temperature", devices.CapSensor), capOf("th.secret", "secret", devices.CapSensor))
	temp, secret := caps["th.temp"], caps["th.secret"]
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: secret, Level: policy.LevelNone})

	// Two finished hours yesterday: 20 then 24.
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	e.historyRow(temp, day.Add(10*time.Hour), `{"value":20}`)
	e.historyRow(temp, day.Add(11*time.Hour), `{"value":24}`)
	e.historyRow(temp, day.Add(12*time.Hour), `{"value":24}`)
	if err := stats.Compile(context.Background()); err != nil {
		t.Fatal(err)
	}
	q := url.Values{"from": {day.Format(time.RFC3339)}, "to": {day.Add(24 * time.Hour).Format(time.RFC3339)}}
	r := b.do("GET", "/api/v1/capabilities/"+temp+"/statistics?"+q.Encode(), nil)
	if list := listOf(r, "statistics"); r.status != 200 || len(list) != 14 || list[0]["min"] != 20.0 {
		t.Fatalf("hours: %d %s", r.status, r.raw)
	}
	q.Set("period", "day")
	r = b.do("GET", "/api/v1/capabilities/"+temp+"/statistics?"+q.Encode(), nil)
	// A UTC day spans one or two local days, depending on the machine's zone.
	if list := listOf(r, "statistics"); r.status != 200 || len(list) < 1 || len(list) > 2 || list[0]["min"] != 20.0 || list[0]["max"] != 24.0 {
		t.Fatalf("day: %d %s", r.status, r.raw)
	}
	for _, id := range []string{secret, "nonexistent"} {
		if r := b.do("GET", "/api/v1/capabilities/"+id+"/statistics", nil); r.status != 404 {
			t.Fatalf("statistics of %s: %d", id, r.status)
		}
	}
	for name, v := range map[string]url.Values{
		"period":     {"period": {"week"}},
		"> 400 days": {"from": {time.Now().AddDate(-2, 0, 0).Format(time.RFC3339)}},
	} {
		if r := b.do("GET", "/api/v1/capabilities/"+temp+"/statistics?"+v.Encode(), nil); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
}

// statsHolder lets the test create the service after the env (it needs its DB).
type statsHolder struct{ *statistics.Service }
