//go:build matterit

package matterit

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/fakecore"
	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginpb"
)

// repoRoot is the repository root, relative to this package.
var repoRoot = filepath.Join("..", "..")

func nodeBin() string {
	if p := os.Getenv("SMARTHOME_NODE"); p != "" {
		return p
	}
	return "node"
}

// waitFor polls cond every 50 ms until it holds or the timeout expires.
func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", timeout, what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// --- virtual devices ---------------------------------------------------------

// device is one virtual matter.js device process (plugins-src/matter/test/virtual-devices.ts).
type device struct {
	t                       *testing.T
	kind, storage           string
	port, passcode, discrim int
	mu                      sync.Mutex
	cmd                     *exec.Cmd
	stdin                   io.WriteCloser
	lines                   []map[string]any
	manualCode              string
	exited                  chan struct{}
}

func startDevice(t *testing.T, kind string, port, passcode, discrim int) *device {
	t.Helper()
	d := &device{t: t, kind: kind, storage: t.TempDir(), port: port, passcode: passcode, discrim: discrim}
	d.start()
	t.Cleanup(d.kill)
	return d
}

func (d *device) start() { d.startWith(0) }

// startWith starts the device; a switch presses its button pressOnStart
// times before it goes online (the events exist before anyone can subscribe).
func (d *device) startWith(pressOnStart int) {
	d.t.Helper()
	script := filepath.Join(repoRoot, "plugins-src", "matter", "build", "test", "virtual-devices.js")
	cmd := exec.Command(nodeBin(), script, d.kind, d.storage, strconv.Itoa(d.port), strconv.Itoa(d.passcode), strconv.Itoa(d.discrim), strconv.Itoa(pressOnStart))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		d.t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		d.t.Fatal(err)
	}
	cmd.Stderr = &prefixWriter{prefix: "[" + d.kind + "] "}
	if err := cmd.Start(); err != nil {
		d.t.Fatal(err)
	}
	exited := make(chan struct{})
	d.mu.Lock()
	d.cmd, d.stdin, d.exited, d.manualCode = cmd, stdin, exited, ""
	d.mu.Unlock()
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue
			}
			d.mu.Lock()
			d.lines = append(d.lines, m)
			if c, ok := m["manualCode"].(string); ok {
				d.manualCode = c
			}
			d.mu.Unlock()
		}
		_ = cmd.Wait()
		close(exited)
	}()
	waitFor(d.t, d.kind+" device ready", 30*time.Second, func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.manualCode != ""
	})
}

func (d *device) code() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.manualCode
}

func (d *device) send(cmd map[string]any) {
	d.t.Helper()
	b, _ := json.Marshal(cmd)
	d.mu.Lock()
	w := d.stdin
	d.mu.Unlock()
	if _, err := w.Write(append(b, '\n')); err != nil {
		d.t.Fatalf("%s: %v", d.kind, err)
	}
}

// waitLine waits for an output line of the device for which match holds;
// only lines from index from on count. Returns the index after the match.
func (d *device) waitLine(what string, from int, timeout time.Duration, match func(map[string]any) bool) int {
	d.t.Helper()
	next := 0
	waitFor(d.t, d.kind+": "+what, timeout, func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		for i := from; i < len(d.lines); i++ {
			if match(d.lines[i]) {
				next = i + 1
				return true
			}
		}
		return false
	})
	return next
}

func (d *device) mark() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.lines)
}

// stop ends the device cleanly ({"exit":true}) and waits for the process.
func (d *device) stop() {
	d.t.Helper()
	d.send(map[string]any{"exit": true})
	select {
	case <-d.exited:
	case <-time.After(10 * time.Second):
		d.kill()
	}
}

func (d *device) kill() {
	d.mu.Lock()
	cmd, exited := d.cmd, d.exited
	d.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	<-exited
}

type prefixWriter struct{ prefix string }

func (w *prefixWriter) Write(p []byte) (int, error) {
	fmt.Fprintf(os.Stderr, "%s%s", w.prefix, p)
	return len(p), nil
}

// --- plugin under a test core ---------------------------------------------------

