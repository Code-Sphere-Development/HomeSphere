// Package app wires the core's services together and runs them: store,
// settings, identity, policy engine, device registry, audit log, plugin
// host and the HTTP API. cmd/smarthome only parses flags, prepares the data
// directory and the plugin launcher, and hands over to App.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"smarthome/internal/api"
	"smarthome/internal/applog"
	"smarthome/internal/apps"
	appsup "smarthome/internal/apps/supervisor"
	"smarthome/internal/audit"
	"smarthome/internal/automations"
	"smarthome/internal/backup"
	"smarthome/internal/calendar"
	"smarthome/internal/dashboards"
	"smarthome/internal/devices"
	"smarthome/internal/events"
	"smarthome/internal/geocode"
	"smarthome/internal/hardware"
	"smarthome/internal/health"
	"smarthome/internal/helpers"
	"smarthome/internal/history"
	"smarthome/internal/identity"
	"smarthome/internal/market"
	"smarthome/internal/maptiles"
	"smarthome/internal/mobile"
	"smarthome/internal/mqtt"
	"smarthome/internal/notify"
	"smarthome/internal/notify/alexa"
	"smarthome/internal/notify/apns"
	"smarthome/internal/notify/signal"
	"smarthome/internal/notify/telegram"
	"smarthome/internal/notify/webpush"
	"smarthome/internal/paths"
	"smarthome/internal/plugingh"
	"smarthome/internal/plugins"
	"smarthome/internal/policy"
	"smarthome/internal/secrets"
	"smarthome/internal/selfupdate"
	"smarthome/internal/settings"
	"smarthome/internal/statistics"
	"smarthome/internal/store"
	"smarthome/internal/stream"
	"smarthome/internal/supervisor"
	"smarthome/internal/sysinfo"
	"smarthome/internal/tasks"
	"smarthome/internal/version"
	"smarthome/internal/widgetgh"
	"smarthome/internal/widgets"
)

// shutdownTimeout bounds the graceful end of open HTTP requests.
const shutdownTimeout = 10 * time.Second

// ErrRestart is returned by Run after a restore was staged: the process
// should end with backup.ExitRestart, so that it is started again and
// applies the restore.
var ErrRestart = errors.New("app: restart requested")

// settingsRegistrars declare every package's settings.
var settingsRegistrars = []func(*settings.Service){
	api.RegisterSettings, identity.RegisterSettings, audit.RegisterSettings,
	devices.RegisterSettings, plugins.RegisterSettings, history.RegisterSettings,
	backup.RegisterSettings, mqtt.RegisterSettings, automations.RegisterSettings,
	webpush.RegisterSettings, apps.RegisterSettings, tasks.RegisterSettings, mobile.RegisterSettings,
	maptiles.RegisterSettings,
}

// newSettings returns the settings registry of db with all keys declared.
func newSettings(db *store.DB) *settings.Service {
	st := settings.New(db)
	for _, register := range settingsRegistrars {
		register(st)
	}
	return st
}

// Config configures an App.
type Config struct {
	// Layout is the data directory (internal/paths).
	Layout paths.Layout
	// Listen is the HTTP address, used when Listener is nil.
	Listen string
	// Listener, if set, is served instead of listening on Listen.
	Listener net.Listener
	// PluginDirs are searched for plugins: the first holds the bundled
	// plugins, further ones hand-placed plugins. The market plugins
	// (Layout.MarketPluginsDir) come last.
	PluginDirs []string
	// Dev is development mode (plugin debug logs are passed on).
	Dev bool
	// MQTTLocalAddr overrides the broker's loopback address (default
	// mqtt.DefaultLocalAddr, or the environment variable mqtt.EnvListen).
	MQTTLocalAddr string
	// AppListen, if set, opens the app ports instead of net.Listen
	// (tests hand out listeners they already hold).
	AppListen func(network, addr string) (net.Listener, error)
	// Launcher starts plugin processes: the launcher client with
	// isolation, plugins.ExecLauncher without (required).
	Launcher plugins.Launcher
	// AppLog is the sink behind the core's slog handler (applog.NewHandler);
	// New attaches the database and starts its writer. nil: a sink only
	// for the web error reports.
	AppLog *applog.Sink
}

// App is the wired core. Create it with New, then call Run once; if Run is
// never called, call Close.
type App struct {
	cfg Config

	db         *store.DB
	bus        *events.Bus
	settings   *settings.Service
	identity   *identity.Service
	grants     *policy.Store
	engine     *policy.Engine
	devices    *devices.Registry
	dashboards *dashboards.Service
	widgets    *widgets.Store
	audit      *audit.Log
	history    *history.Writer
	// stats condenses the history into long-term hourly statistics.
	stats       *statistics.Service
	host        *plugins.Host
	helpers     *helpers.Service
	mobile      *mobile.Service
	automations *automations.Service
	autoEngine  *automations.Engine
	notifier    *notify.Notifier
	push        *webpush.Service
	telegram    *telegram.Service
	apns        *apns.Service
	signal      *signal.Service
	alexa       *alexa.Service
	health      *health.Service
	backup      *backup.Service
	selfUpdate  *selfupdate.Service
	sysinfo     *sysinfo.Collector
	mqtt        *mqtt.Broker
	hardware    *hardware.Detector
	streams     *stream.Manager
	appStore    *apps.Store
	appAuth     *apps.Auth
	appsMgr     *apps.Manager
	appCheck    *apps.Checker
	appService  *api.AppService
	tasks       *tasks.Store
	// calendars and calendarSvc keep the calendar sources and sync them.
	calendars   *calendar.Store
	calendarSvc *calendar.Service
	// calendarAuto feeds the calendar triggers and decides calendar_active.
	calendarAuto *calendar.Automations
	// taskAuto feeds the task triggers and runs task_create (spec §9).
	taskAuto *tasks.Automations
	// marketSources and marketInst are the marketplace: sources (index
	// fetches, media cache) and the installer of its packages.
	marketSources *market.Sources
	marketInst    *market.Installer
	// widgetGH installs and updates widget packages from GitHub releases.
	widgetGH *widgetgh.Service
	// pluginGH installs and updates plugins from GitHub releases.
	pluginGH *plugingh.Service
	// geocoder looks up the home address at Nominatim.
	geocoder *geocode.Service
	// mapTiles fetches and caches the map tiles (Karte dashboard).
	mapTiles *maptiles.Service
	// appJobsCtx is the lifetime of the supervisor job follow-ups; Run
	// cancels it (stopAppJobs) at shutdown.
	appJobsCtx  context.Context
	stopAppJobs context.CancelFunc
	api         *api.Server
	handler     http.Handler

	shutdownHooks []func() // see OnShutdown
	restart       chan struct{}

	appLog     *applog.Sink
	stopAppLog context.CancelFunc
	appLogDone <-chan struct{}

	closeOnce sync.Once
	closeErr  error
	// beforeClose, if set, runs right before the store is closed (tests).
	beforeClose func()
}

