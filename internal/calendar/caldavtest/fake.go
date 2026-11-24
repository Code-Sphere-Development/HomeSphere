// Package caldavtest is a small in-memory CalDAV and ICS server for tests
// and the e2e fake. Fake is a plain http.Handler: wrap it in httptest or any
// http.Server.
//
// Layout: "/" answers 405 (so clients fall back to /.well-known/caldav),
// /.well-known/caldav redirects to the principal, the principal names the
// calendar home (optionally on another host, like iCloud), the home lists
// the calendars, calendars answer PROPFIND (ctag) and REPORT (all objects;
// the time-range filter is not evaluated), objects support GET/PUT/DELETE
// with ETags. ICS feeds are served by GET with conditional requests.
package caldavtest

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Config configures a Fake. Empty paths get defaults.
type Config struct {
	// Username/Password, when set, are required as Basic auth on every
	// request (401 otherwise).
	Username, Password string
	// Principal path, default "/principals/user/".
	Principal string
	// Home path, default "/calendars/user/".
	Home string
	// HomeURL, when set, is returned as calendar-home-set instead of Home,
	// e.g. the absolute home URL of a second Fake on another host.
	HomeURL string
}

// Calendar describes a calendar collection below the home.
type Calendar struct {
	// Slug is the last path segment, e.g. "work".
	Slug, Name, Color string
	// Components defaults to VEVENT.
	Components []string
	// ReadOnly reports a privilege set without write and answers 403 on writes.
	ReadOnly bool
	// NoPrivileges omits current-user-privilege-set.
	NoPrivileges bool
}

// Failure overrides the response for one path.
type Failure struct {
	Status   int    // respond with this status (and Location for 3xx)
	Location string // Location header for redirects
	Body     string // raw body (with Status or 207 when Status is 0)
	Size     int64  // stream this many bytes of filler with status 207
}

// Request is a recorded request (Body capped at 1 MiB).
type Request struct {
	Method, Path, Authorization, Body string
}

type object struct {
	ics, etag string
}

type calendar struct {
	Calendar
	ctag    int
	objects map[string]*object // by name
}

type feed struct {
	body, etag string
	modified   time.Time
}

// Fake is an in-memory CalDAV/ICS server.
type Fake struct {
	cfg Config

	mu        sync.Mutex
	calendars map[string]*calendar // by slug
	feeds     map[string]*feed     // by path
	failures  map[string]Failure
	requests  []Request
	seq       int
}

// New returns a Fake with the given configuration.
func New(cfg Config) *Fake {
	if cfg.Principal == "" {
		cfg.Principal = "/principals/user/"
	}
	if cfg.Home == "" {
		cfg.Home = "/calendars/user/"
	}
	return &Fake{cfg: cfg, calendars: map[string]*calendar{}, feeds: map[string]*feed{},
		failures: map[string]Failure{}}
}

// HomePath returns the path of the calendar home.
func (f *Fake) HomePath() string { return f.cfg.Home }

// CalendarPath returns the path of a calendar collection.
func (f *Fake) CalendarPath(slug string) string { return f.cfg.Home + slug + "/" }

// AddCalendar adds (or replaces) a calendar.
func (f *Fake) AddCalendar(c Calendar) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(c.Components) == 0 {
		c.Components = []string{"VEVENT"}
	}
	f.seq++
	f.calendars[c.Slug] = &calendar{Calendar: c, ctag: f.seq, objects: map[string]*object{}}
}

// PutObject stores an object in a calendar and returns its ETag.
func (f *Fake) PutObject(slug, name, ics string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calendars[slug]
	if c == nil {
		panic("caldavtest: unknown calendar " + slug)
	}
	return f.storeLocked(c, name, ics)
}

// DeleteObject removes an object from a calendar.
func (f *Fake) DeleteObject(slug, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.calendars[slug]; c != nil {
		delete(c.objects, name)
		f.seq++
		c.ctag = f.seq
	}
}

// Object returns the stored ICS and ETag of an object.
func (f *Fake) Object(slug, name string) (ics, etag string, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.calendars[slug]; c != nil {
		if o := c.objects[name]; o != nil {
			return o.ics, o.etag, true
		}
	}
	return "", "", false
}

