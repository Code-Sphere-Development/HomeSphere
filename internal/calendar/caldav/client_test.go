package caldav

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"smarthome/internal/calendar/caldavtest"
)

const (
	testUser  = "anna"
	testPass  = "geheim"
	sampleICS = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:a@x\r\nDTSTART:20261124T080000Z\r\nSUMMARY:Test\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
)

type env struct {
	fake   *caldavtest.Fake
	srv    *httptest.Server
	client *Client
}

func newEnv(t *testing.T, cfg caldavtest.Config) *env {
	t.Helper()
	if cfg.Username == "" {
		cfg.Username, cfg.Password = testUser, testPass
	}
	f := caldavtest.New(cfg)
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, testUser, testPass, Options{HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return &env{fake: f, srv: srv, client: c}
}

func wantClass(t *testing.T, err error, class string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want error of class %s, got nil", class)
	}
	if got := ErrorClass(err); got != class {
		t.Fatalf("ErrorClass(%v) = %q, want %q", err, got, class)
	}
}

func TestClientDiscoverWellKnown(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit", Color: "#FF8800FF"})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "private", Name: "privat", ReadOnly: true})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "family", Name: "Familie", NoPrivileges: true, Color: "blue"})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "todo", Name: "Aufgaben", Components: []string{"VTODO"}})

	got, err := e.client.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []RemoteCalendar{
		{URL: e.srv.URL + e.fake.CalendarPath("work"), Name: "Arbeit", Color: "#ff8800", Writable: true},
		{URL: e.srv.URL + e.fake.CalendarPath("family"), Name: "Familie", Writable: true},
		{URL: e.srv.URL + e.fake.CalendarPath("private"), Name: "privat", Writable: false},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d calendars: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("calendar %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	sawWellKnown := false
	for _, r := range e.fake.Requests() {
		if r.Path == "/.well-known/caldav" {
			sawWellKnown = true
		}
		if r.Authorization == "" {
			t.Errorf("request %s %s without credentials", r.Method, r.Path)
		}
	}
	if !sawWellKnown {
		t.Error("discovery did not use /.well-known/caldav")
	}
}

func TestClientDiscoverCrossHostLikeICloud(t *testing.T) {
	b := newEnv(t, caldavtest.Config{})
	b.fake.AddCalendar(caldavtest.Calendar{Slug: "home", Name: "Zuhause"})
	a := newEnv(t, caldavtest.Config{HomeURL: b.srv.URL + b.fake.HomePath()})

	got, err := a.client.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].URL != b.srv.URL+b.fake.CalendarPath("home") || got[0].Name != "Zuhause" {
		t.Fatalf("got %+v", got)
	}
	for _, r := range b.fake.Requests() {
		if r.Authorization == "" {
			t.Errorf("server-named host got %s %s without credentials", r.Method, r.Path)
		}
	}
	if _, err := a.client.CTag(context.Background(), got[0].URL); err != nil {
		t.Fatalf("CTag on cross-host calendar: %v", err)
	}

	// A fresh client (the sync after a restart) must Trust the stored URL.
	fresh, err := New(a.srv.URL, testUser, testPass, Options{HTTP: a.srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	b.fake.ResetRequests()
	_, err = fresh.CTag(context.Background(), got[0].URL)
	wantClass(t, err, ClassBadResponse)
	if !errors.Is(err, ErrUntrustedHost) || len(b.fake.Requests()) != 0 {
		t.Fatalf("untrusted host: err = %v, requests = %d", err, len(b.fake.Requests()))
	}
	if err := fresh.Trust(got[0].URL); err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.CTag(context.Background(), got[0].URL); err != nil {
		t.Fatalf("CTag after Trust: %v", err)
	}
}

func TestClientDiscoveryIgnoresForeignRedirectTarget(t *testing.T) {
	ms := func(props string) string {
		return `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:response><d:href>/x</d:href>` +
			`<d:propstat><d:prop>` + props + `</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`
	}
	for name, props := range map[string]string{
		"principal": `<d:current-user-principal><d:href>/p/</d:href></d:current-user-principal>`,
		"home":      `<c:calendar-home-set><d:href>/h/</d:href></c:calendar-home-set>`,
		"calendar":  `<d:resourcetype><d:collection/><c:calendar/></d:resourcetype>`,
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, caldavtest.Config{})
			evilFake := caldavtest.New(caldavtest.Config{})
			evilFake.SetFailure("/x", caldavtest.Failure{Body: ms(props)})
			evil := httptest.NewTLSServer(evilFake)
			defer evil.Close()
			e.fake.SetFailure("/", caldavtest.Failure{Status: http.StatusTemporaryRedirect, Location: evil.URL + "/x"})

			got, err := e.client.Discover(context.Background())
			if err == nil || !errors.Is(err, ErrUntrustedHost) {
				t.Fatalf("Discover = %+v, %v; want ErrUntrustedHost", got, err)
			}
			wantClass(t, err, ClassBadResponse)
			reqs := evilFake.Requests()
			if len(reqs) != 1 || reqs[0].Path != "/x" || reqs[0].Authorization != "" {
				t.Fatalf("foreign host requests = %+v", reqs)
			}
		})
	}
}

