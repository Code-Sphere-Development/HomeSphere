// Package hardware detects what the host offers for Zigbee and Matter:
// Zigbee coordinators (USB sticks by their by-id links and sysfs IDs,
// network coordinators by mDNS) and the network prerequisites of Matter.
package hardware

import (
	"context"
	"io"
	"log"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"
)

// Defaults of DetectorOptions.
const (
	DefaultSerialDir = "/dev/serial/by-id"
	DefaultSysfsRoot = "/sys"
	// DefaultInterval is how often the app refreshes the report.
	DefaultInterval = 60 * time.Second
	// browseTimeout bounds one mDNS browse.
	browseTimeout = 3 * time.Second
)

// Coordinator is a Zigbee coordinator the host can reach.
type Coordinator struct {
	// Path is the serial port: /dev/serial/by-id/usb-… or tcp://ip:6638.
	Path string `json:"path"`
	// Adapter is zstack, ember, deconz or zigate; "" if unknown.
	Adapter string `json:"adapter"`
	Name    string `json:"name"`
	// Kind is "serial" or "network".
	Kind string `json:"kind"`
}

// Coordinator kinds.
const (
	KindSerial  = "serial"
	KindNetwork = "network"
)

// Report is the result of one detection run.
type Report struct {
	// Coordinators are sorted by path.
	Coordinators []Coordinator `json:"coordinators"`
	Matter       MatterCheck   `json:"matter"`
	CheckedAt    time.Time     `json:"checked_at"`
}

// DetectorOptions configures a Detector; zero values select the real host.
type DetectorOptions struct {
	// SerialDir holds the by-id links (default /dev/serial/by-id).
	SerialDir string
	// SysfsRoot is the sysfs mount (default /sys).
	SysfsRoot string
	// Browse lists the addresses of an mDNS service; nil browses the
	// network (3 s).
	Browse func(ctx context.Context, service string) ([]string, error)
	// Interfaces lists the network interfaces; nil means net.Interfaces.
	Interfaces func() ([]net.Interface, error)
	// Interval between refreshes of Loop (default 60 s).
	Interval time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	// addrs lists an interface's addresses (tests; default Interface.Addrs).
	addrs func(net.Interface) ([]net.Addr, error)
}

// Detector detects hardware and keeps the latest report.
type Detector struct {
	opts DetectorOptions
	mu   sync.RWMutex
	last Report
}

// NewDetector returns a Detector; nothing runs until Run or Loop.
func NewDetector(opts DetectorOptions) *Detector {
	if opts.SerialDir == "" {
		opts.SerialDir = DefaultSerialDir
	}
	if opts.SysfsRoot == "" {
		opts.SysfsRoot = DefaultSysfsRoot
	}
	if opts.Browse == nil {
		opts.Browse = browseMDNS
	}
	if opts.Interfaces == nil {
		opts.Interfaces = net.Interfaces
	}
	if opts.Interval <= 0 {
		opts.Interval = DefaultInterval
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.addrs == nil {
		opts.addrs = func(i net.Interface) ([]net.Addr, error) { return i.Addrs() }
	}
	return &Detector{opts: opts, last: Report{Coordinators: []Coordinator{}, Matter: MatterCheck{BorderRouters: []string{}, Notes: []string{}}}}
}

// Last returns the report of the latest run (empty, with a zero CheckedAt,
// before the first).
func (d *Detector) Last() Report {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.last
}

// Loop runs detection now and every Interval until ctx is done.
func (d *Detector) Loop(ctx context.Context) {
	d.Run(ctx)
	t := time.NewTicker(d.opts.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.Run(ctx)
		}
	}
}

// Run detects the hardware now and stores the result as Last. A failing
// source (no serial directory, no multicast) contributes nothing.
func (d *Detector) Run(ctx context.Context) Report {
	coords := d.serial()
	services := make([]string, 0, len(networkServices)+1)
	for _, n := range networkServices {
		services = append(services, n.service)
	}
	services = append(services, borderRouterService)
	found := make([][]string, len(services))
	var wg sync.WaitGroup
	for i, s := range services {
		wg.Go(func() {
			ips, err := d.opts.Browse(ctx, s)
			if err != nil {
				slog.Debug("hardware: mdns browse", "service", s, "err", err)
			}
			found[i] = ips
		})
	}
	wg.Wait()
	for i, n := range networkServices {
		for _, ip := range found[i] {
			coords = append(coords, Coordinator{Path: "tcp://" + net.JoinHostPort(ip, networkPort),
				Name: n.name + " (" + ip + ")", Kind: KindNetwork})
		}
	}
	sort.SliceStable(coords, func(i, j int) bool { return coords[i].Path < coords[j].Path })

	ifaces, err := d.opts.Interfaces()
	if err != nil {
		slog.Debug("hardware: interfaces", "err", err)
	}
	rep := Report{Coordinators: coords,
		Matter:    checkMatter(ifaces, d.opts.addrs, found[len(found)-1]),
		CheckedAt: d.opts.Now().UTC()}
	d.mu.Lock()
	d.last = rep
	d.mu.Unlock()
	return rep
}

