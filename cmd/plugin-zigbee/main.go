// Command plugin-zigbee connects to Zigbee2MQTT over MQTT and mirrors its
// devices, states and events (see plugins/zigbee/plugin.yaml). In mode
// builtin Zigbee2MQTT runs next to the plugin on the core's broker, in mode
// external the plugin uses an existing Zigbee2MQTT instance.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

type handler struct {
	mu     sync.Mutex
	b      *bridge
	conn   *mqttConn
	cur    connection // of conn
	locale string     // system language (Welcome), for capability names
	// connGen counts the MQTT connections dialled; callbacks of older
	// ones are ignored (connChanged).
	connGen uint64
	access  func() (url, user, pass string, ok bool)
	out     sink
	ctx     context.Context

	// Management actions (actions.go).
	reqs      requester
	ota       *otaStore
	mapJob    mapJob
	backupJob backupJob
	dataDir   string
	cfgMode   string
	// Settings backup (settingsbackup.go); zero durations mean the default.
	backups     *backupStore
	restoreWait time.Duration
	joinTimeout time.Duration
	snapFirst   time.Duration
	snapEvery   time.Duration
	// known says whether a joining IEEE has a settings backup (nil: none).
	known func(ieee string) bool
	// Timeouts; zero means the default.
	requestTimeout, otaCheckTimeout, otaUpdateTimeout, mapTimeout time.Duration

	// Builtin Zigbee2MQTT; z2mMu serializes (re)starts, which wait for the
	// old child to exit (it holds the serial port).
	z2mMu  sync.Mutex
	z2m    *z2mProcess
	z2mKey z2mSettings
}

// z2mSettings is everything the Zigbee2MQTT configuration file depends on;
// the child is restarted when it changes.
type z2mSettings struct {
	cfg  config
	conn connection
}

func main() { pluginsdk.Run("zigbee", &handler{}) }

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, config json.RawMessage) error {
	h.locale = c.Locale()
	return h.start(ctx, c, c.MQTT, config)
}

// start sets the bridge up and returns at once, so the plugin reports Ready
// while the broker is still unreachable; the MQTT client keeps trying in
// the background. Without a valid configuration it waits for ConfigChanged.
func (h *handler) start(ctx context.Context, out sink, access func() (string, string, string, bool), raw json.RawMessage) error {
	h.mu.Lock()
	h.out, h.access, h.ctx = out, access, ctx
	h.b = newBridge(out, h, time.Now())
	h.b.locale = h.locale
	h.b.startAsync(ctx)
	if h.dataDir == "" {
		h.dataDir = os.Getenv(pluginsdk.EnvData)
	}
	ota, err := loadOTA(h.dataDir)
	if err != nil {
		out.Logf("warn", "ignoring unreadable %s: %v", otaFile, err)
	}
	h.ota = ota
	h.backups = loadBackups(h.dataDir, time.Now)
	if h.known == nil {
		h.known = h.backups.has
	}
	h.b.pairHook = h.onPairEvent
	h.b.stateHook = func(ieee string) {
		if h.backups.expecting(ieee) {
			go h.checkExpected(ieee)
		}
	}
	first, every := h.snapFirst, h.snapEvery
	if first == 0 {
		first = firstSnapshotDelay
	}
	if every == 0 {
		every = snapshotInterval
	}
	h.mu.Unlock()
	if h.backups.enabled() {
		go runPeriodic(ctx, first, every, h.snapshotAll)
	}
	go func() {
		<-ctx.Done()
		h.stop()
	}()
	if err := h.apply(raw); err != nil {
		out.Logf("error", "Zigbee plugin not started: %v", err)
	}
	return nil
}

// apply (re)configures the bridge; the MQTT connection is only replaced if
// its parameters changed (the level takes effect at once).
func (h *handler) apply(raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	conn, err := connectionFor(cfg, h.access)
	if err != nil {
		return err
	}
	h.applyZ2M(cfg, conn)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.b.configure(cfg.BaseTopic, cfg.Level)
	h.cfgMode = cfg.Mode
	h.backups.setMode(cfg.RestoreSettings)
	if h.conn != nil && h.cur == conn {
		return nil
	}
	if h.conn != nil {
		h.conn.Close()
		h.b.setConnected(false)
	}
	h.cur = conn
	h.connGen++
	gen := h.connGen
	h.conn = dialMQTT(conn, mqttHandlers{
		OnMessage: h.onMessage,
		OnUp:      func() { h.connChanged(gen, true) },
		OnDown:    func() { h.connChanged(gen, false) },
		Logf:      h.out.Logf,
	})
	return nil
}

