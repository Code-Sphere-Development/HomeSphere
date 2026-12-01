// Package sysinfo detects, read-only, what the core runs on: the build, the
// operating system, container or virtualization and the install method. All
// access to the host goes through hooks (Config), so tests use fakes. Stable
// values are detected once and cached.
package sysinfo

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Values of Virtualization.Kind.
const (
	KindVM        = "vm"
	KindLXC       = "lxc"
	KindBareMetal = "bare_metal"
	KindUnknown   = "unknown"
)

// Values of Installation.Method.
const (
	MethodContainer = "container"
	MethodSystemd   = "systemd"
	MethodBinary    = "binary"
)

const (
	maxFile    = 1 << 20
	runTimeout = 2 * time.Second
)

// EnvNames are the only environment variables whose values are reported
// (none of them is a secret).
var EnvNames = []string{"SMARTHOME_LISTEN", "SMARTHOME_APP_PORTS", "SMARTHOME_UPDATE_STATUS_DIR"}

// Config wires the collector. Zero hooks mean the real host's.
type Config struct {
	ReadFile  func(path string) ([]byte, error)
	Run       func(ctx context.Context, name string, args ...string) (string, error)
	Getenv    func(string) string
	Hostname  func() (string, error)
	BuildInfo func() (*debug.BuildInfo, bool)
	Now       func() time.Time
	GOOS      string
	GOARCH    string
	NumCPU    int
	GoVersion string

	// Version is the platform version.
	Version string
	// Started is the time of the core start (zero: the time of New).
	Started   time.Time
	DataDir   string
	Dev       bool
	Isolation func() bool
}

// Core describes the running HomeSphere build.
type Core struct {
	Version         string    `json:"version"`
	Commit          string    `json:"commit,omitempty"`
	BuildTime       string    `json:"build_time,omitempty"`
	GoVersion       string    `json:"go_version"`
	StartedAt       time.Time `json:"started_at"`
	UptimeSeconds   int64     `json:"uptime_seconds"`
	DataDir         string    `json:"data_dir"`
	PluginIsolation bool      `json:"plugin_isolation"`
	Dev             bool      `json:"dev"`
}

// Container tells whether the core runs in a container and in which runtime
// (docker, podman, lxc, kubernetes, or "container" when unclear).
type Container struct {
	Detected bool   `json:"detected"`
	Runtime  string `json:"runtime,omitempty"`
}

// Virtualization is Kind (vm, lxc, bare_metal, unknown) and, for a VM, the
// technology as far as known (e.g. "KVM/QEMU", "VMware").
type Virtualization struct {
	Kind       string `json:"kind"`
	Technology string `json:"technology,omitempty"`
}

// CPU is the processor model and the number of logical cores.
type CPU struct {
	Model string `json:"model,omitempty"`
	Cores int    `json:"cores"`
}

// Environment is what the core runs on.
type Environment struct {
	OS             string         `json:"os,omitempty"`
	Kernel         string         `json:"kernel,omitempty"`
	Arch           string         `json:"arch"`
	Hostname       string         `json:"hostname,omitempty"`
	Container      Container      `json:"container"`
	Virtualization Virtualization `json:"virtualization"`
	CPU            CPU            `json:"cpu"`
	MemoryBytes    uint64         `json:"memory_bytes"`
}

// EnvVar is one reported SMARTHOME_* variable.
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Installation is how the core was installed, as far as the core can tell.
type Installation struct {
	Method string `json:"method"`
	// Env lists the set variables of EnvNames, sorted by name.
	Env []EnvVar `json:"env"`
}

// Info is everything the collector knows by itself.
type Info struct {
	Core         Core         `json:"core"`
	Environment  Environment  `json:"environment"`
	Installation Installation `json:"installation"`
}

// Collector detects and caches the stable values.
type Collector struct {
	cfg  Config
	once sync.Once
	env  Environment
}

