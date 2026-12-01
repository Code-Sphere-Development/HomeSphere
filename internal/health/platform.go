package health

import (
	"context"
	"strings"
	"time"

	"smarthome/internal/identity"
	"smarthome/internal/plugins"
)

// Platform problem kinds.
const (
	KindPluginDown              = "plugin_down"
	KindPluginRestarting        = "plugin_restarting"
	KindLauncherGone            = "launcher_gone"
	KindBridgeDisconnected      = "bridge_disconnected"
	KindDiskLow                 = "disk_low"
	KindBackupOld               = "backup_old"
	KindEventsDropped           = "events_dropped"
	KindAdminWithout2FA         = "admin_without_2fa"
	KindPluginIsolationDisabled = "plugin_isolation_disabled"
	KindInsecureExternalAccess  = "insecure_external_access"
	KindManyFailedLogins        = "many_failed_logins"
	// KindMassOutage: many of a plugin's devices went unavailable at once
	// (see OutageDetector).
	KindMassOutage = "mass_outage"
	// KindMQTTBrokerDown: the embedded MQTT broker is enabled but not
	// listening (raised by the mqtt package).
	KindMQTTBrokerDown = "mqtt_broker_down"
	// KindStreamProxyCrashing: go2rtc (camera live video) keeps exiting
	// (raised by the stream package).
	KindStreamProxyCrashing = "stream_proxy_crashing"
	// Raised by the backup package (Config.Extra).
	KindBackupFailed       = "backup_failed"
	KindBackupTargetFailed = "backup_target_failed"
	KindBackupRemoteFailed = "backup_remote_failed"
	KindSecretsUnreadable  = "secrets_unreadable"
	// Raised by the apps package (Config.Extra): an app's upstream does not
	// answer, or installed apps exist but the supervisor does not.
	KindAppUnreachable        = "app_unreachable"
	KindSupervisorUnreachable = "supervisor_unreachable"
	// Raised by the selfupdate package (Config.Extra): the host found new
	// commits for HomeSphere (a hint, severity warning, not an error).
	KindUpdateAvailable = "update_available"
)

// BridgePluginID is the Home Assistant bridge plugin: when it runs but all
// its capabilities are unavailable, the connection to HA is down.
const BridgePluginID = "hass"

// Platform check thresholds.
const (
	diskLowRatio       = 0.10 // free share of the data directory's file system
	backupMaxAge       = 48 * time.Hour
	failedLoginsMax    = 20 // per failedLoginsWindow
	failedLoginsWindow = time.Hour
	droppedWindow      = time.Hour
	insecureWindow     = 24 * time.Hour
)

// failedLoginActions are the audit actions counted as failed sign-ins.
var failedLoginActions = []string{"auth.login_failed", "auth.mfa_failed"}

// PluginSource is what health uses of the plugin host (*plugins.Host).
type PluginSource interface {
	List(ctx context.Context) []plugins.PluginStatus
	IsolationEnabled() bool
}

// BackupInfo tells when the last backup was made; ok is false while that
// is unknown (no backups yet), and then no backup_old problem is raised.
// Implemented by the backup package (Task 18).
type BackupInfo interface {
	LastBackup(ctx context.Context) (time.Time, bool)
}

// NoBackupInfo is the BackupInfo until backups exist: always unknown.
type NoBackupInfo struct{}

// LastBackup implements BackupInfo.
func (NoBackupInfo) LastBackup(context.Context) (time.Time, bool) { return time.Time{}, false }

// ProblemSource reports problems a component knows about itself (the
// backup package: failed backups, secrets the key cannot open). A Since
// left zero is filled in like for the service's own problems.
type ProblemSource interface {
	Problems(ctx context.Context) []Problem
}

// AdminSource lists administrators without a second factor
// (*identity.Service).
type AdminSource interface {
	AdminsWithoutMFA(ctx context.Context) ([]identity.User, error)
}

// ActionCounter counts audit entries (*audit.Log).
type ActionCounter interface {
	CountActions(ctx context.Context, actions []string, since time.Time) (int, error)
	CountCommandsOK(ctx context.Context, capIDs []string, since time.Time) (map[string]int, error)
}

// Resources measures the host: the file system of a path (free and total
// bytes) and the memory the process uses.
type Resources interface {
	Disk(path string) (free, total uint64, err error)
	Memory() uint64
}

