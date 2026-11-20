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
	case "unlock":
		if err := unlock(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "unlock failed:", err)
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
	fmt.Fprintln(os.Stderr, "       smarthome unlock [--data-dir DIR] USERNAME (lift an account lock, e.g. of the last admin)")
	fmt.Fprintln(os.Stderr, "       smarthome launcher (started by serve; not for direct use)")
}

// unlock lifts the account lock of a user (app.Unlock). It must run as the
// user owning the database, so that SQLite files it may create (-wal,
// -shm) stay readable for the core.
func unlock(args []string) error {
	fs := flag.NewFlagSet("unlock", flag.ExitOnError)
	dataDir := fs.String("data-dir", "./data", "data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		usage()
		return fmt.Errorf("exactly one username required")
	}
	data, err := filepath.Abs(*dataDir)
	if err != nil {
		return err
	}
	layout := paths.New(data)
	if err := checkDBOwner(layout.DB()); err != nil {
		return err
	}
	syscall.Umask(0o077)
	if err := app.Unlock(context.Background(), layout, fs.Arg(0)); err != nil {
		return err
	}
	fmt.Printf("account %q unlocked\n", fs.Arg(0))
	return nil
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
