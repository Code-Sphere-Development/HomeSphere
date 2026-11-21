package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type backupAnswer struct {
	IEEE    string
	Model   string
	History []backupEntry
	Last    *restoreResult `json:"last_result"`
	Pending bool           `json:"pending_restore"`
}

func getBackups(t *testing.T, h *handler, ieee string) backupAnswer {
	t.Helper()
	var a backupAnswer
	if err := act(t, h, "settings_backups", map[string]any{"ieee": ieee}, &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func setSensitivity(t *testing.T, h *handler, v string) {
	t.Helper()
	if err := act(t, h, "set_settings", map[string]any{"ieee": fp300IEEE, "values": map[string]any{"presence_sensitivity": v}}, nil); err != nil {
		t.Fatal(err)
	}
}

func waitHistory(t *testing.T, h *handler, n int) backupAnswer {
	t.Helper()
	var a backupAnswer
	waitFor(t, "history", smallWait, func() bool { a = getBackups(t, h, fp300IEEE); return len(a.History) == n })
	return a
}

func rejoin(fake interface {
	Event(string, map[string]any)
}) {
	id := map[string]any{"friendly_name": fp300Name, "ieee_address": "0x" + fp300IEEE}
	fake.Event("device_leave", id)
	fake.Event("device_joined", id)
	fake.Event("device_interview", map[string]any{"friendly_name": fp300Name, "ieee_address": "0x" + fp300IEEE, "status": "successful"})
}

func TestSnapshotOnSetSettings(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	dir := t.TempDir()
	h, _ := startZigbee(t, br, levelManage, dir, 1)
	if a := getBackups(t, h, fp300IEEE); len(a.History) != 0 || a.Last != nil || a.Pending {
		t.Fatalf("before: %+v", a)
	}
	setSensitivity(t, h, "high")
	// The fake echoes the set as a state report, which triggers the snapshot.
	a := waitHistory(t, h, 1)
	if a.History[0].Values["presence_sensitivity"] != "high" || a.Model == "" || a.History[0].At == "" {
		t.Errorf("snapshot = %+v", a)
	}
	if !h.known(fp300IEEE) {
		t.Error("known does not see the backup")
	}
	p := filepath.Join(dir, "settings", fp300IEEE+".json")
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("file: %v %v", st, err)
	}
	var f map[string]any
	raw, _ := os.ReadFile(p)
	if json.Unmarshal(raw, &f) != nil || f["ieee"] != fp300IEEE {
		t.Errorf("file content %s", raw)
	}
	if rs := requestsOf(fake, fp300Name+"/set"); len(rs) != 1 {
		t.Errorf("sets: %v", rs)
	}
	// Same values again: no new entry.
	setSensitivity(t, h, "high")
	time.Sleep(300 * time.Millisecond)
	if a := getBackups(t, h, fp300IEEE); len(a.History) != 1 {
		t.Errorf("duplicate entry: %+v", a.History)
	}
	// A plugin restart keeps the backup known.
	h2, _ := startZigbee(t, br, levelManage, dir, 1)
	if !h2.known(fp300IEEE) || len(getBackups(t, h2, fp300IEEE).History) != 1 {
		t.Error("backup lost after restart")
	}
}

func TestHistoryCappedAtTen(t *testing.T) {
	dir := t.TempDir()
	var tick atomic.Int64
	s := loadBackups(dir, func() time.Time { return time.Unix(1_700_000_000+tick.Add(1), 0) })
	for i := 0; i < 13; i++ {
		if ok, err := s.snapshot(fp300IEEE, "m", map[string]any{"n": float64(i)}); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	f, err := s.read(fp300IEEE)
	if err != nil || len(f.History) != maxHistory {
		t.Fatalf("%d entries, %v", len(f.History), err)
	}
	if f.History[0].Values["n"] != 12.0 || f.History[9].Values["n"] != 3.0 || f.History[0].At <= f.History[1].At {
		t.Errorf("order: first %v last %v", f.History[0], f.History[9])
	}
	if ok, _ := s.snapshot(fp300IEEE, "m", map[string]any{"n": 12.0}); ok {
		t.Error("unchanged values were stored")
	}
	if ok, _ := s.snapshot(fp300IEEE, "m", map[string]any{}); ok {
		t.Error("empty values were stored")
	}
	for _, bad := range []string{"../x", "ab", "00158d00998877zz", "0x00158d0099887766", ""} {
		if _, err := s.snapshot(bad, "m", map[string]any{"a": 1}); err == nil {
			t.Errorf("IEEE %q accepted", bad)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "settings"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp") {
			t.Errorf("temporary file left: %s", e.Name())
		}
	}
}

func TestAutoRestoreOnRejoin(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	h, _ := startZigbee(t, br, levelManage, t.TempDir(), 1)
	setSensitivity(t, h, "high")
	waitHistory(t, h, 1)
	// The device lost its settings (factory reset on re-pairing).
	fake.Report(fp300Name, map[string]any{"presence_sensitivity": "low"})
	rejoin(fake)
	waitFor(t, "the restore", smallWait, func() bool { return len(requestsOf(fake, fp300Name+"/set")) == 2 })
	if p := string(requestsOf(fake, fp300Name+"/set")[1].Payload); p != `{"presence_sensitivity":"high"}` {
		t.Errorf("restore sent %s", p)
	}
	var a backupAnswer
	waitFor(t, "the result", smallWait, func() bool { a = getBackups(t, h, fp300IEEE); return a.Last != nil })
	if len(a.Last.Restored) != 1 || a.Last.Restored[0] != "presence_sensitivity" || len(a.Last.Rejected) != 0 || a.Last.At == "" || a.Pending {
		t.Errorf("result = %+v", a.Last)
	}
	if _, err := os.Stat(filepath.Join(h.dataDir, "settings", fp300IEEE+".result.json")); err != nil {
		t.Error(err)
	}
	// The reset defaults reported meanwhile must not have replaced the stored values.
	if a.History[0].Values["presence_sensitivity"] != "high" {
		t.Errorf("history = %+v", a.History)
	}
}

func TestRestorePartialRejection(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	dir := t.TempDir()
	// A backup with one value the device accepts, one it rejects and one
	// property it does not have (an older model's setting).
	f := backupFile{IEEE: fp300IEEE, Model: "x", History: []backupEntry{{At: "2026-01-01T00:00:00.000Z",
		Values: map[string]any{"presence_sensitivity": "extreme", "led": true, "other": "x"}},
		{At: "2025-01-01T00:00:00.000Z", Values: map[string]any{"presence_sensitivity": "high", "gone": 1.0}}}}
	if err := writeJSONFile(filepath.Join(dir, "settings", fp300IEEE+".json"), f); err != nil {
		t.Fatal(err)
	}
	h, _ := startZigbee(t, br, levelManage, dir, 1)
	var res restoreResult
	if err := act(t, h, "restore_settings", map[string]any{"ieee": fp300IEEE, "at": "2025-01-01T00:00:00.000Z"}, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Restored) != 1 || res.Restored[0] != "presence_sensitivity" || len(res.Rejected) != 1 || res.Rejected[0].Property != "gone" {
		t.Fatalf("result = %+v", res)
	}
	waitFor(t, "the set", smallWait, func() bool { return len(requestsOf(fake, fp300Name+"/set")) == 1 })
	if p := string(requestsOf(fake, fp300Name+"/set")[0].Payload); p != `{"presence_sensitivity":"high"}` {
		t.Errorf("sent %s", p)
	}
	// The newest entry: the invalid value and the unknown properties are rejected, nothing is sent.
	if err := act(t, h, "restore_settings", map[string]any{"ieee": fp300IEEE}, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Restored) != 0 || len(res.Rejected) != 3 || res.Rejected[0].Property != "led" || res.Rejected[1].Property != "other" || res.Rejected[2].Property != "presence_sensitivity" {
		t.Errorf("rejections = %+v", res)
	}
	if a := getBackups(t, h, fp300IEEE); a.Last == nil || len(a.Last.Rejected) != 3 {
		t.Errorf("last result = %+v", a.Last)
	}
	if err := act(t, h, "restore_settings", map[string]any{"ieee": fp300IEEE, "at": "nope"}, nil); errCode(err) != "unknown_backup" {
		t.Errorf("unknown at: %v", err)
	}
	if err := act(t, h, "restore_settings", map[string]any{"ieee": h2IEEE}, nil); errCode(err) != "unknown_device" {
		t.Errorf("unknown device: %v", err)
	}
}

func TestRestoreNeedsManageAndBackup(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	dir := t.TempDir()
	f := backupFile{IEEE: fp300IEEE, History: []backupEntry{{At: "2026-01-01T00:00:00.000Z", Values: map[string]any{"presence_sensitivity": "high"}}}}
	if err := writeJSONFile(filepath.Join(dir, "settings", fp300IEEE+".json"), f); err != nil {
		t.Fatal(err)
	}
	h, _ := startZigbee(t, br, levelControl, dir, 1)
	if err := act(t, h, "restore_settings", map[string]any{"ieee": fp300IEEE}, nil); errCode(err) != "level_too_low" {
		t.Errorf("manual restore at control: %v", err)
	}
	// Automatic restore also does not write at level control.
	rejoin(fake)
	time.Sleep(500 * time.Millisecond)
	if rs := requestsOf(fake, fp300Name+"/set"); len(rs) != 0 {
		t.Errorf("a device was written at level control: %v", rs)
	}
	h2, _ := startZigbee(t, br, levelManage, t.TempDir(), 1)
	if err := act(t, h2, "restore_settings", map[string]any{"ieee": fp300IEEE}, nil); errCode(err) != "no_backup" {
		t.Errorf("no backup: %v", err)
	}
	if err := act(t, h2, "settings_backups", map[string]any{"ieee": "../etc"}, nil); errCode(err) != "invalid_payload" {
		t.Errorf("path traversal: %v", err)
	}
}

func rejoinWithMode(t *testing.T, mode string) (*handler, func() int) {
	t.Helper()
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	dir := t.TempDir()
	f := backupFile{IEEE: fp300IEEE, History: []backupEntry{{At: "2026-01-01T00:00:00.000Z", Values: map[string]any{"presence_sensitivity": "high"}}}}
	if err := writeJSONFile(filepath.Join(dir, "settings", fp300IEEE+".json"), f); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"mode": "external", "level": levelManage, "mqtt_url": br.url,
		"mqtt_username": br.user, "mqtt_password": br.pass, "restore_settings": mode})
	out := &recSink{}
	h := &handler{dataDir: dir}
	ctx, cancel := context.WithCancel(context.Background())
	if err := h.start(ctx, out, nil, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); h.stop() })
	waitFor(t, "devices", smallWait, func() bool { return len(h.b.snapshotDevices()) >= 1 })
	rejoin(fake)
	time.Sleep(600 * time.Millisecond)
	return h, func() int { return len(requestsOf(fake, fp300Name+"/set")) }
}

