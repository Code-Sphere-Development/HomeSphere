// Package plugins runs plugins: it discovers their manifests, starts each
// enabled plugin as a separate process (through a Launcher), serves the
// plugin protocol (proto/plugin/v1) on one Unix socket per plugin, restarts
// crashed plugins with backoff and routes commands, actions and snapshots
// to them. Device reports go into devices.Registry under the plugin's ID,
// which the core takes from the socket a session arrived on.
package plugins

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
	"smarthome/internal/dashboards"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/secrets"
	"smarthome/internal/settings"
	"smarthome/internal/store"
)

// HostConfig configures a Host.
type HostConfig struct {
	// BundledDirs, ManualDirs and MarketDir are searched for plugins, in
	// this order: every subdirectory holding a plugin.yaml is one plugin,
	// and the first directory wins for duplicate IDs. The directory decides
	// a plugin's Origin. In MarketDir only a subdirectory named like the
	// plugin's ID counts (not <id>.prev, <id>.new), as for the launcher.
	BundledDirs []string
	ManualDirs  []string
	MarketDir   string // "": none
	// RunDir holds the sockets (<RunDir>/<id>.sock), usually <data>/run/plugins.
	RunDir string
	// DataDir holds the plugins' private data directories (<DataDir>/<id>).
	DataDir string
	// Dev passes debug log lines of plugins on (otherwise dropped).
	Dev bool
	// DB stores the plugins table (required).
	DB *store.DB
	// Settings provides the plugin_* settings; nil uses the defaults.
	Settings *settings.Service
}

// Plugin states (PluginStatus.Status).
const (
	StatusDisabled = "disabled" // not enabled by an administrator
	StatusStarting = "starting" // process started, waiting for Ready
	StatusReady    = "ready"    // connected and accepting requests
	StatusBackoff  = "backoff"  // failed, waiting to be restarted
	StatusStopped  = "stopped"  // enabled but not running (core stopping)
	StatusFailed   = "failed"   // cannot be run at all (see LastError)
)

// PluginStatus is a plugin as listed for administrators.
type PluginStatus struct {
	ID          string
	Name        LocalizedText
	Version     string
	Builtin     bool
	Origin      Origin
	Enabled     bool
	Status      string
	LastError   string
	Restarts24h int
	UpdatedAt   time.Time
	Manifest    Manifest
}

// StatusEvent is the payload of events.KindPluginStatus.
type StatusEvent struct {
	PluginID, Status, LastError string
}

// ProviderPluginID names the plugin (tasks.PluginEvent).
func (e StatusEvent) ProviderPluginID() string { return e.PluginID }

// plugin is the host's state of one discovered plugin. All fields but man
// are guarded by Host.mu.
type plugin struct {
	man    Manifest
	origin Origin

	enabled   bool
	status    string
	lastError string
	updatedAt time.Time
	restarts  restartLog
	crashes   crashLog
	sup       *supervisor
	// stopping is the done channel of a supervisor Stopped cancelled,
	// until someone saw it closed; nil if there is none.
	stopping <-chan struct{}
	sess     *session
	topics   []string // MQTT topic prefixes of the current session's account
	// conflict: why the plugin must not run (set by Start and Rescan, also
	// by a Rescan of another plugin; written only under Host.ctlMu).
	conflict error
	readyCh  chan struct{} // signalled when a session reports Ready
	endedCh  chan struct{} // signalled when the current session ended
}

// Host runs the plugins. Construct it with NewHost.
type Host struct {
	cfg      HostConfig
	reg      *devices.Registry
	box      *secrets.Box
	bus      *events.Bus
	launcher Launcher

	mqttMu sync.Mutex
	mqtt   MQTTIssuer // nil: plugins get no broker access

	locMu     sync.Mutex
	location  LocationSource // nil: plugins with needs: [location] get none
	locSendMu sync.Mutex     // one LocationChanged at a time: the last one sent is the newest
	// topicsMu serializes choosing and recording sessions' MQTT topics.
	topicsMu sync.Mutex

	// now and sleep are the clock (replaced in tests).
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error

	ctlMu sync.Mutex // serializes Start, Enable, Disable

	// pc debounces ProviderChanged per plugin and kind (see providerChanged).
	pcMu sync.Mutex
	pc   map[string]*pcState

	mu      sync.Mutex
	plugins map[string]*plugin
	widgets dashboards.SpecMap // catalog of the enabled plugins' widgets; nil: to be built
	ctx     context.Context    // set by Start; nil before
	// sentLocale is the system language the running plugins were started
	// with (set by Start and ApplyLocale).
	sentLocale string
	cancel     context.CancelFunc
	wg         sync.WaitGroup // supervisors
}