// New applies a staged restore (backup.ApplyPendingRestore), opens the
// store (migrating it) and the secret key below cfg.Layout and wires all
// services. Nothing runs until Run.
func New(cfg Config) (*App, error) {
	if cfg.Launcher == nil {
		return nil, errors.New("app: launcher required")
	}
	appPorts, err := apps.ParsePortRange(os.Getenv(EnvAppPorts))
	if err != nil {
		return nil, fmt.Errorf("app: %s: %w", EnvAppPorts, err)
	}
	listenHost, mainPort, err := listenAddr(cfg)
	if err != nil {
		return nil, err
	}
	if mainPort != 0 && appPorts.Contains(mainPort) {
		return nil, fmt.Errorf("app: %s: range %d-%d contains the main listen port %d",
			EnvAppPorts, appPorts.From, appPorts.To, mainPort)
	}
	l := cfg.Layout
	if err := os.MkdirAll(l.Core(), 0o700); err != nil {
		return nil, fmt.Errorf("app: core directory: %w", err)
	}
	// Before the store is opened; the migrations then update the
	// restored database.
	restored, err := backup.ApplyPendingRestore(l, time.Now())
	if err != nil {
		return nil, err
	}
	db, err := store.Open(l.DB())
	if err != nil {
		return nil, err
	}
	if err := store.Migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	box, err := secrets.LoadOrCreate(l.SecretKey())
	if err != nil {
		db.Close()
		return nil, err
	}

	a := &App{cfg: cfg, db: db, bus: events.New(), restart: make(chan struct{}, 1)}
	a.settings = newSettings(db)
	// Plugins is set once the host exists (below).
	a.backup = backup.New(backup.Config{DB: db, Layout: l, Settings: a.settings, OnImported: a.afterImport,
		BeforeImport: a.beforeImport, Box: box,
		SecretKey: func() ([]byte, error) { return secrets.ReadKeyFile(l.SecretKey()) }})
	// A database restored from another installation without its key:
	// the core runs, the sealed secrets are reported (not fatal).
	if n, err := backup.CheckSecrets(context.Background(), db, box); err != nil {
		slog.Error("app: check secrets", "err", err)
	} else if n > 0 {
		slog.Warn("app: sealed secrets cannot be opened with the secret key (restored from another installation without its recovery key?)",
			"count", n, "key", l.SecretKey())
		a.backup.SetSecretsUnreadable(n)
	}
	// The exchange with the host's update service (requests out, status in).
	statusDir := os.Getenv(EnvUpdateStatusDir)
	if statusDir == "" {
		statusDir = selfupdate.DefaultStatusDir
	}
	a.selfUpdate = selfupdate.New(statusDir, l.UpdateDir(), nil)
	if err := a.selfUpdate.Ensure(); err != nil {
		slog.Warn("app: update directory", "err", err)
	}
	a.sysinfo = sysinfo.New(sysinfo.Config{Version: version.Version, DataDir: l.Root, Dev: cfg.Dev,
		Isolation: func() bool { return a.host != nil && a.host.IsolationEnabled() }})
	a.mqtt, err = newMQTT(db, a.settings, cfg)
	if err != nil {
		db.Close()
		return nil, err
	}
	a.hardware = hardware.NewDetector(hardware.DetectorOptions{
		SerialDir: os.Getenv(EnvHardwareSerialDir), SysfsRoot: os.Getenv(EnvHardwareSysfs)})
	a.identity = identity.NewService(db, a.bus)
	a.identity.UseSettings(a.settings)
	a.identity.UseSecretBox(box)
	a.grants = policy.NewStore(db, a.bus)
	a.engine = policy.NewEngine(a.grants, policy.NewIdentityLookup(a.identity), nil)
	a.devices = devices.NewRegistry(db, a.bus, a.engine, a.grants)
	a.dashboards = dashboards.New(db)
	// Installed market templates: the dashboards read them, the market
	// installer writes them (same store).
	marketTemplates := dashboards.NewTemplateStore(l.MarketTemplatesDir())
	a.dashboards.SetMarketTemplates(marketTemplates)
	a.dashboards.SetBackgroundDir(l.DashboardBackgrounds())
	a.devices.OnDeviceMerged(a.dashboards.HandleDeviceMerged)
	if err := a.dashboards.EnsureDefaults(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("app: default dashboards: %w", err)
	}
	a.audit = audit.New(db)
	if restored {
		e := audit.AdminEntry(audit.Actor{Kind: "system", Name: "smarthome"}, "backup.restore_applied", "backup", "", "",
			map[string]any{})
		if err := a.audit.Record(context.Background(), e); err != nil {
			slog.Error("app: audit restore", "err", err)
		}
	}
	a.history = history.NewWriter(db, a.bus, history.Config{Settings: a.settings})
	a.stats = statistics.New(db, slog.Default())
	a.audit.UseSettings(a.settings)
	a.host = plugins.NewHost(plugins.HostConfig{
		BundledDirs: bundledDirs(cfg.PluginDirs),
		ManualDirs:  manualDirs(cfg.PluginDirs),
		MarketDir:   l.MarketPluginsDir(),
		RunDir:      l.PluginSockets(),
		DataDir:     l.Plugins(),
		Dev:         cfg.Dev,
		DB:          db,
		Settings:    a.settings,
	}, a.devices, box, a.bus, cfg.Launcher)
	a.host.UseMQTT(a.mqtt)
	// Camera live video: go2rtc is started on the first stream
	// ($SMARTHOME_GO2RTC or /usr/local/bin/go2rtc).
	a.streams = stream.New(stream.Config{Sources: a.host})
	a.widgets, err = widgets.NewStore(l.Widgets())
	if err != nil {
		db.Close()
		return nil, err
	}
	// Layouts may use built-in, plugin (p-<plugin>-<type>) and package
	// (x-<id>) widget types; the prefixes keep them apart.
	a.dashboards.SetCatalog(dashboards.Catalogs{dashboards.BuiltinCatalog(), a.host.WidgetCatalog(), a.widgets})
	// Imported plugin configurations are validated and sealed by the host
	// (the manifests it discovers at start).
	a.backup.UsePlugins(a.host)
	// The core's own helper devices (modes) are commanded by the helpers
	// service, plugin devices by the plugin host.
	a.helpers = helpers.New(db, a.devices, a.bus)
	a.helpers.Locale = func(ctx context.Context) string {
		l, _ := a.settings.GetString(ctx, plugins.SettingLocale)
		return l
	}
	// The HomeSphere app's devices (iPhones) are the other core-owned source.
	a.mobile = mobile.New(db, a.devices, a.grants, a.settings)
	a.mobile.Presence = a.helpers // a registered phone counts for its user's presence
	a.mobile.Locale = func(ctx context.Context) string {
		l, _ := a.settings.GetString(ctx, plugins.SettingLocale)
		return l
	}
	geo := automations.SettingsGeo(a.settings)
	// Plugins with needs: [location] (sun) get the home's location.
	a.host.UseLocation(func() (plugins.HomeLocation, bool) {
		g := geo()
		if !g.Set {
			return plugins.HomeLocation{}, false
		}
		hl := plugins.HomeLocation{Lat: g.Lat, Lon: g.Lon}
		if g.Loc != nil {
			hl.TimeZone = g.Loc.String()
		}
		return hl, true
	})
	// Task lists: dates are local dates of the home's time zone.
	// Completions are announced for the task triggers of automations.
	a.tasks = tasks.NewStore(db, nil)
	a.tasks.SetLocation(func() *time.Location { return geo().Loc })
	a.tasks.UseSettings(a.settings)
	a.tasks.SetBus(a.bus)
	// Task lists and calendars of plugins (provides: tasks / calendar): the
	// host answers their requests and announces what plugins report.
	a.tasks.UseProvider(a.host)
	// The Aufgaben dashboard is open to everyone who sees a task list
	// (spec §10); its widgets filter by the lists' rights themselves.
	a.dashboards.SetTemplateAudience(dashboards.TemplateTodo, func(ctx context.Context, sub policy.Subject) bool {
		lists, err := a.tasks.VisibleLists(ctx, sub)
		if err != nil {
			slog.Error("app: task lists for the Aufgaben dashboard", "err", err)
			return false
		}
		return len(lists) > 0
	})
	a.taskAuto = tasks.NewAutomations(a.tasks, a.bus, nil,
		tasks.ReminderTimeSetting(a.settings))
	// Calendars: CalDAV accounts and ICS subscriptions; the sync runs in
	// Run, times are read in the home's time zone. Passwords are sealed
	// with the secret box. calendarAuto feeds the calendar triggers and
	// decides calendar_active (spec §10).
	a.calendars = calendar.NewStore(db, box, time.Now)
	a.calendarSvc = calendar.NewService(a.calendars, a.bus, realClock{},
		func() *time.Location { return geo().Loc }, calendar.DefaultClientFactory)
	a.calendarSvc.UseProvider(a.host)
	a.calendarAuto = calendar.NewAutomations(a.calendars, a.bus, realClock{},
		func() *time.Location { return geo().Loc })
	// The Kalender dashboard is open to everyone who sees a calendar
	// (spec §11); its widgets ask with the viewer's own rights.
	a.dashboards.SetTemplateAudience(dashboards.TemplateCalendar, func(ctx context.Context, sub policy.Subject) bool {
		cals, err := a.calendars.VisibleCalendars(ctx, sub)
		if err != nil {
			slog.Error("app: calendars for the Kalender dashboard", "err", err)
			return false
		}
		return len(cals) > 0
	})
	a.automations = automations.New(db, automations.NewRegistryRefs(a.devices, a.helpers, a.identity, a.taskAuto, a.calendarAuto))
	// Rules do not publish MQTT messages below the topics of plugins (their
	// mqtt_topics, whether enabled or not) or of the core.
	a.automations.UseTopicGuard(func(ctx context.Context, topic string) error {
		return automations.CheckReservedTopic(topic, a.host.ReservedMQTTTopics(ctx))
	})
	// Notifications: the center of every user; Web Push and Telegram
	// register as channels.
	a.notifier = notify.New(notify.Config{DB: db, Users: a.identity, Access: a.devices, Bus: a.bus,
		Location: func() *time.Location {
			if loc := geo().Loc; loc != nil {
				return loc
			}
			return time.Local
		}})
	// Web Push: the VAPID key pair lives in the database (private key
	// sealed with the secret key).
	a.push, err = webpush.NewService(context.Background(), webpush.Config{DB: db, Box: box, Settings: a.settings})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("app: web push: %w", err)
	}
	a.notifier.RegisterChannel(a.push)
	// Telegram: the bot token is sealed in the database; polling starts in
	// Run once a token is configured.
	a.telegram = telegram.New(telegram.Config{DB: db, Box: box})
	a.notifier.RegisterChannel(a.telegram)
	// App push: the APNs key is sealed in the database; the apps' push tokens
	// live with their device rows.
	a.apns = apns.New(apns.Config{DB: db, Box: box})
	a.notifier.RegisterChannel(a.apns)
	a.signal = signal.New(db)
	a.notifier.RegisterChannel(a.signal)
	a.alexa = alexa.New(db, box)
	a.notifier.RegisterChannel(a.alexa)
	a.autoEngine = automations.NewEngine(automations.EngineDeps{
		Notifier: a.notifier.AutomationNotifier(),
		Store:    a.automations,
		Devices:  a.devices,
		Bus:      a.bus,
		Helpers:  a.helpers,
		Geo:      geo,
		Audit:    a.audit,
		MQTT:     a.mqtt,
		// Asked again at run time: plugins can come after a rule was saved.
		TopicGuard: a.automations,
		Locale: func(ctx context.Context) string {
			l, _ := a.settings.GetString(ctx, plugins.SettingLocale)
			return l
		},
		// Task and calendar triggers, the task_create action and the
		// calendar_active condition.
		TriggerSources: []automations.TriggerSource{a.taskAuto, a.calendarAuto},
		Tasks:          a.taskAuto,
		Calendar:       a.calendarAuto,
		WaterSensors: func(ctx context.Context) []string {
			caps, err := a.devices.HealthSnapshot(ctx)
			var out []string
			for _, c := range caps {
				if c.DisplayType == "water" {
					out = append(out, c.CapabilityID)
				}
			}
			if err != nil {
				return nil
			}
			return out
		},
	})
	// The apps' store and availability checker exist before health, which
	// reads the checker's problems.
	a.appStore = apps.NewStore(db, a.dashboards, appPorts, a.platformURL)
	a.appCheck = apps.NewChecker(a.appStore, nil, time.Now)
	// The supervisor is optional: without its socket the probe fails, which
	// only matters (health problem) once an installed app exists.
	appSuper := appsup.NewClient(cfg.Layout.SupervisorSocket())
	a.appCheck.SetSupervisorProbe(func(ctx context.Context) error {
		_, err := appSuper.Status(ctx)
		return err
	}, a.appStore.HasInstalled)
	// Health only reads.
	a.health = health.New(health.Config{
		DB:           db,
		Devices:      a.devices,
		Bus:          a.bus,
		Plugins:      a.host,
		Admins:       a.identity,
		Audit:        a.audit,
		Backup:       a.backup,
		Extra:        []health.ProblemSource{a.backup, a.mqtt, a.streams, a.autoEngine, a.telegram, a.apns, a.appCheck, a.calendarSvc},
		DataDir:      l.Root,
		DBPath:       l.DB(),
		DropCounters: []func() uint64{a.bus.DroppedTotal, a.history.Dropped},
	})
	// A person's command locks automations on the capability (manual
	// override); recorded synchronously within every command.
	a.devices.OnManualCommand(a.autoEngine.RecordManualCommand)
	// Time and sun triggers follow the home's location and time zone.
	a.settings.OnChange(func(key string) {
		// A new system language restarts the plugins so that they report
		// their names in it. Asynchronous: stopping plugins takes a while;
		// ApplyLocale does nothing before the host started or once it stops.
		if key == "" || key == plugins.SettingLocale {
			go a.host.ApplyLocale(context.Background())
		}
		if key == "" || strings.HasPrefix(key, "location.") {
			a.autoEngine.Reschedule()
			// Plugins with needs: [location] follow the home's location.
			go a.host.LocationChanged(context.Background())
			// All-day and floating events move with the time zone.
			a.calendarSvc.ZoneChanged()
		}
	})
	// A merge rewrites device references in stored rules; the engine then
	// reloads the rules whose revision changed.
	a.devices.OnDeviceMerged(func(ctx context.Context, fromID, intoID string) error {
		err := a.automations.HandleDeviceMerged(ctx, fromID, intoID)
		a.autoEngine.ReloadAll(context.WithoutCancel(ctx))
		return err
	})
	a.devices.ConfigureCommands(devices.CommandConfig{
		Dispatcher: helpers.NewDispatcher(a.helpers, a.host),
		Audit:      a.audit,
		PINs:       a.identity,
		Settings:   a.settings,
		ActorName:  a.actorName,
		// Wrong PINs count toward the account lockout. A lock blocks new
		// logins and PIN checks; existing sessions stay valid.
		PINFailureHook: a.pinFailed,
		OnResult:       a.health.CommandResult,
	})
	// Apps: each on its own origin (a port of appPorts on the main
	// address's IP, or a hostname routed by the main listener). App
	// traffic is checked against the platform sessions and app rights.
	a.appAuth = apps.NewAuth(api.NewAppSessions(a.identity, a.settings), a.dashboards, time.Now)
	a.appsMgr = apps.NewManager(a.appStore, a.appAuth, listenHost, apps.ProxyOptions{
		IsHTTPS: api.RequestIsHTTPS,
		Audit:   a.auditAppEvent,
	})
	a.appsMgr.MainPort = mainPort
	a.appsMgr.Listen = cfg.AppListen
	// The app ports trust X-Forwarded-* from the same proxies as the main
	// listener; nothing else of the core's middleware applies there (the
	// proxy sets its own framing and Origin rules).
	a.appsMgr.Middleware = api.RealIP(a.settings, a.health.RecordInsecureAccess)
	a.appJobsCtx, a.stopAppJobs = context.WithCancel(context.Background())
	a.appService = &api.AppService{Store: a.appStore, Auth: a.appAuth, Manager: a.appsMgr, Checker: a.appCheck,
		Super: appSuper, BaseCtx: a.appJobsCtx, Bus: a.bus}
	// A port taken by something else is tried again every check round.
	a.appCheck.SetPortRetry(a.appsMgr.AnyPortBusy, a.appsMgr.Reload)
	if err := a.newMarket(appSuper, marketTemplates, cfg.Launcher); err != nil {
		db.Close()
		return nil, err
	}
	a.appLog = cfg.AppLog
	if a.appLog == nil {
		a.appLog = applog.NewSink()
	}
	var logCtx context.Context
	logCtx, a.stopAppLog = context.WithCancel(context.Background())
	a.appLogDone = a.appLog.Start(logCtx, db.DB)
	srv := api.NewServer(api.Deps{
		Identity:         a.identity,
		Settings:         a.settings,
		Audit:            a.audit,
		Bus:              a.bus,
		Grants:           a.grants,
		Engine:           a.engine,
		Devices:          a.devices,
		Helpers:          a.helpers,
		Mobile:           a.mobile,
		Automations:      a.automations,
		Notify:           a.notifier,
		Push:             a.push,
		Telegram:         a.telegram,
		Apns:             a.apns,
		Signal:           a.signal,
		Alexa:            a.alexa,
		AutomationEngine: a.autoEngine,
		Dashboards:       a.dashboards,
		History:          history.NewReader(db),
		Plugins:          a.host,
		Tokens:           policy.NewIdentityTokens(a.identity),
		Health:           a.health,
		Metrics:          health.MetricsHandler(a.health, a.bus.DroppedTotal, a.mqtt),
		MQTT:             a.mqtt,
		Hardware:         a.hardware,
		Widgets:          a.widgets,
		WidgetGitHub:     a.widgetGH,
		PluginGitHub:     a.pluginGH,
		Geocoder:         a.geocoder,
		Tiles:            a.mapTiles,
		Streams:          a.streams,
		Backup:           a.backup,
		SelfUpdate:       a.selfUpdate,
		SysInfo:          a.sysinfo,
		Restart:          a.requestRestart,
		Apps:             a.appsMgr,
		AppService:       a.appService,
		AppLog:           a.appLog,
		Market:           a.marketSources,
		MarketInstaller:  a.marketInst,
		Tasks:            a.tasks,
		Calendars:        a.calendars,
		CalendarService:  a.calendarSvc,
		CalendarLocation: func() *time.Location { return geo().Loc },
		Statistics:       a.stats,
	})
	a.handler, a.api = srv, srv
	return a, nil
}

