package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// Settings backup (design §7.5): the values of a device's config exposes
// are kept per IEEE in <data>/settings/<ieee>.json (newest first, at most
// maxHistory entries) and written back when a known device joins again.
//
// Zigbee2MQTT does not confirm a <name>/set. A snapshot after set_settings
// is therefore taken once the device's reported state shows the new values
// (a later state report), not when the message is published; if the device
// never reports them, the daily snapshot catches up.
const (
	settingsDir        = "settings"
	maxHistory         = 10
	backupTimeLayout   = "2006-01-02T15:04:05.000Z" // fixed width, UTC
	firstSnapshotDelay = 10 * time.Minute
	snapshotInterval   = 24 * time.Hour
	defaultRestoreWait = 30 * time.Second
	restorePoll        = 250 * time.Millisecond
	defaultJoinTimeout = 10 * time.Minute

	restoreAuto = "auto"
	restoreAsk  = "ask"
	restoreOff  = "off"
)

// Joining known devices: waiting for the interview, then restoring.
const (
	joinAwaitInterview = iota + 1
	joinRestoring
)

// ieeeFileRE is the only form of IEEE addresses used in file names (the
// normalized hex form), so a name can never leave the settings directory.
var ieeeFileRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

type backupEntry struct {
	At     string         `json:"at"`
	Values map[string]any `json:"values"`
}

type backupFile struct {
	IEEE    string        `json:"ieee"`
	Model   string        `json:"model"`
	History []backupEntry `json:"history"`
	// PendingRestore: the device joined again and restore_settings is "ask".
	PendingRestore bool `json:"pending_restore,omitempty"`
}

type rejection struct {
	Property string `json:"property"`
	Error    string `json:"error"`
}

// restoreResult is the outcome of a restore, kept in <ieee>.result.json.
type restoreResult struct {
	Restored []string    `json:"restored"`
	Rejected []rejection `json:"rejected"`
	At       string      `json:"at"`
	// NotAttempted is the reason nothing was written (the restore stays due).
	NotAttempted string `json:"not_attempted,omitempty"`
}

// backupStore keeps the backup files. An empty dir disables it (nothing is
// written, nothing is known). It never calls into the bridge, so it may be
// used while the bridge's lock is held.
type backupStore struct {
	mu     sync.Mutex
	dir    string
	now    func() time.Time
	known  map[string]bool           // IEEEs with a backup file
	expect map[string]map[string]any // after set_settings: values to see reported
	joined map[string]int            // known devices that joined again
	pend   map[string]bool           // devices with a restore due (mirrors pending_restore of the files)
	seq    map[string]uint64         // join counter per device (stale timeouts)
	mode   string                    // restore_settings (own lock: the bridge calls onPairEvent with its lock held)
}

// loadBackups indexes the existing backup files of <dataDir>/settings.
func loadBackups(dataDir string, now func() time.Time) *backupStore {
	s := &backupStore{now: now, known: map[string]bool{}, expect: map[string]map[string]any{}, joined: map[string]int{}, pend: map[string]bool{}, seq: map[string]uint64{}}
	if dataDir == "" {
		return s
	}
	s.dir = filepath.Join(dataDir, settingsDir)
	entries, _ := os.ReadDir(s.dir)
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && ieeeFileRE.MatchString(id) {
			s.known[id] = true
			var f backupFile
			if readJSONFile(filepath.Join(s.dir, e.Name()), &f) == nil && f.PendingRestore {
				s.pend[id] = true
			}
		}
	}
	return s
}

func (s *backupStore) enabled() bool { return s.dir != "" }

func (s *backupStore) path(ieee, suffix string) (string, error) {
	if !ieeeFileRE.MatchString(ieee) {
		return "", pluginsdk.Errorf("invalid_payload", "%q is not a Zigbee IEEE address", ieee)
	}
	return filepath.Join(s.dir, ieee+suffix), nil
}

func (s *backupStore) has(ieee string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.known[ieee]
}

