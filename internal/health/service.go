package health

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/plugins"
	"smarthome/internal/store"
)

// Scheduling of the checks.
const (
	checkInterval = 30 * time.Second
	// eventDelay: a relevant event triggers a check this much later, so a
	// burst of events causes one check.
	eventDelay = time.Second
	// minCheckGap: event-triggered checks are at least this far apart
	// (state floods must not turn into a check loop).
	minCheckGap = 5 * time.Second
	// dailyEvery: how often the day's values are written.
	dailyEvery  = 15 * time.Minute
	dailyKeep   = 30 // days, including today
	eventBuffer = 4096
)

// ProblemEvent is the payload of events.KindHealth published by the
// service when a problem opens (Opened) or is resolved.
type ProblemEvent struct {
	Opened  bool
	Problem Problem
}

// Config wires the service. DB, Devices and Bus are required; without
// Plugins, Admins or Audit their checks are skipped. Backup defaults to
// NoBackupInfo, Resources to the host's, Now to time.Now and Location
// (offline windows, days of the daily values) to time.Local.
type Config struct {
	DB      *store.DB
	Devices *devices.Registry
	Bus     *events.Bus
	Plugins PluginSource
	Admins  AdminSource
	Audit   ActionCounter
	Backup  BackupInfo
	// Extra are further sources of problems (see ProblemSource).
	Extra []ProblemSource
	// Resources measures disk (of DataDir) and memory.
	Resources Resources
	DataDir   string
	// DBPath is the database file; its size (with the WAL) is reported.
	DBPath string
	// DropCounters are counters of dropped events (bus, history writer);
	// an increase within the last hour raises events_dropped.
	DropCounters []func() uint64
	Now          func() time.Time
	Location     *time.Location
}

// Snapshot is the result of the last check: all problems (sorted, see
// SortProblems), the overall state and what the administrator's health
// page and the metrics show.
type Snapshot struct {
	CheckedAt time.Time
	Status    string
	Problems  []Problem
	Plugins   []plugins.PluginStatus
	Resources ResourceInfo
	// Capabilities counts the non-group capabilities per availability.
	Capabilities map[devices.Availability]int
	// AvailableRatio is the share of available capabilities among those
	// not expected offline now (1 without any).
	AvailableRatio float64
}

// Service runs the health checks. Create it with New; Run drives the
// checks, Check runs one.
type Service struct {
	cfg    Config
	now    func() time.Time
	loc    *time.Location
	res    Resources
	backup BackupInfo
	outage *OutageDetector

	checkMu sync.Mutex // one check at a time; guards the fields below
	// firstSeen: when a problem without a start in the data was first seen.
	firstSeen    map[string]time.Time
	dropLast     []uint64
	dropSince    time.Time // first drop of the current run
	dropLastAt   time.Time // last increase seen
	lookupLogged time.Time // last failed lookup logged

	// Owned by Run.
	lastDailyDay  string
	lastDailyTime time.Time

	mu   sync.RWMutex
	snap Snapshot

	insMu             sync.Mutex
	insFirst, insLast time.Time
	insIP             string

	counterMu    sync.Mutex
	commands     map[string]uint64 // result → count
	restarts     map[string]uint64 // plugin → restarts
	pluginStatus map[string]string // last status per plugin (restart counting)
}

// New creates the service.
func New(cfg Config) *Service {
	s := &Service{cfg: cfg, now: cfg.Now, loc: cfg.Location, res: cfg.Resources, backup: cfg.Backup,
		firstSeen: map[string]time.Time{}, dropLast: make([]uint64, len(cfg.DropCounters)),
		commands: map[string]uint64{}, restarts: map[string]uint64{}, pluginStatus: map[string]string{}}
	if s.now == nil {
		s.now = time.Now
	}
	if s.loc == nil {
		s.loc = time.Local
	}
	if s.res == nil {
		s.res = systemResources{}
	}
	if s.backup == nil {
		s.backup = NoBackupInfo{}
	}
	s.outage = NewOutageDetector(s.now)
	s.snap = Snapshot{Status: StatusOK, Capabilities: map[devices.Availability]int{}, AvailableRatio: 1}
	return s
}

