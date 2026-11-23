package launcher

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestDecodeRequest(t *testing.T) {
	for _, tc := range []struct {
		line string
		want Request
		ok   bool
	}{
		{`{"op":"start","plugin_id":"simulator"}`, Request{Op: OpStart, PluginID: "simulator"}, true},
		{`{"op":"stop","plugin_id":"hass"}`, Request{Op: OpStop, PluginID: "hass"}, true},
		{`{"op":"kill","plugin_id":"hass"}`, Request{Op: OpKill, PluginID: "hass"}, true},
		{`{"op":"start","plugin_id":"simulator","executable":"/bin/sh"}`, Request{}, false},
		{`{"op":"start","plugin_id":"simulator","dir":"/"}`, Request{}, false},
		{`{"op":"exec","plugin_id":"simulator"}`, Request{}, false},
		{`{"op":"start","plugin_id":"../etc"}`, Request{}, false},
		{`{"op":"start","plugin_id":"A"}`, Request{}, false},
		{`{"op":"start"}`, Request{}, false},
		{`{"op":"start","plugin_id":"simulator"} {"op":"stop"}`, Request{}, false},
		{`not json`, Request{}, false},
	} {
		got, err := DecodeRequest([]byte(tc.line))
		if (err == nil) != tc.ok {
			t.Errorf("DecodeRequest(%s) err = %v, want ok=%v", tc.line, err, tc.ok)
			continue
		}
		if tc.ok && got != tc.want {
			t.Errorf("DecodeRequest(%s) = %+v, want %+v", tc.line, got, tc.want)
		}
	}
}

func TestValidPluginID(t *testing.T) {
	for id, ok := range map[string]bool{
		"simulator": true, "hass": true, "my-plugin_2": true,
		"": false, "a": false, "Hass": false, "1abc": false, "a/b": false, "..": false, "a.b": false,
		strings.Repeat("a", 33): false,
	} {
		if ValidPluginID(id) != ok {
			t.Errorf("ValidPluginID(%q) = %v, want %v", id, !ok, ok)
		}
	}
}

// serveTest runs a Server on one end of a pipe and returns the other end.
func serveTest(t *testing.T, cfg Config) (net.Conn, *bufio.Scanner) {
	t.Helper()
	// On Linux the server insists on a root-owned data directory.
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		t.Skip("needs root on Linux (run with make test-linux)")
	}
	srv, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	core, l := net.Pipe()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(l) }()
	t.Cleanup(func() {
		core.Close()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Serve did not return after the connection closed")
		}
		srv.Close()
	})
	return core, bufio.NewScanner(core)
}

func readEvent(t *testing.T, conn net.Conn, sc *bufio.Scanner) Event {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if !sc.Scan() {
		t.Fatalf("no event: %v", sc.Err())
	}
	var ev Event
	if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
		t.Fatalf("event %s: %v", sc.Bytes(), err)
	}
	return ev
}

func send(t *testing.T, conn net.Conn, line string) {
	t.Helper()
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(conn, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

func TestLauncherRejectsUnknownPlugin(t *testing.T) {
	var asked []string
	cfg := Config{DataDir: t.TempDir(), Resolve: func(id string) (Target, error) {
		asked = append(asked, id)
		return Target{}, ErrUnknownPlugin
	}}
	conn, sc := serveTest(t, cfg)
	send(t, conn, `{"op":"start","plugin_id":"nosuch"}`)
	ev := readEvent(t, conn, sc)
	if ev.Event != EventError || ev.PluginID != "nosuch" || ev.Message == "" {
		t.Fatalf("event = %+v, want error for nosuch", ev)
	}
	if len(asked) != 1 || asked[0] != "nosuch" {
		t.Fatalf("resolved %v", asked)
	}
}

func TestLauncherIgnoresPathsFromCore(t *testing.T) {
	resolved := false
	cfg := Config{DataDir: t.TempDir(), Resolve: func(id string) (Target, error) {
		resolved = true
		return Target{}, errors.New("must not be asked")
	}}
	conn, sc := serveTest(t, cfg)
	for _, line := range []string{
		`{"op":"start","plugin_id":"evil","executable":"/bin/sh"}`,
		`{"op":"start","plugin_id":"evil","dir":"/etc"}`,
		`{"op":"start","plugin_id":"evil","env":["LD_PRELOAD=/tmp/x.so"]}`,
		`{"op":"start","plugin_id":"../../bin"}`,
	} {
		send(t, conn, line)
		ev := readEvent(t, conn, sc)
		if ev.Event != EventError {
			t.Fatalf("%s: event = %+v, want error", line, ev)
		}
	}
	if resolved {
		t.Fatal("request with paths reached the manifest lookup")
	}
}

// TestDecodeNewOps: the market plugin operations carry only the plugin
// ID, like every request; their answers name the op, start errors do not.
func TestDecodeNewOps(t *testing.T) {
	for _, op := range []string{OpInstall, OpRollback, OpUninstall, OpPurge} {
		line := `{"op":"` + op + `","plugin_id":"demo"}`
		got, err := DecodeRequest([]byte(line))
		if err != nil || got != (Request{Op: op, PluginID: "demo"}) {
			t.Errorf("DecodeRequest(%s) = %+v, %v", line, got, err)
		}
		for _, bad := range []string{
			`{"op":"` + op + `","plugin_id":"demo","dir":"/tmp/x"}`,
			`{"op":"` + op + `","plugin_id":"demo","staging":"/etc"}`,
			`{"op":"` + op + `","plugin_id":"../demo"}`,
			`{"op":"` + op + `"}`,
		} {
			if _, err := DecodeRequest([]byte(bad)); err == nil {
				t.Errorf("DecodeRequest(%s) accepted", bad)
			}
		}
	}
	for ev, want := range map[*Event]string{
		{Event: EventError, PluginID: "demo", Message: "x"}:                    `{"event":"error","plugin_id":"demo","code":0,"message":"x"}`,
		{Event: EventDone, Op: OpInstall, PluginID: "demo"}:                    `{"event":"done","op":"install","plugin_id":"demo","code":0}`,
		{Event: EventError, Op: OpPurge, PluginID: "demo", Message: "running"}: `{"event":"error","op":"purge","plugin_id":"demo","code":0,"message":"running"}`,
	} {
		b, err := json.Marshal(ev)
		if err != nil || string(b) != want {
			t.Errorf("Marshal(%+v) = %s, %v; want %s", *ev, b, err, want)
		}
	}
}
