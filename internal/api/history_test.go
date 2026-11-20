package api

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"testing"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/policy"
	"smarthome/internal/store"
)

func (e *env) historyRow(capID string, at time.Time, reported string) {
	e.t.Helper()
	if _, err := e.db.ExecContext(context.Background(),
		`INSERT INTO state_history (capability_id, ts, availability, reported) VALUES (?,?,?,?)`,
		capID, store.FormatTime(at), "available", reported); err != nil {
		e.t.Fatal(err)
	}
}

func historyURL(capID string, q url.Values) string {
	return "/api/v1/capabilities/" + capID + "/history?" + q.Encode()
}

func TestCapabilityHistory(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	dev, caps := e.simDevice("plug", capOf("plug.power", "power", devices.CapSwitch), capOf("plug.energy", "energy", devices.CapSensor))
	power, energy := caps["plug.power"], caps["plug.energy"]
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetCapability, TargetID: energy, Level: policy.LevelNone})

	now := time.Now().UTC()
	e.historyRow(power, now.Add(-2*time.Hour), `{"on":false}`)
	e.historyRow(power, now.Add(-30*time.Hour), `{"on":true}`) // outside the default 24 h
	e.historyRow(power, now.Add(-1*time.Hour), `{"on":true}`)
	e.historyRow(energy, now.Add(-1*time.Hour), `{"value":1}`)

	// Default range: last 24 h, oldest first.
	r := b.do("GET", "/api/v1/capabilities/"+power+"/history", nil)
	pts := listOf(r, "points")
	if r.status != 200 || len(pts) != 2 || pts[0]["reported"].(map[string]any)["on"] != false || pts[1]["reported"].(map[string]any)["on"] != true {
		t.Fatalf("default range: %d %s", r.status, r.raw)
	}
	if r.body["downsampled"] != false {
		t.Fatalf("downsampled: %s", r.raw)
	}
	// Explicit range reaches further back.
	q := url.Values{"from": {now.Add(-48 * time.Hour).Format(time.RFC3339)}, "to": {now.Format(time.RFC3339)}}
	if r := b.do("GET", historyURL(power, q), nil); r.status != 200 || len(listOf(r, "points")) != 3 {
		t.Fatalf("explicit range: %d %s", r.status, r.raw)
	}
	// No access, or no such capability: 404 either way.
	for _, id := range []string{energy, "nonexistent"} {
		if r := b.do("GET", "/api/v1/capabilities/"+id+"/history", nil); r.status != 404 || r.errCode() != CodeNotFound {
			t.Fatalf("history of %s: %d %s", id, r.status, r.raw)
		}
	}
	// Bad ranges.
	from := now.Add(-40 * 24 * time.Hour).Format(time.RFC3339)
	for name, q := range map[string]url.Values{
		"not a date": {"from": {"yesterday"}},
		"to < from":  {"from": {now.Format(time.RFC3339)}, "to": {now.Add(-time.Hour).Format(time.RFC3339)}},
		"> 31 days":  {"from": {from}, "to": {now.Format(time.RFC3339)}},
	} {
		if r := b.do("GET", historyURL(power, q), nil); r.status != 400 || r.errCode() != CodeInvalidInput {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	// Unauthenticated.
	if r := e.browser().do("GET", "/api/v1/capabilities/"+power+"/history", nil); r.status != 401 {
		t.Fatalf("anonymous: %d", r.status)
	}
}

func TestCapabilityHistoryDownsamples(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	dev, caps := e.simDevice("s", capOf("s.t", "temp", devices.CapSensor))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})
	id := caps["s.t"]
	now := time.Now().UTC()
	from := now.Add(-20 * time.Hour)
	err := e.db.Tx(context.Background(), func(tx *sql.Tx) error {
		for i := 0; i < 10_050; i++ {
			if _, err := tx.Exec(`INSERT INTO state_history (capability_id, ts, availability, reported) VALUES (?,?,?,?)`,
				id, store.FormatTime(from.Add(time.Duration(i)*time.Second)), "available", fmt.Sprintf(`{"v":%d}`, i)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"from": {from.Format(time.RFC3339)}, "to": {now.Format(time.RFC3339)}}
	r := b.do("GET", historyURL(id, q), nil)
	pts := listOf(r, "points")
	if r.status != 200 || r.body["downsampled"] != true || len(pts) == 0 || len(pts) > 10_000 {
		t.Fatalf("%d, downsampled=%v, %d points", r.status, r.body["downsampled"], len(pts))
	}
	if last := pts[len(pts)-1]["reported"].(map[string]any)["v"]; last != float64(10_049) {
		t.Fatalf("last point %v, want the final value", last)
	}
}

func TestCapabilityHistoryOfGroupIsEmpty(t *testing.T) {
	e := newEnv(t)
	b, uid := e.signedIn("anna", false)
	dev, caps := e.simDevice("l", capOf("l.sw", "sw", devices.CapSwitch))
	e.grant(policy.Grant{UserID: uid, Target: policy.TargetDevice, TargetID: dev, Level: policy.LevelView})
	g, err := e.devices.CreateGroup(context.Background(), "g", "", "switch", []string{caps["l.sw"]})
	if err != nil {
		t.Fatal(err)
	}
	var groupCap string
	if err := e.db.QueryRow(`SELECT id FROM capabilities WHERE device_id = ?`, g.ID).Scan(&groupCap); err != nil {
		t.Fatal(err)
	}
	r := b.do("GET", "/api/v1/capabilities/"+groupCap+"/history", nil)
	if r.status != 200 || len(listOf(r, "points")) != 0 {
		t.Fatalf("group history: %d %s", r.status, r.raw)
	}
}