// New returns a collector; missing hooks default to the real host.
func New(cfg Config) *Collector {
	if cfg.ReadFile == nil {
		cfg.ReadFile = readFile
	}
	if cfg.Run == nil {
		cfg.Run = run
	}
	if cfg.Getenv == nil {
		cfg.Getenv = os.Getenv
	}
	if cfg.Hostname == nil {
		cfg.Hostname = os.Hostname
	}
	if cfg.BuildInfo == nil {
		cfg.BuildInfo = debug.ReadBuildInfo
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.GOOS == "" {
		cfg.GOOS = runtime.GOOS
	}
	if cfg.GOARCH == "" {
		cfg.GOARCH = runtime.GOARCH
	}
	if cfg.NumCPU == 0 {
		cfg.NumCPU = runtime.NumCPU()
	}
	if cfg.GoVersion == "" {
		cfg.GoVersion = runtime.Version()
	}
	if cfg.Started.IsZero() {
		cfg.Started = cfg.Now()
	}
	return &Collector{cfg: cfg}
}

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxFile))
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if out.Len() > maxFile {
		out.Truncate(maxFile)
	}
	return out.String(), err
}

// Info returns the current values; the environment is detected on the first
// call only.
func (c *Collector) Info(ctx context.Context) Info {
	c.once.Do(func() { c.env = c.detect(ctx) })
	up := int64(c.cfg.Now().Sub(c.cfg.Started) / time.Second)
	core := c.core()
	core.UptimeSeconds = max(up, 0)
	return Info{Core: core, Environment: c.env, Installation: c.installation()}
}

func (c *Collector) core() Core {
	k := Core{
		Version: c.cfg.Version, GoVersion: c.cfg.GoVersion, StartedAt: c.cfg.Started.UTC(),
		DataDir: c.cfg.DataDir, Dev: c.cfg.Dev,
	}
	if c.cfg.Isolation != nil {
		k.PluginIsolation = c.cfg.Isolation()
	}
	if bi, ok := c.cfg.BuildInfo(); ok && bi != nil {
		var modified bool
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				k.Commit = s.Value
			case "vcs.time":
				k.BuildTime = s.Value
			case "vcs.modified":
				modified = s.Value == "true"
			}
		}
		if len(k.Commit) > 12 {
			k.Commit = k.Commit[:12]
		}
		if k.Commit != "" && modified {
			k.Commit += "-dirty"
		}
	}
	return k
}

func (c *Collector) installation() Installation {
	in := Installation{Method: MethodBinary, Env: []EnvVar{}}
	switch {
	case c.env.Container.Detected && c.env.Container.Runtime != "lxc":
		in.Method = MethodContainer
	case c.cfg.Getenv("INVOCATION_ID") != "": // set by systemd for its services
		in.Method = MethodSystemd
	}
	names := append([]string(nil), EnvNames...)
	sort.Strings(names)
	for _, n := range names {
		if v := c.cfg.Getenv(n); v != "" {
			in.Env = append(in.Env, EnvVar{Name: n, Value: v})
		}
	}
	return in
}

