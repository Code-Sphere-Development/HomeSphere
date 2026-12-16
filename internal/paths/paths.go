// Package paths is the layout of the data directory. Every component uses
// it instead of joining paths itself, so the layout is the same with and
// without plugin isolation:
//
//	<data>/                        root 0711 (isolated) or the core user 0700
//	<data>/core/                   core 0700: everything the core writes
//	<data>/core/smarthome.db*      core 0600
//	<data>/core/secret.key         core 0600
//	<data>/core/backups/           core 0700
//	<data>/core/tiles/             core 0700: cache of map tiles
//	<data>/core/update/            core 0700: update requests of the web interface
//	<data>/core/widgets/<id>/      core 0700: uploaded widget packages
//	<data>/core/restore-pending.db core 0600: a restore applied at the next start
//	<data>/core/market/staging/<id>/ core: a market plugin unpacked for install
//	<data>/run/                    root 0711
//	<data>/run/plugins/            core 0711: the core's plugin sockets
//	<data>/run/plugins/<id>.sock   plugin 0600
//	<data>/launcher/uids.json      root 0700/0600: plugin ID → UID
//	<data>/plugins/                root 0711
//	<data>/plugins/<id>/           plugin 0700: the plugin's data and HOME
//	<data>/market/plugins/         root 0755: installed market plugins
//	<data>/market/plugins/<id>/    root 0755 (files 0644): one market plugin,
//	                               its previous version in <id>.prev
//
// With isolation, <data>, run/, launcher/ and plugins/ belong to root, so
// the core (which only owns core/ and run/plugins/) cannot rename or
// replace the launcher's state. Without isolation everything belongs to
// the user running smarthome.
package paths

import "path/filepath"

// Layout is the data directory layout below Root (absolute).
type Layout struct {
	Root string
}

// New returns the layout of the data directory root.
func New(root string) Layout { return Layout{Root: root} }

// Core is the core's own directory.
func (l Layout) Core() string { return filepath.Join(l.Root, "core") }

// DB is the SQLite database.
func (l Layout) DB() string { return filepath.Join(l.Core(), "smarthome.db") }

// SecretKey is the key file of secrets.Box.
func (l Layout) SecretKey() string { return filepath.Join(l.Core(), "secret.key") }

// Backups holds the backups.
func (l Layout) Backups() string { return filepath.Join(l.Core(), "backups") }

// Widgets holds the uploaded widget packages (internal/widgets). It lies
// below core/: with isolation the core cannot create directories in
// <data> itself.
func (l Layout) Widgets() string { return filepath.Join(l.Core(), "widgets") }

// ServeLock is the lock file a running server holds (flock), so offline
// commands that must not run alongside it can tell.
func (l Layout) ServeLock() string { return filepath.Join(l.Core(), "serve.lock") }

// RestorePending is a database staged for restore: the core replaces DB
// with it at its next start (internal/backup).
func (l Layout) RestorePending() string { return filepath.Join(l.Core(), "restore-pending.db") }

// DashboardBackgrounds holds the background images of dashboards, one file
// per dashboard ID (internal/dashboards).
func (l Layout) DashboardBackgrounds() string {
	return filepath.Join(l.Core(), "dashboards", "backgrounds")
}

// MapTiles caches the map tiles of the Karte dashboard (internal/maptiles).
// It is not part of backups (they hold the database only) and can be deleted
// at any time.
func (l Layout) MapTiles() string { return filepath.Join(l.Core(), "tiles") }

// MarketStagingDir holds market plugins the core unpacked for the
// launcher's install operation, one directory per plugin ID.
func (l Layout) MarketStagingDir() string { return filepath.Join(l.Core(), "market", "staging") }

// MarketTemplatesDir holds installed marketplace dashboard templates
// (<id>.json).
func (l Layout) MarketTemplatesDir() string { return filepath.Join(l.Core(), "market", "templates") }

// MarketMediaDir caches the icons and screenshots of the marketplace
// sources (<sha256>).
func (l Layout) MarketMediaDir() string { return filepath.Join(l.Core(), "market", "media") }

// MarketDownloadsDir holds market artifacts while they are installed.
func (l Layout) MarketDownloadsDir() string { return filepath.Join(l.Core(), "market", "downloads") }

// MarketPluginsDir is the plugin directory of installed market plugins
// (root-owned with isolation).
func (l Layout) MarketPluginsDir() string { return filepath.Join(l.Root, "market", "plugins") }

// Run holds runtime files (root-owned with isolation).
func (l Layout) Run() string { return filepath.Join(l.Root, "run") }

// PluginSockets is the directory of the plugin sockets
// (plugins.HostConfig.RunDir).
func (l Layout) PluginSockets() string { return filepath.Join(l.Run(), "plugins") }

// PluginSocket is the socket of plugin id.
func (l Layout) PluginSocket(id string) string { return filepath.Join(l.PluginSockets(), id+".sock") }

// Plugins is the parent of the plugins' data directories
// (plugins.HostConfig.DataDir).
func (l Layout) Plugins() string { return filepath.Join(l.Root, "plugins") }

// PluginData is the data directory of plugin id.
func (l Layout) PluginData(id string) string { return filepath.Join(l.Plugins(), id) }

// SupervisorSocket is the API socket of the app supervisor
// (cmd/smarthome-supervisor); the core's client connects to it.
func (l Layout) SupervisorSocket() string {
	return filepath.Join(l.Root, "supervisor", "supervisor.sock")
}

// Launcher is the launcher's private directory.
func (l Layout) Launcher() string { return filepath.Join(l.Root, "launcher") }

// LegacyFiles are core files at their pre-core/ location; serve refuses to
// start while one exists.
func (l Layout) LegacyFiles() []string {
	return []string{filepath.Join(l.Root, "smarthome.db"), filepath.Join(l.Root, "secret.key")}
}

// UpdateDir is where the core writes its update requests (request,
// check-request); the host update service (deploy/homesphere) only looks at
// them. The host's status.json is not here: it lives in a root-owned
// directory mounted read-only (internal/selfupdate.DefaultStatusDir).
func (l Layout) UpdateDir() string { return filepath.Join(l.Core(), "update") }
