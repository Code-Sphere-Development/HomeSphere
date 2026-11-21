package hardware

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hashicorp/mdns"
)

// fakeHost builds a serial dir with one by-id link to ttyUSB0 and a sysfs
// tree whose USB device has the given IDs (the tty hangs below an
// interface directory, as on a real host).
func fakeHost(t *testing.T, byID, vid, pid, product string) (serialDir, sysfs string) {
	t.Helper()
	root := t.TempDir()
	serialDir, sysfs = filepath.Join(root, "serial"), filepath.Join(root, "sys")
	usb := filepath.Join(sysfs, "devices", "pci0", "usb1", "1-1")
	iface := filepath.Join(usb, "1-1:1.0")
	for _, d := range []string{serialDir, iface, filepath.Join(sysfs, "class", "tty", "ttyUSB0")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{"idVendor": vid, "idProduct": pid, "product": product}
	for f, c := range files {
		if c == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(usb, f), []byte(c+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(iface, filepath.Join(sysfs, "class", "tty", "ttyUSB0", "device")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../ttyUSB0", filepath.Join(serialDir, byID)); err != nil {
		t.Fatal(err)
	}
	return serialDir, sysfs
}

func noBrowse(context.Context, string) ([]string, error) { return nil, nil }

func TestDetectSonoffP(t *testing.T) {
	const id = "usb-ITead_Sonoff_Zigbee_3.0_USB_Dongle_Plus_c0ffee-if00-port0"
	serial, sysfs := fakeHost(t, id, "10c4", "ea60", "")
	rep := NewDetector(DetectorOptions{SerialDir: serial, SysfsRoot: sysfs, Browse: noBrowse}).Run(context.Background())
	if len(rep.Coordinators) != 1 {
		t.Fatalf("coordinators: %+v", rep.Coordinators)
	}
	c := rep.Coordinators[0]
	if c.Adapter != "zstack" || c.Kind != "serial" || c.Path != filepath.Join(serial, id) {
		t.Fatalf("coordinator: %+v", c)
	}
}

func TestDetectByProductName(t *testing.T) {
	serial, sysfs := fakeHost(t, "usb-Nabu_Casa_ZBT-1_abc-if00-port0", "10c4", "ea60", "ZBT-1")
	rep := NewDetector(DetectorOptions{SerialDir: serial, SysfsRoot: sysfs, Browse: noBrowse}).Run(context.Background())
	if rep.Coordinators[0].Adapter != "ember" || rep.Coordinators[0].Name != "ZBT-1" {
		t.Fatalf("coordinator: %+v", rep.Coordinators[0])
	}
}

func TestDetectUnknownSerial(t *testing.T) {
	serial, sysfs := fakeHost(t, "usb-Some_Gadget-if00-port0", "dead", "beef", "")
	rep := NewDetector(DetectorOptions{SerialDir: serial, SysfsRoot: sysfs, Browse: noBrowse}).Run(context.Background())
	if len(rep.Coordinators) != 1 || rep.Coordinators[0].Adapter != "" || rep.Coordinators[0].Name != "Some Gadget" {
		t.Fatalf("coordinators: %+v", rep.Coordinators)
	}
}

func TestDetectNoSerialDir(t *testing.T) {
	d := NewDetector(DetectorOptions{SerialDir: filepath.Join(t.TempDir(), "missing"), Browse: noBrowse})
	rep := d.Run(context.Background())
	if rep.Coordinators == nil || len(rep.Coordinators) != 0 {
		t.Fatalf("want empty, non-nil list: %#v", rep.Coordinators)
	}
}

func TestDetectNetworkCoordinator(t *testing.T) {
	browse := func(_ context.Context, svc string) ([]string, error) {
		if svc == "_slzb-06._tcp" {
			return []string{"192.168.1.5"}, nil
		}
		return nil, nil
	}
	rep := NewDetector(DetectorOptions{SerialDir: t.TempDir(), Browse: browse}).Run(context.Background())
	if len(rep.Coordinators) != 1 || rep.Coordinators[0].Path != "tcp://192.168.1.5:6638" || rep.Coordinators[0].Kind != "network" {
		t.Fatalf("coordinators: %+v", rep.Coordinators)
	}
}

func TestCoordinatorsSortedByPath(t *testing.T) {
	browse := func(_ context.Context, svc string) ([]string, error) {
		if svc == "_tubeszb._tcp" {
			return []string{"10.0.0.9", "10.0.0.2"}, nil
		}
		return nil, nil
	}
	serial, sysfs := fakeHost(t, "usb-Sonoff-if00-port0", "10c4", "ea60", "")
	rep := NewDetector(DetectorOptions{SerialDir: serial, SysfsRoot: sysfs, Browse: browse}).Run(context.Background())
	var paths []string
	for _, c := range rep.Coordinators {
		paths = append(paths, c.Path)
	}
	if !slices.IsSorted(paths) || len(paths) != 3 {
		t.Fatalf("paths: %v", paths)
	}
}

func TestMatterCheckNoIPv6(t *testing.T) {
	d := NewDetector(DetectorOptions{SerialDir: t.TempDir(), Browse: noBrowse,
		Interfaces: func() ([]net.Interface, error) {
			return []net.Interface{{Name: "eth0", Flags: net.FlagUp | net.FlagMulticast}}, nil
		}})
	d.opts.addrs = func(net.Interface) ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.1.2"), Mask: net.CIDRMask(24, 32)}}, nil
	}
	m := d.Run(context.Background()).Matter
	if m.IPv6 || !m.Multicast || !slices.Contains(m.Notes, NoteNoIPv6) {
		t.Fatalf("matter: %+v", m)
	}
}

func TestMatterCheckAllGood(t *testing.T) {
	browse := func(_ context.Context, svc string) ([]string, error) {
		if svc == "_meshcop._udp" {
			return []string{"192.168.1.20"}, nil
		}
		return nil, nil
	}
	d := NewDetector(DetectorOptions{SerialDir: t.TempDir(), Browse: browse,
		Interfaces: func() ([]net.Interface, error) {
			return []net.Interface{{Name: "lo", Flags: net.FlagUp | net.FlagLoopback | net.FlagMulticast},
				{Name: "eth0", Flags: net.FlagUp | net.FlagMulticast}}, nil
		}})
	d.opts.addrs = func(net.Interface) ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)}}, nil
	}
	m := d.Run(context.Background()).Matter
	if !m.IPv6 || !m.Multicast || !m.ThreadRoute || len(m.Notes) != 0 || !slices.Equal(m.BorderRouters, []string{"192.168.1.20"}) {
		t.Fatalf("matter: %+v", m)
	}
}