// NewHost creates a host; Start discovers and starts the plugins. bus may
// be nil.
func NewHost(cfg HostConfig, reg *devices.Registry, box *secrets.Box, bus *events.Bus, launcher Launcher) *Host {
	return &Host{cfg: cfg, reg: reg, box: box, bus: bus, launcher: launcher, now: time.Now, sleep: sleepCtx,
		plugins: map[string]*plugin{}}
}

// MQTTIssuer is the core's MQTT broker as far as plugin sessions need it
// (internal/mqtt.Broker; an interface because that package depends on this
// one).
type MQTTIssuer interface {
	// Listening reports whether the broker accepts connections.
	Listening() bool
	// LocalURL is the URL plugins connect to.
	LocalURL() string
	// IssueSessionAccount creates credentials limited to topicPrefixes;
	// revoke ends them.
	IssueSessionAccount(pluginID string, topicPrefixes []string) (username, password string, revoke func())
}

// UseMQTT sets the broker plugins with needs: [mqtt] get access to. Call it
// before Start.
func (h *Host) UseMQTT(b MQTTIssuer) {
	h.mqttMu.Lock()
	h.mqtt = b
	h.mqttMu.Unlock()
}

// HomeLocation is where the home is (settings location.*): coordinates in
// degrees and the IANA time zone name ("" = the system zone).
type HomeLocation struct {
	Lat, Lon float64
	TimeZone string
}

// LocationSource returns the home's location; ok is false while none is
// configured.
type LocationSource func() (loc HomeLocation, ok bool)

// UseLocation sets where plugins with needs: [location] get the home's
// location from. Call it before Start.
func (h *Host) UseLocation(src LocationSource) {
	h.locMu.Lock()
	h.location = src
	h.locMu.Unlock()
}

// homeLocation is the protocol form of the home's location for p: nil unless
// p declares needs: [location] and the home has a location.
func (h *Host) homeLocation(p *plugin) *pluginpb.HomeLocation {
	if !p.man.NeedsContains(NeedLocation) {
		return nil
	}
	h.locMu.Lock()
	src := h.location
	h.locMu.Unlock()
	if src == nil {
		return nil
	}
	l, ok := src()
	if !ok {
		return nil
	}
	return &pluginpb.HomeLocation{Latitude: l.Lat, Longitude: l.Lon, TimeZone: l.TimeZone}
}

// LocationChanged sends the home's current location (or its absence) to the
// connected plugins with needs: [location]; others are not told. Call it
// whenever a location setting changed.
func (h *Host) LocationChanged(ctx context.Context) {
	h.locSendMu.Lock()
	defer h.locSendMu.Unlock()
	h.mu.Lock()
	var targets []*plugin
	for _, p := range h.plugins {
		if p.sess != nil && p.man.NeedsContains(NeedLocation) {
			targets = append(targets, p)
		}
	}
	h.mu.Unlock()
	for _, p := range targets {
		h.sendTo(ctx, p, &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_LocationChanged{
			LocationChanged: &pluginpb.LocationChanged{Location: h.homeLocation(p)}}})
	}
}

