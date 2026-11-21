package hardware

import (
	"net"
	"sort"
)

// i18n keys of the notes of a MatterCheck (web: hardware.matter.*).
const (
	NoteNoIPv6        = "hardware.matter.no_ipv6"
	NoteNoMulticast   = "hardware.matter.no_multicast"
	NoteNoThreadRoute = "hardware.matter.no_thread_route"
)

// MatterCheck says whether the host's network meets what Matter needs.
// Notes holds i18n keys, one for every unmet requirement.
type MatterCheck struct {
	// IPv6: an interface that is up has an IPv6 address.
	IPv6 bool `json:"ipv6"`
	// Multicast: an interface that is up can send and receive multicast
	// (mDNS discovery).
	Multicast bool `json:"multicast"`
	// ThreadRoute: a Thread border router answers and IPv6 works, so
	// Thread devices can be reached.
	ThreadRoute bool `json:"thread_route"`
	// BorderRouters are the addresses of the Thread border routers seen.
	BorderRouters []string `json:"border_routers"`
	Notes         []string `json:"notes"`
}

// checkMatter inspects the network interfaces; routers are the addresses
// of the border routers found by mDNS.
func checkMatter(ifaces []net.Interface, addrs func(net.Interface) ([]net.Addr, error), routers []string) MatterCheck {
	m := MatterCheck{BorderRouters: routers, Notes: []string{}}
	if m.BorderRouters == nil {
		m.BorderRouters = []string{}
	}
	sort.Strings(m.BorderRouters)
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		if ifc.Flags&net.FlagMulticast != 0 {
			m.Multicast = true
		}
		as, err := addrs(ifc)
		if err != nil {
			continue
		}
		for _, a := range as {
			if ip := addrIP(a); ip != nil && ip.To4() == nil && (ip.IsGlobalUnicast() || ip.IsLinkLocalUnicast()) {
				m.IPv6 = true
			}
		}
	}
	m.ThreadRoute = m.IPv6 && len(m.BorderRouters) > 0
	if !m.IPv6 {
		m.Notes = append(m.Notes, NoteNoIPv6)
	}
	if !m.Multicast {
		m.Notes = append(m.Notes, NoteNoMulticast)
	}
	if !m.ThreadRoute {
		m.Notes = append(m.Notes, NoteNoThreadRoute)
	}
	return m
}

func addrIP(a net.Addr) net.IP {
	switch v := a.(type) {
	case *net.IPNet:
		return v.IP
	case *net.IPAddr:
		return v.IP
	}
	return nil
}