// newMarket wires the marketplace (spec §4–§8): the sources, the
// supervisor-backed app installer and the package installer. With
// isolation the launcher installs market plugins (root-owned copies),
// without it the core does (plugins.ExecInstaller).
func (a *App) newMarket(appSuper *appsup.Client, templates *dashboards.TemplateStore, launcher plugins.Launcher) error {
	l := a.cfg.Layout
	catalog, err := supervisor.LoadCatalog()
	if err != nil {
		return fmt.Errorf("app: app catalog: %w", err)
	}
	a.marketSources = market.NewSources(a.db, nil, l.MarketMediaDir(), nil)
	marketApps := &market.SupervisorApps{Client: appSuper, Sources: a.marketSources, Catalog: catalog,
		AfterChange: a.appService.Sync}
	a.marketSources.OnIndex = func(ctx context.Context, src market.Source, data []byte, sig string) {
		a.announceMarket() // before the push, which may wait for the supervisor
		marketApps.OnIndex(ctx, src, data, sig)
	}
	// The supervisor gets the indexes again after it lost them (restart).
	a.appCheck.SetSupervisorSync(marketApps.Sync)
	var ops plugins.PluginInstaller = plugins.ExecInstaller{MarketDir: l.MarketPluginsDir(),
		StagingDir: l.MarketStagingDir(), DataDir: l.Plugins()}
	if li, ok := launcher.(plugins.PluginInstaller); ok && a.host.IsolationEnabled() {
		ops = li
	}
	a.marketInst = market.NewInstaller(market.InstallerDeps{
		DB:        a.db,
		Sources:   a.marketSources,
		Plugins:   a.host,
		PluginOps: ops,
		Widgets:   a.widgets,
		BuiltinWidget: func(typ string) bool {
			_, ok := dashboards.BuiltinCatalog().Lookup(typ)
			return ok
		},
		Templates:   templates,
		Apps:        marketApps,
		StagingDir:  l.MarketStagingDir(),
		DownloadDir: l.MarketDownloadsDir(),
		Audit:       a.audit,
		Notify:      a.announceMarket,
	})
	// A widget package from the marketplace is not replaced by an upload.
	a.widgets.IsMarket = a.marketInst.IsMarketWidget
	// Widget packages from GitHub releases: API and downloads never reach
	// private addresses, whatever GitHub's names resolve to.
	a.widgetGH = widgetgh.New(a.db, a.widgets, func() (*http.Client, error) {
		return a.marketSources.PublicContentClient(), nil
	}, slog.Default())
	// Plugins from GitHub releases: the same content client, installed
	// through the marketplace installer (job slot, staging, stop and rescan).
	a.pluginGH = plugingh.New(a.db, a.marketInst, func() (*http.Client, error) {
		return a.marketSources.PublicContentClient(), nil
	}, slog.Default())
	// Address search: the same client, so Nominatim's name cannot lead
	// to the local network.
	a.geocoder = &geocode.Service{Client: func() (*http.Client, error) {
		return a.marketSources.PublicContentClient(), nil
	}, UserAgent: "HomeSphere/" + version.Version}
	// Map tiles: the same client; the User-Agent names the project and its
	// page (the tile usage policy asks for it), nothing of the installation.
	a.mapTiles = &maptiles.Service{Settings: a.settings, Dir: l.MapTiles(), Client: func() (*http.Client, error) {
		return a.marketSources.PublicContentClient(), nil
	}, UserAgent: "HomeSphere/" + version.Version + " (+https://github.com/Code-Sphere-Development/HomeSphere; self-hosted smart home, tile cache)"}
	return nil
}

