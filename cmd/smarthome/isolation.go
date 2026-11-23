package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"

	"smarthome/internal/launcher"
	"smarthome/internal/paths"
	"smarthome/internal/plugins"
)

// pluginLauncher is how serve starts plugins.
type pluginLauncher struct {
	launcher plugins.Launcher // isolated if it is the launcher client (plugins.Host.IsolationEnabled)
	stop     func()           // ends the launcher process, if any
}

// startPluginLauncher prepares the data directory (internal/paths) and
// the plugin launcher. As root on Linux without --dev it isolates plugins:
// <data> is laid out with root as owner of everything but core/ and
// run/plugins/, "smarthome launcher" is forked (stays root) and the core
// drops to the core user. Otherwise plugins run as children of the core,
// as the same user, and a warning is logged (health:
// plugin_isolation_disabled).
func startPluginLauncher(l paths.Layout, pluginDirs []string, dev bool) (pluginLauncher, error) {
	unisolated := pluginLauncher{launcher: plugins.ExecLauncher{Stdout: os.Stderr, Stderr: os.Stderr}, stop: func() {}}
	reason := ""
	switch {
	case dev:
		reason = "--dev"
	case !launcher.Supported:
		reason = "isolation needs Linux"
	case os.Geteuid() != 0:
		reason = "not started as root"
	}
	if reason != "" {
		slog.Warn("plugin isolation disabled: plugins run as the core's user", "reason", reason, "uid", os.Geteuid())
		return unisolated, prepareOwnDataDir(l)
	}

	if err := launcher.PrepareDataDir(l.Root, coreUID, coreGID); err != nil {
		return pluginLauncher{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return pluginLauncher{}, err
	}
	// The launcher has no PATH: serve resolves node (best effort) for it.
	node, nodeErr := launcher.NodePath()
	if nodeErr != nil {
		slog.Info("node not found; plugins with runtime node cannot start", "err", nodeErr)
		node = ""
	}
	conn, cmd, err := launcher.Fork(launcher.ForkConfig{Executable: exe, DataDir: l.Root, PluginDirs: pluginDirs,
		CoreUID: coreUID, CoreGID: coreGID, Node: node})
	if err != nil {
		return pluginLauncher{}, err
	}
	if err := launcher.DropPrivileges(coreUID, coreGID); err != nil {
		conn.Close()
		_ = cmd.Wait()
		return pluginLauncher{}, err
	}
	slog.Info("plugin isolation enabled", "core_uid", coreUID, "launcher_pid", cmd.Process.Pid)
	client := plugins.NewLauncherClient(conn, l.Root)
	return pluginLauncher{launcher: client, stop: func() {
		client.Close() // the launcher kills the plugins and exits
		_ = cmd.Wait()
	}}, nil
}

// runLauncher is "smarthome launcher", forked by serve.
func runLauncher(args []string) error {
	fs := flag.NewFlagSet("launcher", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "data directory (absolute)")
	uid := fs.Int("core-uid", coreUID, "uid of the core")
	gid := fs.Int("core-gid", coreGID, "gid of the core")
	node := fs.String("node", "", "absolute path of the node binary for runtime node plugins")
	var dirs stringList
	fs.Var(&dirs, "plugin-dir", "plugin directory, repeatable")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("launcher: unexpected arguments")
	}
	pluginDirs, err := trustedPluginDirs(dirs)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(*dataDir) {
		return fmt.Errorf("launcher: data directory %q is not absolute", *dataDir)
	}
	// The launcher creates <data>/market/plugins (root, 0755) when it
	// starts, so it is checked at each lookup rather than here. It comes
	// after the image's directories, which win on duplicate IDs, and only
	// <id> itself counts there, never <id>.prev or <id>.new.
	marketDir := paths.New(*dataDir).MarketPluginsDir()
	return launcher.Run(launcher.Config{DataDir: *dataDir, CoreUID: *uid, CoreGID: *gid, Stderr: os.Stderr,
		Resolve: func(id string) (launcher.Target, error) {
			m, ok := findManifest(pluginDirs, id)
			if !ok {
				market, err := trustedPluginDirs([]string{marketDir})
				if err != nil {
					return launcher.Target{}, err
				}
				if m, ok = findManifest(market, id); ok && filepath.Base(m.Dir) != id {
					ok = false
				}
			}
			if !ok {
				return launcher.Target{}, launcher.ErrUnknownPlugin
			}
			return launcher.ResolveTarget(launcher.ManifestInfo{Dir: m.Dir, ManifestName: plugins.ManifestFile,
				Executable: m.Executable, Runtime: m.Runtime, Node: *node, Builtin: m.Builtin, Devices: m.Devices})
		},
		Fixed: func(id string) bool {
			_, ok := findManifest(pluginDirs, id)
			return ok
		},
		LoadManifest: func(dir string) (launcher.ManifestInfo, error) {
			m, err := plugins.LoadManifest(dir)
			if err != nil {
				return launcher.ManifestInfo{}, err
			}
			return launcher.ManifestInfo{ID: m.ID, Dir: m.Dir, ManifestName: plugins.ManifestFile,
				Executable: m.Executable, Runtime: m.Runtime, Builtin: m.Builtin, Devices: m.Devices}, nil
		}})
}

// findManifest returns the manifest of plugin id in dirs.
func findManifest(dirs []string, id string) (plugins.Manifest, bool) {
	for _, m := range plugins.Discover(dirs) {
		if m.ID == id {
			return m, true
		}
	}
	return plugins.Manifest{}, false
}

// trustedPluginDirs keeps the plugin directories the core cannot change:
// the launcher runs what their manifests name as root's choice, so a
// directory must be owned by root and writable by nobody else. Missing
// directories are skipped.
func trustedPluginDirs(dirs []string) ([]string, error) {
	var out []string
	for _, d := range dirs {
		if !filepath.IsAbs(d) {
			return nil, fmt.Errorf("launcher: plugin directory %q is not absolute", d)
		}
		fi, err := os.Stat(d)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !fi.IsDir() || !ok || st.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
			return nil, fmt.Errorf("launcher: plugin directory %s must be a directory owned by root and writable only by root", d)
		}
		out = append(out, d)
	}
	return out, nil
}
