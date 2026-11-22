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

const defaultCoreGID = 10000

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
	ln, err := supervisor.ListenSocket(*socket, gid)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           supervisor.NewServer(m, supervisor.NewJobs()),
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
	return srv.Shutdown(sctx)
}