// readFile reads a JSON file; a missing one leaves v untouched.
func readJSONFile(path string, v any) error {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// writeJSONFile writes atomically (temporary file, then rename), mode 0600.
func writeJSONFile(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// load returns the backup file of a device (empty if there is none).
func (s *backupStore) load(ieee string) (backupFile, error) {
	f := backupFile{IEEE: ieee, History: []backupEntry{}}
	if !s.enabled() {
		return f, nil
	}
	p, err := s.path(ieee, ".json")
	if err != nil {
		return f, err
	}
	if err := readJSONFile(p, &f); err != nil {
		return backupFile{IEEE: ieee, History: []backupEntry{}}, err
	}
	if f.History == nil {
		f.History = []backupEntry{}
	}
	f.IEEE = ieee
	return f, nil
}

func (s *backupStore) save(f backupFile) error {
	p, err := s.path(f.IEEE, ".json")
	if err != nil {
		return err
	}
	if err := writeJSONFile(p, f); err != nil {
		return err
	}
	s.known[f.IEEE] = true
	return nil
}

func (s *backupStore) read(ieee string) (backupFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(ieee)
}

func (s *backupStore) lastResult(ieee string) (*restoreResult, error) {
	if !s.enabled() {
		return nil, nil
	}
	p, err := s.path(ieee, ".result.json")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var r restoreResult
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &r)
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// snapshot adds the values as the newest entry unless they equal it; false
// if nothing was written.
func (s *backupStore) snapshot(ieee, model string, values map[string]any) (bool, error) {
	if !s.enabled() || len(values) == 0 {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load(ieee)
	if err != nil {
		return false, err
	}
	if len(f.History) > 0 && reflect.DeepEqual(f.History[0].Values, values) {
		return false, nil
	}
	f.Model = model
	f.History = append([]backupEntry{{At: s.now().UTC().Format(backupTimeLayout), Values: values}}, f.History...)
	if len(f.History) > maxHistory {
		f.History = f.History[:maxHistory]
	}
	return true, s.save(f)
}

// finishRestore stores the result; clear also drops the pending mark (the
// restore was attempted), otherwise the restore stays due.
func (s *backupStore) finishRestore(ieee string, r restoreResult, clear bool) error {
	p, err := s.path(ieee, ".result.json")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writeJSONFile(p, r); err != nil {
		return err
	}
	if !clear {
		return nil
	}
	f, err := s.load(ieee)
	if err != nil {
		return err
	}
	delete(s.pend, ieee)
	if !f.PendingRestore {
		return nil
	}
	f.PendingRestore = false
	return s.save(f)
}

func (s *backupStore) setPending(ieee string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setPendingLocked(ieee)
}

func (s *backupStore) setPendingLocked(ieee string) error {
	f, err := s.load(ieee)
	if err != nil {
		return err
	}
	f.PendingRestore = true
	s.pend[ieee] = true
	return s.save(f)
}

func (s *backupStore) pending(ieee string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pend[ieee]
}

// holding reports whether snapshots of the device must wait: it joined
// again and its stored values are not written back yet, so what it reports
// now are factory defaults.
func (s *backupStore) holding(ieee string) bool {
	s.mu.Lock()
	joined := s.joined[ieee] != 0
	s.mu.Unlock()
	return joined || s.pending(ieee)
}

func (s *backupStore) expectValues(ieee string, values map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expect[ieee] = values
}

func (s *backupStore) expecting(ieee string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.expect[ieee]
	return ok
}

// settled reports whether the reported state shows every expected value; if
// so the expectation is dropped.
func (s *backupStore) settled(ieee string, raw map[string]any) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	want, ok := s.expect[ieee]
	if !ok {
		return false
	}
	for p, v := range want {
		if !sameValue(raw[p], v) {
			return false
		}
	}
	delete(s.expect, ieee)
	return true
}

// --- snapshots ---

// currentValues returns the settings the device reported.
func currentValues(fields []settingField) map[string]any {
	out := map[string]any{}
	for _, f := range fields {
		if f.Value != nil {
			out[f.Property] = f.Value
		}
	}
	return out
}

// snapshotDevice stores the device's current setting values if they changed.
func (h *handler) snapshotDevice(ieee string) {
	if !h.backups.enabled() || h.backups.holding(ieee) {
		return
	}
	d, fields, err := h.deviceSettings(ieee)
	if err != nil {
		return
	}
	model := d.dev.ModelID
	if d.dev.Definition != nil && d.dev.Definition.Model != "" {
		model = d.dev.Definition.Model
	}
	if _, err := h.backups.snapshot(ieee, model, currentValues(fields)); err != nil {
		h.out.Logf("warn", "settings backup of %s failed: %v", ieee, err)
	}
}

// snapshotAll is the daily run over every device.
func (h *handler) snapshotAll() {
	for _, d := range h.b.snapshotDevices() {
		h.snapshotDevice(d.ieee)
	}
}

// checkExpected takes the snapshot after set_settings once the device
// reports the new values.
func (h *handler) checkExpected(ieee string) {
	d, err := h.device(ieee)
	if err != nil {
		return
	}
	if h.backups.settled(ieee, d.raw) {
		h.snapshotDevice(ieee)
	}
}

// runPeriodic calls fn after first, then every interval, until ctx ends.
func runPeriodic(ctx context.Context, first, every time.Duration, fn func()) {
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			fn()
			t.Reset(every)
		}
	}
}

