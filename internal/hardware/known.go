package hardware

import "strings"

// Adapter names understood by the Zigbee plugin ("" is an unknown stick).
const (
	AdapterZStack = "zstack"
	AdapterEmber  = "ember"
	AdapterDeconz = "deconz"
	AdapterZigate = "zigate"
)

// ValidAdapter reports whether a is an adapter the Zigbee plugin accepts.
func ValidAdapter(a string) bool {
	switch a {
	case AdapterZStack, AdapterEmber, AdapterDeconz, AdapterZigate:
		return true
	}
	return false
}

// knownSticks maps a USB vendor:product ID to the adapter. Where several
// sticks share an ID, the words (lower case, any of them in the device's
// name) decide; no words matches every name.
var knownSticks = []struct {
	vid, pid string
	words    []string
	adapter  string
}{
	{"10c4", "ea60", []string{"sonoff"}, AdapterZStack},
	{"10c4", "ea60", []string{"skyconnect", "zbt-1"}, AdapterEmber},
	{"1a86", "55d4", nil, AdapterEmber},
	{"1cf1", "0030", nil, AdapterDeconz},
	{"0403", "6015", []string{"zigate"}, AdapterZigate},
}

// adapterFor returns the adapter of a USB stick, "" if unknown. name is
// matched case-insensitively.
func adapterFor(vid, pid, name string) string {
	vid, pid, name = strings.ToLower(strings.TrimSpace(vid)), strings.ToLower(strings.TrimSpace(pid)), strings.ToLower(name)
	for _, k := range knownSticks {
		if k.vid != vid || k.pid != pid {
			continue
		}
		if len(k.words) == 0 {
			return k.adapter
		}
		for _, w := range k.words {
			if strings.Contains(name, w) {
				return k.adapter
			}
		}
	}
	return ""
}

// networkServices are the mDNS services of Zigbee coordinators reachable
// over the network (their Zigbee serial port is served on TCP 6638).
var networkServices = []struct{ service, name string }{
	{"_slzb-06._tcp", "SLZB-06"},
	{"_zig_star_gw._tcp", "ZigStar"},
	{"_tubeszb._tcp", "TubesZB"},
}

// networkPort is the TCP port of the coordinators' serial bridge.
const networkPort = "6638"

// borderRouterService is the mDNS service of Thread border routers.
const borderRouterService = "_meshcop._udp"