// announceMarket tells the WebSocket clients that the marketplace changed.
func (a *App) announceMarket() { a.bus.Publish(events.Event{Kind: events.KindMarketChanged}) }

// Environment variables that point the hardware detection at other
// directories (end-to-end tests fake a stick with them).
const (
	EnvHardwareSerialDir = "SMARTHOME_HARDWARE_SERIAL_DIR"
	EnvHardwareSysfs     = "SMARTHOME_HARDWARE_SYSFS"
)

// EnvUpdateStatusDir is the environment variable with the directory holding
// the host update service's status.json (default selfupdate.DefaultStatusDir,
// a read-only mount).
const EnvUpdateStatusDir = "SMARTHOME_UPDATE_STATUS_DIR"

// EnvAppPorts is the environment variable with the range app ports are
// taken from ("from-to", default apps.DefaultPortRange).
const EnvAppPorts = "SMARTHOME_APP_PORTS"

// bundledDirs returns the directory of the bundled plugins: the first
// plugin directory (/opt/smarthome/plugins in the image).
func bundledDirs(dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	return dirs[:1]
}

// manualDirs returns the directories of hand-placed plugins: every plugin
// directory after the first.
func manualDirs(dirs []string) []string {
	if len(dirs) <= 1 {
		return nil
	}
	return dirs[1:]
}