// Snapshot returns the result of the last check.
func (s *Service) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snap
}

// RecordInsecureAccess notes a request that reached the core over plain
// HTTP through a trusted proxy from a public address (the API middleware
// calls it); it is reported for 24 h after the last occurrence.
func (s *Service) RecordInsecureAccess(clientIP string) {
	now := s.now()
	s.insMu.Lock()
	defer s.insMu.Unlock()
	if s.insLast.IsZero() || now.Sub(s.insLast) > insecureWindow {
		s.insFirst = now
	}
	s.insLast, s.insIP = now, clientIP
}

// CommandResult counts a command attempt by result (devices
// CommandConfig.OnResult; smarthome_commands_total).
func (s *Service) CommandResult(result string) {
	s.counterMu.Lock()
	s.commands[result]++
	s.counterMu.Unlock()
}

// Run checks every 30 s and shortly after relevant events (state, plugin
// status, device changes, unconfirmed commands) until ctx ends. The check
// only reads; writes (unconfirmed commands, daily values) are separate
// short statements.
func (s *Service) Run(ctx context.Context) {
	sub := s.cfg.Bus.SubscribeWithStats(eventBuffer,
		events.KindState, events.KindPluginStatus, events.KindHealth, events.KindDeviceChanged)
	defer sub.Cancel()
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	trigger := time.NewTimer(0) // the first check right away
	defer trigger.Stop()
	pending := true
	var last time.Time
	run := func() {
		last = time.Now()
		s.runCheck(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			if s.handleEvent(ctx, ev) && !pending {
				pending = true
				trigger.Reset(max(eventDelay, minCheckGap-time.Since(last)))
			}
		case <-ticker.C:
			run()
		case <-trigger.C:
			pending = false
			run()
		}
	}
}

func (s *Service) runCheck(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := s.Check(cctx); err != nil {
		if ctx.Err() == nil {
			slog.Error("health: check failed", "err", err)
		}
		return
	}
	now := s.now()
	day := now.In(s.loc).Format(time.DateOnly)
	if day != s.lastDailyDay || now.Sub(s.lastDailyTime) >= dailyEvery {
		if err := s.recordDaily(cctx); err != nil && ctx.Err() == nil {
			slog.Error("health: daily values failed", "err", err)
		}
	}
}

// handleEvent records what an event means for the checks and reports
// whether it should trigger one.
func (s *Service) handleEvent(ctx context.Context, ev events.Event) bool {
	switch p := ev.Payload.(type) {
	case ProblemEvent:
		return false // our own
	case devices.HealthEvent:
		if p.Problem != devices.HealthCommandUnconfirmed {
			return false
		}
		s.CommandResult("unconfirmed")
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := s.cfg.DB.ExecContext(wctx, `INSERT INTO health_unconfirmed (capability_id, ts) VALUES (?, ?)`,
			p.CapabilityID, store.FormatTime(s.now())); err != nil && ctx.Err() == nil {
			slog.Error("health: record unconfirmed command failed", "capability", p.CapabilityID, "err", err)
		}
		return true
	case plugins.StatusEvent:
		s.counterMu.Lock()
		// Every fall into backoff is followed by a restart.
		if p.Status == plugins.StatusBackoff && s.pluginStatus[p.PluginID] != plugins.StatusBackoff {
			s.restarts[p.PluginID]++
		}
		s.pluginStatus[p.PluginID] = p.Status
		s.counterMu.Unlock()
		return true
	}
	return ev.Kind == events.KindState || ev.Kind == events.KindDeviceChanged
}