// --- restore ---

func (s *backupStore) setMode(mode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mode = mode
}

// restoreMode is the configured restore_settings (auto by default); the
// caller holds s.mu or calls it through the handler.
func (s *backupStore) restoreModeLocked() string {
	if s.mode == "" {
		return restoreAuto
	}
	return s.mode
}

func (h *handler) restoreMode() string {
	h.backups.mu.Lock()
	defer h.backups.mu.Unlock()
	return h.backups.restoreModeLocked()
}

// onPairEvent follows known devices through joining and interviewing; it is
// called with the bridge locked, so it only records and starts goroutines.
// A joined device whose interview does not succeed (failed, or no result
// within joinTimeout) is released again but keeps its restore due, so the
// next successful interview or a manual restore still applies it and its
// snapshots stay held.
func (h *handler) onPairEvent(typ, ieee, status string) {
	s := h.backups
	s.mu.Lock()
	defer s.mu.Unlock()
	switch typ {
	case "device_joined":
		if s.known[ieee] && s.restoreModeLocked() != restoreOff && s.joined[ieee] == 0 {
			s.joined[ieee] = joinAwaitInterview
			s.seq[ieee]++
			n := s.seq[ieee]
			timeout := h.joinTimeout
			if timeout == 0 {
				timeout = defaultJoinTimeout
			}
			time.AfterFunc(timeout, func() { h.joinTimedOut(ieee, n) })
		}
	case "device_leave":
		if s.joined[ieee] == joinAwaitInterview {
			delete(s.joined, ieee)
		}
	case "device_interview":
		switch {
		case status == "successful" && s.joined[ieee] == 0 && s.pend[ieee] && s.restoreModeLocked() == restoreAuto:
			s.joined[ieee] = joinRestoring // a restore still due, e.g. after a failed interview
			go h.restoreAfterJoin(ieee)
		case status == "successful" && s.joined[ieee] == joinAwaitInterview:
			s.joined[ieee] = joinRestoring
			go h.restoreAfterJoin(ieee)
		case status == "failed" && s.joined[ieee] == joinAwaitInterview:
			delete(s.joined, ieee)
			h.dueLocked(ieee, "interview failed")
		}
	}
}

// dueLocked keeps a restore due after the device could not be restored now.
func (h *handler) dueLocked(ieee, why string) {
	if err := h.backups.setPendingLocked(ieee); err != nil {
		h.out.Logf("warn", "marking the restore of %s failed: %v", ieee, err)
		return
	}
	h.out.Logf("warn", "%s: settings not restored yet (%s); restore stays pending", ieee, why)
}

func (h *handler) joinTimedOut(ieee string, n uint64) {
	s := h.backups
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seq[ieee] == n && s.joined[ieee] == joinAwaitInterview {
		delete(s.joined, ieee)
		h.dueLocked(ieee, "no successful interview")
	}
}

func (h *handler) restoreAfterJoin(ieee string) {
	defer func() {
		h.backups.mu.Lock()
		delete(h.backups.joined, ieee)
		h.backups.mu.Unlock()
	}()
	f, err := h.backups.read(ieee)
	if err != nil || len(f.History) == 0 {
		return
	}
	switch h.restoreMode() {
	case restoreAsk:
		if err := h.backups.setPending(ieee); err != nil {
			h.out.Logf("warn", "marking the restore of %s failed: %v", ieee, err)
			return
		}
		h.out.Logf("info", "%s joined again; its stored settings can be restored", ieee)
	case restoreAuto:
		if h.b.currentLevel() != levelManage {
			// No write to the device, but keep the restore due: snapshots stay
			// held and defaults never become the newest entry.
			if err := h.backups.setPending(ieee); err != nil {
				h.out.Logf("warn", "marking the restore of %s failed: %v", ieee, err)
			}
			h.out.Logf("warn", "%s joined again; its settings are not restored at level %s (needs %s), restore stays pending", ieee, h.b.currentLevel(), levelManage)
			return
		}
		wait := h.restoreWait
		if wait == 0 {
			wait = defaultRestoreWait
		}
		if _, err := h.restoreEntry(ieee, f.History[0], wait); err != nil {
			h.out.Logf("warn", "restoring the settings of %s failed: %v", ieee, err)
			if err := h.backups.setPending(ieee); err != nil {
				h.out.Logf("warn", "marking the restore of %s failed: %v", ieee, err)
			}
		}
	}
}