// listenAddr returns the host and port of the main listener: those of
// cfg.Listener if set, else of cfg.Listen. An empty Listen gives "" and 0.
func listenAddr(cfg Config) (string, int, error) {
	addr := cfg.Listen
	if cfg.Listener != nil {
		addr = cfg.Listener.Addr().String()
	}
	if addr == "" {
		return "", 0, nil
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, fmt.Errorf("app: listen address %q: %w", addr, err)
	}
	p, err := net.LookupPort("tcp", port)
	if err != nil {
		return "", 0, fmt.Errorf("app: listen address %q: %w", addr, err)
	}
	return host, p, nil
}

// platformURL is the apps.platform_url setting ("" if unset or unreadable).
func (a *App) platformURL(ctx context.Context) string {
	v, err := a.settings.GetString(ctx, apps.SettingPlatformURL)
	if err != nil {
		slog.Warn("app: platform url unreadable", "err", err)
		return ""
	}
	return v
}

// auditAppEvent records a security event on an app origin (a planted
// second app session cookie: "auth.cookie_conflict").
func (a *App) auditAppEvent(action string, r *http.Request) {
	ctx := context.WithoutCancel(r.Context())
	e := audit.AdminEntry(audit.Actor{Kind: "anonymous"}, action, "app", apps.AuditAppID(r), "",
		map[string]any{"ip": api.ClientIP(ctx)})
	e.Result = "signed_out"
	if err := a.audit.Record(ctx, e); err != nil {
		slog.Error("app: audit app event", "action", action, "err", err)
	}
}