// ResourceInfo is the measured resources of the last check (disk values
// are 0 if they could not be read).
type ResourceInfo struct {
	DiskFreeBytes, DiskTotalBytes uint64
	MemoryBytes                   uint64
	DBBytes                       int64
}

// pluginCaps counts a plugin's capabilities and how many are unavailable.
type pluginCaps struct{ total, unavailable int }

// platformInput is what checkPlatform works on.
type platformInput struct {
	now          time.Time
	plugins      []plugins.PluginStatus
	hasPlugins   bool
	isolated     bool
	caps         map[string]pluginCaps
	disk         ResourceInfo
	diskKnown    bool
	lastBackup   time.Time
	backupKnown  bool
	admins       []identity.User
	failedLogins int
	insecureAt   time.Time
	insecureIP   string
	droppedSince time.Time // start of the current run of drops, zero if none in droppedWindow
	droppedTotal uint64
}

// checkPlatform derives the platform and security problems. Problems
// without a start in the data have a zero Since (filled in by the service).
func checkPlatform(in platformInput) []Problem {
	var out []Problem
	add := func(p Problem) { out = append(out, p) }
	for _, p := range in.plugins {
		if !p.Enabled {
			continue
		}
		detail := map[string]any{"status": p.Status, "last_error": p.LastError, "restarts_24h": p.Restarts24h}
		pr := Problem{PluginID: p.ID, Since: p.UpdatedAt, Detail: detail}
		switch {
		case p.Status != plugins.StatusReady && strings.Contains(p.LastError, plugins.ErrLauncherGone.Error()):
			pr.Kind, pr.Severity = KindLauncherGone, SeverityProblem
		case p.Status == plugins.StatusFailed:
			pr.Kind, pr.Severity = KindPluginDown, SeverityProblem
		case p.Status == plugins.StatusBackoff,
			p.Status == plugins.StatusStarting && p.Restarts24h > 0:
			pr.Kind, pr.Severity = KindPluginRestarting, SeverityWarning
		case p.ID == BridgePluginID && p.Status == plugins.StatusReady &&
			in.caps[p.ID].total > 0 && in.caps[p.ID].unavailable == in.caps[p.ID].total:
			pr.Kind, pr.Severity, pr.Since = KindBridgeDisconnected, SeverityProblem, time.Time{}
			pr.Detail = map[string]any{"capabilities": in.caps[p.ID].total}
		default:
			continue
		}
		add(pr)
	}
	if in.hasPlugins && !in.isolated {
		add(Problem{Kind: KindPluginIsolationDisabled, Severity: SeverityWarning, Detail: map[string]any{}})
	}
	if in.diskKnown && in.disk.DiskTotalBytes > 0 &&
		float64(in.disk.DiskFreeBytes) < diskLowRatio*float64(in.disk.DiskTotalBytes) {
		add(Problem{Kind: KindDiskLow, Severity: SeverityWarning, Detail: map[string]any{
			"free_bytes": in.disk.DiskFreeBytes, "total_bytes": in.disk.DiskTotalBytes}})
	}
	if in.backupKnown && in.now.Sub(in.lastBackup) > backupMaxAge {
		add(Problem{Kind: KindBackupOld, Severity: SeverityWarning, Since: in.lastBackup.Add(backupMaxAge),
			Detail: map[string]any{"last_backup": in.lastBackup}})
	}
	if !in.droppedSince.IsZero() {
		add(Problem{Kind: KindEventsDropped, Severity: SeverityWarning, Since: in.droppedSince,
			Detail: map[string]any{"total": in.droppedTotal}})
	}
	for _, u := range in.admins {
		add(Problem{Kind: KindAdminWithout2FA, Severity: SeverityWarning,
			Detail: map[string]any{"user_id": u.ID, "username": u.Username}})
	}
	if in.failedLogins > failedLoginsMax {
		add(Problem{Kind: KindManyFailedLogins, Severity: SeverityWarning,
			Detail: map[string]any{"count": in.failedLogins, "window_seconds": int64(failedLoginsWindow / time.Second)}})
	}
	if !in.insecureAt.IsZero() && in.now.Sub(in.insecureAt) <= insecureWindow {
		add(Problem{Kind: KindInsecureExternalAccess, Severity: SeverityWarning, Since: in.insecureAt,
			Detail: map[string]any{"client_ip": in.insecureIP, "last_seen_at": in.insecureAt}})
	}
	return out
}