func (h *Host) mqttIssuer() MQTTIssuer {
	h.mqttMu.Lock()
	defer h.mqttMu.Unlock()
	return h.mqtt
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// StartBusyBudget is how long Start keeps trying while the database is busy.
var StartBusyBudget = 2 * time.Minute

// Start discovers the plugin manifests and starts all enabled plugins in
// parallel, without waiting for them. Invalid manifests are logged and
// skipped. Plugins run until ctx is cancelled or Stop is called.
func (h *Host) Start(ctx context.Context) error {
	h.ctlMu.Lock()
	defer h.ctlMu.Unlock()
	if h.ctx != nil {
		return errors.New("plugins: host already started")
	}
	discovered := h.discover()
	type found struct {
		m       Manifest
		origin  Origin
		enabled bool
	}
	var all []found
	// A cold start writes a lot at once; SQLITE_BUSY must not end the core.
	// Both steps are upserts or resets, so repeating them is safe.
	err := store.RetryBusy(ctx, StartBusyBudget, func(ctx context.Context) error {
		all = all[:0]
		for _, d := range discovered {
			enabled, err := h.ensureRow(ctx, d.Manifest)
			if err != nil {
				return fmt.Errorf("plugins: register %s: %w", d.Manifest.ID, err)
			}
			all = append(all, found{d.Manifest, d.Origin, enabled})
		}
		// Availability stored by an earlier run says nothing about now: every
		// plugin's capabilities are unknown until the plugin reports them,
		// including plugins whose manifest is gone or that are disabled.
		sources, err := h.reg.SourcePlugins(ctx)
		if err != nil {
			return fmt.Errorf("plugins: list device sources: %w", err)
		}
		for _, id := range sources {
			if devices.IsCoreSource(id) {
				continue // core-internal source, always available
			}
			if err := h.reg.SetPluginAvailability(ctx, id, devices.AvailUnknown, h.now()); err != nil {
				return fmt.Errorf("plugins: reset availability of %s: %w", id, err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	conflicts := topicConflicts(discovered)
	hctx, cancel := context.WithCancel(ctx)
	h.mu.Lock()
	h.ctx, h.cancel = hctx, cancel
	h.sentLocale = h.locale(ctx)
	for _, f := range all {
		h.plugins[f.m.ID] = newPlugin(f.m, f.origin, f.enabled, conflicts[f.m.ID])
	}
	h.invalidateWidgetsLocked()
	h.mu.Unlock()
	for _, f := range all {
		h.run(h.plugin(f.m.ID))
	}
	return nil
}

func newPlugin(m Manifest, origin Origin, enabled bool, conflict error) *plugin {
	return &plugin{man: m, origin: origin, enabled: enabled, conflict: conflict,
		readyCh: make(chan struct{}, 1), endedCh: make(chan struct{}, 1)}
}

// run starts a newly registered plugin's supervisor if it is enabled, or
// records why it does not run.
func (h *Host) run(p *plugin) {
	h.mu.Lock()
	enabled := p.enabled
	h.mu.Unlock()
	switch {
	case p.conflict != nil:
		slog.Error("plugins: not starting plugin", "plugin", p.man.ID, "err", p.conflict)
		h.fail(p, StatusFailed, p.conflict)
	case enabled:
		h.startSupervisor(p)
	default:
		h.setStatus(p, StatusDisabled)
	}
}

// discover loads the manifests of the configured plugin directories.
func (h *Host) discover() []Discovered {
	return DiscoverOrigins(h.cfg.BundledDirs, h.cfg.ManualDirs, h.cfg.MarketDir)
}

// Rescan reads the manifest of plugin id again from the plugin
// directories (bundled, manual, market, the first wins) and adds, replaces
// or removes the plugin without touching other plugins. A running plugin
// is stopped first; the stored configuration and enabled flag are kept,
// and the plugin is started again if it is enabled. A removed plugin's
// capabilities become unavailable (as on Disable); its devices and its
// database row stay.
func (h *Host) Rescan(ctx context.Context, id string) error {
	h.ctlMu.Lock()
	defer h.ctlMu.Unlock()
	h.mu.Lock()
	started := h.ctx != nil
	h.mu.Unlock()
	if !started {
		return errors.New("plugins: host not started")
	}
	var found *Discovered
	for _, d := range h.discover() {
		if d.Manifest.ID == id {
			found = &d
			break
		}
	}
	old := h.plugin(id)
	if old != nil {
		h.stopSupervisor(old)
	}
	if found == nil {
		if old == nil {
			return nil
		}
		h.mu.Lock()
		delete(h.plugins, id)
		h.invalidateWidgetsLocked()
		h.mu.Unlock()
		h.markUnavailable(old)
		slog.Info("plugins: plugin removed", "plugin", id)
		h.recheckConflicts(id)
		return nil
	}
	enabled, err := h.ensureRow(ctx, found.Manifest)
	if err != nil {
		if old != nil { // keep it as it was, not running
			h.setStatus(old, StatusStopped)
		}
		return fmt.Errorf("plugins: register %s: %w", id, err)
	}
	h.mu.Lock()
	p := newPlugin(found.Manifest, found.Origin, enabled, nil)
	h.plugins[id] = p
	p.conflict = topicConflicts(h.discoveredLocked())[id]
	h.invalidateWidgetsLocked()
	h.mu.Unlock()
	if old != nil {
		h.markUnavailable(old) // until the new version reports
	}
	slog.Info("plugins: plugin rescanned", "plugin", id, "version", found.Manifest.Version, "origin", found.Origin)
	h.recheckConflicts(id) // before p runs: a plugin p now outranks stops first
	h.run(p)
	return nil
}

// discoveredLocked returns the manifests and origins of all known plugins
// (h.mu held).
func (h *Host) discoveredLocked() []Discovered {
	out := make([]Discovered, 0, len(h.plugins))
	for _, q := range h.plugins {
		out = append(out, Discovered{Manifest: q.man, Origin: q.origin})
	}
	return out
}

// recheckConflicts recomputes the topic conflicts of the plugins other
// than skip after skip was added, replaced or removed (caller holds
// ctlMu): a plugin that conflicts now is stopped and failed, one whose
// conflict is gone runs again if it is enabled.
func (h *Host) recheckConflicts(skip string) {
	type change struct {
		p   *plugin
		err error
	}
	var changes []change
	h.mu.Lock()
	conflicts := topicConflicts(h.discoveredLocked())
	for id, q := range h.plugins {
		if c := conflicts[id]; id != skip && (c == nil) != (q.conflict == nil) {
			changes = append(changes, change{q, c})
		}
	}
	h.mu.Unlock()
	for _, c := range changes {
		h.mu.Lock()
		c.p.conflict = c.err // set first: no supervisor starts it again
		h.mu.Unlock()
		if c.err == nil {
			slog.Info("plugins: topic conflict resolved", "plugin", c.p.man.ID)
			h.run(c.p)
			continue
		}
		h.stopSupervisor(c.p)
		h.markUnavailable(c.p)
		h.run(c.p) // records the conflict
	}
}

// TopicConflict reports why market plugin m must not be installed because
// its mqtt_topics overlap those of another known plugin (nil if they do
// not): a market plugin never runs beside an overlapping plugin.
func (h *Host) TopicConflict(m Manifest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, q := range h.plugins {
		if id == m.ID {
			continue
		}
		for _, ta := range m.MQTTTopics {
			for _, tb := range q.man.MQTTTopics {
				if topicsOverlap(ta, tb) {
					return fmt.Errorf("mqtt_topics %q overlaps %q of plugin %q", ta, tb, id)
				}
			}
		}
	}
	return nil
}

// Stopped stops plugin id if it runs and waits until its process exited
// or ctx ended. Unlike Disable it keeps the enabled flag: the plugin runs
// again after Rescan (or Enable). An unknown plugin is not running (nil).
func (h *Host) Stopped(ctx context.Context, id string) error {
	h.ctlMu.Lock()
	defer h.ctlMu.Unlock()
	p := h.plugin(id)
	if p == nil {
		return nil
	}
	h.mu.Lock()
	if s := p.sup; s != nil {
		p.sup = nil
		p.stopping = s.done // the next start or stop waits for it, should ctx end first
		s.cancel()
	}
	done := p.stopping
	h.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		h.mu.Lock()
		if p.stopping == done {
			p.stopping = nil
		}
		h.mu.Unlock()
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// waitStopping waits until a supervisor of p that Stopped left exiting
// has ended (bounded by shutdownGrace), so that no second one serves the
// plugin's socket meanwhile.
func (h *Host) waitStopping(p *plugin) {
	h.mu.Lock()
	ch := p.stopping
	h.mu.Unlock()
	if ch == nil {
		return
	}
	<-ch
	h.mu.Lock()
	if p.stopping == ch {
		p.stopping = nil
	}
	h.mu.Unlock()
}

// Origin returns where plugin id was found; false if it is not known.
func (h *Host) Origin(id string) (Origin, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.plugins[id]
	if p == nil {
		return "", false
	}
	return p.origin, true
}

// HasBundled reports whether plugin id is a bundled plugin.
func (h *Host) HasBundled(id string) bool {
	o, ok := h.Origin(id)
	return ok && o == OriginBundled
}

// RecentCrashes returns how often plugin id failed (its process exited,
// lost its session or did not get ready) within window before now.
func (h *Host) RecentCrashes(id string, window time.Duration) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.plugins[id]
	if p == nil {
		return 0
	}
	return p.crashes.since(h.now().Add(-window))
}

// Stop stops all plugins and waits until their processes ended.
func (h *Host) Stop() {
	h.mu.Lock()
	cancel := h.cancel
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	h.wg.Wait()
}

// IsolationEnabled reports whether plugins run isolated, each under its
// own user (false with ExecLauncher; reported as plugin_isolation_disabled).
func (h *Host) IsolationEnabled() bool {
	i, ok := h.launcher.(interface{ Isolated() bool })
	return ok && i.Isolated()
}

// Discover loads the manifests of all plugin directories, sorted by ID:
// every subdirectory holding a plugin.yaml is one plugin, the first
// directory wins for duplicate IDs, and invalid manifests are logged and
// skipped.
func Discover(pluginDirs []string) []Manifest {
	found := DiscoverOrigins(pluginDirs, nil, "")
	out := make([]Manifest, len(found))
	for i, d := range found {
		out[i] = d.Manifest
	}
	return out
}

// Discovered is a manifest found by DiscoverOrigins and its origin.
type Discovered struct {
	Manifest Manifest
	Origin   Origin
}

// DiscoverOrigins is Discover over the bundled, the manual and the market
// plugin directories, in this order, sorted by ID. In the market
// directory ("": none; missing is not logged, it is created on the first
// installation) only a subdirectory named like its manifest's ID counts,
// and builtin manifests are skipped: builtin is reserved for bundled and
// hand-placed plugins.
func DiscoverOrigins(bundled, manual []string, market string) []Discovered {
	seen := map[string]bool{}
	var out []Discovered
	for _, root := range bundled {
		out = discoverDir(out, seen, root, OriginBundled)
	}
	for _, root := range manual {
		out = discoverDir(out, seen, root, OriginManual)
	}
	if market != "" {
		if _, err := os.Stat(market); err == nil {
			out = discoverDir(out, seen, market, OriginMarket)
		} else if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("plugins: cannot read plugin directory", "dir", market, "err", err)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Manifest.ID < out[j].Manifest.ID })
	return out
}

// isInstallerDir reports whether a directory name is a version the
// installer keeps or stages next to a plugin (rollback target, new copy,
// transient swap), not a plugin of its own.
func isInstallerDir(name string) bool {
	return strings.HasSuffix(name, suffixPrev) || strings.HasSuffix(name, suffixNew) || strings.HasSuffix(name, suffixSwap)
}

// discoverDir appends the plugins of directory root to out.
func discoverDir(out []Discovered, seen map[string]bool, root string, origin Origin) []Discovered {
	entries, err := os.ReadDir(root)
	if err != nil {
		slog.Warn("plugins: cannot read plugin directory", "dir", root, "err", err)
		return out
	}
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		if !e.IsDir() {
			continue
		}
		if isInstallerDir(e.Name()) {
			continue // <id>.prev, <id>.new, <id>.swap: versions kept by the installer
			// (Discover also scans the market directory as a plain directory)
		}
		if origin == OriginMarket && !pluginIDPattern.MatchString(e.Name()) {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, ManifestFile)); err != nil {
			continue
		}
		m, err := LoadManifest(dir)
		if err != nil {
			slog.Error("plugins: skipping plugin", "dir", dir, "err", err)
			continue
		}
		if origin == OriginMarket && m.ID != e.Name() {
			slog.Error("plugins: market plugin directory does not match its id, skipping", "id", m.ID, "dir", dir)
			continue
		}
		if origin == OriginMarket && m.Builtin {
			slog.Error("plugins: market plugin must not be builtin, skipping", "id", m.ID, "dir", dir)
			continue
		}
		if seen[m.ID] {
			slog.Error("plugins: duplicate plugin id, skipping", "id", m.ID, "dir", dir)
			continue
		}
		seen[m.ID] = true
		out = append(out, Discovered{Manifest: m, Origin: origin})
	}
	return out
}

func (h *Host) plugin(id string) *plugin {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.plugins[id]
}

func (h *Host) startSupervisor(p *plugin) {
	h.waitStopping(p)
	h.mu.Lock()
	defer h.mu.Unlock()
	if p.sup != nil || p.conflict != nil || h.ctx == nil || h.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(h.ctx)
	s := &supervisor{cancel: cancel, done: make(chan struct{})}
	p.sup = s
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer close(s.done)
		h.supervise(ctx, p)
		h.mu.Lock()
		if p.sup == s { // ended on its own (socket failure, host stopping)
			p.sup = nil
		}
		h.mu.Unlock()
	}()
}

func (h *Host) stopSupervisor(p *plugin) {
	h.waitStopping(p)
	h.mu.Lock()
	s := p.sup
	p.sup = nil
	h.mu.Unlock()
	if s != nil {
		s.cancel()
		<-s.done
	}
}

// Enable enables a plugin and starts it.
func (h *Host) Enable(ctx context.Context, id string) error {
	return h.setEnabled(ctx, id, true)
}

// Disable stops a plugin and disables it; its capabilities become
// unavailable.
func (h *Host) Disable(ctx context.Context, id string) error {
	return h.setEnabled(ctx, id, false)
}

func (h *Host) setEnabled(ctx context.Context, id string, enabled bool) error {
	h.ctlMu.Lock()
	defer h.ctlMu.Unlock()
	p := h.plugin(id)
	if p == nil {
		return ErrNotFound
	}
	if _, err := h.cfg.DB.ExecContext(ctx, `UPDATE plugins SET enabled = ?, updated_at = ? WHERE id = ?`,
		b2i(enabled), store.FormatTime(h.now()), id); err != nil {
		return err
	}
	h.applyEnabled(p, enabled)
	return nil
}

// applyEnabled starts or stops the plugin's supervisor (caller holds
// ctlMu).
func (h *Host) applyEnabled(p *plugin, enabled bool) {
	h.mu.Lock()
	p.enabled = enabled
	h.invalidateWidgetsLocked()
	h.mu.Unlock()
	if enabled {
		if p.conflict != nil {
			h.fail(p, StatusFailed, p.conflict)
			return
		}
		h.startSupervisor(p)
		return
	}
	h.stopSupervisor(p)
	h.markUnavailable(p) // also if it never connected
	h.setStatus(p, StatusDisabled)
}

// Restart stops the plugin (its process and the processes it started end
// with it, as when disabling) and starts it again at once. A restart on
// request is no crash: it neither counts in restarts_24h nor waits for a
// backoff, and a plugin that is in a backoff starts immediately (the new
// supervisor begins with a fresh backoff). It returns once the plugin is
// being started, not once it is ready. ErrNotFound for an unknown plugin,
// ErrDisabled for a disabled one.
func (h *Host) Restart(ctx context.Context, id string) error {
	h.ctlMu.Lock()
	defer h.ctlMu.Unlock()
	p := h.plugin(id)
	if p == nil {
		return ErrNotFound
	}
	h.mu.Lock()
	enabled := p.enabled
	h.mu.Unlock()
	if !enabled {
		return ErrDisabled
	}
	slog.Info("plugins: restarting plugin on request", "plugin", id)
	h.stopSupervisor(p)
	h.startSupervisor(p)
	return nil
}

// ApplyLocale restarts the running plugins if the system language
// (plugin_locale) differs from the one they were started with, so that they
// report their devices and capabilities in the new language (the registry
// lets names follow the plugin, see Registry.UpsertFromPlugin). Disabled and
// stopped plugins pick it up at their next start. It returns once the
// plugins are being restarted, not once they are ready.
func (h *Host) ApplyLocale(ctx context.Context) {
	h.ctlMu.Lock()
	defer h.ctlMu.Unlock()
	l, err := h.readLocale(ctx)
	if err != nil { // do not restart plugins on a guess
		slog.Error("plugins: read system language failed, plugins not restarted", "err", err)
		return
	}
	h.mu.Lock()
	if h.ctx == nil || h.ctx.Err() != nil || h.sentLocale == l { // not started, or stopping
		h.mu.Unlock()
		return
	}
	h.sentLocale = l
	var running []*plugin
	for _, p := range h.plugins {
		if p.enabled && p.sup != nil {
			running = append(running, p)
		}
	}
	h.mu.Unlock()
	slices.SortFunc(running, func(a, b *plugin) int { return strings.Compare(a.man.ID, b.man.ID) })
	for _, p := range running {
		slog.Info("plugins: system language changed, restarting plugin", "plugin", p.man.ID, "locale", l)
		h.stopSupervisor(p)
	}
	for _, p := range running { // start together once all have stopped
		h.startSupervisor(p)
	}
}

// ReloadStored applies the stored enabled flag and configuration of a
// plugin after they were written to the database directly (configuration
// import): it starts or stops the plugin, or sends a running plugin its
// configuration again. A plugin without a manifest is skipped (its row is
// used once it is installed).
func (h *Host) ReloadStored(ctx context.Context, id string) error {
	h.ctlMu.Lock()
	defer h.ctlMu.Unlock()
	p := h.plugin(id)
	if p == nil {
		return nil
	}
	var enabled bool
	if err := h.cfg.DB.QueryRowContext(ctx, `SELECT enabled FROM plugins WHERE id = ?`, id).Scan(&enabled); err != nil {
		return err
	}
	h.mu.Lock()
	was := p.enabled
	h.mu.Unlock()
	if enabled != was {
		h.applyEnabled(p, enabled)
		return nil
	}
	if !enabled {
		return nil
	}
	cfg, err := h.pluginConfig(ctx, id)
	if err != nil {
		return err
	}
	h.notifyConfig(ctx, p, string(cfg))
	return nil
}

// markUnavailable marks all capabilities of the plugin unavailable; a
// no-op for those already unavailable.
func (h *Host) markUnavailable(p *plugin) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.reg.MarkPluginUnavailable(ctx, p.man.ID, h.now()); err != nil {
		slog.Error("plugins: mark capabilities unavailable failed", "plugin", p.man.ID, "err", err)
	}
}

// resetStaleUnavailable sets the capabilities the core marked unavailable
// when an earlier session of the plugin ended back to unknown, as at core
// start: the plugin's reports take over, and capabilities it never reports
// (buttons, rarely reported values) are no longer shown as unavailable.
// What the plugin itself reported unavailable in this session stays.
func (h *Host) resetStaleUnavailable(p *plugin, since time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.reg.ResetStalePluginUnavailable(ctx, p.man.ID, since, h.now()); err != nil {
		slog.Error("plugins: reset availability failed", "plugin", p.man.ID, "err", err)
	}
}

type langKey struct{}

// WithLanguage returns a context carrying the user's language, which List
// sorts by (default German).
func WithLanguage(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, langKey{}, lang)
}