// serial lists the USB serial devices below SerialDir. A missing
// directory (macOS, no stick) is an empty list.
func (d *Detector) serial() []Coordinator {
	out := []Coordinator{}
	entries, err := os.ReadDir(d.opts.SerialDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		link := filepath.Join(d.opts.SerialDir, e.Name())
		target, err := os.Readlink(link)
		if err != nil {
			continue // not a link
		}
		tty := filepath.Base(target)
		vid, pid, product := d.usbIDs(tty)
		name := product
		if name == "" {
			name = byIDName(e.Name())
		}
		out = append(out, Coordinator{Path: link, Adapter: adapterFor(vid, pid, e.Name()+" "+product),
			Name: name, Kind: KindSerial})
	}
	return out
}

// usbIDs finds the USB device of a tty (class/tty/<tty>/device, then up to
// the directory with idVendor) and returns its IDs and product name.
func (d *Detector) usbIDs(tty string) (vid, pid, product string) {
	dir, err := filepath.EvalSymlinks(filepath.Join(d.opts.SysfsRoot, "class", "tty", tty, "device"))
	if err != nil {
		return "", "", ""
	}
	for range 8 {
		if v, err := os.ReadFile(filepath.Join(dir, "idVendor")); err == nil {
			p, _ := os.ReadFile(filepath.Join(dir, "idProduct"))
			n, _ := os.ReadFile(filepath.Join(dir, "product"))
			return strings.TrimSpace(string(v)), strings.TrimSpace(string(p)), strings.TrimSpace(string(n))
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", "", ""
}

// byIDName turns "usb-ITead_Sonoff_Zigbee-if00-port0" into a readable name.
func byIDName(file string) string {
	n := strings.TrimPrefix(file, "usb-")
	if i := strings.LastIndex(n, "-if"); i > 0 {
		n = n[:i]
	}
	return strings.ReplaceAll(n, "_", " ")
}

// browseMDNS lists the IPs announcing service on the local network.
func browseMDNS(ctx context.Context, service string) ([]string, error) {
	entries := make(chan *mdns.ServiceEntry, 32)
	errc := make(chan error, 1)
	go func() {
		p := mdns.DefaultParams(service)
		p.Entries, p.Timeout = entries, browseTimeout
		p.Logger = log.New(io.Discard, "", 0)
		errc <- mdns.Query(p)
		close(entries)
	}()
	return collectEntries(ctx, service, entries, errc)
}

// entryOf reports whether e is an instance of service. The mDNS client
// hands out every answer it overhears on the multicast group, including
// other services' instances (another host's query being answered), which
// must not show up as coordinators or border routers.
func entryOf(e *mdns.ServiceEntry, service string) bool {
	return e != nil && strings.HasSuffix(strings.ToLower(e.Name), "."+strings.ToLower(service)+".local.")
}

// collectEntries gathers the IPs of the entries of service until entries
// is closed (then returns the error from errc) or ctx is done.
func collectEntries(ctx context.Context, service string, entries <-chan *mdns.ServiceEntry, errc <-chan error) ([]string, error) {
	seen := map[string]bool{}
	var ips []string
	for {
		select {
		case <-ctx.Done():
			return ips, ctx.Err()
		case e, ok := <-entries:
			if !ok {
				sort.Strings(ips)
				return ips, <-errc
			}
			if !entryOf(e, service) {
				continue
			}
			for _, a := range []net.IP{e.AddrV4, e.AddrV6} {
				if addr, ok := netip.AddrFromSlice(a); ok && !seen[addr.Unmap().String()] {
					seen[addr.Unmap().String()] = true
					ips = append(ips, addr.Unmap().String())
				}
			}
		}
	}
}