// Check runs all checks once, stores the result (Snapshot) and publishes
// opened and resolved problems. It only reads from the database, outside
// any transaction.
func (s *Service) Check(ctx context.Context) error {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	now := s.now()
	caps, err := s.cfg.Devices.HealthSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("health: capabilities: %w", err)
	}
	unconf, err := s.unconfirmed(ctx, now)
	if err != nil {
		return fmt.Errorf("health: unconfirmed commands: %w", err)
	}
	seen := map[string]bool{}
	first := func(key string) time.Time {
		seen[key] = true
		if t, ok := s.firstSeen[key]; ok {
			return t
		}
		s.firstSeen[key] = now
		return now
	}
	dres := checkDevices(deviceInput{caps: caps, unconfirmed: unconf, now: now, loc: s.loc,
		unavailableSince: func(id string) time.Time { return first("observed_unavailable|" + id) }})

	pin, snapPlugins, resources := s.platformInput(ctx, now, caps)
	problems := append(dres.problems, checkPlatform(pin)...)
	s.observeOutages(caps, dres.exempt, s.outageEligible(pin, now), now)
	problems = append(problems, s.outage.Problems()...)
	for _, src := range s.cfg.Extra {
		problems = append(problems, src.Problems(ctx)...)
	}
	for i := range problems {
		if problems[i].Since.IsZero() {
			problems[i].Since = first(problems[i].key())
		}
	}
	maps.DeleteFunc(s.firstSeen, func(k string, _ time.Time) bool { return !seen[k] })
	SortProblems(problems)

	counts := map[devices.Availability]int{}
	considered, available := 0, 0
	for _, c := range caps {
		counts[c.Availability]++
		if dres.exempt[c.CapabilityID] {
			continue
		}
		considered++
		if c.Availability == devices.AvailAvailable {
			available++
		}
	}
	ratio := 1.0
	if considered > 0 {
		ratio = float64(available) / float64(considered)
	}

	s.mu.Lock()
	prev := s.snap.Problems
	s.snap = Snapshot{CheckedAt: now, Status: StatusOf(problems), Problems: problems, Plugins: snapPlugins,
		Resources: resources, Capabilities: counts, AvailableRatio: ratio}
	s.mu.Unlock()
	s.publishChanges(prev, problems)
	return nil
}

// outageSettle is how long a plugin must have been ready before its
// devices count for mass outages: right after a (core or plugin) start the
// plugin is still reporting its devices' first states.
const outageSettle = 2 * time.Minute

// outageEligible returns which plugins take part in mass outage detection
// (nil: all, when no plugin source is configured). A plugin that is not
// ready, disabled or ready for less than outageSettle is left out — its
// state is plugin_down's business, not a mass outage — and an outage open
// for it is dropped.
func (s *Service) outageEligible(pin platformInput, now time.Time) map[string]bool {
	if !pin.hasPlugins {
		return nil
	}
	ok := map[string]bool{}
	for _, p := range pin.plugins {
		if p.Enabled && p.Status == plugins.StatusReady && now.Sub(p.UpdatedAt) >= outageSettle {
			ok[p.ID] = true
		}
	}
	return ok
}

// observeOutages feeds the outage detector: a device counts as unavailable
// when all its capabilities that are not expected offline are; devices
// without any such capability are left out, as are devices of plugins not
// in eligible (unless eligible is nil).
func (s *Service) observeOutages(caps []devices.CapHealth, exempt, eligible map[string]bool, now time.Time) {
	type dev struct {
		plugin      string
		total, down int
		since       time.Time
	}
	byDev := map[string]*dev{}
	for _, c := range caps {
		if c.PluginID == "" || exempt[c.CapabilityID] || (eligible != nil && !eligible[c.PluginID]) {
			continue
		}
		d := byDev[c.DeviceID]
		if d == nil {
			d = &dev{plugin: c.PluginID}
			byDev[c.DeviceID] = d
		}
		d.total++
		if c.Availability == devices.AvailUnavailable {
			d.down++
			at := now
			if c.AvailabilitySince != nil {
				at = *c.AvailabilitySince
			}
			if at.After(d.since) {
				d.since = at
			}
		}
	}
	totals := map[string]int{}
	keep := map[string]map[string]bool{}
	for id, d := range byDev {
		totals[d.plugin]++
		if d.down == d.total {
			if keep[d.plugin] == nil {
				keep[d.plugin] = map[string]bool{}
			}
			keep[d.plugin][id] = true
		}
	}
	s.outage.SetTotals(totals)
	s.outage.retain(keep)
	for id, d := range byDev {
		s.outage.Observe(d.plugin, id, d.down != d.total, d.since)
	}
}

