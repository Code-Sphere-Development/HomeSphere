// Command smarthome-supervisor owns docker.sock and offers a small local API
// to install and manage catalog apps. It listens on a Unix socket only.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"smarthome/internal/supervisor"
)

const (
	defaultCoreGID   = 10000
	jobShutdownGrace = 2 * time.Minute
)

func main() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("supervisor failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	socket := flag.String("socket", "/run/smarthome-supervisor/supervisor.sock", "path of the API socket")
	dockerSock := flag.String("docker", "/var/run/docker.sock", "path of the Docker engine socket")
	flag.Parse()

	gid := defaultCoreGID
	if v := os.Getenv("SMARTHOME_CORE_GID"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return errors.New("SMARTHOME_CORE_GID must be a non-negative number")
		}
		gid = n
	}

	catalog, err := supervisor.LoadCatalog()
	if err != nil {
		return err
	}
	m := supervisor.NewManager(supervisor.NewDocker(*dockerSock), catalog)
	reconcileAll(m, catalog)
	ln, err := supervisor.ListenSocket(*socket, gid)
	if err != nil {
		return err
	}
	jobs := supervisor.NewJobs()
	srv := &http.Server{
		Handler:           supervisor.NewServer(m, jobs),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	slog.Info("supervisor listening", "socket", *socket, "docker", *dockerSock)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = srv.Shutdown(sctx)
	// Let running jobs finish; after the bound they are cancelled and the
	// reconcile at the next start repairs a half-done update.
	jobs.Shutdown(jobShutdownGrace)
	return err
}

// reconcileAll repairs the leftovers of an update that was cut short.
func reconcileAll(m *supervisor.Manager, catalog []supervisor.CatalogEntry) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, e := range catalog {
		if err := m.Reconcile(ctx, e.ID); err != nil {
			slog.Warn("startup reconcile failed", "catalog_id", e.ID, "err", err)
		}
	}
}
