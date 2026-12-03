package plugins

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
)

// homeKitAllowLoopback lets tests use loopback fakes; never set in
// production code.
var homeKitAllowLoopback bool

// homeKitAddrAllowed: only private unicast addresses (RFC 1918, fc00::/7) are
// cameras. Loopback (the core's own services), link-local (169.254/16,
// fe80::/10, cloud metadata), unspecified, multicast, zones and IPv4-mapped
// IPv6 forms (::ffff:127.0.0.1 would slip past a naive check) are not.
func homeKitAddrAllowed(a netip.Addr) bool {
	if a.Is4In6() || a.Zone() != "" || a.IsUnspecified() || a.IsMulticast() {
		return false
	}
	if a.IsLoopback() {
		return homeKitAllowLoopback
	}
	return a.IsPrivate() && !a.IsLinkLocalUnicast()
}

// homeKitParams are the only query parameters a homekit source may carry
// (go2rtc's pairing data); anything else could switch on options.
var homeKitParams = map[string]bool{"device_id": true, "device_public": true, "client_id": true, "client_private": true}

// validateHomeKitSource checks a homekit:// source. The URL holds the
// controller's private key, so no error repeats any part of it. The camera
// must be a literal address in the local network: go2rtc would otherwise
// connect to whatever the URL names.
func validateHomeKitSource(raw string) error {
	const bad = "homekit stream URL invalid"
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "homekit" || u.User != nil || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return errors.New(bad)
	}
	addr, err := netip.ParseAddr(u.Hostname())
	if err != nil || !homeKitAddrAllowed(addr) {
		return errors.New(bad + ": the camera needs a private network address")
	}
	if port, err := strconv.Atoi(u.Port()); err != nil || port < 1 || port > 65535 {
		return errors.New(bad + ": port")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return errors.New(bad)
	}
	for k, v := range q {
		if !homeKitParams[k] || len(v) != 1 {
			return errors.New(bad + ": unknown parameter")
		}
	}
	for _, k := range []string{"device_id", "client_id", "client_private"} {
		if q.Get(k) == "" {
			return errors.New(bad + ": " + k + " missing")
		}
	}
	return nil
}