// platformInput gathers the platform signals; lookups that fail are logged
// and their checks skipped.
func (s *Service) platformInput(ctx context.Context, now time.Time, caps []devices.CapHealth) (platformInput, []plugins.PluginStatus, ResourceInfo) {
	in := platformInput{now: now, caps: map[string]pluginCaps{}}
	for _, c := range caps {
		if c.PluginID == "" {
			continue
		}
		pc := in.caps[c.PluginID]
		pc.total++
		if c.Availability == devices.AvailUnavailable {
			pc.unavailable++
		}
		in.caps[c.PluginID] = pc
	}
	var list []plugins.PluginStatus
	if s.cfg.Plugins != nil {
		list = s.cfg.Plugins.List(ctx)
		in.plugins, in.hasPlugins, in.isolated = list, true, s.cfg.Plugins.IsolationEnabled()
	}
	var res ResourceInfo
	if s.cfg.DataDir != "" {
		if free, total, err := s.res.Disk(s.cfg.DataDir); err == nil {
			res.DiskFreeBytes, res.DiskTotalBytes, in.diskKnown = free, total, true
		} else {
			s.logLookup("disk", err)
		}
	}
	res.MemoryBytes = s.res.Memory()
	if s.cfg.DBPath != "" {
		for _, p := range []string{s.cfg.DBPath, s.cfg.DBPath + "-wal"} {
			if fi, err := os.Stat(p); err == nil {
				res.DBBytes += fi.Size()
			}
		}
	}
	in.disk = res
	in.lastBackup, in.backupKnown = s.backup.LastBackup(ctx)
	if s.cfg.Admins != nil {
		admins, err := s.cfg.Admins.AdminsWithoutMFA(ctx)
		if err != nil {
			s.logLookup("admins", err)
		}
		in.admins = admins
	}
	if s.cfg.Audit != nil {
		n, err := s.cfg.Audit.CountActions(ctx, failedLoginActions, now.Add(-failedLoginsWindow))
		if err != nil {
			s.logLookup("failed logins", err)
		}
		in.failedLogins = n
	}
	s.insMu.Lock()
	in.insecureAt, in.insecureIP = s.insFirst, s.insIP
	if !s.insLast.IsZero() && now.Sub(s.insLast) > insecureWindow {
		in.insecureAt = time.Time{}
	}
	s.insMu.Unlock()
	in.droppedSince, in.droppedTotal = s.drops(now)
	return in, list, res
}

// drops tracks the drop counters: the start of the current run of drops
// (zero once a whole droppedWindow passed without one) and the total.
func (s *Service) drops(now time.Time) (time.Time, uint64) {
	var total uint64
	increased := false
	for i, f := range s.cfg.DropCounters {
		v := f()
		total += v
		if v > s.dropLast[i] {
			increased = true
		}
		s.dropLast[i] = v
	}
	if increased {
		if s.dropLastAt.IsZero() || now.Sub(s.dropLastAt) >= droppedWindow {
			s.dropSince = now
		}
		s.dropLastAt = now
	}
	if s.dropLastAt.IsZero() || now.Sub(s.dropLastAt) >= droppedWindow {
		return time.Time{}, total
	}
	return s.dropSince, total
}

// logLookup logs a failed lookup at most once a minute (the check runs
// every 30 s).
func (s *Service) logLookup(what string, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	now := time.Now()
	if now.Sub(s.lookupLogged) < time.Minute {
		return
	}
	s.lookupLogged = now
	slog.Warn("health: lookup failed, check skipped", "what", what, "err", err)
}