// CTag returns the current ctag of a calendar.
func (f *Fake) CTag(slug string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.calendars[slug]; c != nil {
		return fmt.Sprintf("ctag-%d", c.ctag)
	}
	return ""
}

// SetICS serves body as an ICS feed at path with a fresh ETag and
// Last-Modified (modified).
func (f *Fake) SetICS(path, body string, modified time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	f.feeds[path] = &feed{body: body, etag: fmt.Sprintf(`"ics-%d"`, f.seq), modified: modified.UTC().Truncate(time.Second)}
}

// SetFailure overrides the response for path; a zero Failure clears it.
func (f *Fake) SetFailure(path string, fl Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if fl == (Failure{}) {
		delete(f.failures, path)
		return
	}
	f.failures[path] = fl
}

// Requests returns the recorded requests.
func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.requests...)
}

// Count returns how many requests used method.
func (f *Fake) Count(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r.Method == method {
			n++
		}
	}
	return n
}

// ResetRequests forgets the recorded requests.
func (f *Fake) ResetRequests() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = nil
}

func (f *Fake) storeLocked(c *calendar, name, ics string) string {
	f.seq++
	etag := fmt.Sprintf(`"etag-%d"`, f.seq)
	c.objects[name] = &object{ics: ics, etag: etag}
	c.ctag = f.seq
	return etag
}

