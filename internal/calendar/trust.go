package calendar

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"smarthome/internal/calendar/caldav"
)

// originOf is scheme://host:port of raw in lower case with the default
// port made explicit (webcal counts as https); ok is false for anything
// but an absolute http(s)/webcal URL.
func originOf(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "webcal" {
		scheme = "https"
	}
	port := u.Port()
	switch {
	case scheme == "https" && port == "":
		port = "443"
	case scheme == "http" && port == "":
		port = "80"
	case scheme != "http" && scheme != "https":
		return "", false
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port, true
}

// SameOrigin reports whether a and b name the same scheme, host and port
// (case-insensitive, default ports made explicit).
func SameOrigin(a, b string) bool {
	oa, ok1 := originOf(a)
	ob, ok2 := originOf(b)
	return ok1 && ok2 && oa == ob
}

// calendarKey normalizes a calendar URL for comparison: origin plus path
// without trailing slash.
func calendarKey(raw string) string {
	o, ok := originOf(raw)
	if !ok {
		return ""
	}
	u, _ := url.Parse(strings.TrimSpace(raw))
	return o + strings.TrimSuffix(u.EscapedPath(), "/")
}

// discovery caches the calendar URLs a discovery with a source's stored
// credentials returned. key changes with the source (url, username,
// updated_at, which every source change bumps), invalidating the entry.
type discovery struct {
	key  string
	urls map[string]bool // calendarKey
}

func discoveryKey(src Source) string {
	return src.URL + "\x00" + src.Username + "\x00" + src.UpdatedAt.Format(time.RFC3339Nano)
}

// trustCalendars trusts the calendars of a CalDAV source the client may
// send the credentials to: those on the source URL's origin, and those on
// other hosts (iCloud) that a discovery with the stored credentials
// returned (cached per source, rerun when a calendar is missing from the
// cache). The others are returned with the class to record (bad_response,
// or the discovery's class when it failed); no request goes to their host.
func (s *Service) trustCalendars(ctx context.Context, client *caldav.Client, src Source, cals []Calendar) map[string]string {
	skip := map[string]string{}
	var foreign []Calendar
	for _, c := range cals {
		if SameOrigin(c.RemoteURL, src.URL) {
			if err := client.Trust(c.RemoteURL); err != nil {
				skip[c.ID] = caldav.ClassBadResponse
			}
			continue
		}
		foreign = append(foreign, c)
	}
	if len(foreign) == 0 {
		return skip
	}
	key := discoveryKey(src)
	s.mu.Lock()
	d, ok := s.discovered[src.ID]
	s.mu.Unlock()
	complete := ok && d.key == key
	for _, c := range foreign {
		complete = complete && d.urls[calendarKey(c.RemoteURL)]
	}
	if !complete {
		found, err := client.Discover(ctx)
		if err != nil {
			class := caldav.ErrorClass(err)
			for _, c := range foreign {
				skip[c.ID] = class
			}
			return skip
		}
		d = discovery{key: key, urls: map[string]bool{}}
		for _, rc := range found {
			d.urls[calendarKey(rc.URL)] = true
		}
		s.mu.Lock()
		s.discovered[src.ID] = d
		s.mu.Unlock()
	}
	for _, c := range foreign {
		if !d.urls[calendarKey(c.RemoteURL)] {
			skip[c.ID] = caldav.ClassBadResponse
			continue
		}
		if err := client.Trust(c.RemoteURL); err != nil {
			skip[c.ID] = caldav.ClassBadResponse
		}
	}
	return skip
}

// DiscoveredCalendars checks the calendars an admin wants for a source
// against the server: for CalDAV each URL must be one a discovery with the
// source's credentials returns (password nil: the stored one), and it
// takes the server's writable flag; an ICS source has only its own URL.
// Anything else is ErrInvalid, so no URL on a foreign host can be planted
// to receive the password. A failing discovery is a *RemoteError. An empty
// list needs no discovery.
func (s *Service) DiscoveredCalendars(ctx context.Context, src Source, password *string, want []RemoteCalendar) ([]RemoteCalendar, error) {
	if len(want) == 0 {
		return want, nil
	}
	if src.Kind == KindPlugin {
		return s.DiscoveredPluginCalendars(ctx, src.PluginID, want)
	}
	if src.Kind == KindICS {
		for _, rc := range want {
			if calendarKey(rc.RemoteURL) != calendarKey(src.URL) {
				return nil, invalid("calendars")
			}
		}
		return want, nil
	}
	pass := ""
	if password != nil {
		pass = *password
	} else {
		p, err := s.st.SourceSecret(ctx, src.ID)
		if errors.Is(err, ErrSecretUnreadable) {
			return nil, &RemoteError{Class: ClassSecretMissing}
		}
		if err != nil {
			return nil, err
		}
		pass = p
	}
	found, _, err := s.Discover(ctx, src.Kind, src.URL, src.Username, pass)
	if err != nil {
		return nil, err
	}
	byKey := map[string]caldav.RemoteCalendar{}
	for _, rc := range found {
		byKey[calendarKey(rc.URL)] = rc
	}
	out := make([]RemoteCalendar, 0, len(want))
	for _, rc := range want {
		d, ok := byKey[calendarKey(rc.RemoteURL)]
		if !ok || calendarKey(rc.RemoteURL) == "" {
			return nil, invalid("calendars")
		}
		rc.RemoteURL, rc.Writable = d.URL, d.Writable
		out = append(out, rc)
	}
	return out, nil
}
