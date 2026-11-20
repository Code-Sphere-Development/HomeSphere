// Command smarthome is the smart-home platform core.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"smarthome/internal/secrets"
	"smarthome/internal/store"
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
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	// As root on Linux this forks the launcher and drops to the core user;
	// everything below runs (and creates files) as that user.
	pl, err := startPluginLauncher(data, dirs, *dev)
	if err != nil {
		return err
	}
	defer pl.stop()
	dataMode := os.FileMode(0o700)
	if pl.isolated {
		dataMode = 0o711 // plugins traverse to their own directory and socket
	}
	if err := hardenDataDir(data, dataMode); err != nil {
		return err
	}
	dbPath := filepath.Join(data, "smarthome.db")
	db, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := store.Migrate(db); err != nil {
		return err
	}
	if err := hardenDBFiles(dbPath); err != nil {
		return err
	}
	if _, err := secrets.LoadOrCreate(filepath.Join(data, "secret.key")); err != nil {
		return err
	}
	_ = pl.launcher // handed to plugins.NewHost once the host is wired into serve (Task 14)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/ping", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
	})
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	slog.Info("listening", "addr", *listen, "dev", *dev, "plugin_isolation", pl.isolated)

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