// connChanged reports a connection's state to the bridge unless the
// connection was replaced since (gen is the connection's generation): a
// late callback of a closed connection must not mark the new one up or
// down.
func (h *handler) connChanged(gen uint64, up bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if gen != h.connGen {
		return
	}
	h.b.setConnected(up)
}

// applyZ2M makes the builtin Zigbee2MQTT match the configuration: running
// with a fresh configuration file in builtin mode (restarted when the
// settings or the session's broker credentials changed), stopped in
// external mode.
func (h *handler) applyZ2M(cfg config, conn connection) {
	h.z2mMu.Lock()
	defer h.z2mMu.Unlock()
	if cfg.Mode != modeBuiltin {
		h.z2m.Stop()
		h.z2m, h.z2mKey = nil, z2mSettings{}
		h.b.setCoordinatorOffline(false)
		return
	}
	// The level only matters to the plugin, never to Zigbee2MQTT: changing it
	// must not restart the child (and drop the radio).
	key := z2mSettings{cfg: cfg, conn: conn}
	key.cfg.Level = ""
	if h.z2m != nil && h.z2mKey == key {
		return
	}
	h.z2m.Stop()
	h.z2m = nil
	dataDir := os.Getenv(pluginsdk.EnvData)
	if dataDir == "" {
		h.out.Logf("error", "Zigbee2MQTT not started: %s is not set", pluginsdk.EnvData)
		h.b.setCoordinatorOffline(true)
		return
	}
	if ch, ok := z2mChannel(dataDir); ok && ch != cfg.Channel {
		h.out.Logf("warn", "Zigbee-Kanal %d aus der Plugin-Konfiguration wird nicht übernommen: das bestehende Netz funkt auf Kanal %d. "+
			"Ein Kanalwechsel nimmt alle Geräte vom Netz; dafür advanced.channel in %s/configuration.yaml selbst ändern und die Geräte neu koppeln.",
			cfg.Channel, ch, z2mDataDir(dataDir))
	}
	if _, err := writeZ2MConfig(dataDir, cfg, conn.URL, conn.Username, conn.Password); err != nil {
		if errors.Is(err, errZ2MConfigCorrupt) {
			h.out.Logf("error", "%v – bitte reparieren oder aus der Sicherung wiederherstellen; Zigbee2MQTT wird nicht gestartet", err)
		} else {
			h.out.Logf("error", "Zigbee2MQTT configuration not written: %v", err)
		}
		h.b.setCoordinatorOffline(true)
		return
	}
	h.z2m, h.z2mKey = startZ2M(h.ctx, dataDir, func(level, msg string) { h.out.Logf(level, "%s", msg) }), key
	h.b.setCoordinatorOffline(h.z2m.Missing())
}

func (h *handler) stop() {
	h.z2mMu.Lock()
	h.z2m.Stop()
	h.z2m = nil
	h.z2mMu.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conn != nil {
		h.conn.Close()
		h.conn = nil
	}
}

// Publish sends through the current MQTT connection.
func (h *handler) Publish(topic string, payload []byte) error {
	h.mu.Lock()
	c := h.conn
	h.mu.Unlock()
	if c == nil {
		return pluginsdk.ErrUnavailable
	}
	return c.Publish(topic, payload)
}

func (h *handler) Command(_ context.Context, extCapID, name string, args map[string]any) error {
	return h.b.command(extCapID, name, args)
}

func (h *handler) Snapshot(context.Context, string) ([]byte, string, error) {
	return nil, "", pluginsdk.Errorf("unsupported", "the Zigbee plugin has no snapshots")
}

func (h *handler) ConfigChanged(_ context.Context, config json.RawMessage) error {
	return h.apply(config)
}