// newMQTT creates the embedded MQTT broker from the settings (read at
// start: changes apply when the core is started the next time).
func newMQTT(db *store.DB, st *settings.Service, cfg Config) (*mqtt.Broker, error) {
	ctx := context.Background()
	opts := mqtt.Options{LocalAddr: cfg.MQTTLocalAddr}
	if opts.LocalAddr == "" {
		opts.LocalAddr = os.Getenv(mqtt.EnvListen)
	}
	lan, err := st.GetBool(ctx, mqtt.SettingLANEnabled)
	if err != nil {
		return nil, fmt.Errorf("app: %w", err)
	}
	if lan {
		port, err := st.GetInt(ctx, mqtt.SettingLANPort)
		if err != nil {
			return nil, fmt.Errorf("app: %w", err)
		}
		opts.LANAddr = net.JoinHostPort("", strconv.Itoa(port))
	}
	b, err := mqtt.New(db, opts)
	if err != nil {
		return nil, err
	}
	b.UseSettings(st)
	return b, nil
}

// pinFailed counts a wrong PIN toward the user's lockout and audits the
// lock if this attempt triggered it.
func (a *App) pinFailed(ctx context.Context, userID string) {
	lt, err := a.identity.RecordFailure(ctx, userID, identity.FailurePIN, identity.ClientProof{})
	if err != nil {
		slog.Error("app: record PIN failure", "user_id", userID, "err", err)
		return
	}
	if lt == nil {
		return
	}
	name := a.actorName(ctx, policy.Actor{UserID: userID})
	e := audit.AdminEntry(audit.Actor{Kind: "user", ID: userID, Name: name}, "auth.lockout", "user", userID, name,
		map[string]any{"kind": lt.Kind, "until": lt.Until})
	e.Result = "account_locked"
	if err := a.audit.Record(ctx, e); err != nil {
		slog.Error("app: audit lockout", "err", err)
	}
}

// actorName is the display name of an actor's user for the audit log.
func (a *App) actorName(ctx context.Context, act policy.Actor) string {
	if act.UserID == "" {
		return ""
	}
	u, err := a.identity.GetUser(ctx, act.UserID)
	if err != nil {
		return act.UserID
	}
	return u.DisplayName
}

// afterImport reloads what caches imported configuration: settings, the
// policy engine (users, roles, grants), device views and the plugins whose
// enabled flag or configuration changed.
func (a *App) afterImport(ctx context.Context, changes []backup.Change) {
	a.settings.Reload()
	a.grants.NotifyChanged()
	a.bus.Publish(events.Event{Kind: events.KindDeviceChanged, Payload: "import"})
	for _, c := range changes {
		if c.Kind != "plugin" || c.Action == backup.ActionUnchanged {
			continue
		}
		if err := a.host.ReloadStored(ctx, c.ID); err != nil {
			slog.Error("app: apply imported plugin configuration", "plugin", c.ID, "err", err)
		}
	}
}

// beforeImport remembers who could see which calendar before an import,
// so the imported calendars are also announced to those who lose access.
func (a *App) beforeImport(ctx context.Context) func(context.Context, []backup.Change) {
	access, err := a.calendars.AllAccess(ctx)
	if err != nil {
		slog.Error("app: calendar access before import", "err", err)
	}
	return func(_ context.Context, changes []backup.Change) { a.afterCalendarImport(changes, access) }
}

// afterCalendarImport publishes calendars_changed for the imported
// calendars that changed (before: their former access entries) and has
// the changed sources synced at once.
func (a *App) afterCalendarImport(changes []backup.Change, before map[string][]calendar.AccessEntry) {
	var ids []string
	for _, c := range changes {
		if c.Action != backup.ActionCreate && c.Action != backup.ActionUpdate {
			continue
		}
		switch c.Kind {
		case "calendar":
			ids = append(ids, c.ID)
		case "calendar_source":
			a.calendarSvc.ResyncSoon(c.ID)
		}
	}
	a.calendarSvc.SyncSoon()
	if len(ids) == 0 {
		return
	}
	slices.Sort(ids)
	prev := map[string][]calendar.AccessEntry{}
	for _, id := range ids {
		if e, ok := before[id]; ok {
			prev[id] = e
		}
	}
	a.bus.Publish(events.Event{Kind: events.KindCalendarsChanged,
		Payload: calendar.ChangedEvent{CalendarIDs: ids, Before: prev}, At: time.Now()})
}

// requestRestart ends Run with ErrRestart (after a restore was staged or an
// administrator asked for a restart).
func (a *App) requestRestart() {
	select {
	case a.restart <- struct{}{}:
	default:
	}
}

// OnShutdown registers fn to be called when the HTTP server begins to shut
// down, for connections http.Server.Shutdown does not track (hijacked
// ones such as WebSockets, Task 14): fn should tell them to close. Call it
// before Run.
func (a *App) OnShutdown(fn func()) { a.shutdownHooks = append(a.shutdownHooks, fn) }

// Handler is the HTTP handler of the core.
func (a *App) Handler() http.Handler { return a.handler }