func (c *Collector) text(path string) string {
	b, err := c.cfg.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func (c *Collector) exists(path string) bool {
	_, err := c.cfg.ReadFile(path)
	return err == nil
}

func (c *Collector) detect(ctx context.Context) Environment {
	e := Environment{Arch: c.cfg.GOARCH, CPU: CPU{Cores: c.cfg.NumCPU}}
	e.Hostname, _ = c.cfg.Hostname()
	e.OS = osName(c.text("/etc/os-release"))
	if out, err := c.cfg.Run(ctx, "uname", "-sr"); err == nil {
		e.Kernel = strings.TrimSpace(out)
	}
	var cpuinfo, sdv string
	if c.cfg.GOOS == "linux" {
		cpuinfo = c.text("/proc/cpuinfo")
		e.CPU.Model = cpuModel(cpuinfo)
		e.MemoryBytes = memTotal(c.text("/proc/meminfo"))
		// Prints "none" and exits 1 on bare metal; an error without output
		// (not installed) leaves it empty.
		out, _ := c.cfg.Run(ctx, "systemd-detect-virt")
		sdv = strings.ToLower(strings.TrimSpace(out))
		if strings.ContainsAny(sdv, " \n") {
			sdv = ""
		}
	}
	e.Container = c.container(sdv)
	e.Virtualization = c.virtualization(sdv, cpuinfo, e.Container)
	return e
}

// osName is PRETTY_NAME of os-release.
func osName(release string) string {
	for _, line := range strings.Split(release, "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return ""
}

func cpuModel(cpuinfo string) string {
	for _, key := range []string{"model name", "Model", "Hardware", "cpu model"} {
		for _, line := range strings.Split(cpuinfo, "\n") {
			k, v, ok := strings.Cut(line, ":")
			if ok && strings.TrimSpace(k) == key && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

func memTotal(meminfo string) uint64 {
	sc := bufio.NewScanner(strings.NewReader(meminfo))
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "MemTotal:"); ok {
			if f := strings.Fields(v); len(f) > 0 {
				if n, err := strconv.ParseUint(f[0], 10, 64); err == nil {
					return n * 1024
				}
			}
		}
	}
	return 0
}

// containerSDV maps systemd-detect-virt container names to runtimes.
var containerSDV = map[string]string{
	"docker": "docker", "podman": "podman", "lxc": "lxc", "lxc-libvirt": "lxc",
	"openvz": "openvz", "systemd-nspawn": "systemd-nspawn", "wsl": "wsl",
}

func (c *Collector) container(sdv string) Container {
	pid1 := ""
	for _, kv := range strings.Split(c.text("/proc/1/environ"), "\x00") {
		if v, ok := strings.CutPrefix(kv, "container="); ok {
			pid1 = strings.ToLower(v)
		}
	}
	switch {
	case c.exists("/run/.containerenv"):
		return Container{Detected: true, Runtime: "podman"}
	case c.exists("/.dockerenv"):
		return Container{Detected: true, Runtime: "docker"}
	case pid1 != "":
		return Container{Detected: true, Runtime: pid1}
	}
	if r, ok := containerSDV[sdv]; ok {
		return Container{Detected: true, Runtime: r}
	}
	cg := strings.ToLower(c.text("/proc/1/cgroup"))
	for _, hint := range []struct{ needle, runtime string }{
		{"kubepods", "kubernetes"}, {"docker", "docker"}, {"podman", "podman"}, {"libpod", "podman"},
		{"/lxc/", "lxc"}, {"containerd", "container"},
	} {
		if strings.Contains(cg, hint.needle) {
			return Container{Detected: true, Runtime: hint.runtime}
		}
	}
	return Container{}
}

// vmSDV maps systemd-detect-virt VM names to a display name.
var vmSDV = map[string]string{
	"kvm": "KVM", "qemu": "QEMU", "vmware": "VMware", "oracle": "VirtualBox", "microsoft": "Hyper-V",
	"xen": "Xen", "bochs": "Bochs", "uml": "UML", "parallels": "Parallels", "bhyve": "bhyve",
	"qnx": "QNX", "acrn": "ACRN", "powervm": "PowerVM", "apple": "Apple", "zvm": "z/VM",
	"amazon": "Amazon", "google": "Google Compute Engine",
}

// dmiTech names a hypervisor from DMI vendor and product strings.
func dmiTech(vendor, product string) string {
	s := strings.ToLower(vendor + " " + product)
	for _, h := range []struct{ needle, tech string }{
		{"proxmox", "Proxmox (KVM/QEMU)"}, {"qemu", "KVM/QEMU"}, {"kvm", "KVM/QEMU"},
		{"vmware", "VMware"}, {"virtualbox", "VirtualBox"}, {"innotek", "VirtualBox"},
		{"microsoft corporation virtual machine", "Hyper-V"}, {"hyper-v", "Hyper-V"},
		{"xen", "Xen"}, {"parallels", "Parallels"}, {"bhyve", "bhyve"},
		{"amazon ec2", "Amazon EC2"}, {"google compute engine", "Google Compute Engine"},
	} {
		if strings.Contains(s, h.needle) {
			return h.tech
		}
	}
	return ""
}

func (c *Collector) virtualization(sdv, cpuinfo string, ct Container) Virtualization {
	if t, ok := vmSDV[sdv]; ok {
		return Virtualization{Kind: KindVM, Technology: t}
	}
	vendor := strings.TrimSpace(c.text("/sys/class/dmi/id/sys_vendor"))
	product := strings.TrimSpace(c.text("/sys/class/dmi/id/product_name"))
	if t := dmiTech(vendor, product); t != "" {
		return Virtualization{Kind: KindVM, Technology: t}
	}
	for _, line := range strings.Split(cpuinfo, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "flags" {
			if slices.Contains(strings.Fields(v), "hypervisor") {
				return Virtualization{Kind: KindVM}
			}
		}
	}
	if ct.Runtime == "lxc" {
		return Virtualization{Kind: KindLXC, Technology: "LXC"}
	}
	if sdv == "none" || (cpuinfo != "" && (vendor != "" || product != "")) {
		return Virtualization{Kind: KindBareMetal}
	}
	return Virtualization{Kind: KindUnknown}
}