// restoreEntry writes a stored entry back. Properties the device no longer
// has or whose value it rejects (unknown_setting, invalid_value) are listed
// as rejected; the rest goes out in one set. Zigbee2MQTT gives no answer to
// a set, so only what the plugin can check counts as rejected. For a device
// that just joined, wait gives Zigbee2MQTT time to list its exposes.
func (h *handler) restoreEntry(ieee string, e backupEntry, wait time.Duration) (restoreResult, error) {
	deadline := time.Now().Add(wait)
	var d deviceSnapshot
	var fields []settingField
	for {
		var err error
		d, fields, err = h.deviceSettings(ieee)
		if err == nil && len(fields) > 0 {
			break
		}
		if !time.Now().Before(deadline) {
			if err != nil {
				return restoreResult{}, err
			}
			break
		}
		select {
		case <-h.ctx.Done():
			return restoreResult{}, h.ctx.Err()
		case <-time.After(restorePoll):
		}
	}
	notAttempted := func(reason string) (restoreResult, error) {
		r := restoreResult{Restored: []string{}, Rejected: []rejection{}, At: h.backups.now().UTC().Format(backupTimeLayout), NotAttempted: reason}
		if err := h.backups.finishRestore(ieee, r, false); err != nil {
			h.out.Logf("warn", "saving the restore result of %s failed: %v", ieee, err)
		}
		return r, pluginsdk.Errorf("not_attempted", "the settings were not restored: %s", reason)
	}
	if len(fields) == 0 {
		return notAttempted("the device's settings are not known yet (no exposes)")
	}
	byProp := map[string]settingField{}
	for _, f := range fields {
		byProp[f.Property] = f
	}
	props := make([]string, 0, len(e.Values))
	for p := range e.Values {
		props = append(props, p)
	}
	slices.Sort(props)
	res := restoreResult{Restored: []string{}, Rejected: []rejection{}, At: h.backups.now().UTC().Format(backupTimeLayout)}
	payload := map[string]any{}
	for _, p := range props {
		f, ok := byProp[p]
		if !ok {
			res.Rejected = append(res.Rejected, rejection{p, "not a setting of this device"})
			continue
		}
		v, err := f.coerce(e.Values[p])
		if err != nil {
			res.Rejected = append(res.Rejected, rejection{p, err.Error()})
			continue
		}
		payload[p] = v
	}
	if len(payload) > 0 {
		if err := h.publishSet(d.dev.FriendlyName, payload); err != nil {
			return notAttempted(err.Error()) // nothing was sent
		}
		for _, p := range props {
			if _, ok := payload[p]; ok {
				res.Restored = append(res.Restored, p)
			}
		}
	}
	if err := h.backups.finishRestore(ieee, res, true); err != nil {
		h.out.Logf("warn", "saving the restore result of %s failed: %v", ieee, err)
	}
	h.out.Logf("info", "%s: %d settings restored, %d rejected", ieee, len(res.Restored), len(res.Rejected))
	for _, r := range res.Rejected {
		h.out.Logf("warn", "%s: setting %s rejected: %s", ieee, r.Property, r.Error)
	}
	return res, nil
}

// --- actions ---

func (h *handler) actionSettingsBackups(_ context.Context, raw json.RawMessage) (any, error) {
	var a ieeeArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	ieee := normalizeIEEE(a.IEEE)
	f, err := h.backups.read(ieee)
	if err != nil {
		return nil, backupError(err)
	}
	last, err := h.backups.lastResult(ieee)
	if err != nil {
		return nil, backupError(err)
	}
	return map[string]any{"ieee": ieee, "model": f.Model, "history": f.History, "last_result": last, "pending_restore": f.PendingRestore}, nil
}

func (h *handler) actionRestoreSettings(_ context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		IEEE string `json:"ieee"`
		At   string `json:"at"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	d, err := h.device(a.IEEE)
	if err != nil {
		return nil, err
	}
	f, err := h.backups.read(d.ieee)
	if err != nil {
		return nil, backupError(err)
	}
	if len(f.History) == 0 {
		return nil, pluginsdk.Errorf("no_backup", "there is no settings backup of %s", d.dev.FriendlyName)
	}
	entry := f.History[0]
	if a.At != "" {
		i := slices.IndexFunc(f.History, func(e backupEntry) bool { return e.At == a.At })
		if i < 0 {
			return nil, pluginsdk.Errorf("unknown_backup", "no backup from %s", a.At)
		}
		entry = f.History[i]
	}
	return h.restoreEntry(d.ieee, entry, 0)
}

func backupError(err error) error {
	var pe *pluginsdk.Error
	if errors.As(err, &pe) {
		return err
	}
	return pluginsdk.Errorf("backup_error", "%s", strings.TrimSpace(fmt.Sprint(err)))
}