// Run starts the policy engine, the history writer, the health checks, the
// backup schedule, the plugin host and the HTTP server and blocks until
// ctx is done, the server fails or a restart is requested (ErrRestart).
// It then shuts down in reverse order – HTTP, plugin host, backup
// schedule, health checks, history writer, engine – and closes the store.
func (a *App) Run(ctx context.Context) (err error) {
	defer func() {
		if cerr := a.Close(); err == nil {
			err = cerr
		}
	}()
	ln := a.cfg.Listener
	if ln == nil {
		if ln, err = net.Listen("tcp", a.cfg.Listen); err != nil {
			return err
		}
	}
	defer ln.Close() // no-op after Shutdown closed it
	// Off the request path: the first unknown-user sign-in must not pay
	// the timing dummy's one-time cost (a timing signal).
	go identity.WarmTimingDummy()

	engCtx, stopEngine := context.WithCancel(context.Background())
	var engWG sync.WaitGroup
	engWG.Go(func() { a.engine.Run(engCtx) })
	defer func() {
		stopEngine()
		engWG.Wait()
	}()

	// The history writer outlives the plugin host (whose shutdown still
	// publishes state changes) and ends, flushing what is pending, before the
	// store is closed.
	histCtx, stopHistory := context.WithCancel(context.Background())
	var histWG sync.WaitGroup
	histWG.Go(func() { a.history.Run(histCtx) })
	histWG.Go(func() { a.stats.Run(histCtx) })
	defer func() {
		stopHistory()
		histWG.Wait()
	}()

	// The health checks read the store and the plugin host: they end after
	// the host stopped and before the store is closed.
	healthCtx, stopHealth := context.WithCancel(context.Background())
	var healthWG sync.WaitGroup
	healthWG.Go(func() { a.health.Run(healthCtx) })
	defer func() {
		stopHealth()
		healthWG.Wait()
	}()

	// The hardware detection refreshes every minute until ctx is done.
	hwCtx, stopHardware := context.WithCancel(context.Background())
	var hwWG sync.WaitGroup
	hwWG.Go(func() { a.hardware.Loop(hwCtx) })
	defer func() {
		stopHardware()
		hwWG.Wait()
	}()

	// Scheduled backups use the store: they end before it is closed.
	backupCtx, stopBackup := context.WithCancel(context.Background())
	var backupWG sync.WaitGroup
	backupWG.Go(func() { a.backup.Run(backupCtx) })
	defer func() {
		stopBackup()
		backupWG.Wait()
	}()

	// The MQTT broker is what plugins (Zigbee2MQTT) talk to: it starts
	// before the plugin host and ends after it. A broker that cannot start
	// (port in use) is a health problem, not fatal.
	if on, err := a.settings.GetBool(context.Background(), mqtt.SettingEnabled); err != nil || on {
		if err := a.mqtt.Start(context.Background()); err != nil {
			slog.Error("app: mqtt broker not started", "err", err)
		}
	}
	defer a.mqtt.Close()

	// The official source exists before anything reads the sources. A bad
	// built-in key is logged; the platform runs without that source.
	if err := a.marketSources.Seed(context.Background()); err != nil {
		slog.Error("app: market: official source not seeded", "err", err)
	}
	// The host's lifetime is ended by Stop below, not by ctx: plugins must
	// outlive the HTTP server during shutdown.
	if err := a.host.Start(context.Background()); err != nil {
		return err
	}
	defer a.host.Stop()
	// The helper devices are reported after the host reset the plugins'
	// availability (the host leaves the "helpers" source alone).
	if err := a.helpers.Start(context.Background()); err != nil {
		return err
	}
	defer a.helpers.Close()
	// The app devices follow: their connectivity check runs while the core does.
	if err := a.mobile.Start(context.Background()); err != nil {
		return err
	}
	defer a.mobile.Close()
	// Telegram polls for link codes; it closes after the notifier, whose
	// worker may still be delivering through it.
	if err := a.telegram.Start(); err != nil {
		return err
	}
	defer a.telegram.Close()
	if err := a.apns.Start(); err != nil {
		return err
	}
	// Critical messages still waiting for acknowledgement resume
	// repeating; the notifier outlives the automations that send to it.
	if err := a.notifier.Start(context.Background()); err != nil {
		return err
	}
	defer a.notifier.Close()
	// Automations run once the helper devices (modes, presence) are
	// reported; they stop before the helpers and the plugin host.
	if err := a.autoEngine.Start(context.Background()); err != nil {
		return err
	}
	defer a.autoEngine.Close()
	// Timers that ran out while the core was down finish now, so the rules
	// listening for them see it.
	if err := a.helpers.ResumeTimers(context.Background()); err != nil {
		return err
	}
	// The task history older than tasks.history_days is pruned daily;
	// task reminders run while the notifier is up (stopped before it);
	// the task triggers of automations fire while the engine runs.
	tasksCtx, stopTasks := context.WithCancel(context.Background())
	var tasksWG sync.WaitGroup
	tasksWG.Go(func() { a.pruneTaskHistory(tasksCtx) })
	tasksWG.Go(func() { a.taskAuto.Run(tasksCtx) })
	tasksWG.Go(func() { a.tasks.RunPluginSync(tasksCtx) })
	reminder := tasks.NewReminder(a.tasks, a.notifier, nil, tasks.ReminderTimeSetting(a.settings), a.bus)
	tasksWG.Go(func() { reminder.Run(tasksCtx) })
	defer func() {
		stopTasks()
		tasksWG.Wait()
	}()
	// Calendars are synced while the core runs; the calendar triggers of
	// automations fire while the engine runs.
	calendarCtx, stopCalendars := context.WithCancel(context.Background())
	var calendarWG sync.WaitGroup
	calendarWG.Go(func() { a.calendarSvc.Run(calendarCtx) })
	calendarWG.Go(func() { a.calendarAuto.Run(calendarCtx) })
	defer func() {
		stopCalendars()
		calendarWG.Wait()
	}()
	// The default rules (disabled) are created once an administrator and
	// matching devices exist: right away, and later while some are still
	// missing (first setup, devices added afterwards).
	defaultsCtx, stopDefaults := context.WithCancel(context.Background())
	var defaultsWG sync.WaitGroup
	defaultsWG.Go(func() { a.ensureDefaultRules(defaultsCtx) })
	defer func() {
		stopDefaults()
		defaultsWG.Wait()
	}()
	// go2rtc ends after the camera stream connections (closed with the
	// other WebSockets below).
	defer a.streams.Close()
	// WebSockets are hijacked connections http.Server.Shutdown neither
	// tracks nor closes: once HTTP is shut down (this defer runs before
	// host.Stop and Close), close them with 1001 and wait for their run
	// loops, which use the store.
	defer a.api.CloseWebSockets()
	// The app ports proxy with the platform sessions (store): opened
	// before the main listener, closed right after its shutdown, once the
	// availability checks and the job follow-ups deferred below have ended
	// (defers run in reverse). A busy port is logged, not fatal.
	if err := a.appsMgr.Start(context.Background()); err != nil {
		return fmt.Errorf("app: app ports: %w", err)
	}
	defer a.appsMgr.Close()
	// Installed apps are reconciled with the supervisor in the background,
	// only when it answers, so the start never waits for it. Job follow-ups
	// of the admin API end with the app (before the store closes).
	a.appService.StartSync()
	defer func() {
		a.stopAppJobs()
		a.appService.WaitJobs()
	}()
	// Availability checks of the apps feed the health problems.
	checkCtx, stopChecks := context.WithCancel(context.Background())
	var checkWG sync.WaitGroup
	checkWG.Go(func() { a.appCheck.Run(checkCtx) })
	defer func() {
		stopChecks()
		checkWG.Wait()
	}()

	// Market packages missing on disk (after a restore) are reinstalled
	// before the API serves, one after the other, each within its own
	// deadline; failures are recorded with the packages and never stop the
	// start. A signal (ctx) interrupts Restore; the packages it did not
	// finish are tried at the next start.
	if err := a.marketInst.Restore(ctx); err != nil {
		slog.Error("app: market: restore installed packages", "err", err)
	}
	// Sources are fetched in the background (first after a minute, then
	// every 6 h); the loop and the media prefetch end before the store.
	marketCtx, stopMarket := context.WithCancel(context.Background())
	var marketWG sync.WaitGroup
	marketWG.Go(func() { a.marketSources.Run(marketCtx) })
	marketWG.Go(func() { a.widgetGH.Run(marketCtx) })
	marketWG.Go(func() { a.pluginGH.Run(marketCtx) })
	marketWG.Go(func() { a.selfUpdate.Run(marketCtx) })
	defer func() {
		stopMarket()
		marketWG.Wait()
		a.marketSources.Close()
	}()
	// Deferred after the sources, so it runs before them: the installer
	// cancels a running job and waits (bounded) for it while the sources,
	// the app follow-ups, the app ports and the plugin host it uses are
	// still there.
	defer a.marketInst.Close()

	srv := &http.Server{Handler: a.handler, ReadHeaderTimeout: 10 * time.Second}
	for _, fn := range a.shutdownHooks {
		srv.RegisterOnShutdown(fn)
	}
	// Tell open WebSockets to go away as soon as shutdown begins (the
	// deferred call above waits for them).
	srv.RegisterOnShutdown(a.api.CloseWebSockets)
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	slog.Info("listening", "addr", ln.Addr().String(), "dev", a.cfg.Dev, "plugin_isolation", a.host.IsolationEnabled())

	restart := false
	select {
	case err := <-serveErr:
		return fmt.Errorf("app: http server: %w", err)
	case <-ctx.Done():
	case <-a.restart:
		// The response that asked for the restart is sent: Shutdown waits
		// for it.
		slog.Info("restart requested, shutting down", "exit_code", backup.ExitRestart)
		restart = true
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		// Requests still running after the grace period are cut off before
		// the plugin host and the store go away under them.
		_ = srv.Close()
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("app: http shutdown: %w", err)
		}
	}
	if restart {
		return ErrRestart
	}
	return nil
}

