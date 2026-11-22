package supervisor

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sv "smarthome/internal/supervisor"
)

// shortDir returns a directory with a short path: macOS limits Unix socket
// paths to ~104 bytes and t.TempDir() is too long.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "cl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func serveUnix(t *testing.T, path string, h http.Handler) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
}

// startSupervisor runs the real supervisor API over a minimal fake Docker
// engine (version and an empty container list).
func startSupervisor(t *testing.T) (*Client, *sv.Jobs) {
	t.Helper()
	dir := shortDir(t)
	dockerSock := filepath.Join(dir, "d.sock")
	serveUnix(t, dockerSock, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/version"):
			_, _ = w.Write([]byte(`{"Version":"27.0.1","ApiVersion":"1.45","MinAPIVersion":"1.24"}`))
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"no such thing"}`))
		}
	}))
	cat, err := sv.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	jobs := sv.NewJobs()
	t.Cleanup(func() { jobs.Shutdown(time.Second) })
	sock := filepath.Join(dir, "s.sock")
	serveUnix(t, sock, sv.NewServer(sv.NewManager(sv.NewDocker(dockerSock), cat), jobs))
	return NewClient(sock), jobs
}

func TestClientAgainstServer(t *testing.T) {
	c, jobs := startSupervisor(t)
	ctx := context.Background()

	if !c.Available(ctx) {
		t.Fatal("not available")
	}
	st, err := c.Status(ctx)
	if err != nil || !st.Docker || st.DockerVersion != "27.0.1" {
		t.Fatalf("status = %+v, %v", st, err)
	}
	cat, err := c.Catalog(ctx)
	if err != nil || len(cat) == 0 {
		t.Fatalf("catalog = %v, %v", cat, err)
	}
	inst, err := c.Installed(ctx)
	if err != nil || len(inst) != 0 {
		t.Fatalf("installed = %v, %v", inst, err)
	}

	// Unknown catalog entries and unknown jobs are not found.
	if _, err := c.Install(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("install unknown: %v", err)
	}
	if _, err := c.Job(ctx, "feedface"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown job: %v", err)
	}
	// Not installed: 409 not_installed.
	if _, err := c.Start(ctx, cat[0].ID); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("start not installed: %v", err)
	}
	if _, err := c.Logs(ctx, cat[0].ID, 10); err == nil {
		t.Fatal("logs of a missing app succeeded")
	}

	// A running job of the app: busy.
	release := make(chan struct{})
	jobID, err := jobs.Start(cat[0].ID, func(context.Context, func(string)) (string, error) {
		<-release
		return "ok", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Restart(ctx, cat[0].ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("restart while busy: %v", err)
	}
	if j, err := c.Job(ctx, jobID); err != nil || j.State != sv.JobRunning {
		t.Fatalf("job = %+v, %v", j, err)
	}
	close(release)
	for i := 0; ; i++ {
		j, err := c.Job(ctx, jobID)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == sv.JobDone && j.Result == "ok" {
			break
		}
		if i > 200 {
			t.Fatalf("job did not finish: %+v", j)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestClientUnavailableWithoutSocket(t *testing.T) {
	c := NewClient(filepath.Join(shortDir(t), "none.sock"))
	ctx := context.Background()
	if c.Available(ctx) {
		t.Fatal("available without socket")
	}
	if _, err := c.Status(ctx); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("status: %v", err)
	}
	if _, err := c.Install(ctx, "x"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("install: %v", err)
	}
}

func TestClientGenericErrorAndNoRedirect(t *testing.T) {
	sock := filepath.Join(shortDir(t), "s.sock")
	serveUnix(t, sock, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/status":
			http.Redirect(w, r, "/v1/apps", http.StatusFound)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"internal","message":"boom"}`))
		}
	}))
	c := NewClient(sock)
	if _, err := c.Status(context.Background()); err == nil || errors.Is(err, ErrUnavailable) {
		t.Fatalf("redirect followed or mapped wrongly: %v", err)
	}
	_, err := c.Installed(context.Background())
	var se *Error
	if !errors.As(err, &se) || se.Status != 502 || se.Code != "internal" {
		t.Fatalf("generic error: %v", err)
	}
}
