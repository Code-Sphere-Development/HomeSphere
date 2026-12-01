package sysinfo

import (
	"context"
	"errors"
	"runtime/debug"
	"testing"
	"time"
)

type fakeHost struct {
	files map[string]string
	cmds  map[string]string
	env   map[string]string
	runs  int
}

func (f *fakeHost) cfg() Config {
	return Config{
		ReadFile: func(p string) ([]byte, error) {
			if v, ok := f.files[p]; ok {
				return []byte(v), nil
			}
			return nil, errors.New("not found")
		},
		Run: func(_ context.Context, name string, _ ...string) (string, error) {
			f.runs++
			if v, ok := f.cmds[name]; ok {
				return v, nil
			}
			return "", errors.New("not found")
		},
		Getenv:    func(k string) string { return f.env[k] },
		Hostname:  func() (string, error) { return "hs-box", nil },
		BuildInfo: func() (*debug.BuildInfo, bool) { return nil, false },
		GOOS:      "linux", GOARCH: "amd64", NumCPU: 4, GoVersion: "go1.test",
		Version: "1.2.3",
	}
}

const cpuinfo = "processor : 0\nmodel name\t: Test CPU @ 3GHz\nflags\t\t: fpu vme sse\n"

func TestBareMetal(t *testing.T) {
	f := &fakeHost{
		files: map[string]string{
			"/proc/cpuinfo": cpuinfo, "/proc/meminfo": "MemTotal:       2048 kB\n",
			"/etc/os-release":              "NAME=Debian\nPRETTY_NAME=\"Debian GNU/Linux 12\"\n",
			"/sys/class/dmi/id/sys_vendor": "ASUS\n", "/sys/class/dmi/id/product_name": "PRIME\n",
		},
		cmds: map[string]string{"uname": "Linux 6.1.0\n", "systemd-detect-virt": "none\n"},
	}
	info := New(f.cfg()).Info(context.Background())
	e := info.Environment
	if e.Container.Detected || e.Virtualization.Kind != KindBareMetal {
		t.Fatalf("container/virt: %+v %+v", e.Container, e.Virtualization)
	}
	if e.OS != "Debian GNU/Linux 12" || e.Kernel != "Linux 6.1.0" || e.CPU.Model != "Test CPU @ 3GHz" || e.CPU.Cores != 4 ||
		e.MemoryBytes != 2048*1024 || e.Hostname != "hs-box" || e.Arch != "amd64" {
		t.Fatalf("environment: %+v", e)
	}
	if info.Installation.Method != MethodBinary {
		t.Fatalf("method: %q", info.Installation.Method)
	}
}

func TestVMDetection(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		sdv   string
		kind  string
		tech  string
	}{
		{"systemd-detect-virt", nil, "kvm", KindVM, "KVM"},
		{"dmi vmware", map[string]string{"/sys/class/dmi/id/sys_vendor": "VMware, Inc.", "/proc/cpuinfo": cpuinfo}, "", KindVM, "VMware"},
		{"dmi proxmox", map[string]string{"/sys/class/dmi/id/product_name": "Standard PC (Q35) Proxmox", "/sys/class/dmi/id/sys_vendor": "QEMU"}, "", KindVM, "Proxmox (KVM/QEMU)"},
		{"dmi qemu", map[string]string{"/sys/class/dmi/id/sys_vendor": "QEMU"}, "", KindVM, "KVM/QEMU"},
		{"cpuinfo hypervisor flag", map[string]string{"/proc/cpuinfo": "flags : fpu hypervisor sse\n"}, "", KindVM, ""},
		{"nothing readable", nil, "", KindUnknown, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeHost{files: tc.files, cmds: map[string]string{}}
			if tc.sdv != "" {
				f.cmds["systemd-detect-virt"] = tc.sdv
			}
			v := New(f.cfg()).Info(context.Background()).Environment.Virtualization
			if v.Kind != tc.kind || v.Technology != tc.tech {
				t.Fatalf("got %+v", v)
			}
		})
	}
}

func TestContainerDetection(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]string
		sdv     string
		runtime string
	}{
		{"docker", map[string]string{"/.dockerenv": ""}, "", "docker"},
		{"podman", map[string]string{"/run/.containerenv": ""}, "", "podman"},
		{"pid1 lxc", map[string]string{"/proc/1/environ": "PATH=/bin\x00container=lxc\x00"}, "", "lxc"},
		{"cgroup", map[string]string{"/proc/1/cgroup": "0::/docker/abc123\n"}, "", "docker"},
		{"kubernetes", map[string]string{"/proc/1/cgroup": "0::/kubepods/besteffort/pod1\n"}, "", "kubernetes"},
		{"sdv", nil, "docker", "docker"},
		{"none", map[string]string{"/proc/1/cgroup": "0::/init.scope\n"}, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeHost{files: tc.files, cmds: map[string]string{"systemd-detect-virt": tc.sdv}}
			c := New(f.cfg()).Info(context.Background())
			got := c.Environment.Container
			if got.Runtime != tc.runtime || got.Detected != (tc.runtime != "") {
				t.Fatalf("got %+v", got)
			}
			wantMethod := MethodContainer
			if tc.runtime == "" || tc.runtime == "lxc" {
				wantMethod = MethodBinary
			}
			if c.Installation.Method != wantMethod {
				t.Fatalf("method %q", c.Installation.Method)
			}
		})
	}
}

func TestLXC(t *testing.T) {
	f := &fakeHost{
		files: map[string]string{"/proc/1/environ": "container=lxc\x00", "/proc/cpuinfo": cpuinfo},
		cmds:  map[string]string{},
	}
	info := New(f.cfg()).Info(context.Background())
	if info.Environment.Virtualization.Kind != KindLXC || info.Installation.Method != MethodBinary {
		t.Fatalf("%+v", info)
	}
}

func TestSystemdAndEnv(t *testing.T) {
	f := &fakeHost{env: map[string]string{
		"INVOCATION_ID": "x", "SMARTHOME_LISTEN": ":8081", "SMARTHOME_APP_PORTS": "8100-8199", "SMARTHOME_SECRET": "nope",
	}}
	in := New(f.cfg()).Info(context.Background()).Installation
	if in.Method != MethodSystemd || len(in.Env) != 2 || in.Env[0].Name != "SMARTHOME_APP_PORTS" || in.Env[1].Value != ":8081" {
		t.Fatalf("%+v", in)
	}
}

func TestCoreAndCache(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	f := &fakeHost{cmds: map[string]string{}}
	cfg := f.cfg()
	cfg.Now = func() time.Time { return now }
	cfg.Started = now.Add(-90 * time.Second)
	cfg.DataDir, cfg.Dev = "/data", true
	cfg.Isolation = func() bool { return true }
	cfg.BuildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"}, {Key: "vcs.time", Value: "2026-11-30T10:00:00Z"}, {Key: "vcs.modified", Value: "true"},
		}}, true
	}
	c := New(cfg)
	k := c.Info(context.Background()).Core
	if k.Version != "1.2.3" || k.Commit != "0123456789ab-dirty" || k.BuildTime != "2026-11-30T10:00:00Z" ||
		k.UptimeSeconds != 90 || k.DataDir != "/data" || !k.Dev || !k.PluginIsolation || k.GoVersion != "go1.test" {
		t.Fatalf("%+v", k)
	}
	runs := f.runs
	now = now.Add(time.Minute)
	if k := c.Info(context.Background()).Core; k.UptimeSeconds != 150 {
		t.Fatalf("uptime %d", k.UptimeSeconds)
	}
	if f.runs != runs {
		t.Fatal("environment detected again")
	}
}