func TestLastAndLoopStopsWithContext(t *testing.T) {
	runs := make(chan struct{}, 10)
	browse := func(context.Context, string) ([]string, error) {
		select {
		case runs <- struct{}{}:
		default:
		}
		return nil, nil
	}
	d := NewDetector(DetectorOptions{SerialDir: t.TempDir(), Browse: browse, Interval: 10 * time.Millisecond})
	if !d.Last().CheckedAt.IsZero() {
		t.Fatal("Last before the first run must be empty")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Loop(ctx); close(done) }()
	for range 10 { // at least two runs: 5 browses each
		<-runs
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Loop did not stop")
	}
	if d.Last().CheckedAt.IsZero() {
		t.Fatal("Last after runs must be set")
	}
}

func TestCollectEntriesIgnoresForeignAnswers(t *testing.T) {
	entries := make(chan *mdns.ServiceEntry, 4)
	errc := make(chan error, 1)
	entries <- &mdns.ServiceEntry{Name: "SLZB-06._slzb-06._tcp.local.", AddrV4: net.ParseIP("192.168.1.20")}
	entries <- &mdns.ServiceEntry{Name: "Printer._ipp._tcp.local.", AddrV4: net.ParseIP("192.168.1.30")}   // overheard
	entries <- &mdns.ServiceEntry{Name: "fake_slzb-06._tcp.local.", AddrV4: net.ParseIP("192.168.1.31")}   // not an instance
	entries <- &mdns.ServiceEntry{Name: "Other._SLZB-06._TCP.local.", AddrV4: net.ParseIP("192.168.1.21")} // case-insensitive
	close(entries)
	errc <- nil
	ips, err := collectEntries(context.Background(), "_slzb-06._tcp", entries, errc)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ips, []string{"192.168.1.20", "192.168.1.21"}) {
		t.Fatalf("ips: %v", ips)
	}
}