// plugin is the real Matter plugin (plugins/matter/dist/main.js) connected to a fake core.
type plugin struct {
	t       *testing.T
	name    string
	core    *fakecore.Core
	cmd     *exec.Cmd
	dataDir string
	mu      sync.Mutex
	msgs    []*pluginpb.PluginMessage
	reqID   int
	exited  chan struct{}
}

func startPlugin(t *testing.T, name string) *plugin {
	t.Helper()
	return startPluginIn(t, name, t.TempDir())
}

// startPluginIn starts the plugin with the given data directory (a restart
// passes the directory of the previous run).
func startPluginIn(t *testing.T, name, dataDir string) *plugin {
	t.Helper()
	core, sock := fakecore.ListenTemp(t)
	p := &plugin{t: t, name: name, core: core, dataDir: dataDir, exited: make(chan struct{})}
	script := filepath.Join(repoRoot, "plugins", "matter", "dist", "main.js")
	if s := os.Getenv("MATTER_PLUGIN_SCRIPT"); s != "" {
		script = s // e.g. the unbundled build/src/main.js while debugging
	}
	p.cmd = exec.Command(nodeBin(), script)
	p.cmd.Env = append(os.Environ(), "SMARTHOME_PLUGIN_SOCKET="+sock, "SMARTHOME_PLUGIN_DATA="+p.dataDir, "SMARTHOME_PLUGIN_ID=matter")
	p.cmd.Stdout = &prefixWriter{prefix: "[" + name + " out] "}
	p.cmd.Stderr = &prefixWriter{prefix: "[" + name + " err] "}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = p.cmd.Wait()
		close(p.exited)
	}()
	t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.exited
	})
	hello := core.Next(t)
	if hello.GetHello().GetPluginId() != "matter" {
		t.Fatalf("first message = %v", hello)
	}
	core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Welcome{Welcome: &pluginpb.Welcome{ConfigJson: "{}", Locale: "de"}}}
	go func() {
		for {
			select {
			case m := <-core.In:
				if l := m.GetLog(); l != nil {
					fmt.Fprintf(os.Stderr, "[%s log] %s: %s\n", name, l.GetLevel(), l.GetMessage())
				}
				p.mu.Lock()
				p.msgs = append(p.msgs, m)
				p.mu.Unlock()
			case <-p.exited:
				return
			}
		}
	}()
	waitFor(t, name+" ready", 60*time.Second, func() bool {
		return p.find(0, func(m *pluginpb.PluginMessage) bool { return m.GetReady() != nil }) >= 0
	})
	return p
}

func (p *plugin) pid() int { return p.cmd.Process.Pid }

func (p *plugin) mark() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.msgs)
}

// find returns the index of the first message from index from on that matches, or -1.
func (p *plugin) find(from int, match func(*pluginpb.PluginMessage) bool) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := from; i < len(p.msgs); i++ {
		if match(p.msgs[i]) {
			return i
		}
	}
	return -1
}

func (p *plugin) waitMsg(what string, from int, timeout time.Duration, match func(*pluginpb.PluginMessage) bool) *pluginpb.PluginMessage {
	p.t.Helper()
	var hit *pluginpb.PluginMessage
	waitFor(p.t, p.name+": "+what, timeout, func() bool {
		i := p.find(from, match)
		if i < 0 {
			return false
		}
		p.mu.Lock()
		hit = p.msgs[i]
		p.mu.Unlock()
		return true
	})
	return hit
}

func (p *plugin) nextID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reqID++
	return fmt.Sprintf("%s-%d", p.name, p.reqID)
}

// action runs a plugin action and returns its result (payload decoded into out if not nil).
func (p *plugin) action(name string, payload any, out any) *pluginpb.ActionResult {
	p.t.Helper()
	id := p.nextID()
	body, _ := json.Marshal(payload)
	from := p.mark()
	p.core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_ActionRequest{ActionRequest: &pluginpb.ActionRequest{RequestId: id, Action: name, PayloadJson: string(body)}}}
	// The core waits 10 s for an action.
	res := p.waitMsg("result of "+name, from, 10*time.Second, func(m *pluginpb.PluginMessage) bool { return m.GetActionResult().GetRequestId() == id }).GetActionResult()
	if out != nil && res.GetOk() {
		if err := json.Unmarshal([]byte(res.GetPayloadJson()), out); err != nil {
			p.t.Fatalf("%s: %v (%s)", name, err, res.GetPayloadJson())
		}
	}
	return res
}