func TestClientDirectCalendarURL(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit"})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "other", Name: "Anderer"})
	c, err := New(e.srv.URL+e.fake.CalendarPath("work"), testUser, testPass, Options{HTTP: e.srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "Arbeit" || !got[0].Writable {
		t.Fatalf("got %+v", got)
	}
	if n := e.fake.Count("PROPFIND"); n != 1 {
		t.Errorf("PROPFIND count = %d, want 1", n)
	}
}

func TestClientCTagStable(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit"})
	etag := e.fake.PutObject("work", "a.ics", sampleICS)
	cal := e.srv.URL + e.fake.CalendarPath("work")
	ctx := context.Background()

	c1, err := e.client.CTag(ctx, cal)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := e.client.CTag(ctx, cal)
	if err != nil {
		t.Fatal(err)
	}
	if c1 == "" || c1 != c2 {
		t.Fatalf("ctag not stable: %q vs %q", c1, c2)
	}
	if n := e.fake.Count("REPORT"); n != 0 {
		t.Fatalf("CTag issued %d REPORTs", n)
	}

	from := time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC)
	objs, err := e.client.FetchEvents(ctx, cal, from, from.AddDate(0, 0, 430))
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 1 || objs[0].Href != cal+"a.ics" || objs[0].ETag != etag || objs[0].ICS != sampleICS {
		t.Fatalf("objects = %+v", objs)
	}
	if n := e.fake.Count("REPORT"); n != 1 {
		t.Fatalf("REPORT count = %d", n)
	}
	for _, r := range e.fake.Requests() {
		if r.Method == "REPORT" && (!strings.Contains(r.Body, `start="20261025T000000Z"`) ||
			!strings.Contains(r.Body, `end="`+from.AddDate(0, 0, 430).Format("20060102T150405Z")+`"`)) {
			t.Fatalf("REPORT body lacks the time range: %s", r.Body)
		}
	}

	e.fake.PutObject("work", "b.ics", sampleICS)
	c3, err := e.client.CTag(ctx, cal)
	if err != nil {
		t.Fatal(err)
	}
	if c3 == c1 {
		t.Fatal("ctag did not change after a write")
	}
}

func TestClientAuthError(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit"})
	c, err := New(e.srv.URL, testUser, "falsch", Options{HTTP: e.srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Discover(context.Background())
	wantClass(t, err, ClassAuth)
	if strings.Contains(err.Error(), "unauthorized") {
		t.Errorf("error leaks server text: %v", err)
	}
	_, err = c.CTag(context.Background(), e.srv.URL+e.fake.CalendarPath("work"))
	wantClass(t, err, ClassAuth)
}

func TestClientNotFound(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	_, err := e.client.CTag(context.Background(), e.srv.URL+e.fake.CalendarPath("gone"))
	wantClass(t, err, ClassNotFound)
}

func TestClientBodyTooLarge(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit"})
	cal := e.srv.URL + e.fake.CalendarPath("work")
	e.fake.SetFailure(e.fake.CalendarPath("work"), caldavtest.Failure{Size: 50 << 20})
	_, err := e.client.CTag(context.Background(), cal)
	wantClass(t, err, ClassTooLarge)
	_, err = e.client.FetchEvents(context.Background(), cal, time.Now(), time.Now().Add(time.Hour))
	wantClass(t, err, ClassTooLarge)

	e.fake.SetFailure("/feed.ics", caldavtest.Failure{Status: 200, Size: MaxBody + 1})
	_, _, _, _, err = e.client.FetchICS(context.Background(), e.srv.URL+"/feed.ics", "", "", "", "")
	wantClass(t, err, ClassTooLarge)
}

func TestClientRefusesHTTPSDowngrade(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	plainFake := caldavtest.New(caldavtest.Config{})
	plain := httptest.NewServer(plainFake)
	defer plain.Close()
	e.fake.SetFailure("/cal/", caldavtest.Failure{Status: http.StatusMovedPermanently, Location: plain.URL + "/cal/"})

	_, err := e.client.CTag(context.Background(), e.srv.URL+"/cal/")
	wantClass(t, err, ClassUnreachable)
	if !errors.Is(err, ErrRedirect) {
		t.Errorf("err = %v, want ErrRedirect", err)
	}
	if n := len(plainFake.Requests()); n != 0 {
		t.Fatalf("plain HTTP server received %d requests", n)
	}
}

func TestClientRedirectLimit(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.SetFailure("/loop", caldavtest.Failure{Status: http.StatusTemporaryRedirect, Location: "/loop"})
	_, err := e.client.CTag(context.Background(), e.srv.URL+"/loop")
	wantClass(t, err, ClassUnreachable)
	if n := len(e.fake.Requests()); n != MaxRedirects+1 {
		t.Errorf("requests = %d, want %d", n, MaxRedirects+1)
	}
}

func TestClientNoCredentialsToForeignRedirect(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	foreignFake := caldavtest.New(caldavtest.Config{})
	foreignFake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Fremd"})
	foreign := httptest.NewTLSServer(foreignFake)
	defer foreign.Close()
	e.fake.SetFailure("/cal/", caldavtest.Failure{Status: http.StatusTemporaryRedirect,
		Location: foreign.URL + foreignFake.CalendarPath("work")})

	if _, err := e.client.CTag(context.Background(), e.srv.URL+"/cal/"); err != nil {
		t.Fatal(err)
	}
	reqs := foreignFake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("foreign host requests = %d", len(reqs))
	}
	if reqs[0].Method != "PROPFIND" {
		t.Errorf("redirect changed method to %s", reqs[0].Method)
	}
	if reqs[0].Authorization != "" {
		t.Fatal("credentials sent to a foreign redirect target")
	}
	if own := e.fake.Requests(); len(own) != 1 || own[0].Authorization == "" {
		t.Fatalf("configured host requests = %+v", own)
	}

	// Object hrefs from the foreign host are never trusted.
	foreignFake.PutObject("work", "a.ics", sampleICS)
	objs, err := e.client.FetchEvents(context.Background(), e.srv.URL+"/cal/", time.Now(), time.Now().Add(time.Hour))
	if err != nil || len(objs) != 0 {
		t.Fatalf("FetchEvents via foreign redirect = %+v, %v", objs, err)
	}
}

func TestClientWriteStaysOnTrustedHosts(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit"})
	otherFake := caldavtest.New(caldavtest.Config{})
	otherFake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Fremd"})
	other := httptest.NewTLSServer(otherFake)
	defer other.Close()
	ctx := context.Background()
	cal := e.srv.URL + e.fake.CalendarPath("work")
	otherHost := strings.TrimPrefix(other.URL, "https://")

	for _, href := range []string{"//" + otherHost + "/calendars/user/work/x.ics", other.URL + "/calendars/user/work/x.ics"} {
		_, err := e.client.Put(ctx, cal, href, sampleICS, "", true)
		if !errors.Is(err, ErrOutsideCalendar) {
			t.Errorf("Put(%s) err = %v, want ErrOutsideCalendar", href, err)
		}
		wantClass(t, err, ClassBadResponse)
	}
	err := e.client.Delete(ctx, cal, other.URL+"/calendars/user/work/x.ics", "")
	if !errors.Is(err, ErrOutsideCalendar) {
		t.Errorf("Delete err = %v", err)
	}
	// The collection itself must be on a trusted host.
	_, err = e.client.Put(ctx, other.URL+"/calendars/user/work/", "x.ics", sampleICS, "", true)
	if !errors.Is(err, ErrUntrustedHost) {
		t.Errorf("Put on untrusted collection err = %v", err)
	}

	// PUT/DELETE redirected to another host are refused (no body re-sent).
	e.fake.SetFailure(e.fake.CalendarPath("work")+"r.ics", caldavtest.Failure{Status: http.StatusTemporaryRedirect,
		Location: other.URL + "/calendars/user/work/r.ics"})
	_, err = e.client.Put(ctx, cal, "r.ics", sampleICS, "", true)
	wantClass(t, err, ClassUnreachable)
	if !errors.Is(err, ErrRedirect) {
		t.Errorf("Put redirect err = %v", err)
	}
	err = e.client.Delete(ctx, cal, cal+"r.ics", "")
	wantClass(t, err, ClassUnreachable)
	if n := len(otherFake.Requests()); n != 0 {
		t.Fatalf("other host received %d requests", n)
	}
}

func TestClientWriteRefusesTraversal(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit"})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "other", Name: "Anderer"})
	e.fake.PutObject("other", "x.ics", sampleICS)
	ctx := context.Background()
	cal := e.srv.URL + e.fake.CalendarPath("work")
	e.fake.ResetRequests()

	segments := []string{"", " ", ".", "..", "a/b.ics", "../other/x.ics", `..\other\x.ics`, "x.ics?q=1", "x.ics#f", "a\x00b.ics"}
	absolute := []string{
		cal + "../other/x.ics",
		cal + "%2e%2e/other/x.ics",
		cal + "./x.ics",
		cal + "a//x.ics",
		cal + "x.ics?q=1",
		cal,
		e.srv.URL + e.fake.CalendarPath("other") + "x.ics",
		e.srv.URL + "/x.ics",
		strings.Replace(cal, "https://", "http://", 1) + "x.ics",
		"/calendars/user/work/x.ics",
	}
	for _, href := range append(segments, absolute...) {
		_, err := e.client.Put(ctx, cal, href, sampleICS, "", true)
		if !errors.Is(err, ErrOutsideCalendar) {
			t.Errorf("Put(%q) err = %v, want ErrOutsideCalendar", href, err)
		}
	}
	for _, href := range absolute {
		err := e.client.Delete(ctx, cal, href, "")
		if !errors.Is(err, ErrOutsideCalendar) {
			t.Errorf("Delete(%q) err = %v, want ErrOutsideCalendar", href, err)
		}
		wantClass(t, err, ClassBadResponse)
	}
	if n := len(e.fake.Requests()); n != 0 {
		t.Fatalf("server received %d requests", n)
	}
	if _, _, ok := e.fake.Object("other", "x.ics"); !ok {
		t.Fatal("object of another calendar touched")
	}

	// A segment with characters that need escaping stays one member.
	if _, err := e.client.Put(ctx, cal, "a b:c%.ics", sampleICS, "", true); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := e.fake.Object("work", "a b:c%.ics"); !ok {
		t.Fatalf("escaped segment not stored: %+v", e.fake.Requests())
	}
	// Absolute member hrefs (stored from FetchEvents) are accepted.
	objs, err := e.client.FetchEvents(ctx, cal, time.Now(), time.Now().Add(time.Hour))
	if err != nil || len(objs) != 1 {
		t.Fatalf("FetchEvents = %+v, %v", objs, err)
	}
	if _, err := e.client.Put(ctx, cal, objs[0].Href, sampleICS, objs[0].ETag, false); err != nil {
		t.Fatalf("Put on stored href: %v", err)
	}
	if err := e.client.Delete(ctx, strings.TrimSuffix(cal, "/"), objs[0].Href, ""); err != nil {
		t.Fatalf("Delete on stored href: %v", err)
	}
}

func TestClientDestinationPolicy(t *testing.T) {
	resolve := func(_ context.Context, host string) ([]net.IP, error) {
		m := map[string]string{
			"meta.example.test":   "169.254.169.254",
			"mapped.example.test": "::ffff:169.254.169.254",
			"ll6.example.test":    "fe80::1",
			"zero.example.test":   "0.0.0.1",
			"unspec.example.test": "::",
			"mcast.example.test":  "224.0.0.251",
			"mcast6.example.test": "ff02::1",
		}
		if ip, ok := m[host]; ok {
			return []net.IP{net.ParseIP(ip)}, nil
		}
		return nil, errors.New("no such host")
	}
	noDial := &http.Transport{DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
		t.Errorf("unexpected dial to %s", addr)
		return nil, errors.New("no network")
	}}
	hosts := []string{"meta.example.test", "mapped.example.test", "ll6.example.test", "zero.example.test",
		"unspec.example.test", "mcast.example.test", "mcast6.example.test",
		"169.254.169.254", "[fe80::1]", "0.0.0.0", "[::]", "[::ffff:169.254.169.254]", "239.1.2.3"}
	for _, host := range hosts {
		for _, scheme := range []string{"https", "http"} {
			base := scheme + "://" + host + "/"
			c, err := New(base, "", "", Options{HTTP: &http.Client{Transport: noDial}, Resolve: resolve})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Discover(context.Background())
			wantClass(t, err, ClassUnreachable)
			if !errors.Is(err, ErrForbiddenDestination) {
				t.Errorf("%s: err = %v, want ErrForbiddenDestination", base, err)
			}
			_, _, _, _, err = c.FetchICS(context.Background(), base+"f.ics", "", "", "", "")
			if !errors.Is(err, ErrForbiddenDestination) {
				t.Errorf("%s: FetchICS err = %v", base, err)
			}
		}
	}

	// Every hop is checked: a redirect to the metadata address is refused.
	e := newEnv(t, caldavtest.Config{})
	c, err := New(e.srv.URL, testUser, testPass, Options{HTTP: e.srv.Client(), Resolve: resolve})
	if err != nil {
		t.Fatal(err)
	}
	e.fake.SetFailure("/cal/", caldavtest.Failure{Status: http.StatusTemporaryRedirect, Location: "https://meta.example.test/latest/"})
	_, err = c.CTag(context.Background(), e.srv.URL+"/cal/")
	if !errors.Is(err, ErrForbiddenDestination) {
		t.Fatalf("redirect hop err = %v", err)
	}
}

func TestClientRefuses303ForDAVMethods(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit"})
	e.fake.SetFailure("/see/", caldavtest.Failure{Status: http.StatusSeeOther, Location: e.fake.CalendarPath("work")})
	_, err := e.client.CTag(context.Background(), e.srv.URL+"/see/")
	wantClass(t, err, ClassBadResponse)
	if !errors.Is(err, ErrRedirect) {
		t.Errorf("err = %v, want ErrRedirect", err)
	}
	// GET (ICS) may follow a 303.
	e.fake.SetICS("/feed.ics", sampleICS, time.Now())
	e.fake.SetFailure("/old.ics", caldavtest.Failure{Status: http.StatusSeeOther, Location: "/feed.ics"})
	if _, _, _, _, err := e.client.FetchICS(context.Background(), e.srv.URL+"/old.ics", testUser, testPass, "", ""); err != nil {
		t.Fatalf("FetchICS via 303: %v", err)
	}
}

// failTransport fails the test when a request reaches the network.
type failTransport struct{ t *testing.T }

func (f failTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Errorf("unexpected request to %s", r.URL)
	return nil, errors.New("no network")
}

func TestClientRefusesPlainBasicAuthPublic(t *testing.T) {
	resolve := func(_ context.Context, host string) ([]net.IP, error) {
		switch host {
		case "calendar.example.test":
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		case "nas.example.test":
			return []net.IP{net.ParseIP("192.168.1.5")}, nil
		case "homeserver.local":
			return []net.IP{net.ParseIP("192.168.1.6")}, nil
		case "rebind.local":
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		case "mixed.example.test":
			return []net.IP{net.ParseIP("10.0.0.2"), net.ParseIP("8.8.8.8")}, nil
		}
		return nil, errors.New("no such host")
	}
	// The check runs in the dialer: the resolved peer addresses must all be
	// local, otherwise nothing is dialled (rebind.local: a .local name with a
	// public address).
	noDial := &http.Transport{DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
		t.Errorf("unexpected dial to %s", addr)
		return nil, errors.New("no network")
	}}
	for _, host := range []string{"calendar.example.test", "mixed.example.test", "8.8.8.8", "rebind.local"} {
		c, err := New("http://"+host+"/dav/", testUser, testPass,
			Options{HTTP: &http.Client{Transport: noDial}, Resolve: resolve})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Discover(context.Background())
		wantClass(t, err, ClassUnreachable)
		if !errors.Is(err, ErrInsecureAuth) {
			t.Errorf("%s: err = %v, want ErrInsecureAuth", host, err)
		}
		_, _, _, _, err = c.FetchICS(context.Background(), "http://"+host+"/f.ics", testUser, testPass, "", "")
		if !errors.Is(err, ErrInsecureAuth) {
			t.Errorf("%s: FetchICS err = %v, want ErrInsecureAuth", host, err)
		}
	}

	// A RoundTripper the client cannot wrap cannot enforce the destination
	// policy: every request is refused.
	c, err := New("http://192.168.1.5/dav/", testUser, testPass, Options{HTTP: &http.Client{Transport: failTransport{t}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Discover(context.Background()); !errors.Is(err, ErrForbiddenDestination) {
		t.Errorf("custom transport: err = %v, want ErrForbiddenDestination", err)
	}

	// Local hosts over plain HTTP are allowed (Nextcloud in the home network).
	f := caldavtest.New(caldavtest.Config{Username: testUser, Password: testPass})
	f.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit"})
	plain := httptest.NewServer(f)
	defer plain.Close()
	addr := plain.Listener.Addr().String()
	hc := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
	_, port, _ := net.SplitHostPort(addr)
	for _, base := range []string{plain.URL, "http://nas.example.test:" + port, "http://homeserver.local:" + port} {
		c, err := New(base, testUser, testPass, Options{HTTP: hc, Resolve: resolve})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := c.Discover(context.Background()); err != nil || len(got) != 1 {
			t.Errorf("%s: Discover = %+v, %v", base, got, err)
		}
	}

	// Without credentials plain HTTP to public hosts is fine (ICS feeds).
	c, _ = New(plain.URL, "", "", Options{})
	if c.creds.empty() != true {
		t.Error("empty credentials not detected")
	}
}

func TestLocalIP(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "10.1.2.3": true, "172.16.0.1": true, "192.168.0.10": true,
		"fd00::1": true, "169.254.1.1": false, "fe80::1": false, "8.8.8.8": false, "2001:db8::1": false,
		"172.32.0.1": false,
	} {
		if got := localIP(net.ParseIP(host)); got != want {
			t.Errorf("localIP(%s) = %v, want %v", host, got, want)
		}
	}
}

func TestClientPutCreateAndConflict(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "work", Name: "Arbeit"})
	e.fake.AddCalendar(caldavtest.Calendar{Slug: "ro", Name: "Nur lesen", ReadOnly: true})
	ctx := context.Background()
	cal := strings.TrimSuffix(e.srv.URL+e.fake.CalendarPath("work"), "/")

	etag1, err := e.client.Put(ctx, cal, "new.ics", sampleICS, "", true)
	if err != nil || etag1 == "" {
		t.Fatalf("create: %q, %v", etag1, err)
	}
	if ics, etag, ok := e.fake.Object("work", "new.ics"); !ok || ics != sampleICS || etag != etag1 {
		t.Fatalf("stored object = %q %q %v", ics, etag, ok)
	}
	if _, err := e.client.Put(ctx, cal, "new.ics", sampleICS, "", true); !errors.Is(err, ErrPreconditionFailed) {
		t.Fatalf("second create err = %v", err)
	}
	updated := strings.Replace(sampleICS, "SUMMARY:Test", "SUMMARY:Neu", 1)
	etag2, err := e.client.Put(ctx, cal, "new.ics", updated, etag1, false)
	if err != nil || etag2 == "" || etag2 == etag1 {
		t.Fatalf("update: %q, %v", etag2, err)
	}
	if _, err := e.client.Put(ctx, cal, "new.ics", sampleICS, etag1, false); !errors.Is(err, ErrPreconditionFailed) {
		t.Fatalf("stale update err = %v", err)
	}
	href := e.srv.URL + e.fake.CalendarPath("work") + "new.ics"
	if err := e.client.Delete(ctx, cal, href, etag1); !errors.Is(err, ErrPreconditionFailed) {
		t.Fatalf("stale delete err = %v", err)
	}
	if err := e.client.Delete(ctx, cal, href, etag2); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, _, ok := e.fake.Object("work", "new.ics"); ok {
		t.Fatal("object still there")
	}
	wantClass(t, e.client.Delete(ctx, cal, href, ""), ClassNotFound)

	_, err = e.client.Put(ctx, e.srv.URL+e.fake.CalendarPath("ro"), "x.ics", sampleICS, "", true)
	wantClass(t, err, ClassAuth)
}