// unconfirmed loads the unconfirmed commands of the last 7 days per
// capability, with the sent commands of those unconfirmed within 24 h.
func (s *Service) unconfirmed(ctx context.Context, now time.Time) (map[string]unconfirmedStats, error) {
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT capability_id, COUNT(*), MIN(CASE WHEN ts >= ? THEN ts END)
		FROM health_unconfirmed WHERE ts >= ? GROUP BY capability_id`,
		store.FormatTime(now.Add(-unresponsiveFor)), store.FormatTime(now.Add(-failureRateWindow)))
	if err != nil {
		return nil, err
	}
	out := map[string]unconfirmedStats{}
	var recent []string
	for rows.Next() {
		var (
			id    string
			n     int
			first sql.NullString
		)
		if err := rows.Scan(&id, &n, &first); err != nil {
			rows.Close()
			return nil, err
		}
		u := unconfirmedStats{count: n}
		if first.Valid {
			if u.recent, err = store.ParseTime(first.String); err != nil {
				rows.Close()
				return nil, err
			}
			recent = append(recent, id)
		}
		out[id] = u
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(recent) == 0 || s.cfg.Audit == nil {
		return out, nil
	}
	sent, err := s.cfg.Audit.CountCommandsOK(ctx, recent, now.Add(-failureRateWindow))
	if err != nil {
		return nil, err
	}
	for id, n := range sent {
		u := out[id]
		u.total = n
		out[id] = u
	}
	return out, nil
}

// publishChanges publishes a ProblemEvent for every problem opened or
// resolved since the previous check. A problem whose severity changed is
// resolved with the old and opened with the new severity.
func (s *Service) publishChanges(prev, cur []Problem) {
	if s.cfg.Bus == nil {
		return
	}
	id := func(p Problem) string { return p.key() + "|" + p.Severity }
	before := map[string]bool{}
	for _, p := range prev {
		before[id(p)] = true
	}
	now := map[string]bool{}
	for _, p := range cur {
		now[id(p)] = true
	}
	for _, p := range prev {
		if !now[id(p)] {
			s.cfg.Bus.Publish(events.Event{Kind: events.KindHealth, Payload: ProblemEvent{Opened: false, Problem: p}})
		}
	}
	for _, p := range cur {
		if !before[id(p)] {
			s.cfg.Bus.Publish(events.Event{Kind: events.KindHealth, Payload: ProblemEvent{Opened: true, Problem: p}})
			if p.Kind == KindMassOutage {
				unavailable, _ := p.Detail["unavailable"].(int)
				total, _ := p.Detail["total"].(int)
				s.cfg.Bus.Publish(events.Event{Kind: events.KindHealth,
					Payload: MassOutage{PluginID: p.PluginID, Unavailable: unavailable, Total: total}})
			}
		}
	}
}

// DailyValue is one day of the 30-day history (Day: YYYY-MM-DD, server
// time zone).
type DailyValue struct {
	Day            string
	AvailableRatio float64
	Problems       int
}

// recordDaily writes today's values from the last check and removes
// values and unconfirmed commands that are no longer needed.
func (s *Service) recordDaily(ctx context.Context) error {
	snap := s.Snapshot()
	now := s.now()
	local := now.In(s.loc)
	day := local.Format(time.DateOnly)
	if _, err := s.cfg.DB.ExecContext(ctx, `INSERT INTO health_daily (day, available_ratio, problems) VALUES (?, ?, ?)
		ON CONFLICT(day) DO UPDATE SET available_ratio = excluded.available_ratio, problems = excluded.problems`,
		day, snap.AvailableRatio, len(snap.Problems)); err != nil {
		return err
	}
	cutoff := local.AddDate(0, 0, -(dailyKeep - 1)).Format(time.DateOnly)
	if _, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM health_daily WHERE day < ?`, cutoff); err != nil {
		return err
	}
	if _, err := s.cfg.DB.ExecContext(ctx, `DELETE FROM health_unconfirmed WHERE ts < ?`,
		store.FormatTime(now.Add(-failureRateWindow))); err != nil {
		return err
	}
	s.lastDailyDay, s.lastDailyTime = day, now
	return nil
}

