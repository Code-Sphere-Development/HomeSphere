package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Environment variables and defaults for the builtin Zigbee2MQTT.
const (
	envZ2MDir  = "SMARTHOME_Z2M_DIR"
	envNode    = "SMARTHOME_NODE"
	defaultZ2M = "/opt/zigbee2mqtt"
)

// Restart backoff (variables so tests can shorten them): doubles from min
// to max; a run that lasted stableAfter starts over at min. stopGrace is
// how long Zigbee2MQTT gets after SIGTERM before it is killed.
var (
	z2mMinBackoff  = time.Second
	z2mMaxBackoff  = 5 * time.Minute
	z2mStableAfter = time.Minute
	z2mStopGrace   = 5 * time.Second
)

// z2mProcess supervises the Zigbee2MQTT child process.
type z2mProcess struct {
	cancel  context.CancelFunc
	done    chan struct{}
	missing bool
}

// Missing reports that Zigbee2MQTT is not installed (nothing runs).
func (p *z2mProcess) Missing() bool { return p.missing }

// Stop ends the child (SIGTERM, SIGKILL after z2mStopGrace) and waits
// until the supervisor has finished. Safe on nil.
func (p *z2mProcess) Stop() {
	if p == nil {
		return
	}
	p.cancel()
	<-p.done
}

// startZ2M runs `node <Z2M_DIR>/index.js` with ZIGBEE2MQTT_DATA=<dir>/z2m
// (configuration written by writeZ2MConfig) and restarts it with backoff
// until ctx ends or Stop is called. Its output goes to logf.
func startZ2M(ctx context.Context, dir string, logf func(level, msg string)) *z2mProcess {
	z2mDir := os.Getenv(envZ2MDir)
	if z2mDir == "" {
		z2mDir = defaultZ2M
	}
	ctx, cancel := context.WithCancel(ctx)
	p := &z2mProcess{cancel: cancel, done: make(chan struct{})}
	script := filepath.Join(z2mDir, "index.js")
	if fi, err := os.Stat(script); err != nil || fi.IsDir() {
		logf("error", "Zigbee2MQTT nicht gefunden: "+z2mDir)
		p.missing = true
		close(p.done)
		return p
	}
	go func() {
		defer close(p.done)
		p.supervise(ctx, script, z2mDataDir(dir), logf)
	}()
	return p
}

func (p *z2mProcess) supervise(ctx context.Context, script, dataDir string, logf func(level, msg string)) {
	backoff := z2mMinBackoff
	for ctx.Err() == nil {
		node, err := findNode()
		var ran time.Duration
		if err != nil {
			logf("error", err.Error())
		} else {
			began := time.Now()
			err = runZ2M(ctx, node, script, dataDir, logf)
			ran = time.Since(began)
			if ctx.Err() != nil {
				return
			}
			logf("warn", fmt.Sprintf("Zigbee2MQTT beendet (%v); Neustart in %s", err, backoff))
		}
		if ran >= z2mStableAfter {
			backoff = z2mMinBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, z2mMaxBackoff)
	}
}

func runZ2M(ctx context.Context, node, script, dataDir string, logf func(level, msg string)) error {
	cmd := exec.CommandContext(ctx, node, script)
	cmd.Dir = filepath.Dir(script)
	cmd.Env = []string{
		"ZIGBEE2MQTT_DATA=" + dataDir,
		"HOME=" + filepath.Dir(dataDir),
		"NODE_ENV=production",
		"LANG=C.UTF-8",
	}
	if p := os.Getenv("PATH"); p != "" {
		cmd.Env = append(cmd.Env, "PATH="+p)
	}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = z2mStopGrace
	lw := &lineWriter{logf: logf}
	cmd.Stdout, cmd.Stderr = lw, lw
	err := cmd.Run()
	lw.flush()
	return err
}

// findNode returns the node binary: $SMARTHOME_NODE, else node in PATH,
// else the usual install locations (the launcher gives plugins no PATH).
func findNode() (string, error) {
	if p := os.Getenv(envNode); p != "" {
		return p, nil
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p, nil
	}
	for _, p := range []string{"/usr/local/bin/node", "/usr/bin/node"} {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, nil
		}
	}
	return "", fmt.Errorf("node nicht gefunden (set %s)", envNode)
}

// lineWriter turns the child's output into one log call per line. The
// level comes from Zigbee2MQTT's "[timestamp] level: message" format.
type lineWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	logf func(level, msg string)
}

const maxLogLine = 8192

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	for {
		i := bytes.IndexByte(w.buf.Bytes(), '\n')
		if i < 0 {
			break
		}
		w.emit(string(w.buf.Next(i + 1)))
	}
	if w.buf.Len() > maxLogLine {
		w.emit(string(w.buf.Next(w.buf.Len())))
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.emit(string(w.buf.Next(w.buf.Len())))
}

// ansiColor matches the color codes Zigbee2MQTT's console log contains.
var ansiColor = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func (w *lineWriter) emit(line string) {
	line = ansiColor.ReplaceAllString(strings.TrimRight(line, "\r\n"), "")
	if strings.TrimSpace(line) == "" {
		return
	}
	level := "info"
	switch {
	case strings.Contains(line, "] error:"):
		level = "error"
	case strings.Contains(line, "] warning:"):
		level = "warn"
	case strings.Contains(line, "] debug:"):
		level = "debug"
	}
	w.logf(level, "z2m: "+line)
}