func TestClientFetchICSConditional(t *testing.T) {
	e := newEnv(t, caldavtest.Config{Username: "-", Password: "-"})
	mod := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	e.fake.SetICS("/feeds/holidays.ics", sampleICS, mod)
	webcal := "webcal://" + strings.TrimPrefix(e.srv.URL, "https://") + "/feeds/holidays.ics"
	ctx := context.Background()

	body, etag, lm, changed, err := e.client.FetchICS(ctx, webcal, "-", "-", "", "")
	if err != nil || !changed || body != sampleICS || etag == "" || lm == "" {
		t.Fatalf("first fetch: %q %q %q %v %v", body, etag, lm, changed, err)
	}
	body, etag2, lm2, changed, err := e.client.FetchICS(ctx, webcal, "-", "-", etag, lm)
	if err != nil || changed || body != "" || etag2 != etag || lm2 != lm {
		t.Fatalf("conditional fetch: %q %q %q %v %v", body, etag2, lm2, changed, err)
	}
	if _, _, _, changed, err := e.client.FetchICS(ctx, webcal, "-", "-", "", lm); err != nil || changed {
		t.Fatalf("If-Modified-Since fetch: %v %v", changed, err)
	}

	e.fake.SetICS("/feeds/holidays.ics", strings.Replace(sampleICS, "Test", "Neu", 1), mod.Add(time.Hour))
	body, etag3, _, changed, err := e.client.FetchICS(ctx, webcal, "-", "-", etag, lm)
	if err != nil || !changed || !strings.Contains(body, "Neu") || etag3 == etag {
		t.Fatalf("changed fetch: %q %q %v %v", body, etag3, changed, err)
	}

	_, _, _, _, err = e.client.FetchICS(ctx, webcal, "-", "falsch", "", "")
	wantClass(t, err, ClassAuth)
	_, _, _, _, err = e.client.FetchICS(ctx, e.srv.URL+"/feeds/missing.ics", "-", "-", "", "")
	wantClass(t, err, ClassNotFound)
}