func language(ctx context.Context) string {
	if l, _ := ctx.Value(langKey{}).(string); l != "" {
		return l
	}
	return "de"
}

// List returns all discovered plugins sorted by their name in the language
// of WithLanguage (case-insensitive), then by ID.
func (h *Host) List(ctx context.Context) []PluginStatus {
	lang := language(ctx)
	now := h.now()
	h.mu.Lock()
	out := make([]PluginStatus, 0, len(h.plugins))
	for _, p := range h.plugins {
		out = append(out, PluginStatus{ID: p.man.ID, Name: p.man.Name, Version: p.man.Version, Builtin: p.man.Builtin,
			Origin: p.origin, Enabled: p.enabled, Status: p.status, LastError: p.lastError, Restarts24h: p.restarts.count(now),
			UpdatedAt: p.updatedAt, Manifest: p.man})
	}
	h.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name.In(lang)), strings.ToLower(out[j].Name.In(lang))
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// setStatus records a new status and announces it. The last error stays
// while the plugin is starting or stopping; once it is ready again the error
// is over and cleared (restarts_24h still shows that something happened).
func (h *Host) setStatus(p *plugin, status string) {
	h.mu.Lock()
	lastErr := p.lastError
	h.mu.Unlock()
	if status == StatusReady {
		lastErr = ""
	}
	h.updateStatus(p, status, lastErr)
}

// fail records a status with the error that caused it.
func (h *Host) fail(p *plugin, status string, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	h.updateStatus(p, status, msg)
}

func (h *Host) updateStatus(p *plugin, status, lastErr string) {
	now := h.now()
	h.mu.Lock()
	p.status, p.lastError, p.updatedAt = status, lastErr, now
	restarts := p.restarts.count(now)
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := h.cfg.DB.ExecContext(ctx, `UPDATE plugins SET status = ?, last_error = ?, restarts_24h = ?, updated_at = ?
		WHERE id = ?`, status, lastErr, restarts, store.FormatTime(now), p.man.ID); err != nil {
		slog.Error("plugins: store status failed", "plugin", p.man.ID, "err", err)
	}
	if h.bus != nil {
		h.bus.Publish(events.Event{Kind: events.KindPluginStatus,
			Payload: StatusEvent{PluginID: p.man.ID, Status: status, LastError: lastErr}})
	}
}
