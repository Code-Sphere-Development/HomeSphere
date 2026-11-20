// Command smarthome is the smart-home platform core.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"smarthome/internal/app"
	"smarthome/internal/paths"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		if err := serve(os.Args[2:]); err != nil {
			slog.Error("serve failed", "err", err)
			os.Exit(1)
		}
	case "launcher":
		if err := runLauncher(os.Args[2:]); err != nil {
			slog.Error("launcher failed", "err", err)
			os.Exit(1)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: smarthome serve [--data-dir DIR] [--listen ADDR] [--plugin-dir DIR]... [--dev]")
	fmt.Fprintln(os.Stderr, "       smarthome launcher (started by serve; not for direct use)")
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dataDir := fs.String("data-dir", "./data", "data directory")
	listen := fs.String("listen", ":8080", "listen address")
	dev := fs.Bool("dev", false, "development mode (no launcher, isolation off)")
	var pluginDirs stringList
	fs.Var(&pluginDirs, "plugin-dir", "plugin directory, repeatable (default ./plugins)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if len(pluginDirs) == 0 {
		pluginDirs = stringList{"./plugins"}
	}
	data, err := filepath.Abs(*dataDir)
	if err != nil {
		return err
	}
	dirs, err := pluginDirs.abs()
	if err != nil {
		return err
	}
	syscall.Umask(0o077) // everything the core creates is private
	layout := paths.New(data)
	if err := refuseLegacyLayout(layout); err != nil {
		return err
	}
	// As root on Linux this forks the launcher and drops to the core user;
	// everything below runs (and creates files) as that user.
	pl, err := startPluginLauncher(layout, dirs, *dev)
	if err != nil {
		return err
	}
	defer pl.stop()
	if err := hardenCoreDir(layout); err != nil {
		return err
	}
	a, err := app.New(app.Config{Layout: layout, Listen: *listen, PluginDirs: dirs, Dev: *dev, Launcher: pl.launcher})
	if err != nil {
		return err
	}
	if err := hardenDBFiles(layout.DB()); err != nil {
		a.Close()
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return a.Run(ctx)
}