func TestClientGarbageResponse(t *testing.T) {
	e := newEnv(t, caldavtest.Config{})
	ctx := context.Background()
	deep := strings.Repeat("<a>", 20000) + strings.Repeat("</a>", 20000)
	cases := map[string]caldavtest.Failure{
		"/notxml/":    {Body: "<html><body>Wartung"},
		"/wrongroot/": {Body: `<?xml version="1.0"?><foo xmlns="DAV:"/>`},
		"/deep/":      {Body: `<d:multistatus xmlns:d="DAV:"><d:response><d:href>/x</d:href><d:propstat><d:prop><d:displayname>` + deep + `</d:displayname></d:prop></d:propstat></d:response></d:multistatus>`},
		"/okhtml/":    {Status: 200, Body: "<html>hallo</html>"},
		"/teapot/":    {Status: 418},
	}
	for path, fl := range cases {
		e.fake.SetFailure(path, fl)
		_, err := e.client.CTag(ctx, e.srv.URL+path)
		wantClass(t, err, ClassBadResponse)
		_, err = e.client.FetchEvents(ctx, e.srv.URL+path, time.Now(), time.Now().Add(time.Hour))
		wantClass(t, err, ClassBadResponse)
	}

	e.fake.SetFailure("/feed.ics", caldavtest.Failure{Status: 200, Body: "<!doctype html><p>Login</p>"})
	_, _, _, _, err := e.client.FetchICS(ctx, e.srv.URL+"/feed.ics", "", "", "", "")
	wantClass(t, err, ClassBadResponse)

	// Discovery against a server that answers nothing useful.
	e.fake.SetFailure("/", caldavtest.Failure{Body: "garbage"})
	e.fake.SetFailure("/.well-known/caldav", caldavtest.Failure{Body: "<<<"})
	_, err = e.client.Discover(ctx)
	wantClass(t, err, ClassBadResponse)
}

func TestClientTimeout(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(block)
	c, err := New(srv.URL, "", "", Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = c.CTag(ctx, srv.URL+"/cal/")
	wantClass(t, err, ClassTimeout)
}

func TestNewRejectsBadURLs(t *testing.T) {
	for _, raw := range []string{"", "ftp://x/", "/relative", "https://user:pw@host/"} {
		if _, err := New(raw, "", "", Options{}); err == nil {
			t.Errorf("New(%q) accepted", raw)
		}
	}
	c, err := New("webcal://example.test/cal.ics", "", "", Options{})
	if err != nil || c.base.Scheme != "https" {
		t.Fatalf("webcal: %v %v", c, err)
	}
}

func TestNormalizeColor(t *testing.T) {
	for in, want := range map[string]string{
		"#FF8800FF": "#ff8800", "#00aa11": "#00aa11", "blue": "", "#12345": "", "#GGGGGG": "", "": "",
	} {
		if got := normalizeColor(in); got != want {
			t.Errorf("normalizeColor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestErrorClassUnknown(t *testing.T) {
	if ErrorClass(nil) != "" {
		t.Error("nil error has a class")
	}
	if ErrorClass(ErrPreconditionFailed) != ClassBadResponse {
		t.Error("precondition class")
	}
}