func TestAskModeMarksPending(t *testing.T) {
	h, sets := rejoinWithMode(t, "ask")
	waitFor(t, "pending", smallWait, func() bool { return getBackups(t, h, fp300IEEE).Pending })
	if sets() != 0 {
		t.Error("ask mode wrote settings")
	}
	var st struct {
		Joined []struct {
			IEEE           string
			PendingRestore bool `json:"pending_restore"`
			Known          bool
		}
	}
	if err := act(t, h, "pairing_status", nil, &st); err != nil || len(st.Joined) != 1 || !st.Joined[0].PendingRestore || !st.Joined[0].Known {
		t.Errorf("pairing_status: %+v %v", st, err)
	}
	// Daily snapshots wait: the device reports defaults until restored.
	h.snapshotAll()
	if a := getBackups(t, h, fp300IEEE); len(a.History) != 1 {
		t.Errorf("snapshot while pending: %+v", a.History)
	}
	// Restoring clears the mark.
	if err := act(t, h, "restore_settings", map[string]any{"ieee": fp300IEEE}, nil); err != nil {
		t.Fatal(err)
	}
	if a := getBackups(t, h, fp300IEEE); a.Pending || a.Last == nil || len(a.Last.Restored) != 1 {
		t.Errorf("after restore: %+v", a)
	}
	waitFor(t, "the set", smallWait, func() bool { return sets() == 1 })
}