// command sends a command and returns its result.
func (p *plugin) command(capID, name string, args map[string]any) *pluginpb.CommandResult {
	p.t.Helper()
	id := p.nextID()
	if args == nil {
		args = map[string]any{}
	}
	body, _ := json.Marshal(args)
	from := p.mark()
	p.core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Command{Command: &pluginpb.Command{RequestId: id, ExternalCapabilityId: capID, Name: name, ArgsJson: string(body)}}}
	return p.waitMsg("result of "+name, from, 10*time.Second, func(m *pluginpb.PluginMessage) bool { return m.GetCommandResult().GetRequestId() == id }).GetCommandResult()
}

// waitState waits for a state update of capID from index from on whose reported JSON satisfies match.
func (p *plugin) waitState(what string, from int, capID string, timeout time.Duration, match func(avail pluginpb.Availability, reason string, rep map[string]any) bool) map[string]any {
	p.t.Helper()
	var rep map[string]any
	p.waitMsg(what, from, timeout, func(m *pluginpb.PluginMessage) bool {
		s := m.GetStateUpdate()
		if s == nil || s.GetExternalCapabilityId() != capID {
			return false
		}
		r := map[string]any{}
		if s.GetReportedJson() != "" && json.Unmarshal([]byte(s.GetReportedJson()), &r) != nil {
			return false
		}
		if !match(s.GetAvailability(), s.GetAvailabilityReason(), r) {
			return false
		}
		rep = r
		return true
	})
	return rep
}

// commission runs commission with the code and polls commission_status until done.
func (p *plugin) commission(code string) (nodeID, name string) {
	p.t.Helper()
	var job struct {
		State  string `json:"state"`
		NodeID string `json:"node_id"`
		Name   string `json:"name"`
		Error  string `json:"error"`
	}
	if res := p.action("commission", map[string]any{"code": code}, &job); !res.GetOk() {
		p.t.Fatalf("commission: %s", res.GetErrorCode())
	}
	deadline := time.Now().Add(3 * time.Minute)
	for job.State == "running" && time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		p.action("commission_status", map[string]any{}, &job)
	}
	if job.State != "done" {
		p.t.Fatalf("commission %s: state %q error %q", code, job.State, job.Error)
	}
	return job.NodeID, job.Name
}

// device returns the last upsertDevice of the external ID, or nil.
func (p *plugin) device(extID string) *pluginpb.Device {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.msgs) - 1; i >= 0; i-- {
		if d := p.msgs[i].GetUpsertDevice().GetDevice(); d != nil && d.GetExternalId() == extID {
			return d
		}
	}
	return nil
}

// events returns the event names reported for capID from index from on.
func (p *plugin) events(capID string, from int) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for i := from; i < len(p.msgs); i++ {
		s := p.msgs[i].GetStateUpdate()
		if s.GetExternalCapabilityId() != capID || s.GetReportedJson() == "" {
			continue
		}
		var r map[string]any
		if json.Unmarshal([]byte(s.GetReportedJson()), &r) == nil {
			if ev, ok := r["event"].(string); ok {
				out = append(out, ev)
			}
		}
	}
	return out
}

// shutdown sends Shutdown like the core does and waits for the process to exit.
func (p *plugin) shutdown() {
	p.t.Helper()
	p.core.Out <- &pluginpb.CoreMessage{Msg: &pluginpb.CoreMessage_Shutdown{Shutdown: &pluginpb.Shutdown{}}}
	select {
	case <-p.exited:
	case <-time.After(15 * time.Second):
		p.t.Fatalf("%s did not exit after Shutdown", p.name)
	}
}

// states returns the reported states of capID with the given availability from index from on.
func (p *plugin) states(capID string, from int, avail pluginpb.Availability) []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []map[string]any
	for i := from; i < len(p.msgs); i++ {
		s := p.msgs[i].GetStateUpdate()
		if s.GetExternalCapabilityId() != capID || s.GetAvailability() != avail || s.GetReportedJson() == "" {
			continue
		}
		var r map[string]any
		if json.Unmarshal([]byte(s.GetReportedJson()), &r) == nil {
			out = append(out, r)
		}
	}
	return out
}
