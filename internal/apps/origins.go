package apps

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

// ErrNoOrigin: no origin can be computed for the app and request.
var ErrNoOrigin = errors.New("apps: no origin")

// requestLabelRe is a DNS label of a request's Host. It is laxer than
// hostLabelRe (underscores, as in some container names) but admits
// nothing that could leave a URL authority or a CSP source.
var requestLabelRe = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)

// requestHostname returns the lower-cased host name (IP addresses in
// canonical form, IPv6 without brackets) of a Host header value. ok is
// false unless it is a syntactically valid DNS name or IP address with an
// optional numeric port: no user info, no path, no spaces or other
// characters that would let an attacker-controlled Host change a
// redirect target or a CSP. A trailing dot is dropped.
func requestHostname(hostport string) (string, bool) {
	h := hostport
	if host, port, err := net.SplitHostPort(hostport); err == nil {
		if port != "" {
			if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || strings.TrimLeft(port, "0123456789") != "" {
				return "", false
			}
		}
		h = host
	} else if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	if h == "" || len(h) > maxHostLen {
		return "", false
	}
	if a, err := netip.ParseAddr(h); err == nil {
		if a.Zone() != "" {
			return "", false
		}
		return a.String(), true
	}
	for _, label := range strings.Split(h, ".") {
		if !requestLabelRe.MatchString(label) {
			return "", false
		}
	}
	return h, true
}

// formatOrigin builds scheme://host[:port]; the scheme's default port and
// port 0 are left out, IPv6 addresses get brackets.
func formatOrigin(scheme, host string, port int) string {
	if port == 0 || (scheme == "http" && port == 80) || (scheme == "https" && port == 443) {
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		return scheme + "://" + host
	}
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func schemeOf(https bool) string {
	if https {
		return "https"
	}
	return "http"
}

// configuredPlatform returns the origin of the apps.platform_url setting
// (lower-case scheme://host[:port]), "" when it is not set or unusable.
func (m *Manager) configuredPlatform(r *http.Request) string {
	raw := m.st.platformHost(r.Context())
	if raw == "" {
		return ""
	}
	u, err := parseHTTPURL(raw)
	if err != nil {
		return ""
	}
	host, ok := requestHostname(u.Host)
	if !ok {
		return ""
	}
	port := 0
	if p := u.Port(); p != "" {
		port, _ = strconv.Atoi(p)
	}
	return formatOrigin(strings.ToLower(u.Scheme), host, port)
}

// PlatformOrigin is the platform origin a port-mode app origin redirects
// to and allows as frame ancestor (spec 4): the request's scheme (IsHTTPS)
// and host name with the main listener's port. apps.platform_url does not
// apply here: the browser reached the app port under this very host, so
// the platform page that frames it runs under the same host too.
//
// The host name comes from the request's Host header, which the client
// controls. That is acceptable because the redirect then goes to the very
// host the browser already used, only on the platform's port; the name is
// validated (DNS name or IP address, no user info, no path) so it cannot
// smuggle another target or CSP syntax in. An invalid Host yields "" (the
// app handler answers 400).
func (m *Manager) PlatformOrigin(r *http.Request) string {
	host, ok := requestHostname(r.Host)
	if !ok {
		return ""
	}
	return formatOrigin(schemeOf(m.opts.IsHTTPS(r)), host, m.MainPort)
}

// RequestOrigin is the origin a request to the platform itself was made
// to: the request's scheme (https) and its Host header, port included, in
// the same validated form PlatformOrigin uses, so it can be written into a
// CSP. "" for an invalid Host.
func RequestOrigin(r *http.Request, https bool) string {
	host, ok := requestHostname(r.Host)
	if !ok {
		return ""
	}
	port := 0
	if _, p, err := net.SplitHostPort(r.Host); err == nil && p != "" {
		port, _ = strconv.Atoi(p) // requestHostname checked it
	}
	return formatOrigin(schemeOf(https), host, port)
}

// platformOriginFor is the platform origin for a request to app a. A
// hostname app is reached under its own name, so the request's Host never
// names the platform: such an app uses apps.platform_url. A port app always
// uses the request-derived origin.
func (m *Manager) platformOriginFor(a App, r *http.Request) string {
	if a.Hostname != "" {
		return m.configuredPlatform(r)
	}
	return m.PlatformOrigin(r)
}

// FrameOrigins lists the app origins a platform page may frame (spec 5.3):
// for port-mode apps the request's scheme and host name with each app
// port, for hostname apps https://<hostname> (http when apps.platform_url
// is http). Port origins are left out when the request's Host is not a
// valid host name.
func (m *Manager) FrameOrigins(r *http.Request) []string {
	snap := m.snapshot()
	var out []string
	if len(snap.ports) > 0 {
		if host, ok := requestHostname(r.Host); ok {
			scheme := schemeOf(m.opts.IsHTTPS(r))
			for _, p := range snap.ports {
				out = append(out, formatOrigin(scheme, host, p))
			}
		}
	}
	if len(snap.hostnames) > 0 {
		scheme := m.hostnameScheme(r)
		for _, h := range snap.hostnames {
			out = append(out, formatOrigin(scheme, h, 0))
		}
	}
	return out
}

// hostnameScheme is the scheme of hostname app origins: https unless
// apps.platform_url is http.
func (m *Manager) hostnameScheme(r *http.Request) string {
	if strings.HasPrefix(m.configuredPlatform(r), "http://") {
		return "http"
	}
	return "https"
}

// AppOrigin is the origin (scheme://host[:port]) of app a as reached from
// the browser that sent r; it is the element of FrameOrigins(r) for a.
// ErrNoOrigin when it cannot be computed: an invalid Host for a port app,
// a hostname app without apps.platform_url.
func (m *Manager) AppOrigin(a App, r *http.Request) (string, error) {
	if a.Hostname != "" {
		if m.configuredPlatform(r) == "" {
			return "", ErrNoOrigin
		}
		return formatOrigin(m.hostnameScheme(r), strings.ToLower(a.Hostname), 0), nil
	}
	host, ok := requestHostname(r.Host)
	if !ok || a.Port == 0 {
		return "", ErrNoOrigin
	}
	return formatOrigin(schemeOf(m.opts.IsHTTPS(r)), host, a.Port), nil
}