// Close closes the store. Run calls it on return; it is idempotent.
func (a *App) Close() error {
	a.closeOnce.Do(func() {
		if a.beforeClose != nil {
			a.beforeClose()
		}
		if a.stopAppLog != nil {
			a.stopAppLog() // the writer drains its queue before the store goes
			<-a.appLogDone
		}
		a.closeErr = a.db.Close()
	})
	return a.closeErr
}

// taskPruneEvery is how often the task history is pruned.
const taskPruneEvery = 24 * time.Hour

// pruneTaskHistory deletes the task history older than
// tasks.history_days, now and every taskPruneEvery until ctx ends.
func (a *App) pruneTaskHistory(ctx context.Context) {
	t := time.NewTicker(taskPruneEvery)
	defer t.Stop()
	for {
		if n, err := a.tasks.PruneHistory(ctx); err != nil && ctx.Err() == nil {
			slog.Error("app: prune task history", "err", err)
		} else if n > 0 {
			slog.Info("app: task history pruned", "entries", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// defaultRulesEvery is how often missing default rules are looked for.
const defaultRulesEvery = 10 * time.Minute

// ensureDefaultRules creates the default automation rules, now and every
// defaultRulesEvery until ctx ends. Each default is created only once.
func (a *App) ensureDefaultRules(ctx context.Context) {
	t := time.NewTicker(defaultRulesEvery)
	defer t.Stop()
	for {
		if err := a.createDefaultRules(ctx); err != nil && ctx.Err() == nil {
			slog.Error("app: default automation rules", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *App) createDefaultRules(ctx context.Context) error {
	users, err := a.identity.ListUsers(ctx)
	if err != nil {
		return err
	}
	// The rules have no owner; the language of their texts is the first
	// administrator's, so nothing is created before one exists (the setup).
	var in automations.DefaultsInput
	found := false
	for _, u := range users {
		if u.IsAdmin && !u.Disabled && u.Kind == identity.KindPerson {
			in.Locale, found = u.Locale, true
			break
		}
	}
	if !found {
		return nil
	}
	caps, err := a.devices.HealthSnapshot(ctx)
	if err != nil {
		return err
	}
	for _, c := range caps {
		in.Capabilities = append(in.Capabilities, automations.DefaultCap{ID: c.CapabilityID, DisplayType: c.DisplayType})
	}
	in.OnChange = func(ctx context.Context, id string) {
		if err := a.autoEngine.Reload(ctx, id); err != nil {
			slog.Error("app: reload default rule", "automation", id, "err", err)
		}
	}
	return a.automations.EnsureDefaults(ctx, in)
}

// realClock is the wall clock of the calendar service.
type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) automations.Timer {
	return time.AfterFunc(d, f)
}