func TestOffModeDoesNothing(t *testing.T) {
	h, sets := rejoinWithMode(t, "off")
	if sets() != 0 {
		t.Error("off mode wrote settings")
	}
	if a := getBackups(t, h, fp300IEEE); a.Pending || a.Last != nil {
		t.Errorf("off mode: %+v", a)
	}
}

func TestDailySnapshot(t *testing.T) {
	br := startTestBroker(t)
	fake := startFake(t, br, "aqara_fp300")
	h, _ := startZigbee(t, br, levelManage, t.TempDir(), 1)
	h.snapshotAll() // no values reported yet: nothing to store
	if a := getBackups(t, h, fp300IEEE); len(a.History) != 0 {
		t.Fatalf("empty snapshot stored: %+v", a)
	}
	fake.Report(fp300Name, map[string]any{"presence_sensitivity": "low"})
	waitFor(t, "state", smallWait, func() bool {
		d, _ := h.device(fp300IEEE)
		return d.raw["presence_sensitivity"] == "low"
	})
	h.snapshotAll()
	h.snapshotAll() // unchanged: no second entry
	if a := getBackups(t, h, fp300IEEE); len(a.History) != 1 || a.History[0].Values["presence_sensitivity"] != "low" {
		t.Errorf("history = %+v", a.History)
	}
	fake.Report(fp300Name, map[string]any{"presence_sensitivity": "high"})
	waitFor(t, "state", smallWait, func() bool {
		d, _ := h.device(fp300IEEE)
		return d.raw["presence_sensitivity"] == "high"
	})
	h.snapshotAll()
	if a := getBackups(t, h, fp300IEEE); len(a.History) != 2 || a.History[0].Values["presence_sensitivity"] != "high" {
		t.Errorf("history = %+v", a.History)
	}
}

func TestRunPeriodic(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var n atomic.Int32
	done := make(chan struct{})
	go func() { runPeriodic(ctx, 20*time.Millisecond, 20*time.Millisecond, func() { n.Add(1) }); close(done) }()
	waitFor(t, "three runs", smallWait, func() bool { return n.Load() >= 3 })
	cancel()
	select {
	case <-done:
	case <-time.After(smallWait):
		t.Fatal("runPeriodic did not stop")
	}
}