// ServeHTTP implements http.Handler.
func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, Request{Method: r.Method, Path: r.URL.Path, Authorization: r.Header.Get("Authorization"),
		Body: string(body[:min(len(body), 1<<20)])})

	if fl, ok := f.failures[r.URL.Path]; ok {
		f.mu.Unlock()
		serveFailure(w, fl)
		f.mu.Lock()
		return
	}
	if f.cfg.Username != "" || f.cfg.Password != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != f.cfg.Username || p != f.cfg.Password {
			w.Header().Set("WWW-Authenticate", `Basic realm="caldavtest"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}
	path := r.URL.Path
	switch {
	case f.feeds[path] != nil:
		f.serveFeed(w, r, f.feeds[path])
	case path == "/.well-known/caldav":
		http.Redirect(w, r, f.cfg.Principal, http.StatusMovedPermanently)
	case same(path, f.cfg.Principal) && r.Method == "PROPFIND":
		home := f.cfg.Home
		if f.cfg.HomeURL != "" {
			home = f.cfg.HomeURL
		}
		writeMultistatus(w, response(f.cfg.Principal, `<d:resourcetype><d:collection/><d:principal/></d:resourcetype>`+
			`<d:current-user-principal><d:href>`+esc(f.cfg.Principal)+`</d:href></d:current-user-principal>`+
			`<c:calendar-home-set><d:href>`+esc(home)+`</d:href></c:calendar-home-set>`))
	case same(path, f.cfg.Home) && r.Method == "PROPFIND":
		f.serveHome(w, r)
	case strings.HasPrefix(path, f.cfg.Home):
		f.serveCalendarPath(w, r, strings.TrimPrefix(path, f.cfg.Home), body)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		http.NotFound(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func serveFailure(w http.ResponseWriter, fl Failure) {
	if fl.Location != "" {
		w.Header().Set("Location", fl.Location)
	}
	status := fl.Status
	if status == 0 {
		status = http.StatusMultiStatus
	}
	switch {
	case fl.Size > 0:
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(status)
		chunk := bytes.Repeat([]byte("x"), 64<<10)
		for n := fl.Size; n > 0; n -= int64(len(chunk)) {
			if n < int64(len(chunk)) {
				chunk = chunk[:n]
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	default:
		w.WriteHeader(status)
		_, _ = io.WriteString(w, fl.Body)
	}
}

func (f *Fake) serveHome(w http.ResponseWriter, r *http.Request) {
	resps := []string{response(f.cfg.Home, `<d:resourcetype><d:collection/></d:resourcetype>`)}
	if r.Header.Get("Depth") != "0" {
		slugs := make([]string, 0, len(f.calendars))
		for s := range f.calendars {
			slugs = append(slugs, s)
		}
		sort.Strings(slugs)
		for _, s := range slugs {
			resps = append(resps, f.calendarResponse(f.calendars[s]))
		}
	}
	writeMultistatus(w, resps...)
}

func (f *Fake) calendarResponse(c *calendar) string {
	var b strings.Builder
	b.WriteString(`<d:resourcetype><d:collection/><c:calendar/></d:resourcetype>`)
	b.WriteString(`<d:displayname>` + esc(c.Name) + `</d:displayname>`)
	if c.Color != "" {
		b.WriteString(`<a:calendar-color>` + esc(c.Color) + `</a:calendar-color>`)
	}
	b.WriteString(fmt.Sprintf(`<cs:getctag>ctag-%d</cs:getctag>`, c.ctag))
	b.WriteString(`<c:supported-calendar-component-set>`)
	for _, comp := range c.Components {
		b.WriteString(`<c:comp name="` + esc(comp) + `"/>`)
	}
	b.WriteString(`</c:supported-calendar-component-set>`)
	if !c.NoPrivileges {
		b.WriteString(`<d:current-user-privilege-set><d:privilege><d:read/></d:privilege>`)
		if !c.ReadOnly {
			b.WriteString(`<d:privilege><d:write/></d:privilege>`)
		}
		b.WriteString(`</d:current-user-privilege-set>`)
	}
	return response(f.CalendarPath(c.Slug), b.String())
}

func (f *Fake) serveCalendarPath(w http.ResponseWriter, r *http.Request, rest string, body []byte) {
	slug, name, _ := strings.Cut(rest, "/")
	c := f.calendars[slug]
	if c == nil {
		http.NotFound(w, r)
		return
	}
	if name == "" {
		switch r.Method {
		case "PROPFIND":
			writeMultistatus(w, f.calendarResponse(c))
		case "REPORT":
			names := make([]string, 0, len(c.objects))
			for n := range c.objects {
				names = append(names, n)
			}
			sort.Strings(names)
			resps := make([]string, 0, len(names))
			for _, n := range names {
				o := c.objects[n]
				resps = append(resps, response((&url.URL{Path: f.CalendarPath(slug) + n}).EscapedPath(),
					`<d:getetag>`+esc(o.etag)+`</d:getetag><c:calendar-data>`+esc(o.ics)+`</c:calendar-data>`))
			}
			writeMultistatus(w, resps...)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}
	o := c.objects[name]
	switch r.Method {
	case http.MethodGet:
		if o == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("ETag", o.etag)
		w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
		_, _ = io.WriteString(w, o.ics)
	case http.MethodPut:
		if c.ReadOnly {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if !preconditionOK(r, o) {
			http.Error(w, "precondition failed", http.StatusPreconditionFailed)
			return
		}
		etag := f.storeLocked(c, name, string(body))
		w.Header().Set("ETag", etag)
		if o == nil {
			w.WriteHeader(http.StatusCreated)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
	case http.MethodDelete:
		if c.ReadOnly {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if o == nil {
			http.NotFound(w, r)
			return
		}
		if !preconditionOK(r, o) {
			http.Error(w, "precondition failed", http.StatusPreconditionFailed)
			return
		}
		delete(c.objects, name)
		f.seq++
		c.ctag = f.seq
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func preconditionOK(r *http.Request, o *object) bool {
	if r.Header.Get("If-None-Match") == "*" && o != nil {
		return false
	}
	if m := r.Header.Get("If-Match"); m != "" && (o == nil || (m != "*" && m != o.etag)) {
		return false
	}
	return true
}

func (f *Fake) serveFeed(w http.ResponseWriter, r *http.Request, fd *feed) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("ETag", fd.etag)
	w.Header().Set("Last-Modified", fd.modified.Format(http.TimeFormat))
	if inm := r.Header.Get("If-None-Match"); inm != "" {
		if inm == fd.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	} else if ims := r.Header.Get("If-Modified-Since"); ims != "" {
		if t, err := http.ParseTime(ims); err == nil && !fd.modified.After(t) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	_, _ = io.WriteString(w, fd.body)
}

func same(a, b string) bool { return strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/") }

func response(href, props string) string {
	return `<d:response><d:href>` + esc(href) + `</d:href><d:propstat><d:prop>` + props +
		`</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`
}

func writeMultistatus(w http.ResponseWriter, responses ...string) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = io.WriteString(w, `<?xml version="1.0" encoding="utf-8"?>`+
		`<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" `+
		`xmlns:cs="http://calendarserver.org/ns/" xmlns:a="http://apple.com/ns/ical/">`+
		strings.Join(responses, "")+`</d:multistatus>`)
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