// Daily returns the stored daily values, oldest first.
func (s *Service) Daily(ctx context.Context) ([]DailyValue, error) {
	rows, err := s.cfg.DB.QueryContext(ctx, `SELECT day, available_ratio, problems FROM health_daily ORDER BY day`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DailyValue{}
	for rows.Next() {
		var d DailyValue
		if err := rows.Scan(&d.Day, &d.AvailableRatio, &d.Problems); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Filter narrows a report: only problems of the area (device problems),
// the plugin or the kind. Zero fields do not filter.
type Filter struct {
	AreaID, PluginID, Kind string
}

// Viewer is who looks at the health state: administrators see everything;
// everyone else only device problems of capabilities Visible reports
// (level ≥ View), without plugin or platform data.
type Viewer struct {
	Admin   bool
	Visible func(capabilityID string) bool
}

// Count is a number of devices with problems per area or plugin.
type Count struct {
	ID      string
	Devices int
}

// Figures are the key figures of the administrator's health page.
type Figures struct {
	AvailableRatio float64
	Capabilities   map[devices.Availability]int
	ByArea         []Count
	ByPlugin       []Count
	Daily          []DailyValue
}

// AdminReport is the part of a report only administrators get.
type AdminReport struct {
	Plugins   []plugins.PluginStatus
	Resources ResourceInfo
	Figures   Figures
}

// Report is the health state as one viewer sees it. Status is the state of
// all problems the viewer may see (before Filter).
type Report struct {
	CheckedAt time.Time
	Status    string
	Problems  []Problem
	Admin     *AdminReport
}

// nonAdminDetail are the detail keys of device problems shown to
// non-administrators (nothing from plugins).
var nonAdminDetail = []string{"failure_rate", "battery", "linkquality", "last_seen_at", "stale_after_seconds"}

// visibleProblems returns the problems v may see; for non-administrators
// copies without plugin and with only nonAdminDetail.
func visibleProblems(snap Snapshot, v Viewer) []Problem {
	if v.Admin {
		return snap.Problems
	}
	var out []Problem
	for _, p := range snap.Problems {
		if !p.IsDevice() || v.Visible == nil || !v.Visible(p.CapabilityID) {
			continue
		}
		d := map[string]any{}
		for _, k := range nonAdminDetail {
			if val, ok := p.Detail[k]; ok {
				d[k] = val
			}
		}
		p.PluginID, p.Detail = "", d
		out = append(out, p)
	}
	return out
}

// Summary is the overall state and number of problems as v sees them (the
// WebSocket health message).
func (s *Service) Summary(v Viewer) (string, int) {
	ps := visibleProblems(s.Snapshot(), v)
	return StatusOf(ps), len(ps)
}

// Report returns the health state for v, filtered by f. The plugin filter
// applies to administrators only (others see no plugin data).
func (s *Service) Report(ctx context.Context, v Viewer, f Filter) (Report, error) {
	snap := s.Snapshot()
	visible := visibleProblems(snap, v)
	r := Report{CheckedAt: snap.CheckedAt, Status: StatusOf(visible), Problems: []Problem{}}
	for _, p := range visible {
		if f.AreaID != "" && (!p.IsDevice() || p.AreaID != f.AreaID) ||
			f.PluginID != "" && v.Admin && p.PluginID != f.PluginID ||
			f.Kind != "" && p.Kind != f.Kind {
			continue
		}
		r.Problems = append(r.Problems, p)
	}
	if !v.Admin {
		return r, nil
	}
	daily, err := s.Daily(ctx)
	if err != nil {
		return Report{}, err
	}
	r.Admin = &AdminReport{Plugins: snap.Plugins, Resources: snap.Resources, Figures: Figures{
		AvailableRatio: snap.AvailableRatio, Capabilities: snap.Capabilities,
		ByArea:   devicesPer(snap.Problems, func(p Problem) string { return p.AreaID }),
		ByPlugin: devicesPer(snap.Problems, func(p Problem) string { return p.PluginID }),
		Daily:    daily,
	}}
	if r.Admin.Plugins == nil {
		r.Admin.Plugins = []plugins.PluginStatus{}
	}
	return r, nil
}

// devicesPer counts the devices with device problems per key (area or
// plugin; "" for none), most devices first, then by key.
func devicesPer(ps []Problem, key func(Problem) string) []Count {
	devs := map[string]map[string]bool{}
	for _, p := range ps {
		if !p.IsDevice() {
			continue
		}
		k := key(p)
		if devs[k] == nil {
			devs[k] = map[string]bool{}
		}
		devs[k][p.DeviceID] = true
	}
	out := make([]Count, 0, len(devs))
	for k, d := range devs {
		out = append(out, Count{ID: k, Devices: len(d)})
	}
	slices.SortFunc(out, func(a, b Count) int {
		if a.Devices != b.Devices {
			return b.Devices - a.Devices
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}
