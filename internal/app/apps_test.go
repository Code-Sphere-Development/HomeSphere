package app

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"smarthome/internal/apps"
	"smarthome/internal/paths"
	"smarthome/internal/plugins"
)

func TestParsePortRangeEnv(t *testing.T) {
	t.Setenv(EnvAppPorts, "8199-8100")
	_, err := New(Config{Layout: paths.New(shortTempDir(t)), Launcher: plugins.ExecLauncher{}})
	if err == nil || !strings.Contains(err.Error(), EnvAppPorts) {
		t.Fatalf("invalid %s: %v", EnvAppPorts, err)
	}

	t.Setenv(EnvAppPorts, "9100-9105")
	a, err := New(Config{Layout: paths.New(shortTempDir(t)), Launcher: plugins.ExecLauncher{}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	got, err := a.appStore.Create(context.Background(), apps.NewApp{Name: "Kuma", UpstreamURL: "http://127.0.0.1:3001"})
	if err != nil || got.Port != 9100 {
		t.Fatalf("store range: %+v %v", got, err)
	}
}

// TestPortRangeMustNotHoldMainPort: an app range containing the main
// listen port is refused at startup.
func TestPortRangeMustNotHoldMainPort(t *testing.T) {
	t.Setenv(EnvAppPorts, "8000-8100")
	_, err := New(Config{Layout: paths.New(shortTempDir(t)), Listen: "127.0.0.1:8080", Launcher: plugins.ExecLauncher{}})
	if err == nil || !strings.Contains(err.Error(), "main listen port") {
		t.Fatalf("err = %v", err)
	}
}

// TestAppPortServesApp: at boot the core opens a listener per port-mode
// app on the main address's IP; it redirects to the platform on the main
// port.
func TestAppPortServesApp(t *testing.T) {
	// The app port's listener is held from the start and handed to the
	// core, so nothing else can take the port in between.
	appLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := appLn.Addr().(*net.TCPAddr).Port
	t.Setenv(EnvAppPorts, strconv.Itoa(port)+"-"+strconv.Itoa(port))
	appListen := func(network, addr string) (net.Listener, error) {
		if addr == appLn.Addr().String() {
			return appLn, nil
		}
		return net.Listen(network, addr)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Layout: paths.New(shortTempDir(t)), Listener: ln, AppListen: appListen, Launcher: plugins.ExecLauncher{}})
	if err != nil {
		appLn.Close()
		t.Fatal(err)
	}
	if _, err := a.appStore.Create(context.Background(), apps.NewApp{Name: "Kuma", UpstreamURL: "http://127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("app did not stop")
		}
		if c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second); err == nil {
			c.Close()
			t.Error("app port still open after shutdown")
		}
	}()

	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	mainPort := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	want := "http://127.0.0.1:" + mainPort + "/apps/kuma?next=%2F"
	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, err := client.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != want {
				t.Fatalf("app port: %d %q", resp.StatusCode, resp.Header.Get("Location"))
			}
			if resp.Header.Get("X-Frame-Options") != "" {
				t.Fatal("core security headers on the app origin")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("app port never answered: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
