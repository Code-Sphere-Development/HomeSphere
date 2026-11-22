package apps

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"smarthome/internal/settings"
)

// SettingPlatformURL is the setting holding the public address of the
// platform ("" or http(s)://host[:port] without path). It is required for
// apps reached by hostname.
const SettingPlatformURL = "apps.platform_url"

// RegisterSettings declares the apps settings.
func RegisterSettings(s *settings.Service) {
	s.Register(SettingPlatformURL, "", func(v any) error {
		raw, _ := v.(string)
		if raw == "" {
			return nil
		}
		u, err := parseHTTPURL(raw)
		if err != nil {
			return err
		}
		// A lone trailing "/" is fine; NewStore drops it for the readers.
		if (u.Path != "" && u.Path != "/") || (u.RawPath != "" && u.RawPath != "/") {
			return errors.New("must not have a path")
		}
		return nil
	})
}

const (
	maxNameLen = 64
	maxIconLen = 64
	maxURLLen  = 2048
	maxHostLen = 253
)

var hostLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// PortRange is the inclusive range app ports are taken from.
type PortRange struct{ From, To int }

// DefaultPortRange is used when SMARTHOME_APP_PORTS is not set.
var DefaultPortRange = PortRange{8100, 8199}

// ParsePortRange parses "from-to" (for example "8100-8199"). An empty
// string gives DefaultPortRange.
func ParsePortRange(s string) (PortRange, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return DefaultPortRange, nil
	}
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return PortRange{}, fmt.Errorf("apps: port range %q: want from-to", s)
	}
	from, err1 := strconv.Atoi(strings.TrimSpace(a))
	to, err2 := strconv.Atoi(strings.TrimSpace(b))
	if err1 != nil || err2 != nil || from < 1 || to > 65535 || from > to {
		return PortRange{}, fmt.Errorf("apps: port range %q: want from-to within 1-65535", s)
	}
	return PortRange{from, to}, nil
}

// Contains reports whether p is in the range.
func (r PortRange) Contains(p int) bool { return p >= r.From && p <= r.To }

// parseHTTPURL parses an absolute http(s) URL with a host and without user
// info, query and fragment.
func parseHTTPURL(raw string) (*url.URL, error) {
	if len(raw) > maxURLLen {
		return nil, errors.New("too long")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("not a valid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("scheme must be http or https")
	}
	if u.Hostname() == "" {
		return nil, errors.New("host is missing")
	}
	if u.User != nil {
		return nil, errors.New("must not contain credentials")
	}
	if u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "?") {
		return nil, errors.New("must not have a query")
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return nil, errors.New("must not have a fragment")
	}
	return u, nil
}

// validUpstreamURL checks an app's upstream address.
func validUpstreamURL(raw string) error {
	_, err := parseHTTPURL(raw)
	return err
}

// validHostname checks an already lower-cased DNS name that is not an IP.
func validHostname(h string) error {
	if h == "" || len(h) > maxHostLen {
		return errors.New("hostname has an invalid length")
	}
	if _, err := netip.ParseAddr(strings.Trim(h, "[]")); err == nil {
		return errors.New("hostname must not be an IP address")
	}
	for _, label := range strings.Split(h, ".") {
		if !hostLabelRe.MatchString(label) {
			return errors.New("hostname is not a valid DNS name")
		}
	}
	return nil
}

// hostOf returns the lower-cased host (without port and trailing dot) of
// platform, which is the platform URL or a bare host; "" if it has none.
// App hostnames never end in a dot (validHostname), so both compare equal.
func hostOf(platform string) string {
	platform = strings.TrimSpace(platform)
	if platform == "" {
		return ""
	}
	if !strings.Contains(platform, "://") {
		platform = "http://" + platform
	}
	u, err := url.Parse(platform)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func validText(s string, max int) bool {
	return strings.TrimSpace(s) != "" && len([]rune(s)) <= max
}
